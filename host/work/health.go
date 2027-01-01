package work

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpChecked = "host.checked"
	AskedFile = "agents.asked"
)

var timedOut = regexp.MustCompile(`(?i)\brequests?\b.*\btimed[ -]?out\b`)

func (f *Factory) Checked() (map[string]cloud.Agent, error) {
	kept, err := f.Results()
	if err != nil {
		return nil, err
	}
	probes := map[engine.Account]engine.Probe{}
	f.Book.View(func(_ engine.Applied, state engine.State) { maps.Copy(probes, state.Probes) })
	return factory.Stand(kept, probes, f.knows), nil
}

func (f *Factory) Asked() time.Time {
	text, _ := os.ReadFile(f.Runtime(AskedFile))
	at, _ := time.Parse(time.RFC3339Nano, string(text))
	return at
}

func (f *Factory) wanted(name string, a factory.Agent, kept cloud.Agent, now time.Time) bool {
	n := factory.StateOf(name, a, kept, engine.Limit{}, now)
	return n.State != cloud.AtLimit && n.Checked.Before(f.Asked())
}

func (f *Factory) Heard(name string, a factory.Agent, r engine.Report) error {
	return f.KeepResult(name, a, r, nil, nil, time.Now())
}

func (f *Factory) KeepResult(name string, a factory.Agent, r engine.Report, asked *cloud.Head, ran *factory.RanCommand, at time.Time) error {
	f.Kept.Lock()
	defer f.Kept.Unlock()
	kept, err := f.Results()
	if err != nil {
		return err
	}
	n := factory.Lately{Agent: factory.ResultOf(name, a, r, at), Named: r.Limit != nil && r.Limit.Named, Ran: ran}
	was := kept[name]
	if asked != nil {
		n.Head, n.Answered = *asked, n.State == cloud.Working
	} else if a.Is(was.Agent) {
		n.Head, n.Answered = was.Head, was.Answered
	}
	if ran == nil && a.Is(was.Agent) {
		n.Ran = was.Ran
	}
	kept[name] = n
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	part := f.Runtime("agents.part")
	if err := factory.WriteFile(part, string(data)); err != nil {
		return err
	}
	return os.Rename(part, f.Runtime(factory.ChecksFile))
}

func (f *Factory) Worked(name string, a factory.Agent, r engine.Report) {
	if r.Verdict == engine.Cannot && r.Limit == nil {
		if f.Distrusted(a.Program) {
			f.Heard(name, a, r)
		}
		return
	}
	r.Verdict = engine.Passed
	f.Heard(name, a, r)
}

func (f *Factory) AgentNow(name string, a factory.Agent, kept cloud.Agent, now time.Time) cloud.Agent {
	limit, _ := f.Limit(name, a)
	return factory.StateOf(name, a, kept, limit, now)
}

func (f *Factory) AgentsNow(ctx context.Context) ([]cloud.Agent, error) {
	source, err := f.Source()
	if err != nil {
		return nil, err
	}
	agents, err := f.AgentsHere(ctx, source)
	if err != nil {
		return nil, err
	}
	kept, err := f.Checked()
	if err != nil {
		return nil, err
	}
	found := []cloud.Agent{}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		found = append(found, f.AgentNow(name, agents[name], kept[name], time.Now()))
	}
	return found, nil
}

func (f *Factory) Due(name string, a factory.Agent, kept cloud.Agent, began, now time.Time) bool {
	n := f.AgentNow(name, a, kept, now)
	return n.State != cloud.AtLimit && !f.limitedElsewhere(name, a, now) &&
		(n.Checked.Before(began) || kept.State == cloud.AtLimit || now.Sub(n.Checked) >= a.Interval(kept.State))
}

func (f *Factory) awaits(name string, a factory.Agent) (again time.Time, is bool) {
	f.Able.Mu.Lock()
	at, slow := f.Able.Slow[name]
	f.Able.Mu.Unlock()
	if !slow {
		return again, false
	}
	kept, err := f.Checked()
	last := kept[name]
	return at.Add(factory.AgentLate), err == nil && a.Counts(last) && last.Checked.Equal(at)
}

