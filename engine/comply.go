package engine

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
)

type Breach struct{ Step, Missing string }

const passedOver = "it was passed over, and the story went on at %s"

type facts struct {
	category, repository string
	tags                 []string
	revision             Revision
}

func (f facts) meets(w When) bool {
	return w.unmet(f.category, f.tags, f.repository, f.revision.Paths) == ""
}

type proof struct {
	verdict  Verdict
	revision Revision
	version  string
	seq      uint64
	named    bool
}

type saidYes struct {
	proof
	event uint64
	over  bool
}

type asking struct {
	to  string
	seq uint64
	facts
}

type passage struct {
	facts
	step    string
	version string
	gates   []string
}

type Trail struct {
	Applied
	facts
	id, workflow, version string
	step, prior, cause    string
	entered               uint64
	worked                bool
	open                  map[string]Attempt
	proofs                map[string]proof
	yes                   map[string]saidYes
	request               *asking
	task                  string
	carried               Revision
	landed                *Revision
	last                  *passage
	breaches              []Breach
}

func (a Applied) Answers(e ledger.Event, g Gate) bool {
	by, _ := a.Person(cmp.Or(signedIn(e), e.Actor))
	role := ""
	err := with(e, func(v struct{ ByRole string }) { role = v.ByRole })
	switch {
	case err != nil || g.Person == "":
		return false
	case e.ActorKind == ledger.KindAgent:
		return g.Orchestrator && role == Orchestrator
	}
	return e.ActorKind == ledger.KindPerson && (by.is(g.Person) || role == g.Person)
}

func NewTrail(id string) *Trail {
	return &Trail{id: id, proofs: map[string]proof{}, yes: map[string]saidYes{}}
}

func (t *Trail) Follow(applied Applied, e ledger.Event, named bool) {
	t.Applied = applied
	read := func(e ledger.Event) error { return t.follows(e, named) }
	if e.Subject != t.id {
		read = t.carries
	}
	if err := read(e); err != nil {
		t.lacks(t.step, "event %d cannot be read: %v", e.Sequence, err)
	}
}

func (t *Trail) Versions() []string {
	all := []string{t.version}
	if t.last != nil {
		all = append(all, t.last.version)
	}
	for _, p := range t.proofs {
		all = append(all, p.version)
	}
	for _, yes := range t.yes {
		all = append(all, yes.version)
	}
	return all
}

func (t *Trail) Breaches() []Breach {
	now := *t
	now.breaches = slices.Clip(t.breaches)
	if t.flow(t.version).Steps[t.step].End {
		now.ends(t.revision)
	}
	return now.breaches
}

func (t *Trail) lacks(step, format string, args ...any) {
	if b := (Breach{step, fmt.Sprintf(format, args...)}); !slices.Contains(t.breaches, b) {
		t.breaches = append(t.breaches, b)
	}
}

func (t *Trail) flow(version string) Workflow { return t.set(version).Workflows[t.workflow] }

func (t *Trail) enters(step string, seq uint64) {
	t.step, t.entered, t.worked = step, seq, false
	t.open, t.request, t.task, t.landed = map[string]Attempt{}, nil, "", nil
}

func (t *Trail) begins(step string, seq uint64) {
	if start := t.flow(t.version).Start; step != start {
		t.lacks(start, "it began at %s, and not here", step)
	}
	t.prior = ""
	t.enters(step, seq)
}

