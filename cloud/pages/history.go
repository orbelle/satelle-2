package pages

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var errNoHistory = cloud.Refuse(http.StatusServiceUnavailable, "The history of this item cannot be read now. Ask again in a moment.")

type noted struct {
	sequence uint64
	at       time.Time
}

type reads struct {
	ctx    context.Context
	source interface {
		Picked(ctx context.Context, factory string, sequences []uint64) ([]ledger.Event, error)
	}
	held map[uint64]ledger.Event
	err  error
}

type facts struct {
	acts      map[uint64]string
	worker    string
	worked    bool
	askers    map[uint64]string
	released  map[uint64]bool
	questions map[uint64]*exchange
	moving    []uint64
	judging   []judging
	judged    map[uint64]uint64
	classes   map[string]uint64
	start     *start
}

type exchange struct{ asked, at, moves uint64 }

type judging struct {
	id          uint64
	gate        string
	part, visit int
}

type start struct {
	verdicts map[string]map[int]bool
	left     []departure
}

type departure struct {
	version, to string
	passed, all bool
}

func newFacts() facts {
	return facts{acts: map[uint64]string{}, askers: map[uint64]string{}, released: map[uint64]bool{}, questions: map[uint64]*exchange{}, judged: map[uint64]uint64{}, classes: map[string]uint64{}}
}

func (h *Pages) begin(ctx context.Context, f Factory) *kept {
	k := newKept(f.ID, f.Name)
	k.source, k.reader = h.source, &reads{ctx: ctx, source: h.source, held: map[uint64]ledger.Event{}}
	return k
}

func (k *kept) fetch(sequences []uint64) {
	r := k.reader
	ask := slices.DeleteFunc(slices.Clone(sequences), func(sequence uint64) bool {
		_, held := r.held[sequence]
		return held || sequence == 0
	})
	if len(ask) == 0 || r.err != nil {
		return
	}
	slices.Sort(ask)
	events, err := r.source.Picked(r.ctx, k.id, slices.Compact(ask))
	if err != nil {
		r.err = errNoHistory
		return
	}
	for _, e := range events {
		r.held[e.Sequence] = e
	}
}

func (k *kept) spot(id string, sequence uint64) (noted, bool) {
	if k.live != nil {
		e, there := k.hasSaid(sequence)
		return noted{e.Sequence, moment(e)}, there
	}
	log := k.side(id).log
	i, found := slices.BinarySearchFunc(log, sequence, func(s noted, at uint64) int { return cmp.Compare(s.sequence, at) })
	if !found {
		return noted{}, false
	}
	return log[i], true
}

func (k *kept) events(id string, sequences ...uint64) (found []ledger.Event) {
	mine := slices.DeleteFunc(slices.Clone(sequences), func(sequence uint64) bool { _, in := k.spot(id, sequence); return !in })
	k.fetch(mine)
	for _, sequence := range mine {
		if e, held := k.reader.held[sequence]; held {
			found = append(found, e)
		}
	}
	return found
}

func (k *kept) event(id string, sequence uint64) (e ledger.Event) {
	if found := k.events(id, sequence); len(found) != 0 {
		e = found[0]
	}
	return e
}

func (k *kept) each(id string, span ledger.Span, do func(ledger.Event) bool) error {
	var all []uint64
	for _, s := range k.side(id).log {
		if s.sequence >= span.From && s.sequence <= span.To {
			all = append(all, s.sequence)
		}
	}
	if span.Newest {
		slices.Reverse(all)
	}
	for some := range slices.Chunk(all, rows) {
		ask := slices.Sorted(slices.Values(some))
		events, err := k.reader.source.Picked(k.reader.ctx, k.id, ask)
		if err != nil {
			return errNoHistory
		}
		if span.Newest {
			slices.Reverse(events)
		}
		for _, e := range events {
			if !do(e) {
				return nil
			}
		}
	}
	return nil
}

func (f *facts) question(id uint64) *exchange {
	q := f.questions[id]
	if q == nil {
		q = &exchange{}
		f.questions[id] = q
	}
	return q
}

func (f *facts) follow(e ledger.Event, s said, it *engine.Item) {
	switch e.Operation {
	case engine.OpAsked:
		if s.Call != nil {
			f.question(e.Sequence).asked = e.Sequence
		}
	case engine.OpReplied:
		if q := f.question(s.ID); q.at == 0 {
			q.at = e.Sequence
		}
	case engine.OpTakenBack:
		if q := f.question(s.ID); q.at == s.Reply {
			q.at = 0
		}
	case engine.OpReleased:
		f.released[s.ID] = e.ActorKind == ledger.KindAgent
	case engine.OpStarted:
		if s.Gate == "" {
			f.worker, f.worked = s.where(), true
		}
		if s.Kind == engine.KindPerson {
			f.judging = append(f.judging, judging{e.Sequence, s.Gate, s.Part, s.Visit})
		}
	case engine.OpFinished:
		f.judging = slices.DeleteFunc(f.judging, func(q judging) bool {
			same := q.gate == s.Gate && q.part == s.Part && q.visit == s.Visit
			if same {
				f.judged[q.id] = e.Sequence
			}
			return same
		})
		if s.Gate == "" && (s.Verdict == string(engine.Passed) || s.Verdict == string(engine.Failed)) {
			f.classes[e.Station] = e.Sequence
		}
	}
	if e.Operation == engine.OpMoved {
		f.moving = nil
	}
	if e.Operation == engine.OpDeclined || e.Operation == engine.OpReworded && s.Withdrawn {
		for _, of := range f.moving {
			if q := f.questions[of]; q.at == q.moves {
				q.at = 0
			}
		}
		f.moving = nil
	}
	if moved := e.Operation == engine.OpMoved; s.Answered != nil && (moved || e.Operation == engine.OpRequested) {
		q := f.question(s.Answered.ID)
		*q = exchange{asked: e.Sequence, at: e.Sequence}
		if !moved {
			q.moves = e.Sequence
			f.moving = append(f.moving, s.Answered.ID)
		}
	}
	if f.worked && asksAt(it, e.Sequence) && engine.EndsWork(e) {
		f.askers[e.Sequence] = f.worker
	}
}