func (f *Factory) Watch(ctx context.Context, tell func(string)) {
	w := &Watch{F: f, Began: time.Now(), Tell: tell, Asking: map[string]bool{}}
	defer w.All.Wait()
	for {
		if err := w.Look(ctx); err != nil && ctx.Err() == nil {
			tell("the agents cannot be checked: " + err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(factory.Every):
		}
	}
}

type Watch struct {
	F      *Factory
	Began  time.Time
	Tell   func(string)
	All    sync.WaitGroup
	mu     sync.Mutex
	Asking map[string]bool
}

func (w *Watch) Look(ctx context.Context) error {
	source, err := w.F.Source()
	if err != nil {
		return err
	}
	if w.F.LacksAt(ctx, source) != nil || w.F.Self().TakesNone() {
		return nil
	}
	c, err := w.F.ConfigAt(ctx, source)
	if err != nil {
		return err
	}
	agents, err := w.F.AgentsHere(ctx, source)
	if err != nil {
		return err
	}
	held := w.F.Held()[w.F.Me()]
	w.mu.Lock()
	defer w.mu.Unlock()
	kept, err := w.F.Checked()
	if err != nil {
		return err
	}
	for name, a := range agents {
		if w.Asking[name] || a.AtOnce != 0 && Sessions(held, name)+w.F.Talks.With(name) >= a.AtOnce ||
			!w.isToAsk(name, a, kept[name], agents) {
			continue
		}
		w.Asking[name] = true
		w.All.Go(func() {
			err := w.asks(ctx, name, a, c, agents)
			w.mu.Lock()
			defer w.mu.Unlock()
			delete(w.Asking, name)
			if err != nil {
				w.Tell("the check of an agent cannot be kept: " + err.Error())
			}
		})
	}
	return nil
}

func (w *Watch) isToAsk(name string, a factory.Agent, kept cloud.Agent, agents map[string]factory.Agent) bool {
	now := time.Now()
	if again, is := w.F.awaits(name, a); is {
		return !now.Before(again) && w.F.AgentNow(name, a, kept, now).State != cloud.AtLimit && !w.F.limitedElsewhere(name, a, now)
	}
	return w.F.Due(name, a, kept, w.Began, now) || w.F.wanted(name, a, kept, now) || w.F.probes(name, a, now) ||
		w.F.AgentNow(name, a, kept, now).State != cloud.AtLimit && !w.F.limitedElsewhere(name, a, now) && w.F.triesCommand(name, a, agents, now)
}

func (w *Watch) asks(ctx context.Context, name string, a factory.Agent, c factory.Config, agents map[string]factory.Agent) error {
	defer w.F.OnlyAsker(name)()
	kept, err := w.F.Checked()
	if err != nil || !w.isToAsk(name, a, kept[name], agents) {
		return err
	}
	r, err := w.F.QuestionAgent(ctx, name, a, c, w.F.NeedsCommands(agents)[name])
	if errors.As(err, new(factory.Slowly)) {
		return nil
	}
	if _, reached := w.F.Limit(name, a); ctx.Err() == nil && r.Limit == nil && r.Verdict != engine.Passed && (!reached || cloud.Replaced(r.Reason)) {
		w.F.Able.Fails(factory.AgentOf(name), factory.Fault(r))
	}
	return err
}

func (f *Factory) asksInTime(ctx context.Context, a factory.Agent, s factory.AgentSession, env []string) (r engine.Report, late bool) {
	within, cancel := context.WithTimeout(ctx, factory.Trying)
	defer cancel()
	r = f.AskAgent(within, a, s, env)
	return r, errors.Is(within.Err(), context.DeadlineExceeded) || timedOut.MatchString(r.Reason)
}

func (f *Factory) QuestionAgent(ctx context.Context, name string, a factory.Agent, c factory.Config, commands bool) (engine.Report, error) {
	s := factory.AgentSession{ID: factory.NewUUID(), Dir: f.Root, Config: c, Prompt: factory.Question}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		s.Trusted = append(s.Trusted, c.Repositories[name].Path)
	}
	defer os.RemoveAll(f.SessionDir(s.ID))
	var head cloud.Head
	head.Sequence, head.Hash = f.Book.Head()
	_, second := f.awaits(name, a)
	began := time.Now()
	slowNow := func(r engine.Report, late bool) bool {
		return late && !second && r.Limit == nil && r.Verdict != engine.Passed && f.Gauge.StrainedSince(began)
	}
	var r engine.Report
	var ran *factory.RanCommand
	var late bool
	if commands {
		r, ran, late = f.asksWithCommand(ctx, a, s, slowNow)
	} else {
		r, late = f.asksInTime(ctx, a, s, nil)
	}
	at := time.Now()
	var slow error
	if slowNow(r, late) {
		slow = factory.Slowly{At: at, Why: r.Reason}
	}
	if errors.Is(ctx.Err(), context.Canceled) || f.Asked().After(began) {
		return r, slow
	}
	if slow != nil {
		f.Able.Mu.Lock()
		f.Able.Awaits(name, at)
		f.Able.Mu.Unlock()
	}
	err := cmp.Or(f.KeepResult(name, a, r, &head, ran, at), slow)
	if _, reached := f.Limit(name, a); reached {
		f.Share.Hurry.Store(true)
	}
	return r, err
}

