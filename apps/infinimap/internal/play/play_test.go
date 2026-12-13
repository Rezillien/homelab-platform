package play

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"infinimap/internal/settings"
	"infinimap/internal/world"
)

func job(path string, x, y int, client string) *Job {
	p, _ := world.ParsePath(path)
	return &Job{Path: p, At: world.Coord{X: x, Y: y}, Client: client}
}

func TestQueueLimitsAndJoin(t *testing.T) {
	q := NewQueue(3)
	if pos, joined, err := q.Add(job("", 0, 0, "a")); pos != 1 || joined || err != nil {
		t.Fatalf("first: %d %v %v", pos, joined, err)
	}
	if pos, joined, err := q.Add(job("", 0, 0, "b")); pos != 1 || !joined || err != nil {
		t.Errorf("same cell joins: %d %v %v", pos, joined, err)
	}
	q.Add(job("", 1, 0, "a"))
	if q.ClientCount("a") != 2 || q.ClientCount("b") != 0 {
		t.Errorf("counts a=%d b=%d (a joined cell doesn't count for b)", q.ClientCount("a"), q.ClientCount("b"))
	}
	q.Add(job("", 2, 0, "b"))
	if _, _, err := q.Add(job("", 3, 0, "c")); !errors.Is(err, ErrQueueFull) {
		t.Errorf("fourth overall: %v", err)
	}
	if q.Len() != 3 || !q.Queued("", world.Coord{X: 2, Y: 0}) {
		t.Errorf("len %d", q.Len())
	}
}

func TestQueueOrderAndPositions(t *testing.T) {
	q := NewQueue(10)
	a, b := job("", 0, 0, "x"), job("1,1", 3, 3, "x")
	q.Add(a)
	q.Add(b)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := q.Next(ctx)
	if err != nil || got != a {
		t.Fatalf("Next = %v, %v", got, err)
	}
	if s := q.Snapshot(""); len(s) != 1 || s[0].Pos != 0 {
		t.Errorf("running job is position 0: %+v", s)
	}
	if s := q.Snapshot("1,1"); len(s) != 1 || s[0].Pos != 1 {
		t.Errorf("next job is position 1: %+v", s)
	}
	if p := q.Paths(); strings.Join(p, ";") != ";1,1" {
		t.Errorf("paths %q", p)
	}
	q.Done(a)
	if s := q.Snapshot(""); len(s) != 0 {
		t.Errorf("done job still listed: %+v", s)
	}
	// The client's count went down: it can queue again.
	if _, _, err := q.Add(job("", 5, 5, "x")); err != nil {
		t.Error(err)
	}
}

func TestQueueNextWaits(t *testing.T) {
	q := NewQueue(10)
	got := make(chan *Job)
	go func() {
		j, _ := q.Next(context.Background())
		got <- j
	}()
	time.Sleep(20 * time.Millisecond)
	j := job("", 0, 0, "x")
	q.Add(j)
	select {
	case g := <-got:
		if g != j {
			t.Error("wrong job")
		}
	case <-time.After(time.Second):
		t.Fatal("Next didn't wake up")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := q.Next(ctx); err == nil {
		t.Error("a running job blocks Next until ctx ends")
	}
}

func TestHub(t *testing.T) {
	h := NewHub(2)
	a, stopA, _ := h.Subscribe("")
	_, stopB, _ := h.Subscribe("1,1")
	if _, _, err := h.Subscribe(""); !errors.Is(err, ErrTooManyWatchers) {
		t.Errorf("third: %v", err)
	}
	h.Publish("", "cell", map[string]int{"x": 1})
	h.Publish("2,2", "cell", 1) // nobody watching
	select {
	case ev := <-a:
		if ev.Type != "cell" || string(ev.Data) != `{"x":1}` {
			t.Errorf("event %+v", ev)
		}
	default:
		t.Error("no event")
	}
	stopA()
	stopA() // twice is fine
	stopB()
	if h.Watchers() != 0 {
		t.Errorf("watchers %d", h.Watchers())
	}
	// A slow watcher doesn't block publishing.
	c, stop, _ := h.Subscribe("")
	defer stop()
	for range 200 {
		h.Publish("", "queue", 1)
	}
	if len(c) != cap(c) {
		t.Errorf("buffered %d of %d", len(c), cap(c))
	}
}

type fakeModel struct {
	mu      sync.Mutex
	prompts []string
	fail    bool
}

func (f *fakeModel) Options(_ context.Context, user string) ([]world.Option, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, user)
	if f.fail {
		return nil, errors.New("down")
	}
	return []world.Option{
		{Name: "Mill", Emoji: "🌾", Color: "wood", Weight: 5},
		{Name: "Pond", Emoji: "🦆", Color: "water", Weight: 5},
	}, nil
}

