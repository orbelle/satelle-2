package reqtrace

import (
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Step string

const (
	Load     Step = "load"
	Commit   Step = "commit"
	Postgres Step = "postgres"
	Held     Step = "held"
)

const (
	Committed   = "committed"
	Refused     = "refused"
	Shed        = "shed"
	Noop        = "no-op"
	Unavailable = "unavailable"
)

var Outcomes = []string{Committed, Refused, Shed, Noop, Unavailable}

type Trace struct {
	mu         sync.Mutex
	steps      map[Step]time.Duration
	open       map[Step]int
	outside    time.Duration
	name       string
	outcome    string
	refusal    string
	statements int
	written    int64
}

var (
	active sync.Map
	count  atomic.Int64
)

func Begin() (*Trace, func()) {
	t := &Trace{steps: map[Step]time.Duration{}, open: map[Step]int{}}
	id := goroutine()
	active.Store(id, t)
	count.Add(1)
	return t, func() {
		active.Delete(id)
		count.Add(-1)
	}
}

func Open() int64 {
	return count.Load()
}

func current() *Trace {
	if count.Load() == 0 {
		return nil
	}
	t, ok := active.Load(goroutine())
	if !ok {
		return nil
	}
	return t.(*Trace)
}

func Time(step Step) func() time.Duration {
	start := time.Now()
	t := current()
	if t == nil {
		return func() time.Duration { return time.Since(start) }
	}
	t.mu.Lock()
	t.open[step]++
	outer := t.open[step] == 1
	t.mu.Unlock()
	return func() time.Duration {
		d := time.Since(start)
		t.mu.Lock()
		defer t.mu.Unlock()
		t.open[step]--
		if outer {
			t.add(step, d)
		}
		return d
	}
}

func Add(step Step, d time.Duration) {
	if t := current(); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.add(step, d)
	}
}

func Statement(written int64) {
	if t := current(); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.statements++
		t.written += written
	}
}

func (t *Trace) Statements() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.statements
}

func (t *Trace) Written() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.written
}

func (t *Trace) add(step Step, d time.Duration) {
	t.steps[step] += d
	if step == Postgres && t.open[Load] == 0 && t.open[Commit] == 0 {
		t.outside += d
	}
}

func (t *Trace) Spent(step Step) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.steps[step]
}

func (t *Trace) PostgresOutside() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.outside
}

func goroutine() uint64 {
	var buf [40]byte
	n := runtime.Stack(buf[:], false)
	field, _, _ := strings.Cut(strings.TrimPrefix(string(buf[:n]), "goroutine "), " ")
	id, _ := strconv.ParseUint(field, 10, 64)
	return id
}

func Name(name string) {
	if t := current(); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.name = name
	}
}

func Outcome(outcome string) {
	if t := current(); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.outcome = outcome
	}
}

func Refusal(reason string) {
	if t := current(); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.refusal = reason
	}
}

func (t *Trace) Named() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.name
}

func (t *Trace) Outcome() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.outcome
}

func (t *Trace) Refusal() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.refusal
}

func (t *Trace) Holding() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.open[Held] > 0
}