func (f *Factory) Answers(ctx context.Context, name string, a factory.Agent, c factory.Config, agents map[string]factory.Agent, since time.Time) error {
	defer f.OnlyAsker(name)()
	again, awaited := f.awaits(name, a)
	kept, err := f.Checked()
	if err != nil {
		return err
	}
	switch now, last := f.AgentNow(name, a, kept[name], time.Now()), kept[name]; {
	case now.State == cloud.AtLimit || f.limitedElsewhere(name, a, time.Now()):
		if !a.Counts(last) || last.State != cloud.Failing || !cloud.Replaced(last.Reason) {
			return nil
		}
		if !last.Checked.Before(f.Able.AskedAt()) {
			return errors.New(string(engine.Cannot) + ": " + last.Reason)
		}
	case awaited && time.Now().Before(again):
		return factory.Slowly{At: last.Checked, Why: last.Reason}
	case awaited || now.State == cloud.Unchecked || now.Checked.Before(since):
	case now.State == cloud.Failing:
		return errors.New(string(engine.Cannot) + ": " + now.Reason)
	case f.triesCommand(name, a, agents, time.Now()):
	default:
		return nil
	}
	r, err := f.QuestionAgent(ctx, name, a, c, f.NeedsCommands(agents)[name])
	if r.Limit != nil || errors.As(err, new(factory.Slowly)) {
		return err
	}
	return errors.Join(factory.Fault(r), err)
}

type Health struct {
	ID      int64
	Host    string
	Agent   string
	Program string
	Model   string
	State   string
	Until   time.Time `json:",omitzero"`
	Reason  string    `json:",omitempty"`
}

type spot struct {
	id    int64
	agent string
}

type Told struct {
	last uint64
	of   map[spot]Health
	at   map[spot]time.Time
}

func (t *Told) read(events []ledger.Event) error {
	if t.of == nil {
		t.of, t.at = map[spot]Health{}, map[spot]time.Time{}
	}
	for _, e := range events {
		if e.Operation == OpChecked {
			var said Health
			if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil {
				return err
			}
			at := spot{said.ID, said.Agent}
			t.of[at] = said
			t.at[at], _ = time.Parse(time.RFC3339Nano, e.At)
		}
		t.last = e.Sequence
	}
	return nil
}

func recordedAs(h cloud.Host) string {
	if h.ID == 0 {
		return h.Machine
	}
	return h.Name()
}

func (f *Factory) NoteAgents(ctx context.Context, hosts []cloud.Host, whole bool) error {
	events, err := f.Store.Read(f.Told.last)
	if err != nil {
		return err
	}
	if err := f.Told.read(events); err != nil {
		return err
	}
	gone := map[int64]string{}
	if whole {
		for at, said := range f.Told.of {
			gone[at.id] = said.Host
		}
	}
	for _, h := range hosts {
		delete(gone, h.ID)
		name := recordedAs(h)
		if h.Gone && !h.This {
			gone[h.ID] = name
			continue
		}
		if h.This {
			if h.Agents, err = f.AgentsNow(ctx); err != nil {
				return err
			}
		}
		for _, a := range h.Agents {
			if err := f.NoteAgent(Health{h.ID, name, a.Name, a.Program, a.Model, a.State, a.Until, a.Reason}); err != nil {
				return err
			}
		}
	}
	for _, at := range slices.SortedFunc(maps.Keys(f.Told.of), func(a, b spot) int { return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.agent, b.agent)) }) {
		if name, ok := gone[at.id]; ok {
			n := f.Told.of[at]
			n.Host, n.State, n.Until, n.Reason = name, cloud.Unchecked, time.Time{}, "the machine is not seen any more"
			if err := f.NoteAgent(n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) NoteAgent(n Health) error {
	at := spot{n.ID, n.Agent}
	old, known := f.Told.of[at]
	if !known && n.State == cloud.Unchecked ||
		known && old.Program == n.Program && old.Model == n.Model && old.State == n.State && old.Until.Equal(n.Until) {
		return nil
	}
	if err := f.Book.Note(OpChecked, "", n, factory.Satelle); err != nil {
		return err
	}
	f.Told.of[at], f.Told.at[at] = n, time.Now()
	return nil
}
