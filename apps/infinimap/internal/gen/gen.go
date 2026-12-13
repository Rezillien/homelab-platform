// Package gen asks the model what is in a cell: it builds the prompt from
// the cell's context, constrains the reply with a JSON Schema, checks the
// options again, and draws one by weight.
package gen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"infinimap/internal/world"
)

// Palette is the 16 colour names the model may use, in order, with what
// each one stands for. The page maps each to a colour for light and dark
// mode.
var Palette = []string{
	"water", "deep", "grass", "meadow", "forest", "sand", "earth", "stone",
	"snow", "wood", "brick", "gold", "fire", "royal", "shadow", "bone",
}

var paletteMeaning = []string{
	"water: rivers, lakes, wells, fountains",
	"deep: the sea, deep water, the night sky",
	"grass: lawns, pastures, gardens",
	"meadow: open fields, farmland, crops",
	"forest: woods, trees, plants",
	"sand: beaches, deserts, dry paths",
	"earth: dirt, mud, caves, burrows",
	"stone: rock, castles, walls, cobbles",
	"snow: ice, snow, frost, white things",
	"wood: timber buildings, furniture, docks",
	"brick: houses, streets, workshops",
	"gold: treasure, wealth, holy or royal light",
	"fire: forges, hearths, lava, danger",
	"royal: magic, nobility, the strange",
	"shadow: ruins, crypts, curses, darkness",
	"bone: graves, skeletons, the dead",
}

// namePattern is one capitalised word: letters and apostrophes, no spaces,
// hyphens or inner capitals, so "Gilded-Grove" and "GildedGrove" can't
// sneak two words in. llama.cpp's grammar converter ignores \S, and the
// model slips CJK letters or commas through a [^ ] class, so it lists
// what is allowed.
const namePattern = `^[A-Z][a-z']{1,15}$`

var nameRE = regexp.MustCompile(namePattern)

// Schema is the reply the model must produce.
func Schema() json.RawMessage {
	colors, _ := json.Marshal(Palette)
	pat, _ := json.Marshal(namePattern)
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["options"],
"properties":{"options":{"type":"array","minItems":3,"maxItems":5,"items":{
"type":"object","additionalProperties":false,"required":["name","emoji","color","weight"],
"properties":{
"name":{"type":"string","pattern":` + string(pat) + `},
"emoji":{"type":"string","minLength":1,"maxLength":8},
"color":{"enum":` + string(colors) + `},
"weight":{"type":"integer","minimum":1,"maximum":10}}}}}}`)
}

// Prompt builds the user message for cell N.
func Prompt(ctx world.Context, hint string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "World theme: %s\n", ctx.WorldTheme)
	scale := Active().Scale
	fmt.Fprintf(&b, "%s\n", scale[min(len(ctx.Ancestors), len(scale)-1)])
	if len(ctx.Ancestors) > 0 {
		b.WriteString("Where: World")
		for _, a := range ctx.Ancestors {
			fmt.Fprintf(&b, " › %s %s", a.Name, a.Emoji)
		}
		b.WriteString("\n")
		if ctx.MapTheme != "" {
			fmt.Fprintf(&b, "Region theme: %s\n", ctx.MapTheme)
		}
		fmt.Fprintf(&b, "This is the inside of %s: a %d×%d map.\n",
			ctx.Ancestors[len(ctx.Ancestors)-1].Name, world.InnerSize, world.InnerSize)
	}
	b.WriteString("Neighbours (N is the empty cell to fill, . is unexplored):\n")
	for y, row := range ctx.Neighbours {
		cells := make([]string, 3)
		for x, n := range row {
			switch {
			case x == 1 && y == 1:
				cells[x] = "N"
			case n != nil:
				cells[x] = n.Name + " " + n.Emoji
			default:
				cells[x] = "."
			}
		}
		b.WriteString("  " + strings.Join(cells, " | ") + "\n")
	}
	if hint != "" {
		fmt.Fprintf(&b, "Player's hint: %q\n", hint)
	}
	return b.String()
}

// Client calls llama-server's OpenAI-compatible API.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// Options asks the model for the cell's options and returns the valid ones.
func (c *Client) Options(ctx context.Context, user string) ([]world.Option, error) {
	body := map[string]any{
		"messages": []map[string]string{
			{"role": "system", "content": SystemMessage()},
			{"role": "user", "content": user},
		},
		"max_tokens": 400,
		// Plain over surprising: the map should read like a map.
		"temperature":          0.6,
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
		"response_format": map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "cell", "strict": true, "schema": Schema()},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(c.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("model server unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("model server: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("model server reply: %w", err)
	}
	if len(out.Choices) == 0 {
		return nil, errors.New("model server sent no choices")
	}
	return Parse(out.Choices[0].Message.Content)
}

// Parse decodes a reply and keeps only options that follow the rules, so a
// grammar gap never reaches the map. Duplicate names are dropped.
func Parse(content string) ([]world.Option, error) {
	var r struct {
		Options []world.Option `json:"options"`
	}
	if err := json.Unmarshal([]byte(content), &r); err != nil {
		return nil, fmt.Errorf("the model's reply isn't JSON: %w", err)
	}
	valid := map[string]bool{}
	for _, p := range Palette {
		valid[p] = true
	}
	seen := map[string]bool{}
	var out []world.Option
	for _, o := range r.Options {
		o.Name = strings.TrimSpace(o.Name)
		o.Emoji = strings.TrimSpace(o.Emoji)
		key := strings.ToLower(o.Name)
		if !nameRE.MatchString(o.Name) || o.Emoji == "" || utf8.RuneCountInString(o.Emoji) > 8 ||
			!valid[o.Color] || o.Weight < 1 || o.Weight > 10 || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, o)
	}
	if len(out) == 0 {
		return nil, errors.New("the model gave no usable option")
	}
	return out, nil
}

// Pick draws one option with probability weight/sum and returns it and the
// others, in their original order.
func Pick(opts []world.Option, r *rand.Rand) (world.Option, []world.Option) {
	total := 0
	for _, o := range opts {
		total += o.Weight
	}
	n := r.IntN(total)
	chosen := len(opts) - 1
	for i, o := range opts {
		if n < o.Weight {
			chosen = i
			break
		}
		n -= o.Weight
	}
	rest := make([]world.Option, 0, len(opts)-1)
	rest = append(rest, opts[:chosen]...)
	rest = append(rest, opts[chosen+1:]...)
	return opts[chosen], rest
}
