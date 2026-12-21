package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const OpTrainCleaned = "train.cleaned"

type IndexRow struct {
	Sequence  uint64
	Hash      string
	Operation string
	Item      string
	Actor     string
	At        string
}

type History interface {
	Head() (uint64, string)
	IndexAt(seq uint64) (IndexRow, bool)
	ItemEvents(id string) []Event
	ItemIndex(id string) []IndexRow
	IndexByOperation(ops ...string) []IndexRow
	PinnedEvents(ops ...string) []Event
	LatestAnchor() (Event, bool)
}

var _ History = (*State)(nil)

type reduction struct {
	index  []IndexRow
	bodies []Event
	pinned []uint64
}

func rowOf(e Event) IndexRow {
	return IndexRow{Sequence: e.Sequence, Hash: e.Hash, Operation: e.Operation, Item: e.Subject, Actor: e.Actor, At: e.At}
}

func (s *State) Reduced() bool { return s.reduced != nil }

func (s *State) index() []IndexRow {
	if s.reduced != nil {
		return s.reduced.index
	}
	out := make([]IndexRow, len(s.Events))
	for i, e := range s.Events {
		out[i] = rowOf(e)
	}
	return out
}

func (s *State) bodies() []Event {
	if s.reduced != nil {
		return s.reduced.bodies
	}
	return s.Events
}

func (s *State) Head() (uint64, string) {
	if s.reduced != nil {
		if n := len(s.reduced.index); n > 0 {
			last := s.reduced.index[n-1]
			return last.Sequence, last.Hash
		}
		return 0, ""
	}
	return ledger.Head(s.Events)
}

func (s *State) IndexAt(seq uint64) (IndexRow, bool) {
	if seq == 0 {
		return IndexRow{}, false
	}
	if s.reduced != nil {
		if seq > uint64(len(s.reduced.index)) || s.reduced.index[seq-1].Sequence != seq {
			return IndexRow{}, false
		}
		return s.reduced.index[seq-1], true
	}
	if seq > uint64(len(s.Events)) || s.Events[seq-1].Sequence != seq {
		return IndexRow{}, false
	}
	return rowOf(s.Events[seq-1]), true
}

func (s *State) ItemEvents(id string) []Event {
	if it := s.Items[id]; it != nil && it.Stubbed() {
		return nil
	}
	var out []Event
	for _, e := range s.bodies() {
		if e.Subject == id {
			out = append(out, e)
		}
	}
	return out
}

func (s *State) Superseding(id string) string {
	for _, e := range s.ItemEvents(id) {
		if e.Operation != "story.new" {
			continue
		}
		var raised struct {
			Superseding string `json:"superseding"`
		}
		if json.Unmarshal([]byte(e.Evidence), &raised) != nil {
			return ""
		}
		return raised.Superseding
	}
	return ""
}

func (s *State) SupersededBy(id string) string {
	for _, e := range s.ItemEvents(id) {
		if e.Operation != OpStoryCancel {
			continue
		}
		var cancelled struct {
			SupersededBy string `json:"superseded_by"`
		}
		if json.Unmarshal([]byte(e.Evidence), &cancelled) == nil && cancelled.SupersededBy != "" {
			return cancelled.SupersededBy
		}
	}
	return ""
}

func (s *State) ItemIndex(id string) []IndexRow {
	var out []IndexRow
	if s.reduced != nil {
		for _, r := range s.reduced.index {
			if r.Item == id {
				out = append(out, r)
			}
		}
		return out
	}
	for _, e := range s.Events {
		if e.Subject == id {
			out = append(out, rowOf(e))
		}
	}
	return out
}

func (s *State) IndexSince(after uint64) []IndexRow {
	if s.reduced != nil {
		idx := s.reduced.index
		return idx[sort.Search(len(idx), func(i int) bool { return idx[i].Sequence > after }):]
	}
	if after >= uint64(len(s.Events)) {
		return nil
	}
	out := make([]IndexRow, 0, uint64(len(s.Events))-after)
	for _, e := range s.Events[after:] {
		out = append(out, rowOf(e))
	}
	return out
}

func (s *State) IndexByOperation(ops ...string) []IndexRow {
	var out []IndexRow
	if s.reduced != nil {
		for _, r := range s.reduced.index {
			if slices.Contains(ops, r.Operation) {
				out = append(out, r)
			}
		}
		return out
	}
	for _, e := range s.Events {
		if slices.Contains(ops, e.Operation) {
			out = append(out, rowOf(e))
		}
	}
	return out
}

func (s *State) PinnedEvents(ops ...string) []Event {
	var out []Event
	if s.reduced == nil {
		for _, e := range s.Events {
			if len(ops) == 0 || slices.Contains(ops, e.Operation) {
				out = append(out, e)
			}
		}
		return out
	}
	bodies := s.reduced.bodies
	for _, seq := range s.reduced.pinned {
		i, ok := slices.BinarySearchFunc(bodies, seq, func(e Event, n uint64) int { return cmp.Compare(e.Sequence, n) })
		if ok && (len(ops) == 0 || slices.Contains(ops, bodies[i].Operation)) {
			out = append(out, bodies[i])
		}
	}
	return out
}