func (t *Trail) follows(e ledger.Event, named bool) error {
	switch e.Operation {
	case OpCreated:
		return with(e, func(v Created) {
			t.facts = facts{v.Category, v.Repository, v.Tags, v.Revision}
			t.workflow, t.version = v.Workflow, v.Version
			t.begins(e.Station, e.Sequence)
		})
	case OpDescribed:
		return with(e, func(v Created) { t.category, t.tags = v.Category, v.Tags })
	case OpReworded:
		return with(e, func(v Created) { t.reworded(v, e) })
	case OpTagged:
		return with(e, func(v tagged) {
			t.tags = append(slices.DeleteFunc(slices.Clone(t.tags), func(tag string) bool { return slices.Contains(v.Removed, tag) }), v.Added...)
		})
	case OpRevised:
		return with(e, t.revises)
	case OpReceived:
		return with(e, func(v received) {
			if v.From != "" && t.flow(t.version).Steps[t.step].codes() {
				request := t.request
				t.enters(t.step, e.Sequence)
				t.request = request
			}
		})
	case OpFinished, OpAsked, OpLimited:
		return with(e, func(v Result) { t.reports(v, e, named) })
	case OpStarted, OpLapsed, OpRequested, OpDeclined, OpPaused, OpMoved, OpAdopted, OpStood:
		return with(e, func(v Action) {
			v.seq = e.Sequence
			t.acts(v, e.Operation)
		})
	}
	return nil
}

func (t *Trail) reworded(v Created, e ledger.Event) {
	t.category, t.tags, t.proofs = v.Category, v.Tags, map[string]proof{}
	for k, yes := range t.yes {
		yes.over = true
		t.yes[k] = yes
	}
	if v.Withdrawn {
		t.request = nil
	}
	if v.Workflow == "" {
		return
	}
	if v.Repository != t.repository {
		t.revision, t.yes = Revision{}, map[string]saidYes{}
	}
	t.workflow, t.version, t.repository = v.Workflow, v.Version, v.Repository
	t.begins(e.Station, e.Sequence)
}

func (t *Trail) revises(r Revision) {
	r = t.kept(r, t.repository, t.version, t.workflow)
	if r.ID != t.revision.ID {
		maps.DeleteFunc(t.open, func(k string, _ Attempt) bool { return k != "" })
	}
	t.revision = r
}

func (t *Trail) reports(v Result, e ledger.Event, named bool) {
	k := key(v.Gate, v.Part)
	open, ok := t.open[k]
	switch {
	case e.Operation == OpAsked && v.Attempt == 0:
		t.open, t.task = map[string]Attempt{}, ""
		return
	case e.Operation == OpLimited && (!ok || v.Attempt != open.Attempt):
		return
	case open.Kind == KindAsk && v.Verdict == Passed && !open.Asked:
		open.Asked, open.Worker = true, ""
		t.open[k] = open
		return
	}
	delete(t.open, k)
	if v.After != nil {
		t.revises(*v.After)
	}
	switch {
	case e.Operation == OpLimited || v.Again || !ok:
	case v.Gate == "":
		t.worked = v.Verdict == Passed
	case open.Look == nil && !t.flow(t.version).looksBy(v.Gate):
		p := proof{verdict: v.Verdict, revision: Revision{ID: v.Revision}, version: open.Version, seq: open.seq, named: named}
		if v.Revision == t.revision.ID {
			p.revision = t.revision
		}
		t.proofs[k] = p
		if open.Kind != KindPerson {
			return
		}
		if yes, had := t.yes[k]; v.Verdict == Passed {
			t.yes[k] = saidYes{proof: p, event: e.Sequence}
		} else if had && v.Verdict == Failed && t.set(t.version).Gates[v.Gate].alike(yes.revision, p.revision) {
			yes.over = true
			t.yes[k] = yes
		}
	}
}

func (t *Trail) acts(v Action, operation string) {
	switch k := key(v.Gate, v.Part); operation {
	case OpStarted:
		t.open[k] = Attempt{Action: v}
	case OpLapsed:
		maps.DeleteFunc(t.open, func(of string, open Attempt) bool { return open.Worker == v.Worker && (v.Attempt == 0 || of == k) })
	case OpStood:
		yes := t.yes[k]
		if g := t.set(t.version).Gates[v.Gate]; v.Stood != nil && yes.event != 0 && yes.event == v.Stood.Event && !yes.over && g.CarryPaths && g.alike(yes.revision, t.revision) {
			yes.revision = t.revision
			t.proofs[k] = yes.proof
		}
	case OpRequested:
		t.request = &asking{v.To, v.seq, t.facts}
	case OpDeclined:
		t.request = nil
	case OpPaused:
		t.open, t.task = map[string]Attempt{}, ""
	case OpMoved:
		t.leaves(v)
		t.moves(v)
	case OpAdopted:
		t.leaves(v)
		t.adopted(v)
		t.version, t.prior = v.Onto, ""
		t.enters(v.To, v.seq)
	}
}

