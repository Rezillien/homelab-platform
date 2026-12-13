// Package llm streams chat completions from llama-server's
// OpenAI-compatible endpoint, with or without a JSON Schema constraint.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client talks to one llama-server.
type Client struct {
	BaseURL string // e.g. http://llama-server:8080
	HTTP    *http.Client
}

// Request is one generation.
type Request struct {
	System    string
	User      string
	Schema    json.RawMessage // nil: no constraint
	MaxTokens int
}

// Stats are llama-server's own timings for the request, plus the time to
// the first token as the demo saw it.
type Stats struct {
	PromptTokens    int     `json:"prompt_tokens"`
	PromptMS        float64 `json:"prompt_ms"`
	GeneratedTokens int     `json:"generated_tokens"`
	GenerateMS      float64 `json:"generate_ms"`
	TokensPerSecond float64 `json:"tokens_per_second"`
	FirstTokenMS    float64 `json:"first_token_ms"`
	TotalMS         float64 `json:"total_ms"`
	FinishReason    string  `json:"finish_reason"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type responseFormat struct {
	Type       string         `json:"type"`
	JSONSchema map[string]any `json:"json_schema,omitempty"`
}

type body struct {
	Messages       []message       `json:"messages"`
	Stream         bool            `json:"stream"`
	MaxTokens      int             `json:"max_tokens"`
	Temperature    float64         `json:"temperature"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	// Qwen3.5 thinks before answering by default; the demo wants the
	// answer only. Needs llama-server --jinja.
	ChatTemplateKwargs map[string]any `json:"chat_template_kwargs"`
}

type chunk struct {
	// llama-server reports a failure mid-stream as a data frame with an
	// error object instead of choices.
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Timings *struct {
		PromptN            int     `json:"prompt_n"`
		PromptMS           float64 `json:"prompt_ms"`
		PredictedN         int     `json:"predicted_n"`
		PredictedMS        float64 `json:"predicted_ms"`
		PredictedPerSecond float64 `json:"predicted_per_second"`
	} `json:"timings"`
}

// ErrIncomplete: the stream ended without its terminator, so the text may
// be cut short even if it happens to parse.
var ErrIncomplete = errors.New("model server stream ended before it finished")

// Stream runs r and calls onToken for every piece of text as it arrives.
// It returns the full text and the stats.
func (c *Client) Stream(ctx context.Context, r Request, onToken func(string) error) (string, Stats, error) {
	b := body{
		Messages: []message{
			{Role: "system", Content: r.System},
			{Role: "user", Content: r.User},
		},
		Stream:             true,
		MaxTokens:          r.MaxTokens,
		Temperature:        0.7,
		ChatTemplateKwargs: map[string]any{"enable_thinking": false},
	}
	if r.Schema != nil {
		if !json.Valid(r.Schema) {
			return "", Stats{}, errors.New("schema isn't valid JSON")
		}
		// Passed through as written: llama-server's grammar keeps the
		// properties in schema order, and a decoded map would sort them.
		b.ResponseFormat = &responseFormat{
			Type:       "json_schema",
			JSONSchema: map[string]any{"name": "reply", "strict": true, "schema": r.Schema},
		}
	}
	payload, err := json.Marshal(b)
	if err != nil {
		return "", Stats{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(c.BaseURL, "/")+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", Stats{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", Stats{}, fmt.Errorf("model server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", Stats{}, fmt.Errorf("model server: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}

	var (
		text  strings.Builder
		stats Stats
	)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	done := false // the stream ends with "data: [DONE]"; anything else is cut short
	for sc.Scan() {
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		if data == "[DONE]" {
			done = true
			break
		}
		var ch chunk
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			return text.String(), stats, fmt.Errorf("model server sent %q: %w", data, err)
		}
		if ch.Error != nil {
			return text.String(), stats, fmt.Errorf("model server: %s", ch.Error.Message)
		}
		for _, choice := range ch.Choices {
			if choice.Delta.Content != "" {
				if stats.FirstTokenMS == 0 {
					stats.FirstTokenMS = ms(time.Since(start))
				}
				text.WriteString(choice.Delta.Content)
				if err := onToken(choice.Delta.Content); err != nil {
					return text.String(), stats, err
				}
			}
			if choice.FinishReason != nil {
				stats.FinishReason = *choice.FinishReason
			}
		}
		if t := ch.Timings; t != nil {
			stats.PromptTokens = t.PromptN
			stats.PromptMS = t.PromptMS
			stats.GeneratedTokens = t.PredictedN
			stats.GenerateMS = t.PredictedMS
			stats.TokensPerSecond = t.PredictedPerSecond
		}
	}
	if err := sc.Err(); err != nil {
		return text.String(), stats, fmt.Errorf("model server stream: %w", err)
	}
	if !done {
		return text.String(), stats, ErrIncomplete
	}
	stats.TotalMS = ms(time.Since(start))
	return text.String(), stats, nil
}

// Info is what the demo shows about the model server.
type Info struct {
	Ready   bool   `json:"ready"`
	Model   string `json:"model,omitempty"`
	Context int    `json:"context,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Status asks llama-server whether the model is loaded, and which one.
func (c *Client) Status(ctx context.Context) Info {
	base := strings.TrimRight(c.BaseURL, "/")
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return Info{Error: "model server unreachable"}
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Info{Error: "model is loading"}
	}
	info := Info{Ready: true}

	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, base+"/props", nil)
	resp, err = c.httpClient().Do(req)
	if err != nil {
		return info
	}
	defer resp.Body.Close()
	var props struct {
		ModelAlias string `json:"model_alias"`
		ModelPath  string `json:"model_path"`
		Settings   struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&props) == nil {
		info.Model = props.ModelAlias
		if info.Model == "" {
			info.Model = props.ModelPath[strings.LastIndex(props.ModelPath, "/")+1:]
		}
		info.Context = props.Settings.NCtx
	}
	return info
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// ErrBusy means every slot on the GPU is taken.
var ErrBusy = errors.New("the GPU is busy with another request")