func asksAt(it *engine.Item, sequence uint64) bool {
	if it.Call != nil && it.Call.ID == sequence {
		return true
	}
	for _, open := range it.Open {
		if open.Call != nil && open.Call.ID == sequence {
			return true
		}
	}
	return false
}

func (k *kept) leaves(e ledger.Event, s said, it *engine.Item) {
	if it.IsTask() || s.Again {
		return
	}
	if it.Worded == e.Sequence {
		k.side(it.ID).facts.start = nil
		return
	}
	version, ok := it.Version, false
	switch e.Operation {
	case engine.OpFinished:
		ok = s.Verdict == string(engine.Passed) || s.Verdict == string(engine.Skipped)
	case engine.OpSkipped, engine.OpStood:
		ok = true
	case engine.OpMoved:
		version = s.Version
	default:
		return
	}
	set := k.applied.Sets[version]
	if set == nil || e.Station != set.Workflows[it.Workflow].Start {
		return
	}
	of := &k.side(it.ID).facts
	if of.start == nil {
		of.start = &start{verdicts: map[string]map[int]bool{}}
	}
	at := of.start
	if e.Operation != engine.OpMoved {
		if at.verdicts[s.Gate] == nil {
			at.verdicts[s.Gate] = map[int]bool{}
		}
		at.verdicts[s.Gate][s.Part] = ok
		return
	}
	left := departure{version, s.To, s.Cause == engine.CausePass, true}
	for _, gate := range slices.Concat(set.Workflows[it.Workflow].Steps[e.Station].Gates...) {
		verdicts := at.verdicts[gate]
		left.all = left.all && len(verdicts) != 0
		for _, passed := range verdicts {
			left.all = left.all && passed
		}
	}
	if !slices.Contains(at.left, left) {
		at.left = append(at.left, left)
	}
}

func (k *kept) passed(it *engine.Item, set *engine.Set) bool {
	flow, at := set.Workflows[it.Workflow], k.side(it.ID).facts.start
	begins := flow.Steps[flow.Start]
	return at != nil && slices.ContainsFunc(at.left, func(left departure) bool {
		k.fails(k.book.Needs(left.version))
		then := k.applied.Sets[left.version]
		if then.Workflows[it.Workflow].Start != flow.Start || !reflect.DeepEqual(then.Workflows[it.Workflow].Steps[flow.Start], begins) {
			return false
		}
		to := flow.Steps[left.to]
		let := begins.Pass == "" && !to.End && !to.Park && left.all
		return (left.passed || let) && !slices.ContainsFunc(slices.Concat(begins.Gates...), func(gate string) bool { return !reflect.DeepEqual(then.Gates[gate], set.Gates[gate]) })
	})
}

func (k *kept) trails(e ledger.Event, it *engine.Item, named bool) {
	s := k.side(it.ID)
	if aStory(it) {
		if s.trail == nil {
			s.trail = engine.NewTrail(it.ID)
		}
		k.goes(s.trail, e, named)
	}
	for _, c := range it.Carries {
		if !slices.Contains(s.carried, c.Item) {
			s.carried = append(s.carried, c.Item)
		}
	}
	k.items(s.carried...)
	for _, id := range s.carried {
		if k.state.Items[id] == nil {
			continue
		}
		if trail := k.side(id).trail; trail != nil {
			k.goes(trail, e, false)
		}
	}
}

func (k *kept) goes(trail *engine.Trail, e ledger.Event, named bool) {
	k.fails(k.book.Needs(trail.Versions()...))
	trail.Follow(k.applied, e, named)
}

func (k *kept) replied(about string, action uint64) (r engine.Replied, at uint64) {
	q := k.exchanged(about, action)
	if q == nil {
		return r, 0
	}
	k.events(about, q.asked, q.at)
	asked, answer := k.event(about, q.asked), k.event(about, q.at)
	if asked.Sequence != q.asked || answer.Sequence != q.at {
		return r, 0
	}
	var call engine.Call
	if said := answeredIn(asked); said != nil {
		call = said.Question
	} else {
		var result engine.Result
		if json.Unmarshal([]byte(asked.Evidence), &result) == nil && result.Call != nil {
			call = *result.Call
		}
	}
	if said := answeredIn(answer); said != nil {
		r = engine.Replied{ID: said.ID, Step: answer.Station, Answer: said.Answer, Note: said.Note, By: answer.Actor}
	} else if q.at != 0 {
		json.Unmarshal([]byte(answer.Evidence), &r)
		r.By = answer.Actor
	}
	r.Call = call
	return r, q.at
}