func newGame(m Asker) *Game {
	return &Game{
		World: world.New("Medieval", 100), Queue: NewQueue(30), Hub: NewHub(10),
		Model: m, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Timeout: time.Second, Rand: rand.New(rand.NewPCG(1, 1)),
	}
}

func next(t *testing.T, ch <-chan Event, typ string) Event {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", typ)
		}
	}
}

func TestGameChooses(t *testing.T) {
	m := &fakeModel{}
	g := newGame(m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	events, stop, _ := g.Hub.Subscribe("")
	defer stop()

	if _, err := g.Click(&Job{At: world.Coord{X: 3, Y: 4}, Hint: "a mill", Nick: "ana", Client: "c"}); err != nil {
		t.Fatal(err)
	}
	ev := next(t, events, "choosing")
	var ch ChoosingEvent
	json.Unmarshal(ev.Data, &ch)
	if ch.X != 3 || len(ch.Options) != 2 || ch.Seconds < 20 {
		t.Fatalf("choosing event %s", ev.Data)
	}
	if !strings.Contains(m.prompts[0], `Player's hint: "a mill"`) {
		t.Errorf("prompt: %s", m.prompts[0])
	}
	// While it's being chosen: nobody else can click it, the cell is empty,
	// and only the clicker may choose.
	if _, err := g.Click(&Job{At: world.Coord{X: 3, Y: 4}, Client: "other"}); !errors.Is(err, ErrChoosing) {
		t.Errorf("click on a cell being chosen: %v", err)
	}
	if err := g.Choose(world.Path{}, world.Coord{X: 3, Y: 4}, "other", 0); !errors.Is(err, ErrNotYours) {
		t.Errorf("someone else choosing: %v", err)
	}
	if err := g.Choose(world.Path{}, world.Coord{X: 3, Y: 4}, "c", 9); !errors.Is(err, ErrBadIndex) {
		t.Errorf("bad index: %v", err)
	}
	if mine := g.ChoosingOn("", "c"); len(mine) != 1 || len(mine[0].Options) != 2 {
		t.Errorf("the clicker sees its options: %+v", mine)
	}
	if theirs := g.ChoosingOn("", "other"); len(theirs) != 1 || theirs[0].Options != nil {
		t.Errorf("others see the cell only: %+v", theirs)
	}
	if err := g.Choose(world.Path{}, world.Coord{X: 3, Y: 4}, "c", 1); err != nil {
		t.Fatal(err)
	}
	next(t, events, "cell")
	cell := g.World.Get(world.Path{}, world.Coord{X: 3, Y: 4})
	if cell == nil || cell.Name != ch.Options[1].Name || cell.By != "ana" || len(cell.Alts) != 1 {
		t.Fatalf("cell %+v, want option 1 (%s)", cell, ch.Options[1].Name)
	}
	if err := g.Choose(world.Path{}, world.Coord{X: 3, Y: 4}, "c", 0); !errors.Is(err, ErrNoChoice) {
		t.Errorf("choosing twice: %v", err)
	}
	if _, err := g.Click(&Job{At: world.Coord{X: 3, Y: 4}, Client: "c"}); !errors.Is(err, world.ErrExists) {
		t.Errorf("click on a filled cell: %v", err)
	}
	inner, _ := world.ParsePath("5,5")
	if _, err := g.Click(&Job{Path: inner, At: world.Coord{X: 1, Y: 1}, Client: "c"}); !errors.Is(err, world.ErrNoParent) {
		t.Errorf("click inside an unopened cell: %v", err)
	}
}

func TestChoiceTimesOut(t *testing.T) {
	defer settings.Use(settings.Default)
	s := settings.Default
	s.ChoiceSeconds = 1
	settings.Use(s)
	g := newGame(&fakeModel{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	events, stop, _ := g.Hub.Subscribe("")
	defer stop()
	g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "c"})
	next(t, events, "choosing")
	start := time.Now()
	next(t, events, "cell")
	if time.Since(start) < 500*time.Millisecond || g.World.Get(world.Path{}, world.Coord{}) == nil {
		t.Error("the server should pick by weight after the timeout")
	}
}

func TestOpenChoicesCountAsPending(t *testing.T) {
	defer settings.Use(settings.Default)
	s := settings.Default
	s.PerIP.Pending = 1
	settings.Use(s)
	g := newGame(&fakeModel{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	events, stop, _ := g.Hub.Subscribe("")
	defer stop()
	g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "c"})
	next(t, events, "choosing")
	if _, err := g.Click(&Job{At: world.Coord{X: 5, Y: 5}, Client: "c"}); !errors.Is(err, ErrClientLimit) {
		t.Errorf("an open choice must count: %v", err)
	}
	if _, err := g.Click(&Job{At: world.Coord{X: 5, Y: 5}, Client: "d"}); err != nil {
		t.Errorf("another client: %v", err)
	}
}

func TestGameFailure(t *testing.T) {
	g := newGame(&fakeModel{fail: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	events, stop, _ := g.Hub.Subscribe("")
	defer stop()
	g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "c"})
	ev := next(t, events, "failed")
	if !strings.Contains(string(ev.Data), "try again") {
		t.Errorf("failed event %s", ev.Data)
	}
	if g.World.Get(world.Path{}, world.Coord{}) != nil || g.Queue.Len() != 0 {
		// Give Done a moment: it runs right after the event.
		time.Sleep(50 * time.Millisecond)
		if g.Queue.Len() != 0 {
			t.Error("a failed job must leave the queue and the cell empty")
		}
	}
}

func TestGameFullCountsQueued(t *testing.T) {
	g := newGame(&fakeModel{})
	g.World.MaxCells = 1
	g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "a"})
	if _, err := g.Click(&Job{At: world.Coord{X: 1, Y: 0}, Client: "b"}); !errors.Is(err, world.ErrFull) {
		t.Errorf("queued cells count towards the cap: %v", err)
	}
}

