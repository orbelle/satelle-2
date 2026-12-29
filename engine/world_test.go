package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

var (
	satelle      = Actor{Name: "satelle", Kind: ledger.KindSatelle}
	owner        = Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"owner", "editor"}}
	bystander    = Actor{Name: "bo", Kind: ledger.KindPerson}
	orchestrator = Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{"orchestrator"}}
	errKilled    = errors.New("killed")
)

func writeScript(name string, text []byte) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(name, text, 0o755)
}

type memory struct {
	mu     sync.Mutex
	events []ledger.Event
	dies   int
	races  int
	calls  int
}

func (m *memory) Read(after uint64) ([]ledger.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events[after:]), nil
}

func (m *memory) Append(events []ledger.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dies != 0 && len(m.events) >= m.dies {
		return errKilled
	}
	m.calls++
	if m.races != 0 && m.calls%m.races == 0 {
		m.events = ledger.Append(m.events, ledger.Event{Actor: "another", ActorKind: ledger.KindSatelle, Operation: "item.note"})
	}
	if events[0].Sequence != uint64(len(m.events))+1 {
		return ErrMoved
	}
	m.events = append(m.events, events...)
	return nil
}

type world struct {
	t       *testing.T
	dir     string
	mu      sync.Mutex
	clock   time.Time
	count   int
	store   *memory
	book    *Book
	loop    *Loop
	told    []string
	reports map[string][]Report
	hold    map[string]chan struct{}
	seen    []Action
	family  string
}

func newWorld(t *testing.T, set *Set) *world {
	t.Helper()
	w := &world{t: t, dir: t.TempDir(), clock: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC), store: &memory{},
		reports: map[string][]Report{}, hold: map[string]chan struct{}{}, family: "first"}
	t.Cleanup(func() {
		if events, _ := w.store.Read(0); !t.Failed() {
			goesOnFrom(t, events, w.now(), len(events)/4, len(events)/2)
			w.steady()
		}
	})
	for _, d := range []string{"items", "ran", "exits", "state"} {
		if err := os.Mkdir(filepath.Join(w.dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.open("host-1")
	if set != nil {
		if _, err := w.book.Apply(set, owner); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *world) open(worker string) {
	w.t.Helper()
	w.loop = w.another(worker)
	w.book = w.loop.Book
}

func (w *world) another(worker string) *Loop {
	w.t.Helper()
	book, err := Open(w.store, worker, w.now)
	if err != nil {
		w.t.Fatal(err)
	}
	scripts, err := filepath.Abs("testdata/scripts")
	if err != nil {
		w.t.Fatal(err)
	}
	commands := Commands{Scripts: func(string) string { return scripts }, Work: w.work, Env: []string{"WORLD=" + w.dir}}
	return &Loop{Book: book, By: satelle, Worker: worker, Revisions: w, NewID: w.newID, Every: 5 * time.Millisecond,
		Tell: func(s string) { w.mu.Lock(); w.told = append(w.told, s); w.mu.Unlock() },
		Runners: map[Kind]Runner{KindCommand: commands, KindAsk: commands, KindCheck: commands,
			KindAgent: fake(w.agent), KindCold: fake(w.cold)}}
}

type fake func(context.Context, Action) Report

func (f fake) Run(ctx context.Context, a Action) Report { return f(ctx, a) }

func (w *world) now() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.clock
}

func (w *world) pass(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clock = w.clock.Add(d)
}

func (w *world) newID() (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.count++
	id := fmt.Sprintf("tsk_%08d", w.count)
	return id, os.MkdirAll(w.work(id), 0o755)
}

func (w *world) work(id string) string { return filepath.Join(w.dir, "items", id) }

func (w *world) Revision(_ context.Context, id string) (Revision, error) {
	entries, err := os.ReadDir(w.work(id))
	if err != nil {
		return Revision{}, err
	}
	h := sha256.New()
	r := Revision{Paths: []string{}}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(w.work(id), e.Name()))
		if err != nil {
			return Revision{}, err
		}
		fmt.Fprintf(h, "%s %d\n%s", e.Name(), len(data), data)
		r.Paths = append(r.Paths, e.Name())
	}
	r.ID = hex.EncodeToString(h.Sum(nil))[:12]
	return r, nil
}

