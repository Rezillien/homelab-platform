package play

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"infinimap/internal/settings"
	"infinimap/internal/world"
)

// clock is a settable time for the budget and the windows.
type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{t: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)} }
func use(t *testing.T, s settings.Settings) {
	t.Cleanup(func() { settings.Use(settings.Default) })
	settings.Use(s)
}

func TestBudgetWindow(t *testing.T) {
	c := newClock()
	b := &Budget{Now: c.now}
	for range 3 {
		b.Spend()
		c.add(10 * time.Minute)
	}
	if b.Used() != 3 {
		t.Fatalf("used %d", b.Used())
	}
	c.add(31 * time.Minute) // the first call is 61 min old
	if b.Used() != 2 {
		t.Errorf("after an hour the first call leaves: used %d", b.Used())
	}
}

func TestRestingAndPrefetchPause(t *testing.T) {
	s := settings.Default
	s.CellsPerHour = 10
	s.PerIP.Pending = 100
	use(t, s)
	c := newClock()
	g := newGame(&fakeModel{})
	g.Budget.Now = c.now

	for i := range 8 {
		if !g.prefetchAllowed() {
			t.Fatalf("pre-generation paused after %d calls of 10", i)
		}
		g.Budget.Spend()
		c.add(time.Minute)
	}
	// 2 of 10 left: 20%, pre-generation stops; clicks still get the rest.
	if g.prefetchAllowed() {
		t.Error("pre-generation must pause at 20% left")
	}
	if g.Resting() != 0 {
		t.Fatal("2 calls left: not resting yet")
	}
	// Queued clicks reserve budget.
	for i := range 2 {
		if _, err := g.Click(&Job{At: world.Coord{X: i, Y: 0}, Client: "a"}); err != nil {
			t.Fatalf("click %d: %v", i, err)
		}
	}
	_, err := g.Click(&Job{At: world.Coord{X: 5, Y: 0}, Client: "a"})
	var resting *RestingError
	if !errors.As(err, &resting) {
		t.Fatalf("a click past the budget: %v", err)
	}
	// 8 calls made (the oldest 8 min ago) and 2 queued: one call has to
	// leave the window, so the wait is for the oldest.
	if want := 52 * time.Minute; resting.Wait != want {
		t.Errorf("wait %v, want %v", resting.Wait, want)
	}
	if got := resting.Error(); got != "the map is resting — new land in 52 min" {
		t.Errorf("message %q", got)
	}
	// Joining a queued cell costs nothing, so it's allowed.
	if _, err := g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "b"}); err != nil {
		t.Errorf("joining while resting: %v", err)
	}
	// An hour later the window is free again.
	c.add(time.Hour)
	if g.Resting() != 0 {
		t.Error("still resting after an hour")
	}
}

func TestBudgetCountsEveryModelCall(t *testing.T) {
	s := settings.Default
	s.CellsPerHour = 100
	use(t, s)
	m := &countingModel{}
	g := newGame(m)
	g.Prefetch = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	_, stop, _ := g.Hub.Subscribe("")
	defer stop()
	if _, err := g.Click(&Job{At: world.Coord{}, Client: "a"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the choice", func() bool { return g.choosing("", world.Coord{}) })
	g.Choose(world.Path{}, world.Coord{}, "a", 0)
	waitFor(t, "pre-generation", func() bool { return g.Prefetched() == 8 })
	if g.Budget.Used() != m.n() || m.n() != 9 {
		t.Errorf("budget %d, model calls %d; want both 9", g.Budget.Used(), m.n())
	}
}

func TestPrefetchedClickNeedsNoBudget(t *testing.T) {
	s := settings.Default
	s.CellsPerHour = 9
	use(t, s)
	g := newGame(&countingModel{})
	g.Prefetch = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	_, stop, _ := g.Hub.Subscribe("")
	defer stop()
	g.Click(&Job{At: world.Coord{}, Client: "a"})
	waitFor(t, "the choice", func() bool { return g.choosing("", world.Coord{}) })
	g.Choose(world.Path{}, world.Coord{}, "a", 0)
	// Pre-generation stops below 20% left: at 1 call of 9 left, after 7.
	waitFor(t, "pre-generation up to the pause", func() bool { return g.Prefetched() == 7 })
	time.Sleep(50 * time.Millisecond)
	if g.Prefetched() != 7 || g.Budget.Used() != 8 {
		t.Fatalf("prefetched %d, used %d", g.Prefetched(), g.Budget.Used())
	}
	// The 7 stored neighbours come back at once, without the budget; the
	// eighth takes the last call; after that the map rests.
	instant := 0
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			res, err := g.Click(&Job{At: world.Coord{X: dx, Y: dy}, Client: fmt.Sprint("c", dx, dy)})
			if err != nil {
				t.Fatalf("neighbour %d:%d: %v", dx, dy, err)
			}
			if res.Instant {
				instant++
			}
		}
	}
	if instant != 7 {
		t.Errorf("instant clicks %d, want 7", instant)
	}
	var r *RestingError
	if _, err := g.Click(&Job{At: world.Coord{X: 3, Y: 3}, Client: "z"}); !errors.As(err, &r) {
		t.Errorf("a click with the budget spent: %v", err)
	}
}

