package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpChecked  = "host.checked"
	question   = "The verdict is passed. The reason is ok."
	brief      = 300
	checksFile = "agents.json"
	askedFile  = "agents.asked"
)

var timedOut = regexp.MustCompile(`(?i)\brequests?\b.*\btimed[ -]?out\b`)

type slowly struct {
	at  time.Time
	why string
}

func (s slowly) Error() string { return s.why }

func short(text string) string {
	text = strings.Join(strings.FieldsFunc(veil(text), func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if long := []rune(text); len(long) > brief {
		return string(long[:brief])
	}
	return text
}

type lately struct {
	cloud.Agent
	Named    bool       `json:"named,omitempty"`
	Head     cloud.Head `json:"head,omitzero"`
	Answered bool       `json:"answered,omitempty"`

	Ran *ranCommand `json:"ran,omitempty"`
}

func (f *Factory) results() (map[string]lately, error) {
	kept := map[string]lately{}
	data, err := os.ReadFile(f.runtime(checksFile))
	if errors.Is(err, os.ErrNotExist) {
		return kept, nil
	}
	if err == nil && json.Unmarshal(data, &kept) != nil {
		kept = map[string]lately{}
	}
	return kept, err
}

func (f *Factory) checked() (map[string]cloud.Agent, error) {
	kept, err := f.results()
	if err != nil {
		return nil, err
	}
	probes := map[engine.Account]engine.Probe{}
	f.Book.View(func(_ engine.Applied, state engine.State) { maps.Copy(probes, state.Probes) })
	return stand(kept, probes, f.knows), nil
}

func (f *Factory) asked() time.Time {
	text, _ := os.ReadFile(f.runtime(askedFile))
	at, _ := time.Parse(time.RFC3339Nano, string(text))
	return at
}

func (f *Factory) wanted(name string, a Agent, kept cloud.Agent, now time.Time) bool {
	n := stateOf(name, a, kept, engine.Limit{}, now)
	return n.State != cloud.AtLimit && n.Checked.Before(f.asked())
}

func resultOf(name string, a Agent, r engine.Report, now time.Time) cloud.Agent {
	n := cloud.Agent{Name: name, Program: a.Program, Model: a.Model, Effort: a.Effort, State: cloud.Failing, Reason: short(r.Reason), Checked: now}
	switch {
	case r.Limit != nil:
		n.State, n.Until = cloud.AtLimit, r.Limit.Until
	case r.Verdict == engine.Passed:
		n.State, n.Reason = cloud.Working, ""
	}
	return n
}

func (f *Factory) heard(name string, a Agent, r engine.Report) error {
	return f.keepResult(name, a, r, nil, nil, time.Now())
}

func (f *Factory) keepResult(name string, a Agent, r engine.Report, asked *cloud.Head, ran *ranCommand, at time.Time) error {
	f.kept.Lock()
	defer f.kept.Unlock()
	kept, err := f.results()
	if err != nil {
		return err
	}
	n := lately{Agent: resultOf(name, a, r, at), Named: r.Limit != nil && r.Limit.Named, Ran: ran}
	was := kept[name]
	if asked != nil {
		n.Head, n.Answered = *asked, n.State == cloud.Working
	} else if a.is(was.Agent) {
		n.Head, n.Answered = was.Head, was.Answered
	}
	if ran == nil && a.is(was.Agent) {
		n.Ran = was.Ran
	}
	kept[name] = n
	data, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	part := f.runtime("agents.part")
	if err := writeFile(part, string(data)); err != nil {
		return err
	}
	return os.Rename(part, f.runtime(checksFile))
}

func (f *Factory) worked(name string, a Agent, r engine.Report) {
	if r.Verdict == engine.Cannot && r.Limit == nil {
		if f.distrusted(a.Program) {
			f.heard(name, a, r)
		}
		return
	}
	r.Verdict = engine.Passed
	f.heard(name, a, r)
}

func (a Agent) interval(state string) time.Duration {
	switch {
	case a.Check != 0:
		return time.Duration(a.Check)
	case state == cloud.Failing:
		return agentBad
	}
	return agentGood
}

func (a Agent) again() time.Duration { return time.Duration(cmp.Or(a.Again, a.Limit)) }

func (a Agent) is(kept cloud.Agent) bool { return kept.Program == a.Program && kept.Model == a.Model }

func (a Agent) counts(kept cloud.Agent) bool {
	return a.is(kept) && (kept.Effort == a.Effort || kept.State == cloud.AtLimit)
}

func stateOf(name string, a Agent, kept cloud.Agent, limit engine.Limit, now time.Time) cloud.Agent {
	n := cloud.Agent{Name: name, Program: a.Program, Model: a.Model, Effort: a.Effort, Change: a.instead(), Fallback: a.Fallback, State: cloud.Unchecked}
	if a.counts(kept) {
		n.Checked = kept.Checked
		fresh := kept.Until
		if kept.State != cloud.AtLimit {
			fresh = kept.Checked.Add(2*a.interval(kept.State) + time.Duration(a.Limit))
		}
		if now.Before(fresh) {
			n.State, n.Reason, n.Until = kept.State, kept.Reason, kept.Until
		}
	}
	if limit.Until.After(now) && limit.Until.After(n.Until) {
		n.State, n.Reason, n.Until = cloud.AtLimit, short(limit.Reason), limit.Until
	}
	return n
}

func (f *Factory) agentNow(name string, a Agent, kept cloud.Agent, now time.Time) cloud.Agent {
	limit, _ := f.limit(name, a)
	return stateOf(name, a, kept, limit, now)
}

func (f *Factory) agentsNow(ctx context.Context) ([]cloud.Agent, error) {
	source, err := f.source()
	if err != nil {
		return nil, err
	}
	agents, err := f.agentsHere(ctx, source)
	if err != nil {
		return nil, err
	}
	kept, err := f.checked()
	if err != nil {
		return nil, err
	}
	found := []cloud.Agent{}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		found = append(found, f.agentNow(name, agents[name], kept[name], time.Now()))
	}
	return found, nil
}

func (f *Factory) due(name string, a Agent, kept cloud.Agent, began, now time.Time) bool {
	n := f.agentNow(name, a, kept, now)
	return n.State != cloud.AtLimit && !f.limitedElsewhere(name, a, now) &&
		(n.Checked.Before(began) || kept.State == cloud.AtLimit || now.Sub(n.Checked) >= a.interval(kept.State))
}

func (f *Factory) awaits(name string, a Agent) (again time.Time, is bool) {
	f.able.mu.Lock()
	at, slow := f.able.slow[name]
	f.able.mu.Unlock()
	if !slow {
		return again, false
	}
	kept, err := f.checked()
	last := kept[name]
	return at.Add(agentLate), err == nil && a.counts(last) && last.Checked.Equal(at)
}

func (f *Factory) watch(ctx context.Context, tell func(string)) {
	w := &watch{f: f, began: time.Now(), tell: tell, asking: map[string]bool{}}
	defer w.all.Wait()
	for {
		if err := w.look(ctx); err != nil && ctx.Err() == nil {
			tell("the agents cannot be checked: " + err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

type watch struct {
	f      *Factory
	began  time.Time
	tell   func(string)
	all    sync.WaitGroup
	mu     sync.Mutex
	asking map[string]bool
}

func (w *watch) look(ctx context.Context) error {
	source, err := w.f.source()
	if err != nil {
		return err
	}
	if w.f.lacksAt(ctx, source) != nil || w.f.self().TakesNone() {
		return nil
	}
	c, err := w.f.configAt(ctx, source)
	if err != nil {
		return err
	}
	agents, err := w.f.agentsHere(ctx, source)
	if err != nil {
		return err
	}
	held := w.f.held()[w.f.me()]
	w.mu.Lock()
	defer w.mu.Unlock()
	kept, err := w.f.checked()
	if err != nil {
		return err
	}
	for name, a := range agents {
		if w.asking[name] || a.AtOnce != 0 && sessions(held, name)+w.f.talks.with(name) >= a.AtOnce ||
			!w.isToAsk(name, a, kept[name], agents) {
			continue
		}
		w.asking[name] = true
		w.all.Go(func() {
			err := w.asks(ctx, name, a, c, agents)
			w.mu.Lock()
			defer w.mu.Unlock()
			delete(w.asking, name)
			if err != nil {
				w.tell("the check of an agent cannot be kept: " + err.Error())
			}
		})
	}
	return nil
}

func (w *watch) isToAsk(name string, a Agent, kept cloud.Agent, agents map[string]Agent) bool {
	now := time.Now()
	if again, is := w.f.awaits(name, a); is {
		return !now.Before(again) && w.f.agentNow(name, a, kept, now).State != cloud.AtLimit && !w.f.limitedElsewhere(name, a, now)
	}
	return w.f.due(name, a, kept, w.began, now) || w.f.wanted(name, a, kept, now) || w.f.probes(name, a, now) ||
		w.f.agentNow(name, a, kept, now).State != cloud.AtLimit && !w.f.limitedElsewhere(name, a, now) && w.f.triesCommand(name, a, agents, now)
}

func (w *watch) asks(ctx context.Context, name string, a Agent, c Config, agents map[string]Agent) error {
	defer w.f.onlyAsker(name)()
	kept, err := w.f.checked()
	if err != nil || !w.isToAsk(name, a, kept[name], agents) {
		return err
	}
	r, err := w.f.question(ctx, name, a, c, w.f.needsCommands(agents)[name])
	if errors.As(err, new(slowly)) {
		return nil
	}
	if _, reached := w.f.limit(name, a); ctx.Err() == nil && r.Limit == nil && r.Verdict != engine.Passed && (!reached || cloud.Replaced(r.Reason)) {
		w.f.able.fails(agentOf(name), fault(r))
	}
	return err
}

func (f *Factory) onlyAsker(name string) (done func()) {
	found, _ := f.questions.LoadOrStore(name, &sync.Mutex{})
	found.(*sync.Mutex).Lock()
	return found.(*sync.Mutex).Unlock
}

func (f *Factory) asksInTime(ctx context.Context, a Agent, s session, env []string) (r engine.Report, late bool) {
	within, cancel := context.WithTimeout(ctx, trying)
	defer cancel()
	r = f.ask(within, a, s, env)
	return r, errors.Is(within.Err(), context.DeadlineExceeded) || timedOut.MatchString(r.Reason)
}

func (f *Factory) question(ctx context.Context, name string, a Agent, c Config, commands bool) (engine.Report, error) {
	s := session{id: newUUID(), dir: f.Root, config: c, prompt: question}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		s.trusted = append(s.trusted, c.Repositories[name].Path)
	}
	defer os.RemoveAll(f.sessionDir(s.id))
	var head cloud.Head
	head.Sequence, head.Hash = f.Book.Head()
	_, second := f.awaits(name, a)
	began := time.Now()
	slowNow := func(r engine.Report, late bool) bool {
		return late && !second && r.Limit == nil && r.Verdict != engine.Passed && f.gauge.strainedSince(began)
	}
	var r engine.Report
	var ran *ranCommand
	var late bool
	if commands {
		r, ran, late = f.asksWithCommand(ctx, a, s, slowNow)
	} else {
		r, late = f.asksInTime(ctx, a, s, nil)
	}
	at := time.Now()
	var slow error
	if slowNow(r, late) {
		slow = slowly{at, r.Reason}
	}
	if errors.Is(ctx.Err(), context.Canceled) || f.asked().After(began) {
		return r, slow
	}
	if slow != nil {
		f.able.mu.Lock()
		f.able.awaits(name, at)
		f.able.mu.Unlock()
	}
	err := cmp.Or(f.keepResult(name, a, r, &head, ran, at), slow)
	if _, reached := f.limit(name, a); reached {
		f.share.hurry.Store(true)
	}
	return r, err
}

func (f *Factory) answers(ctx context.Context, name string, a Agent, c Config, agents map[string]Agent, since time.Time) error {
	defer f.onlyAsker(name)()
	again, awaited := f.awaits(name, a)
	kept, err := f.checked()
	if err != nil {
		return err
	}
	switch now, last := f.agentNow(name, a, kept[name], time.Now()), kept[name]; {
	case now.State == cloud.AtLimit || f.limitedElsewhere(name, a, time.Now()):
		if !a.counts(last) || last.State != cloud.Failing || !cloud.Replaced(last.Reason) {
			return nil
		}
		if !last.Checked.Before(f.able.askedAt()) {
			return errors.New(string(engine.Cannot) + ": " + last.Reason)
		}
	case awaited && time.Now().Before(again):
		return slowly{last.Checked, last.Reason}
	case awaited || now.State == cloud.Unchecked || now.Checked.Before(since):
	case now.State == cloud.Failing:
		return errors.New(string(engine.Cannot) + ": " + now.Reason)
	case f.triesCommand(name, a, agents, time.Now()):
	default:
		return nil
	}
	r, err := f.question(ctx, name, a, c, f.needsCommands(agents)[name])
	if r.Limit != nil || errors.As(err, new(slowly)) {
		return err
	}
	return errors.Join(fault(r), err)
}

type health struct {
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

type told struct {
	last uint64
	of   map[spot]health
	at   map[spot]time.Time
}

func (t *told) read(events []ledger.Event) error {
	if t.of == nil {
		t.of, t.at = map[spot]health{}, map[spot]time.Time{}
	}
	for _, e := range events {
		if e.Operation == OpChecked {
			var said health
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

func (f *Factory) toldNow() (now told, err error) {
	if kept := f.saidAt.Load(); kept != nil {
		now = told{kept.last, maps.Clone(kept.of), maps.Clone(kept.at)}
	}
	last, err := f.store.last()
	if err != nil {
		return told{}, err
	}
	events, err := f.store.did(OpChecked, now.last)
	if err != nil {
		return told{}, err
	}
	err = now.read(events)
	now.last = last
	return now, err
}

func recordedAs(h cloud.Host) string {
	if h.ID == 0 {
		return h.Machine
	}
	return h.Name()
}

func (f *Factory) noteAgents(ctx context.Context, hosts []cloud.Host, whole bool) error {
	if f.told.of == nil {
		said, err := f.toldNow()
		if err != nil {
			return err
		}
		f.told = said
	}
	events, err := f.store.Read(f.told.last)
	if err != nil {
		return err
	}
	if err := f.told.read(events); err != nil {
		return err
	}
	gone := map[int64]string{}
	if whole {
		for at, said := range f.told.of {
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
			if h.Agents, err = f.agentsNow(ctx); err != nil {
				return err
			}
		}
		for _, a := range h.Agents {
			if err := f.noteAgent(health{h.ID, name, a.Name, a.Program, a.Model, a.State, a.Until, a.Reason}); err != nil {
				return err
			}
		}
	}
	for _, at := range slices.SortedFunc(maps.Keys(f.told.of), func(a, b spot) int { return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.agent, b.agent)) }) {
		if name, ok := gone[at.id]; ok {
			n := f.told.of[at]
			n.Host, n.State, n.Until, n.Reason = name, cloud.Unchecked, time.Time{}, "the machine is not seen any more"
			if err := f.noteAgent(n); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) noteAgent(n health) error {
	at := spot{n.ID, n.Agent}
	old, known := f.told.of[at]
	if !known && n.State == cloud.Unchecked ||
		known && old.Program == n.Program && old.Model == n.Model && old.State == n.State && old.Until.Equal(n.Until) {
		return nil
	}
	if err := f.Book.Note(OpChecked, "", n, satelle); err != nil {
		return err
	}
	f.told.of[at], f.told.at[at] = n, time.Now()
	return nil
}
