package play

import (
	"cmp"
	"errors"
	"slices"
	"time"

	"infinimap/internal/gen"
	"infinimap/internal/settings"
	"infinimap/internal/world"
)

// Choosing: once the model has answered (or a pre-generated answer is
// there), the player who clicked picks one of the options. Everyone else
// sees "someone is choosing" on the cell. If the clicker doesn't pick within
// settings.ChoiceSeconds, the server picks by weight, as it did before
// choosing existed.

var (
	ErrChoosing = errors.New("someone is choosing what goes here")
	ErrNoChoice = errors.New("there's nothing to choose here (time ran out?)")
	ErrNotYours = errors.New("this choice belongs to whoever clicked the cell")
	ErrBadIndex = errors.New("no such option")
)

// Choice is an open choice on one cell.
type Choice struct {
	path     world.Path
	at       world.Coord
	options  []world.Option // most likely first
	client   string
	who      string // Job.who, for the per-IP pending limit
	nick     string
	deadline time.Time
	timer    *time.Timer
}

// OptionView is what a player sees of an option: no weights.
type OptionView struct {
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
	Color string `json:"color"`
}

// ChoosingEvent tells a map's watchers that a cell is being chosen. The
// options are not secret; the page shows them only to the clicker.
type ChoosingEvent struct {
	X       int          `json:"x"`
	Y       int          `json:"y"`
	Options []OptionView `json:"options"`
	Seconds int          `json:"seconds"` // left to choose
}

func (c *Choice) event() ChoosingEvent {
	ev := ChoosingEvent{X: c.at.X, Y: c.at.Y, Seconds: int(time.Until(c.deadline).Round(time.Second).Seconds())}
	for _, o := range c.options {
		ev.Options = append(ev.Options, OptionView{Name: o.Name, Emoji: o.Emoji, Color: o.Color})
	}
	return ev
}

// offer opens a choice for the clicker of j and tells the watchers.
func (g *Game) offer(j *Job, opts []world.Option) ChoosingEvent {
	opts = slices.Clone(opts)
	slices.SortStableFunc(opts, func(a, b world.Option) int { return cmp.Compare(b.Weight, a.Weight) })
	wait := time.Duration(settings.Get().ChoiceSeconds) * time.Second
	c := &Choice{path: j.Path, at: j.At, options: opts, client: j.Client, who: j.who(), nick: j.Nick,
		deadline: time.Now().Add(wait)}
	k := key(j.Path.String(), j.At)
	g.chMu.Lock()
	if g.choices == nil {
		g.choices = map[string]*Choice{}
	}
	g.choices[k] = c
	c.timer = time.AfterFunc(wait, func() { g.expire(k) })
	g.chMu.Unlock()
	ev := c.event()
	g.Hub.Publish(j.Path.String(), "choosing", ev)
	return ev
}

// Choose places option index of the open choice on the cell, if client is
// the one who clicked it.
func (g *Game) Choose(p world.Path, at world.Coord, client string, index int) error {
	// Closing the choice and placing the cell are one step for Click.
	g.admitMu.Lock()
	defer g.admitMu.Unlock()
	k := key(p.String(), at)
	g.chMu.Lock()
	c := g.choices[k]
	switch {
	case c == nil:
		g.chMu.Unlock()
		return ErrNoChoice
	case c.client != client:
		g.chMu.Unlock()
		return ErrNotYours
	case index < 0 || index >= len(c.options):
		g.chMu.Unlock()
		return ErrBadIndex
	}
	delete(g.choices, k)
	c.timer.Stop()
	g.chMu.Unlock()
	rest := slices.Delete(slices.Clone(c.options), index, index+1)
	return g.put(c.path, c.at, c.options[index], rest, c.nick, "chosen")
}

// expire picks by weight for a clicker who didn't choose in time.
func (g *Game) expire(k string) {
	g.admitMu.Lock()
	defer g.admitMu.Unlock()
	g.chMu.Lock()
	c := g.choices[k]
	delete(g.choices, k)
	g.chMu.Unlock()
	if c == nil {
		return // chosen just before the timer fired
	}
	g.randMu.Lock()
	chosen, rest := gen.Pick(c.options, g.Rand)
	g.randMu.Unlock()
	if err := g.put(c.path, c.at, chosen, rest, c.nick, "timed out"); err != nil {
		g.Log.Warn("placing a timed-out choice", "err", err)
	}
}

// choosing reports whether the cell has an open choice.
func (g *Game) choosing(path string, at world.Coord) bool {
	g.chMu.Lock()
	defer g.chMu.Unlock()
	return g.choices[key(path, at)] != nil
}

// openChoices counts all open choices.
func (g *Game) openChoices() int {
	g.chMu.Lock()
	defer g.chMu.Unlock()
	return len(g.choices)
}

// choicesFor counts the open choices of one IP (Job.who).
func (g *Game) choicesFor(who string) int {
	g.chMu.Lock()
	defer g.chMu.Unlock()
	n := 0
	for _, c := range g.choices {
		if c.who == who {
			n++
		}
	}
	return n
}

// ChoosingOn lists the open choices of one map: everyone gets the cells;
// the client who clicked also gets the options, so a reloaded page can show
// its choice again.
func (g *Game) ChoosingOn(path, client string) []ChoosingEvent {
	g.chMu.Lock()
	defer g.chMu.Unlock()
	out := []ChoosingEvent{}
	for _, c := range g.choices {
		if c.path.String() != path {
			continue
		}
		ev := c.event()
		if c.client != client {
			ev.Options = nil
		}
		out = append(out, ev)
	}
	return out
}