func TestPerIPLimits(t *testing.T) {
	s := settings.Default
	s.PerIP = settings.PerIP{Pending: 2, ClicksPerMinute: 3, Streams: 2}
	use(t, s)
	c := newClock()
	g := newGame(&fakeModel{})
	g.Clicks.Now = c.now

	// Pending counts by IP, across browsers.
	g.Click(&Job{At: world.Coord{X: 0}, Client: "tab1", IP: "192.0.2.1"})
	g.Click(&Job{At: world.Coord{X: 1}, Client: "tab2", IP: "192.0.2.1"})
	if _, err := g.Click(&Job{At: world.Coord{X: 2}, Client: "tab3", IP: "192.0.2.1"}); !errors.Is(err, ErrClientLimit) {
		t.Errorf("third pending from one IP: %v", err)
	}
	if _, err := g.Click(&Job{At: world.Coord{X: 3}, Client: "tab1", IP: "192.0.2.2"}); err != nil {
		t.Errorf("another IP: %v", err)
	}
	// Clicks a minute: 192.0.2.1 has 2 (a click refused for pending isn't
	// counted). Empty the queue so only the rate matters.
	g.Queue = NewQueue(30)
	if _, err := g.Click(&Job{At: world.Coord{X: 4}, Client: "x", IP: "192.0.2.1"}); err != nil {
		t.Fatalf("third click in the minute: %v", err)
	}
	g.Queue = NewQueue(30)
	if _, err := g.Click(&Job{At: world.Coord{X: 5}, Client: "x", IP: "192.0.2.1"}); !errors.Is(err, ErrClickRate) {
		t.Errorf("fourth click in a minute: %v", err)
	}
	c.add(time.Minute)
	if _, err := g.Click(&Job{At: world.Coord{X: 5}, Client: "x", IP: "192.0.2.1"}); err != nil {
		t.Errorf("a minute later: %v", err)
	}

	// Streams per IP.
	h := NewHub(10)
	_, stop1, _ := h.SubscribeFrom("", "192.0.2.1", 2)
	_, _, err := h.SubscribeFrom("1,1", "192.0.2.1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.SubscribeFrom("", "192.0.2.1", 2); !errors.Is(err, ErrTooManyStreams) {
		t.Errorf("third stream: %v", err)
	}
	if _, _, err := h.SubscribeFrom("", "192.0.2.9", 2); err != nil {
		t.Errorf("another IP's stream: %v", err)
	}
	stop1()
	stop1() // twice is harmless
	if _, _, err := h.SubscribeFrom("", "192.0.2.1", 2); err != nil {
		t.Errorf("after closing one: %v", err)
	}
}

func TestWindowForgetsOldKeys(t *testing.T) {
	c := newClock()
	w := &Window{Now: c.now}
	for i := range maxKeys + 1 {
		w.Allow(string(rune(i)), 1, time.Minute)
	}
	c.add(time.Minute)
	w.Allow("new", 1, time.Minute)
	if len(w.hits) != 1 {
		t.Errorf("keys kept: %d", len(w.hits))
	}
	if !w.Allow("unlimited", 0, time.Minute) || len(w.hits) != 1 {
		t.Error("limit 0 must allow and record nothing")
	}
}
