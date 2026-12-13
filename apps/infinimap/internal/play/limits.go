package play

import (
	"fmt"
	"sync"
	"time"

	"infinimap/internal/settings"
)

// Limits for a public map: a GPU budget of model calls per
// rolling hour, and per-IP windows. The numbers are live settings.

// ErrClickRate is returned when an IP clicks faster than
// settings.PerIP.ClicksPerMinute.
var ErrClickRate = fmt.Errorf("you're clicking too fast; wait a moment")

// RestingError is returned for a click that needs the model when the
// hour's budget is spent. Wait is how long until a call is free again.
type RestingError struct{ Wait time.Duration }

func (e *RestingError) Error() string {
	return fmt.Sprintf("the map is resting — new land in %s", restingText(e.Wait))
}

func restingText(d time.Duration) string {
	if m := int((d + time.Minute - 1) / time.Minute); m > 1 {
		return fmt.Sprintf("%d min", m)
	}
	return "a minute"
}

// Budget counts model calls in the last hour: clicks, pre-generation and
// retries alike. The zero value is ready to use.
type Budget struct {
	Now func() time.Time // for tests; nil is time.Now

	mu    sync.Mutex
	calls []time.Time // oldest first, within the last hour
}

const budgetWindow = time.Hour

func (b *Budget) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// prune drops calls older than the window. Callers hold b.mu.
func (b *Budget) prune(now time.Time) {
	i := 0
	for i < len(b.calls) && now.Sub(b.calls[i]) >= budgetWindow {
		i++
	}
	b.calls = b.calls[i:]
}

// Spend records one model call.
func (b *Budget) Spend() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.prune(now)
	b.calls = append(b.calls, now)
}

// Used is the number of calls in the last hour.
func (b *Budget) Used() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(b.now())
	return len(b.calls)
}

// wait is how long until the call that is n-th from the oldest leaves the
// window, i.e. until n more calls fit. Callers hold b.mu.
func (b *Budget) wait(n int, now time.Time) time.Duration {
	if n <= 0 || len(b.calls) == 0 {
		return 0
	}
	if n > len(b.calls) {
		n = len(b.calls)
	}
	return b.calls[n-1].Add(budgetWindow).Sub(now)
}

// left is what the hour still allows after the calls already made and
// reserved (queued clicks). ok is false when there's no cap.
func (g *Game) budgetLeft() (left int, ok bool) {
	cap := settings.Get().CellsPerHour
	if cap <= 0 {
		return 0, false
	}
	return cap - g.Budget.Used() - g.Queue.Len(), true
}

// Resting is how long until a click can reach the model again; 0 when it
// can now (or there's no cap).
func (g *Game) Resting() time.Duration {
	left, ok := g.budgetLeft()
	if !ok || left > 0 {
		return 0
	}
	b := &g.Budget
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	b.prune(now)
	// 1 - left calls must leave the window before one fits.
	w := b.wait(1-left, now)
	if w <= 0 {
		w = time.Second // queued clicks hold it; they finish soon
	}
	return w
}

// prefetchAllowed: pre-generation only spends the top 80% of the budget,
// so clicks always have the last 20%.
func (g *Game) prefetchAllowed() bool {
	left, ok := g.budgetLeft()
	return !ok || left*5 > settings.Get().CellsPerHour
}

// Window counts events per key over a sliding period, e.g. clicks per IP
// per minute. The zero value is ready to use.
type Window struct {
	Now func() time.Time // for tests; nil is time.Now

	mu   sync.Mutex
	hits map[string][]time.Time
}

// maxKeys bounds the memory of a Window: past it, stale keys are dropped.
const maxKeys = 10_000

// Allow records an event for key and reports true if fewer than limit
// happened in the last period; limit 0 means no limit (nothing recorded).
func (w *Window) Allow(key string, limit int, period time.Duration) bool {
	if limit <= 0 {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	if w.hits == nil {
		w.hits = map[string][]time.Time{}
	}
	if len(w.hits) > maxKeys {
		for k, h := range w.hits {
			if len(h) == 0 || now.Sub(h[len(h)-1]) >= period {
				delete(w.hits, k)
			}
		}
	}
	h := w.hits[key]
	i := 0
	for i < len(h) && now.Sub(h[i]) >= period {
		i++
	}
	h = h[i:]
	if len(h) >= limit {
		w.hits[key] = h
		return false
	}
	w.hits[key] = append(h, now)
	return true
}
