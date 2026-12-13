package gen

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// Prompts is the part of the prompt meant to be tuned without a rebuild:
// the system prompt and what one cell is at each depth. In the cluster it
// comes from a ConfigMap (the chart's prompt.* values), read by Watch.
//
// The technical rules stay in code: the palette and its meanings are added
// where the system prompt says {{PALETTE}} (or at its end), and the
// compact-JSON rule always follows it, so an edit can't drop the colours or
// slow every reply down.
type Prompts struct {
	System string
	Scale  []string // index = depth; deeper maps reuse the last line
}

// Default is the built-in prompt, used until a prompt directory is read.
var Default = Prompts{
	System: `You are the cartographer of an endless map that players explore one cell at a time.
For the empty cell N, propose 3 to 5 different things that could be there.
- Each name is ONE plain, common word, like a label on a map: Forest, River, Farm, Village, Mill, Road, Hill, Tavern, Well.
- Fit the world theme, the region and the neighbours: terrain continues (Forest next to Forest is fine), so do roads, rivers and coasts.
- Inside a place, propose its parts (inside a town: buildings and streets; inside a building: rooms and objects).
- Pick one fitting emoji.
- Pick the colour by what the thing is made of or looks like:
  {{PALETTE}}
- Give each option a weight from 1 (unusual) to 10 (very likely here).
- A player's hint is a wish, not an order: follow it if it fits the theme.`,
	Scale: []string{
		"This is the world map: one cell is a whole area (about a kilometre). Fill it with terrain, settlements, roads, rivers and landmarks, never single rooms or objects.",
		"This map is the inside of one world cell: one cell is a place within it (a building, a street, a grove, a field).",
		"This map is the inside of a place: one cell is a part of it (a room, a stall, a corner, a yard).",
		"This map is the inside of a part: one cell is a thing in it (furniture, an object, a creature, a feature).",
		"This map is the inside of a thing: one cell is a small detail of it.",
	},
}

const compactRule = "- Write the JSON compactly on one line, with no spaces or line breaks."

type active struct {
	p       Prompts
	system  string // the full system message
	version uint64
}

var current atomic.Pointer[active]

func init() { Use(Default) }

// Use makes p the prompt for every request from now on.
func Use(p Prompts) {
	pal := strings.Join(paletteMeaning, "\n  ")
	sys := strings.TrimSpace(p.System)
	if strings.Contains(sys, "{{PALETTE}}") {
		sys = strings.Replace(sys, "{{PALETTE}}", pal, 1)
	} else {
		sys += "\n- Pick the colour by what the thing is made of or looks like:\n  " + pal
	}
	sys += "\n" + compactRule
	var v uint64 = 1
	if old := current.Load(); old != nil {
		v = old.version + 1
	}
	current.Store(&active{p: p, system: sys, version: v})
}

// Active returns the prompts in use.
func Active() Prompts { return current.Load().p }

// SystemMessage is the full system message sent to the model.
func SystemMessage() string { return current.Load().system }

// Version changes whenever the prompts do, so answers made with an older
// prompt can be told apart.
func Version() uint64 { return current.Load().version }

// Files in a prompt directory (the ConfigMap's keys).
const (
	SystemFile = "system.txt"
	ScaleFile  = "scale.txt" // one line per depth, world first
)

// Load reads a prompt directory. A missing file keeps that part of Default.
func Load(dir string) (Prompts, error) {
	p := Default
	if b, err := os.ReadFile(filepath.Join(dir, SystemFile)); err == nil {
		if strings.TrimSpace(string(b)) == "" {
			return p, errors.New(SystemFile + " is empty")
		}
		p.System = string(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	if b, err := os.ReadFile(filepath.Join(dir, ScaleFile)); err == nil {
		var lines []string
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) == 0 {
			return p, errors.New(ScaleFile + " has no lines")
		}
		p.Scale = lines
	} else if !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	return p, nil
}

func same(a, b Prompts) bool {
	return a.System == b.System && strings.Join(a.Scale, "\n") == strings.Join(b.Scale, "\n")
}

// Watch loads dir now and again every interval until ctx ends, switching
// to the new prompts when the files change. Kubernetes updates a mounted
// ConfigMap in place within about a minute, so a prompt edit needs no
// restart and keeps the world. A broken file is logged and ignored: the
// last good prompts stay in use.
func Watch(ctx context.Context, dir string, interval time.Duration, log *slog.Logger) {
	reload := func() {
		p, err := Load(dir)
		if err != nil {
			log.Warn("prompt files not used", "dir", dir, "err", err)
			return
		}
		if !same(p, Active()) {
			Use(p)
			log.Info("prompt loaded", "dir", dir, "version", Version(), "scale_lines", len(p.Scale))
		}
	}
	reload()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			reload()
		}
	}
}
