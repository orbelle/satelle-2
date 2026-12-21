package factory

import (
	"encoding/json"
	"slices"
	"sort"
	"sync"
	"time"
)

// The history-derived sets of a head (Pinned, the last traceable candidate
// of each member that ActiveSet keeps, the waiting deferrals) are kept
// incrementally by a LedgerView: its historyScan consumes only the events a
// new head appended, and each head's summary is derived from the scan and
// the head's items, never from a loop over the whole event history. The
// summary is kept with the head's State (headHistory) and computed once, on
// first use. A State whose events no longer match the head it was installed
// at (a transaction recording on a copy) falls back to the whole scans.

// historyScan is the running fold of a chain's events that the
// history-derived sets need. It is owned by one LedgerView and advanced
// under its mutex, in chain order.
type historyScan struct {
	mu   sync.Mutex
	fold *historyFold
}

// historyFold is the fold itself, advanced one event at a time.
type historyFold struct {
	n    int
	last string

	anchor   uint64
	selected map[string]uint64
	latest   map[string]uint64
	spans    map[string]*scanSpan
	// timed are escapes and cooling unavailabilities pinned while their
	// until is after the head's time, ordered by until.
	timed []timedPin
	// orphans are the events, other than observations, deferrals, anchors
	// and escapes, whose subject was no item when scanned, by subject, and
	// orphanSeqs the same sequences in chain order. An orphan subject that
	// later names an item leaves both (items are never removed).
	orphans    map[string][]uint64
	orphanSeqs []uint64
	deferrals  map[string]*deferral
	deferOrder []*deferral
	// landings is each member's last traceable candidate (a train landed
	// with a revision, or accepted as untraceable); pendingLandings are
	// such events whose subject was no item when scanned.
	landings        map[string]landing
	pendingLandings []landing

	scanned uint64 // events consumed, for tests
}

type scanSpan struct {
	seqs       []uint64
	hostScoped bool
	settled    uint64
}

type timedPin struct {
	until time.Time
	seq   uint64
}

type landing struct {
	seq uint64
	id  string
}

// headHistory is one head's history-derived sets, computed once from the
// view's scan.
type headHistory struct {
	n    int
	last string
	scan *historyScan

	once sync.Once
	sum  *historySummary
}

type historySummary struct {
	pinned    []uint64
	traceable map[string]string
	waiting   []deferral
}

func newHistoryScan() *historyScan { return &historyScan{fold: newHistoryFold()} }

func newHistoryFold() *historyFold {
	return &historyFold{selected: map[string]uint64{}, latest: map[string]uint64{}, spans: map[string]*scanSpan{},
		orphans: map[string][]uint64{}, deferrals: map[string]*deferral{}, landings: map[string]landing{}}
}

// historyOf attaches the head's history to s, a State a view installs.
func (sc *historyScan) historyOf(s *State) *headHistory {
	h := &headHistory{n: len(s.Events), scan: sc}
	if h.n > 0 {
		h.last = s.Events[h.n-1].Hash
	}
	return h
}

// historySummary is s's history-derived sets, or nil when s carries none
// that still matches its events.
func (s *State) historySummary() *historySummary {
	h := s.history
	if h == nil || s.reduced != nil || len(s.Events) != h.n || h.n > 0 && s.Events[h.n-1].Hash != h.last {
		return nil
	}
	h.once.Do(func() { h.sum = h.scan.summaryAt(s) })
	return h.sum
}

// summaryAt advances the scan to s's head and summarises it. A head behind
// the scan (an older State asked for late) is summarised from a scan of its
// own; a chain the scan does not prefix restarts the scan.
func (sc *historyScan) summaryAt(s *State) *historySummary {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	use := sc.fold
	switch {
	case use.n > len(s.Events):
		use = newHistoryFold()
	case use.n > 0 && s.Events[use.n-1].Hash != use.last:
		sc.fold = newHistoryFold()
		use = sc.fold
	}
	use.advance(s)
	return use.summary(s)
}