func (s *State) LatestAnchor() (Event, bool) {
	pinned := s.PinnedEvents(OpObserveAnchor)
	if len(pinned) == 0 {
		return Event{}, false
	}
	return pinned[len(pinned)-1], true
}

func observationOp(op string) bool {
	switch op {
	case OpSessionSeen, OpWouldRefuse, OpHookGap, OpHookRun, OpTripwire, OpRefused:
		return true
	}
	return false
}

// Pinned is the sequences of the events a reduced state keeps beside its
// active items' events. A State a LedgerView installed derives it from the
// view's incremental scan; any other is scanned whole.
func Pinned(s *State) []uint64 {
	if sum := s.historySummary(); sum != nil {
		return slices.Clip(sum.pinned)
	}
	return pinnedScan(s)
}

func pinnedScan(s *State) []uint64 {
	var at time.Time
	if n := len(s.Events); n > 0 {
		at, _ = time.Parse(time.RFC3339Nano, s.Events[n-1].At)
	}
	pin := map[uint64]bool{}
	var anchor uint64
	selected := map[string]uint64{}
	latest := map[string]uint64{}
	type span struct {
		seqs       []uint64
		hostScoped bool
		settled    uint64
	}
	spans := map[string]*span{}
	for _, e := range s.Events {
		switch e.Operation {
		case OpObserveAnchor:
			anchor = e.Sequence
			continue
		case OpEscape:
			if escapeOpen(e, at) {
				pin[e.Sequence] = true
			}
			continue
		case OpBreakGlassOpen, OpBreakGlassClose:
			if until, ok := breakGlassUntil(e); ok && until.After(at) {
				pin[e.Sequence] = true
			}
			continue
		case OpSelected:
			var ev struct{ Chosen string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Chosen != "" {
				selected[ev.Chosen] = e.Sequence
			}
		case OpRecovered:
			var r Recovered
			if json.Unmarshal([]byte(e.Evidence), &r) == nil && spans[r.Agent] != nil {
				sp := spans[r.Agent]
				sp.seqs = append(sp.seqs, e.Sequence)
				if !sp.hostScoped || r.Host == "" {
					sp.settled = e.Sequence
				}
			}
		}
		if u, ok := UnavailableOf(e); ok && Cools(u.Cause) {
			latest[u.Agent] = e.Sequence
			if until, err := time.Parse(time.RFC3339, u.Until); err == nil && until.After(at) {
				pin[e.Sequence] = true
			}
			sp := spans[u.Agent]
			if sp == nil {
				sp = &span{}
				spans[u.Agent] = sp
			} else if sp.settled != 0 {
				*sp = span{seqs: []uint64{sp.settled}}
			}
			sp.seqs = append(sp.seqs, e.Sequence)
			sp.hostScoped = sp.hostScoped || u.Scope == ScopeHost
		}
		if s.Items[e.Subject] == nil && !observationOp(e.Operation) && e.Operation != OpFlowDeferred {
			pin[e.Sequence] = true
		}
	}
	for _, x := range s.waitingDeferrals(s.Events) {
		for _, seq := range x.seqs {
			pin[seq] = true
		}
	}
	if anchor != 0 {
		pin[anchor] = true
	}
	for _, seq := range selected {
		pin[seq] = true
	}
	for _, seq := range latest {
		pin[seq] = true
	}
	for _, sp := range spans {
		for _, seq := range sp.seqs {
			pin[seq] = true
		}
	}
	out := make([]uint64, 0, len(pin))
	for seq := range pin {
		out = append(out, seq)
	}
	slices.Sort(out)
	return out
}

func escapeOpen(e Event, at time.Time) bool {
	var x Escape
	if json.Unmarshal([]byte(e.Evidence), &x) != nil {
		return false
	}
	until, err := time.Parse(time.RFC3339, x.Until)
	return err == nil && until.After(at)
}

func ActiveSet(s *State) map[string]bool {
	set := map[string]bool{}
	for id, it := range s.Items {
		if !it.Done && !it.Cancelled || it.Train != nil && it.Train.Landed != "" && !it.Train.Cleaned {
			set[id] = true
		}
	}
	for _, id := range lastTraceableCandidates(s) {
		set[id] = true
	}
	name := func(id string) {
		if s.Items[id] != nil {
			set[id] = true
		}
	}
	for _, id := range slices.Sorted(func(yield func(string) bool) {
		for id := range set {
			if !yield(id) {
				return
			}
		}
	}) {
		it := s.Items[id]
		if it.Train != nil {
			for _, story := range it.Train.Stories {
				name(story)
			}
			for story := range it.Train.Revisions {
				name(story)
			}
		}
		if it.Andon != nil {
			name(it.Andon.Item)
		}
	}
	for _, c := range s.Candidates {
		for _, id := range c.Items {
			name(id)
		}
	}
	for _, g := range s.Goals {
		for _, id := range g.Items {
			name(id)
		}
		for id := range g.Coverage {
			name(id)
		}
	}
	for _, r := range s.Requests {
		name(r.Subject)
	}
	return set
}

func lastTraceableCandidates(s *State) map[string]string {
	if sum := s.historySummary(); sum != nil {
		return sum.traceable
	}
	return traceableScan(s)
}

func traceableScan(s *State) map[string]string {
	out := map[string]string{}
	for _, e := range s.Events {
		if e.Operation != OpTrainStep {
			continue
		}
		var step struct {
			Step, Revision string
			Accepted       bool
		}
		if json.Unmarshal([]byte(e.Evidence), &step) != nil {
			continue
		}
		if !(step.Step == StepLanded && step.Revision != "" || step.Step == StepUntraceable && step.Accepted) {
			continue
		}
		if it := s.Items[e.Subject]; it != nil && it.Member != "" {
			out[it.Member] = it.ID
		}
	}
	return out
}

func (it *Item) Stubbed() bool { return it.stub != nil }

func (it *Item) Stub() Stub {
	if it.stub != nil {
		return *it.stub
	}
	return StubOf(it)
}

func stubItem(st Stub, digest string) *Item {
	return &Item{ID: st.ID, Kind: st.Kind, Station: st.Station, Fields: map[string]string{"title": st.Title},
		Done: st.Finished == "done", Cancelled: st.Finished == "cancelled", stub: &st, digest: digest}
}

func (it *Item) HeldDigest() string {
	if it.stub != nil {
		return it.digest
	}
	return ItemDigest(it)
}

func Reduce(s *State) *State {
	keep := ActiveSet(s)
	pinned := Pinned(s)
	header := *s
	header.Items = make(map[string]*Item, len(keep))
	var stubs []Stub
	for id, it := range s.Items {
		if keep[id] {
			header.Items[id] = it
		} else {
			stubs = append(stubs, StubOf(it))
		}
	}
	pin := make(map[uint64]bool, len(pinned))
	for _, seq := range pinned {
		pin[seq] = true
	}
	index := make([]IndexRow, 0, len(s.Events))
	var bodies []Event
	for _, e := range s.Events {
		index = append(index, rowOf(e))
		if keep[e.Subject] || pin[e.Sequence] {
			bodies = append(bodies, e)
		}
	}
	digests := make(map[string]string, len(stubs))
	for _, st := range stubs {
		digests[st.ID] = ItemDigest(s.Items[st.ID])
	}
	return held(&header, stubs, digests, index, bodies, pinned)
}

func Held(header *State, stubs []Stub, index []IndexRow, bodies []Event, pinned []uint64) *State {
	digests := make(map[string]string, len(stubs))
	for _, st := range stubs {
		digests[st.ID] = header.Manifest[st.ID].Item
	}
	return held(header, stubs, digests, index, bodies, pinned)
}

func held(header *State, stubs []Stub, digests map[string]string, index []IndexRow, bodies []Event, pinned []uint64) *State {
	r := *header
	r.Events, r.obs = nil, nil
	r.Items = make(map[string]*Item, len(header.Items)+len(stubs))
	for id, it := range header.Items {
		r.Items[id] = it
	}
	for _, st := range stubs {
		r.Items[st.ID] = stubItem(st, digests[st.ID])
	}
	r.reduced = &reduction{index: index, bodies: bodies, pinned: pinned}
	return &r
}

func (s *State) HeldEvents() []Event { return s.bodies() }

func (s *State) PinnedSequences() []uint64 {
	if s.reduced != nil {
		return s.reduced.pinned
	}
	return Pinned(s)
}

func (s *State) HeldItems() (items map[string]*Item, stubs []Stub) {
	items = make(map[string]*Item, len(s.Items))
	for id, it := range s.Items {
		if it.Stubbed() {
			stubs = append(stubs, it.Stub())
		} else {
			items[id] = it
		}
	}
	slices.SortFunc(stubs, func(a, b Stub) int { return cmp.Compare(a.ID, b.ID) })
	return items, stubs
}

func (f *Factory) TrainCleaned(actor, id string) error {
	err := f.update(func(s *State) error {
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Train == nil:
			return errors.New("no candidate " + id)
		case !it.Done || it.Train.Landed == "":
			return errors.New(id + " has not landed")
		case it.Train.Cleaned:
			return errUnchanged
		}
		it.Train.Cleaned = true
		s.record(actor, OpTrainCleaned, it.ID, it.Station, mustJSON(map[string]string{"landed": it.Train.Landed}))
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return err
}