func TestGameFullStillJoinsTheQueuedCell(t *testing.T) {
	g := newGame(&fakeModel{})
	g.World.MaxCells = 1
	if _, err := g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "a"}); err != nil {
		t.Fatal(err)
	}
	r, err := g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "b"})
	if err != nil || !r.Joined {
		t.Errorf("joining the cell in the last slot: joined=%v err=%v", r.Joined, err)
	}
}

func TestGameConcurrentClicksRespectTheCap(t *testing.T) {
	g := newGame(&fakeModel{})
	g.World.MaxCells = 3
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := g.Click(&Job{At: world.Coord{X: i, Y: 0}, Client: fmt.Sprintf("c%d", i)}); err == nil {
				mu.Lock()
				accepted++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if accepted > 3 {
		t.Errorf("%d new cells accepted with a cap of 3", accepted)
	}
}

type countingModel struct {
	mu    sync.Mutex
	calls int
}

func (m *countingModel) Options(context.Context, string) ([]world.Option, error) {
	m.mu.Lock()
	m.calls++
	m.mu.Unlock()
	return []world.Option{{Name: "Farm", Emoji: "🌾", Color: "meadow", Weight: 5}}, nil
}

func (m *countingModel) n() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 200 {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPrefetch(t *testing.T) {
	m := &countingModel{}
	g := newGame(m)
	g.Prefetch = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)

	// Nobody watching: nothing is pre-generated.
	if _, err := g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "a"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first choice", func() bool { return g.choosing("", world.Coord{}) })
	if err := g.Choose(world.Path{}, world.Coord{}, "a", 0); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if g.Prefetched() != 0 {
		t.Fatalf("pre-generated %d cells with nobody watching", g.Prefetched())
	}

	// Someone watches: the 8 neighbours get pre-generated.
	_, stop, _ := g.Hub.Subscribe("")
	defer stop()
	waitFor(t, "8 pre-generated neighbours", func() bool { return g.Prefetched() == 8 })

	// A click without a hint gets its options at once, without the model.
	before := m.n()
	res, err := g.Click(&Job{At: world.Coord{X: 1, Y: 0}, Client: "a"})
	if err != nil || !res.Instant || len(res.Options) == 0 || res.Seconds == 0 {
		t.Fatalf("click = %+v, %v; want instant options", res, err)
	}
	if err := g.Choose(world.Path{}, world.Coord{X: 1, Y: 0}, "a", 0); err != nil ||
		g.World.Get(world.Path{}, world.Coord{X: 1, Y: 0}) == nil {
		t.Fatalf("choosing the instant cell: %v", err)
	}
	// A click with a hint is queued, even though an answer is stored.
	res, err = g.Click(&Job{At: world.Coord{X: -1, Y: 0}, Hint: "a tower", Client: "b"})
	if err != nil || res.Instant {
		t.Fatalf("hinted click = %+v, %v; want queued", res, err)
	}
	waitFor(t, "the hinted cell's choice", func() bool { return g.choosing("", world.Coord{X: -1, Y: 0}) })
	if m.n() == before {
		t.Error("the hinted click should have asked the model")
	}
}

func TestUsable(t *testing.T) {
	base := world.Context{WorldTheme: "Medieval"}
	base.Neighbours[0][0] = &world.Placed{Name: "Farm"}
	oneMore := base
	oneMore.Neighbours[1][0] = &world.Placed{Name: "Road"}
	twoMore := oneMore
	twoMore.Neighbours[2][2] = &world.Placed{Name: "Hill"}
	changed := base
	changed.Neighbours[0][0] = &world.Placed{Name: "Mill"}
	themed := base
	themed.MapTheme = "swamp"

	for name, tc := range map[string]struct {
		now  world.Context
		want bool
	}{
		"same":                {base, true},
		"one neighbour added": {oneMore, true},
		"two added":           {twoMore, false},
		"one changed":         {changed, false},
		"theme changed":       {themed, false},
	} {
		if got := usable(base, tc.now); got != tc.want {
			t.Errorf("%s: usable = %v, want %v", name, got, tc.want)
		}
	}
	if current(base, oneMore) {
		t.Error("an answer missing a neighbour is usable but not current")
	}
}

func TestPrefetchStartsAtNewestCell(t *testing.T) {
	g := newGame(&countingModel{})
	g.Prefetch = true
	_, stop, _ := g.Hub.Subscribe("")
	defer stop()
	for _, c := range []world.Coord{{X: 0, Y: 0}, {X: 10, Y: 10}} {
		g.World.Set(world.Path{}, c, world.Cell{Name: "Farm"})
		g.discovered(world.Path{}, c)
	}
	_, c, _, ok := g.candidate()
	if !ok || c.X < 9 || c.X > 11 || c.Y < 9 || c.Y > 11 {
		t.Fatalf("candidate %v, want a neighbour of the newest cell 10:10", c)
	}
}

// A click that finds the cell queued must not end up queueing it again
// because the worker moved it on to a choice meanwhile (review of !128):
// the click pauses between its checks and its reservation, and the worker
// must not open the choice and leave the queue in that window.
func TestClickDuringQueueToChoice(t *testing.T) {
	m := &countingModel{}
	g := newGame(m)
	if _, err := g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "a"}); err != nil {
		t.Fatal(err)
	}
	paused, resume := make(chan struct{}), make(chan struct{})
	afterAdmitChecks = func(j *Job) {
		if j.Client == "b" {
			close(paused)
			<-resume
		}
	}
	defer func() { afterAdmitChecks = func(*Job) {} }()
	type result struct {
		r   ClickResult
		err error
	}
	b := make(chan result, 1)
	go func() {
		r, err := g.Click(&Job{At: world.Coord{X: 0, Y: 0}, Client: "b"})
		b <- result{r, err}
	}()
	<-paused // b saw the cell queued and has passed its checks

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go g.Run(ctx)
	waitFor(t, "the model call", func() bool { return m.n() == 1 })
	time.Sleep(50 * time.Millisecond) // room for the worker to open the choice, if it could
	if g.choosing("", world.Coord{X: 0, Y: 0}) {
		t.Fatal("the worker opened the choice while a click was between its checks and its reservation")
	}
	close(resume)
	got := <-b
	if got.err != nil || !got.r.Joined {
		t.Fatalf("second click = %+v, %v; want it to join the queued cell", got.r, got.err)
	}
	waitFor(t, "the choice", func() bool { return g.choosing("", world.Coord{X: 0, Y: 0}) })
	waitFor(t, "an empty queue", func() bool { return g.Queue.Len() == 0 })
	time.Sleep(50 * time.Millisecond)
	if n := m.n(); n != 1 {
		t.Fatalf("%d model calls for one cell", n)
	}
}