func (t *Trail) adopted(v Action) {
	if !v.Unstuck {
		if !t.goesOn(v, v.Step) {
			t.lacks(v.Step, "no route leads to %s", v.To)
		}
		return
	}
	flow, from := t.flow(v.Version), v.Step
	if flow.Steps[from].Park {
		from = t.prior
	}
	if flow.passes(from, v.To) {
		t.lacks(from, passedOver, v.To)
	}
}

func (t *Trail) leaves(v Action) {
	if v.Step != t.step {
		t.lacks(t.step, "no move leads from here to %s, where it went on", v.Step)
	}
}

func (t *Trail) goesOn(v Action, at string) bool {
	if v.To == at {
		return true
	}
	flow, onto := t.flow(v.Version), t.flow(v.Onto)
	if !flow.has(at) || onto.has(at) || !onto.has(v.To) {
		return false
	}
	if flow.passes(at, v.To) {
		t.lacks(at, passedOver, v.To)
	}
	return true
}

func (t *Trail) moves(v Action) {
	flow, onto := t.flow(v.Version), t.flow(v.Onto)
	was, now := flow.Steps[v.Step], onto.Steps[v.To]
	if was.End && (t.cause == CausePass || t.cause == CauseSkip) {
		t.ends(t.revision)
	}
	to := ""
	switch v.Cause {
	case CausePass:
		to = was.Pass
		t.passes(v, was)
	case CauseSkip:
		to = was.Pass
		if t.meets(was.When) {
			t.lacks(v.Step, "it was skipped, and its condition is met")
		}
	case CauseFail:
		if to = was.Fail; v.To == v.Step {
			to = v.Step
		}
	case CauseHold:
		if was.Hold != nil {
			to = was.Hold.To
		}
	case CauseStuck:
		to = cmp.Or(was.Stuck, flow.Stuck)
	case CauseLook:
		if flow.Look != nil && slices.Contains(slices.Collect(maps.Values(flow.Look.To)), v.To) {
			to = v.To
		}
	case CauseNone:
		if was.Stories != nil {
			to = was.Stories.Cancelled
		}
	case CauseMessage:
		if was.End {
			to = onto.Message
		}
	case CauseRequest:
		if missing := t.taken(v, flow); missing != "" {
			t.lacks(v.Step, "%s", missing)
		}
		to = v.To
	}
	if to == "" || to != v.To {
		t.lacks(v.Step, "no route leads to %s", v.To)
	}
	if was.End {
		t.last = nil
	}
	if now.Park && !was.Park {
		t.prior = v.Step
	} else if was.Park && !now.Park {
		t.prior = ""
	}
	t.version, t.cause = v.Onto, v.Cause
	t.enters(v.To, v.seq)
}

func (t *Trail) passes(v Action, s Step) {
	set := t.set(v.Version)
	if s.works() && !t.worked {
		t.lacks(v.Step, "the work of the step did not pass")
	}
	gates := slices.Concat(s.Needs, slices.Concat(s.Gates...))
	for _, name := range gates {
		since := uint64(0)
		if set.Gates[name].Room != 0 {
			since = t.entered
		}
		if !t.proved(set, name, since) {
			t.lacks(v.Step, "%s", t.unproved(set, name))
		}
	}
	if len(gates) != 0 {
		t.last = &passage{t.facts, v.Step, v.Version, gates}
	}
	if s.Queue == "" {
		return
	}
	switch {
	case t.landed == nil:
		t.lacks(v.Step, "no task of queue %s landed it", s.Queue)
	case t.landed.ID != t.revision.ID:
		t.lacks(v.Step, "%s", strayed(*t.landed))
	default:
		landed := *t.landed
		landed.Paths, landed.Files = t.revision.Paths, t.revision.Files
		t.ends(landed)
	}
	t.last = nil
}