func (w *world) next(skill string, a Action) (Report, bool) {
	w.mu.Lock()
	hold := w.hold[skill+" "+a.Item]
	w.seen = append(w.seen, a)
	w.mu.Unlock()
	if hold != nil {
		<-hold
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if q := w.reports[skill]; len(q) != 0 {
		w.reports[skill] = q[1:]
		return q[0], true
	}
	return Report{Verdict: Passed}, false
}

func (w *world) agent(ctx context.Context, a Action) Report {
	r, told := w.next(a.Skill, a)
	r.Session, r.Family = fmt.Sprintf("work-%s-%s-%d", a.Item, a.Step, a.Attempt), w.family
	if (!told || r.Verdict == Passed) && len(a.Writes) != 0 {
		file := filepath.Join(w.work(a.Item), "change.txt")
		text, err := os.ReadFile(file)
		if err != nil || len(a.Evidence) != 0 {
			text = fmt.Appendf(nil, "the change of %s\n%s\n", a.Item, strings.Join(a.Evidence, "\n"))
		}
		if err := os.WriteFile(file, text, 0o644); err != nil {
			return Report{Verdict: Cannot, Reason: err.Error()}
		}
	}
	return r
}

func (w *world) cold(ctx context.Context, a Action) Report {
	r, _ := w.next(a.Skill, a)
	if r.Session == "" {
		r.Session = fmt.Sprintf("cold-%s-%s-%d-%d", a.Item, a.Gate, a.Part, a.Attempt)
	}
	if r.Family == "" {
		r.Family = "second"
	}
	return r
}

func (w *world) write(id, name, text string) {
	w.t.Helper()
	if err := os.MkdirAll(w.work(id), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.work(id), name), []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) exits(script string, codes ...int) {
	w.t.Helper()
	for i, code := range codes {
		name := fmt.Sprintf("%s.%02d", script, i)
		if err := os.WriteFile(filepath.Join(w.dir, "exits", name), fmt.Append(nil, code, "\n"), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *world) ran(script string) int {
	data, _ := os.ReadFile(filepath.Join(w.dir, "ran", script))
	return strings.Count(string(data), "\n")
}

func (w *world) state(name string) string {
	data, _ := os.ReadFile(filepath.Join(w.dir, "state", name))
	return string(data)
}

func (w *world) answer(id, text string) {
	w.t.Helper()
	w.must(os.WriteFile(filepath.Join(w.dir, "state", "answer-"+id), []byte(text), 0o644))
}

func (w *world) create(id string, c Created) {
	w.t.Helper()
	w.write(id, "story.txt", "as an operator, I want "+id+"\n")
	w.must(w.book.Create(id, c, owner))
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) refused(err error, want string) {
	w.t.Helper()
	var r Refusal
	if !errors.As(err, &r) || !strings.Contains(err.Error(), want) {
		w.t.Fatalf("%v, want a refusal with %q", err, want)
	}
}

func (w *world) settle() {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	w.must(w.loop.Settle(ctx))
}

func (w *world) until(id, step string) {
	w.t.Helper()
	for range 8 {
		w.settle()
		if _, state := w.fold(); state.Items[id] != nil && state.Items[id].Step == step {
			return
		}
		w.pass(15 * time.Minute)
	}
	w.t.Fatalf("%s is at %s and not at %s\n%s", id, w.item(id).Step, step, w.history(id))
}

func (w *world) item(id string) Item {
	w.t.Helper()
	_, state := w.fold()
	it := state.Items[id]
	if it == nil {
		w.t.Fatalf("there is no %s", id)
	}
	return *it
}

func (w *world) fold() (Applied, State) {
	w.t.Helper()
	events, _ := w.store.Read(0)
	if err := ledger.Verify(events); err != nil {
		w.t.Fatal(err)
	}
	applied, state, err := Fold(events)
	w.must(err)
	return applied, state
}

func (w *world) due(kind Kind, id string) []Action {
	w.t.Helper()
	all, err := w.book.Due()
	w.must(err)
	return slices.DeleteFunc(all, func(a Action) bool { return a.Kind != kind || a.Item != id })
}

func (w *world) history(id string) string {
	var b strings.Builder
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Subject == id {
			fmt.Fprintf(&b, "%d %s %s %s\n", e.Sequence, e.Operation, e.Station, e.Evidence)
		}
	}
	for _, s := range w.told {
		fmt.Fprintln(&b, "told:", s)
	}
	return b.String()
}

func (w *world) moves(id string) []Action {
	w.t.Helper()
	var out []Action
	events, _ := w.store.Read(0)
	for _, e := range events {
		if e.Subject == id && e.Operation == OpMoved {
			w.must(with(e, func(a Action) { out = append(out, a) }))
		}
	}
	return out
}

func (w *world) path(id string) string {
	var out []string
	for i, m := range w.moves(id) {
		if i == 0 {
			out = append(out, m.Step)
		}
		out = append(out, m.Cause, m.To)
	}
	return strings.Join(out, " ")
}

func (w *world) went(id, want string) {
	w.t.Helper()
	if got := w.path(id); got != want {
		w.t.Fatalf("%s went\n%s\nwant\n%s\n%s", id, got, want, w.history(id))
	}
}
