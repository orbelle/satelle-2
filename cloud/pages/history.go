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
	flat "github.com/orbelle/satelle/v2/internal/whole"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	perEvent = 144
	perItem  = 16 << 10
)

var errNoHistory = cloud.Refuse(http.StatusServiceUnavailable, "The history of this item cannot be read now. Ask again in a moment.")

type noted struct {
	sequence uint64
	at       time.Time
}

type reads struct {
	ctx    context.Context
	source Source
	held   map[uint64]ledger.Event
	err    error
}

type facts struct {
	acts      map[uint64]string
	workers   map[string]string
	askers    map[uint64]string
	released  map[uint64]bool
	questions map[uint64]*exchange
	moving    map[string][]uint64
	judging   map[string][]judging
	judged    map[uint64]uint64
	classes   map[station]uint64
	starts    map[string]*start
}

type exchange struct{ asked, at, moves uint64 }

type judging struct {
	id          uint64
	gate        string
	part, visit int
}

type station struct{ item, step string }

type start struct {
	verdicts map[string]map[int]bool
	left     []departure
}

type departure struct {
	version, to string
	passed, all bool
}

func newFacts() facts {
	return facts{map[uint64]string{}, map[string]string{}, map[uint64]string{}, map[uint64]bool{}, map[uint64]*exchange{}, map[string][]uint64{},
		map[string][]judging{}, map[uint64]uint64{}, map[station]uint64{}, map[string]*start{}}
}

func (k *kept) begin(ctx context.Context, source Source) (end func()) {
	k.mu.Lock()
	k.reader = &reads{ctx: ctx, source: source, held: map[uint64]ledger.Event{}}
	return func() {
		k.reader = nil
		k.mu.Unlock()
	}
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
	log := k.log[id]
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
	for _, s := range k.log[id] {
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
	id := it.ID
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
			f.workers[id] = s.where()
		}
		if s.Kind == engine.KindPerson {
			f.judging[id] = append(f.judging[id], judging{e.Sequence, s.Gate, s.Part, s.Visit})
		}
	case engine.OpFinished:
		f.judging[id] = slices.DeleteFunc(f.judging[id], func(q judging) bool {
			same := q.gate == s.Gate && q.part == s.Part && q.visit == s.Visit
			if same {
				f.judged[q.id] = e.Sequence
			}
			return same
		})
		if s.Gate == "" && (s.Verdict == string(engine.Passed) || s.Verdict == string(engine.Failed)) {
			f.classes[station{id, e.Station}] = e.Sequence
		}
	}
	if e.Operation == engine.OpMoved {
		delete(f.moving, id)
	}
	if e.Operation == engine.OpDeclined || e.Operation == engine.OpReworded && s.Withdrawn {
		for _, of := range f.moving[id] {
			if q := f.questions[of]; q.at == q.moves {
				q.at = 0
			}
		}
		delete(f.moving, id)
	}
	if moved := e.Operation == engine.OpMoved; s.Answered != nil && (moved || e.Operation == engine.OpRequested) {
		q := f.question(s.Answered.ID)
		*q = exchange{asked: e.Sequence, at: e.Sequence}
		if !moved {
			q.moves = e.Sequence
			f.moving[id] = append(f.moving[id], s.Answered.ID)
		}
	}
	if worker, worked := f.workers[id]; worked && asksAt(it, e.Sequence) && engine.EndsWork(e) {
		f.askers[e.Sequence] = worker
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
		delete(k.facts.starts, it.ID)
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
	at := k.facts.starts[it.ID]
	if at == nil {
		at = &start{verdicts: map[string]map[int]bool{}}
		k.facts.starts[it.ID] = at
	}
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
	flow, at := set.Workflows[it.Workflow], k.facts.starts[it.ID]
	begins := flow.Steps[flow.Start]
	return at != nil && slices.ContainsFunc(at.left, func(left departure) bool {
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
	if aStory(it) {
		if k.trail[it.ID] == nil {
			k.trail[it.ID] = engine.NewTrail(it.ID)
		}
		k.trail[it.ID].Follow(k.applied, e, named)
	}
	for _, c := range it.Carries {
		if !slices.Contains(k.carried[it.ID], c.Item) {
			k.carried[it.ID] = append(k.carried[it.ID], c.Item)
		}
	}
	for _, id := range k.carried[it.ID] {
		if trail := k.trail[id]; trail != nil {
			trail.Follow(k.applied, e, false)
		}
	}
}

func (k *kept) replied(about string, action uint64) (r engine.Replied, at uint64) {
	q := k.facts.questions[action]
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

func (k *kept) weighs(grow func(int64)) {
	for id := range k.touched {
		k.pace.rest()
		size := int64(perItem)
		if data, err := flat.Write(*k.state.Items[id]); err == nil {
			size += int64(len(data)) * 3 / 2
		}
		k.weight += size - k.weights[id]
		k.weights[id] = size
	}
	clear(k.touched)
	grow(k.weight)
}