func (t *Trail) taken(v Action, flow Workflow) string {
	missing := strings.TrimSuffix(fmt.Sprintf("no route leads to %s for %s", v.To, v.By), " for ")
	for _, r := range flow.Routes {
		to := r.To
		if to == Prior {
			to = t.prior
		}
		by := v.Unstuck || len(r.By) == 0 || slices.Contains(r.By, v.Role) || slices.Contains(r.By, v.By)
		if to == "" || !by || !flow.covers(r, v.Step) {
			continue
		}
		at, since := t.facts, uint64(math.MaxUint64)
		if t.request != nil && t.request.to == r.To {
			at, since = t.request.facts, t.request.seq
		}
		if !at.meets(r.When) || !t.goesOn(v, to) {
			continue
		}
		lacking := slices.DeleteFunc(slices.Concat(r.Gates...), func(name string) bool { return t.proved(t.set(v.Version), name, since) })
		if len(lacking) == 0 {
			return ""
		}
		missing = fmt.Sprintf("the route to %s has no pass of gate %s", v.To, strings.Join(lacking, ", "))
	}
	return missing
}

func (t *Trail) proved(set *Set, name string, since uint64) bool {
	g := set.Gates[name]
	if !t.meets(g.When) {
		return true
	}
	parts, passed := max(1, len(g.Agents)), 0
	for part := range parts {
		p, ok := t.proofs[key(name, part)]
		if ok && p.verdict == Passed && p.seq > since && (g.Person == "" || p.named) &&
			reflect.DeepEqual(t.set(p.version).Gates[name], g) && g.holds(p.revision, t.revision) {
			passed++
		}
	}
	switch g.Combine {
	case "any":
		return passed >= 1
	case "majority":
		return passed > parts/2
	}
	return passed == parts
}

func (t *Trail) unproved(set *Set, name string) string {
	of := ""
	if person := set.Gates[name].Person; person != "" {
		of = " by " + person
	}
	return fmt.Sprintf("gate %s has no pass%s for revision %.12s", name, of, t.revision.ID)
}

func (g Gate) holds(judged, now Revision) bool {
	if g.CarryPaths {
		return g.alike(judged, now)
	}
	return judged.ID == now.ID || g.Carry && judged.Change != "" && judged.Change == now.Change
}

func strayed(landed Revision) string {
	return fmt.Sprintf("revision %.12s landed, and it is not the one that passed", landed.ID)
}

func (t *Trail) ends(landed Revision) {
	p := t.last
	if p == nil {
		return
	}
	if slices.ContainsFunc(p.gates, func(name string) bool {
		g := t.set(p.version).Gates[name]
		return p.meets(g.When) && !g.holds(p.revision, landed)
	}) {
		t.lacks(p.step, "%s", strayed(landed))
	}
}

func (t *Trail) carries(e ledger.Event) error {
	switch e.Operation {
	case OpCreated:
		return with(e, func(v Created) {
			for _, c := range v.Carries {
				if c.Item == t.id {
					t.task, t.carried = e.Subject, c.Revision
				}
			}
		})
	case OpFinished:
		return with(e, func(v Result) {
			if t.task == e.Subject && slices.ContainsFunc(v.Back, func(b Back) bool { return b.Item == t.id }) {
				t.task = ""
			}
			if slices.ContainsFunc(v.Along, func(a Along) bool { return a.Item == t.id && a.Refused == "" }) {
				t.task, t.carried = e.Subject, t.revision
			}
		})
	case OpMoved:
		return with(e, func(v Action) {
			end := t.set(v.Onto).Workflows[v.Workflow].Steps[v.To]
			if t.task != e.Subject || !end.End {
				return
			}
			if t.task = ""; end.Carried == "pass" {
				landed := t.carried
				t.landed = &landed
			}
		})
	}
	return nil
}