func (sc *historyFold) advance(s *State) {
	for _, e := range s.Events[sc.n:] {
		sc.add(s, e)
	}
	sc.scanned += uint64(len(s.Events) - sc.n)
	sc.n = len(s.Events)
	if sc.n > 0 {
		sc.last = s.Events[sc.n-1].Hash
	}
}

// add folds one event as Pinned, lastTraceableCandidates and
// waitingDeferrals read it.
func (sc *historyFold) add(s *State, e Event) {
	switch e.Operation {
	case OpObserveAnchor:
		sc.anchor = e.Sequence
		return
	case OpEscape:
		var x Escape
		if json.Unmarshal([]byte(e.Evidence), &x) == nil {
			if until, err := time.Parse(time.RFC3339, x.Until); err == nil {
				sc.addTimed(until, e.Sequence)
			}
		}
		return
	case OpBreakGlassOpen, OpBreakGlassClose:
		if until, ok := breakGlassUntil(e); ok {
			sc.addTimed(until, e.Sequence)
		}
		return
	case OpSelected:
		var ev struct{ Chosen string }
		if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Chosen != "" {
			sc.selected[ev.Chosen] = e.Sequence
		}
	case OpRecovered:
		var r Recovered
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && sc.spans[r.Agent] != nil {
			sp := sc.spans[r.Agent]
			sp.seqs = append(sp.seqs, e.Sequence)
			if !sp.hostScoped || r.Host == "" {
				sp.settled = e.Sequence
			}
		}
	case OpTrainStep:
		sc.addLanding(s, e)
	case OpFlowDeferred:
		sc.addDeferral(e)
	}
	if u, ok := UnavailableOf(e); ok && Cools(u.Cause) {
		sc.latest[u.Agent] = e.Sequence
		if until, err := time.Parse(time.RFC3339, u.Until); err == nil {
			sc.addTimed(until, e.Sequence)
		}
		sp := sc.spans[u.Agent]
		if sp == nil {
			sp = &scanSpan{}
			sc.spans[u.Agent] = sp
		} else if sp.settled != 0 {
			*sp = scanSpan{seqs: []uint64{sp.settled}}
		}
		sp.seqs = append(sp.seqs, e.Sequence)
		sp.hostScoped = sp.hostScoped || u.Scope == ScopeHost
	}
	if s.Items[e.Subject] == nil && !observationOp(e.Operation) && e.Operation != OpFlowDeferred {
		sc.orphans[e.Subject] = append(sc.orphans[e.Subject], e.Sequence)
		sc.orphanSeqs = append(sc.orphanSeqs, e.Sequence)
	}
}

func (sc *historyFold) addTimed(until time.Time, seq uint64) {
	i := sort.Search(len(sc.timed), func(i int) bool { return sc.timed[i].until.After(until) })
	sc.timed = slices.Insert(sc.timed, i, timedPin{until: until, seq: seq})
}

func (sc *historyFold) addLanding(s *State, e Event) {
	var step struct {
		Step, Revision string
		Accepted       bool
	}
	if json.Unmarshal([]byte(e.Evidence), &step) != nil {
		return
	}
	if !(step.Step == StepLanded && step.Revision != "" || step.Step == StepUntraceable && step.Accepted) {
		return
	}
	it := s.Items[e.Subject]
	if it == nil {
		sc.pendingLandings = append(sc.pendingLandings, landing{seq: e.Sequence, id: e.Subject})
		return
	}
	if it.Member != "" {
		sc.landings[it.Member] = landing{seq: e.Sequence, id: it.ID}
	}
}

