// Package play runs the game: the click queue in front of the one GPU
// slot, the worker that fills cells, and the hub that pushes changes to
// everyone watching a map.
package play

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"infinimap/internal/world"
)

var (
	ErrClientLimit = errors.New("you already have as many cells waiting as allowed; finish one first")
	ErrQueueFull   = errors.New("the queue is full; try again in a moment")
)

// Job is one click waiting for the GPU.
type Job struct {
	Path   world.Path
	At     world.Coord
	Hint   string
	Nick   string
	Client string // the browser: owns the choice
	IP     string // the client's address: the per-IP limits ("" in tests: Client)
}

func (j *Job) key() string { return key(j.Path.String(), j.At) }

// who is what the per-IP limits count by.
func (j *Job) who() string {
	if j.IP != "" {
		return "ip:" + j.IP
	}
	return j.Client
}

func key(path string, c world.Coord) string {
	return path + "|" + strconv.Itoa(c.X) + "," + strconv.Itoa(c.Y)
}

// Pending is a queued cell as players see it.
type Pending struct {
	X   int `json:"x"`
	Y   int `json:"y"`
	Pos int `json:"pos"` // 0: being generated now
}

// Queue is the FIFO of clicks. One job is "running" at a time. It counts
// each client's jobs; the game enforces the per-client limit, because open
// choices count too.
type Queue struct {
	MaxTotal int

	mu        sync.Mutex
	jobs      []*Job // jobs[0] is running once taken
	running   *Job
	byKey     map[string]*Job
	perClient map[string]int
	wake      chan struct{}
	arrived   chan struct{} // closed and replaced on every new job
}

// NewQueue returns an empty queue.
func NewQueue(maxTotal int) *Queue {
	return &Queue{MaxTotal: maxTotal,
		byKey: map[string]*Job{}, perClient: map[string]int{}, wake: make(chan struct{}, 1),
		arrived: make(chan struct{})}
}

// Add queues a click. If the same cell is already queued, the click joins
// it: joined is true and nothing new is queued. pos counts from 1 for the
// first waiting job; 0 means it's being generated.
func (q *Queue) Add(j *Job) (pos int, joined bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if existing := q.byKey[j.key()]; existing != nil {
		return q.position(existing), true, nil
	}
	if len(q.jobs) >= q.MaxTotal {
		return 0, false, ErrQueueFull
	}
	q.jobs = append(q.jobs, j)
	q.byKey[j.key()] = j
	q.perClient[j.who()]++
	select {
	case q.wake <- struct{}{}:
	default:
	}
	close(q.arrived)
	q.arrived = make(chan struct{})
	return q.position(j), false, nil
}

// position: callers hold q.mu.
func (q *Queue) position(j *Job) int {
	for i, x := range q.jobs {
		if x == j {
			if q.running != nil {
				return i // jobs[0] is the running one
			}
			return i + 1
		}
	}
	return -1
}

// Arrived returns a channel that is closed when the next job is added. Get
// it before TryNext, so a job added in between isn't missed.
func (q *Queue) Arrived() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.arrived
}

// TryNext marks the first waiting job running and returns it, or nil.
func (q *Queue) TryNext() *Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running == nil && len(q.jobs) > 0 {
		q.running = q.jobs[0]
		return q.running
	}
	return nil
}

// Next blocks until a job is waiting, marks it running and returns it.
func (q *Queue) Next(ctx context.Context) (*Job, error) {
	for {
		q.mu.Lock()
		if q.running == nil && len(q.jobs) > 0 {
			q.running = q.jobs[0]
			j := q.running
			q.mu.Unlock()
			return j, nil
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-q.wake:
		}
	}
}

// Done removes the running job.
func (q *Queue) Done(j *Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running == j {
		q.running = nil
		q.jobs = q.jobs[1:]
	}
	delete(q.byKey, j.key())
	if q.perClient[j.who()]--; q.perClient[j.who()] <= 0 {
		delete(q.perClient, j.who())
	}
	if len(q.jobs) > 0 {
		select {
		case q.wake <- struct{}{}:
		default:
		}
	}
}

// Snapshot lists the queued cells of one map with their positions.
func (q *Queue) Snapshot(path string) []Pending {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := []Pending{}
	for _, j := range q.jobs {
		if j.Path.String() == path {
			out = append(out, Pending{X: j.At.X, Y: j.At.Y, Pos: q.position(j)})
		}
	}
	return out
}

// Paths lists the maps that have queued cells.
func (q *Queue) Paths() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, j := range q.jobs {
		if p := j.Path.String(); !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// ClientCount is the number of queued jobs of one IP (Job.who).
func (q *Queue) ClientCount(client string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.perClient[client]
}

// Len is the number of queued jobs, the running one included.
func (q *Queue) Len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.jobs)
}

// Queued reports whether the cell is waiting or being generated.
func (q *Queue) Queued(path string, c world.Coord) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.byKey[key(path, c)] != nil
}