func (sc *historyFold) addDeferral(e Event) {
	var ev struct {
		Source, SHA256, Title string
	}
	if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
		return
	}
	key := ev.Source
	if key == "" || key == "-" {
		key = "sha256:" + ev.SHA256
	}
	if x, ok := sc.deferrals[key]; ok {
		x.d.SHA256, x.d.Title = ev.SHA256, ev.Title
		x.d.Times++
		x.seqs = append(x.seqs, e.Sequence)
		return
	}
	x := &deferral{d: DeferredStory{Source: ev.Source, SHA256: ev.SHA256, Title: ev.Title, At: e.At, Actor: e.Actor, Times: 1},
		seq: e.Sequence, seqs: []uint64{e.Sequence}}
	sc.deferrals[key] = x
	sc.deferOrder = append(sc.deferOrder, x)
}

// summary derives the head's sets from the scan and s's items. Its cost is
// that of the sets it returns and of the subjects and agents the history
// names, not of the history's length.
func (sc *historyFold) summary(s *State) *historySummary {
	// Orphan subjects that now name items are no longer pinned, and never
	// will be again.
	var adopted map[uint64]bool
	for subject, seqs := range sc.orphans {
		if s.Items[subject] == nil {
			continue
		}
		if adopted == nil {
			adopted = map[uint64]bool{}
		}
		for _, seq := range seqs {
			adopted[seq] = true
		}
		delete(sc.orphans, subject)
	}
	if adopted != nil {
		sc.orphanSeqs = slices.DeleteFunc(sc.orphanSeqs, func(seq uint64) bool { return adopted[seq] })
	}
	if len(sc.pendingLandings) > 0 {
		sc.pendingLandings = slices.DeleteFunc(sc.pendingLandings, func(l landing) bool {
			it := s.Items[l.id]
			if it == nil {
				return false
			}
			if was, ok := sc.landings[it.Member]; it.Member != "" && (!ok || was.seq < l.seq) {
				sc.landings[it.Member] = landing{seq: l.seq, id: it.ID}
			}
			return true
		})
	}

	var at time.Time
	if n := len(s.Events); n > 0 {
		at, _ = time.Parse(time.RFC3339Nano, s.Events[n-1].At)
	}
	var waiting []deferral
	if len(sc.deferOrder) > 0 {
		byKey := make(map[string]*deferral, len(sc.deferOrder))
		for _, x := range sc.deferOrder {
			c := *x
			c.seqs = slices.Clone(x.seqs)
			key := c.d.Source
			if key == "" || key == "-" {
				key = "sha256:" + c.d.SHA256
			}
			byKey[key] = &c
		}
		waiting = waitingOf(s, byKey)
	}

	var dynamic []uint64
	if sc.anchor != 0 {
		dynamic = append(dynamic, sc.anchor)
	}
	for _, seq := range sc.selected {
		dynamic = append(dynamic, seq)
	}
	for _, seq := range sc.latest {
		dynamic = append(dynamic, seq)
	}
	for _, sp := range sc.spans {
		dynamic = append(dynamic, sp.seqs...)
	}
	for i := sort.Search(len(sc.timed), func(i int) bool { return sc.timed[i].until.After(at) }); i < len(sc.timed); i++ {
		dynamic = append(dynamic, sc.timed[i].seq)
	}
	for _, x := range waiting {
		dynamic = append(dynamic, x.seqs...)
	}
	slices.Sort(dynamic)
	pinned := make([]uint64, 0, len(sc.orphanSeqs)+len(dynamic))
	a, b := sc.orphanSeqs, dynamic
	for len(a) > 0 || len(b) > 0 {
		var next uint64
		switch {
		case len(b) == 0 || len(a) > 0 && a[0] <= b[0]:
			next, a = a[0], a[1:]
		default:
			next, b = b[0], b[1:]
		}
		if n := len(pinned); n == 0 || pinned[n-1] != next {
			pinned = append(pinned, next)
		}
	}

	traceable := make(map[string]string, len(sc.landings))
	for member, l := range sc.landings {
		traceable[member] = l.id
	}
	return &historySummary{pinned: pinned, traceable: traceable, waiting: waiting}
}
