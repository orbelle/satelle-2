package driver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

// TrainLedger is what the train needs of the ledger: the local
// factory on the hub host, or a joined replica whose every write is a hub
// command (so the hub's lock decides which machine holds a candidate).
type TrainLedger interface {
	Snapshot() (*factory.State, error)
	OpenTrain(actor, workflow, member string, sel factory.TrainStep) (*factory.Item, error)
	ClaimTrain(actor, id string) (*factory.Item, error)
	RecordTrain(actor, id string, epoch uint64, step factory.TrainStep) error
	Renew(actor, id string, epoch uint64) (*factory.Item, error)
	Release(actor, id string, epoch uint64) error
	PutBlob(data []byte) (string, error)
	// HoldOverdueUpgrade holds a candidate whose upgrade was not settled
	// within the infrastructure bound (factory.HoldOverdueUpgrade).
	HoldOverdueUpgrade(actor, id string) (bool, error)
	TrainCleaned(actor, id string) error
	RecordPullRequest(id string, pr factory.PullRequest) error
}

// Train drives trains (SPEC 14, appendix A.6): every workflow
// whose start station selects. It performs the stations no agent performs
// by their declared action:
//
//   - select gathers the items waiting at the declared station by the
//     declared rule (min, max, max_wait) and opens the member's candidate
//     under the hub's lock;
//   - merge merges each carried item's approved revision onto the
//     member's current main, oldest arrival first, in a candidate worktree,
//     and pushes the candidate branch; an item that conflicts is extracted;
//   - a station's check gates run on the candidate revision like any check
//     gate, with evidence bound to it and the merged revisions; isolate,
//     when they reject, finds the culprit by rebuilding without one item at
//     a time and extracts it, or holds the candidate when no single item is
//     to blame;
//   - land checks that the remote main is still the candidate's base, runs
//     the member's declared land command, verifies the remote main is the
//     candidate revision and records every item done with it; a landing
//     found on the remote unrecorded is recorded (repair), a moved main
//     rebuilds the candidate;
//   - run, at a post-land station after land, runs the member's declared
//     command in the member checkout with the land command's placeholders
//     and environment, stores its output as evidence and moves on when it
//     exits 0; a failure counts a round and holds past the station's rounds,
//     and never reverts the landing or the stories it finished.
//
// Each step is one ledger transaction under the candidate's lease, so a
// driver stopped at any point is resumed by whichever driver claims the
// candidate next.
type Train struct {
	Ledger  TrainLedger
	primary TrainLedger
	// Actor is the principal the train acts as: satelle on the hub host, a
	// joined machine's token principal (role driver) elsewhere.
	Actor string
	// Control is the control repository (policy at the applied revision).
	Control string
	// Remote is the members' Git remote (default origin).
	Remote string
	Log    io.Writer
	// Tick is how often a held candidate's lease is renewed (default a
	// third of the lease).
	Tick time.Duration
	// RetryWait spaces retries of a candidate that waited (default 1m).
	RetryWait time.Duration
	// Lease is how long a granted or renewed train lease lasts as this
	// driver counts it (default factory.LeaseSeconds), from the moment it
	// asked: the work stops at nine tenths of it unless a renewal extended
	// it, whatever the hub's clock says.
	Lease time.Duration
	// Now is the clock for max_wait (default time.Now).
	Now func() time.Time
	// Bin is the executable satelle serve runs from, and Running the digest
	// of the build it runs (Reloader.Running): a settle = "upgrade"
	// station's passing install command records Bin's digest as installed,
	// which settles at once when it equals Running and otherwise awaits
	// driver.upgraded for it (SPEC 22.1 decision 5).
	Bin     string
	Running func() string

	mu      sync.Mutex
	waited  map[string]time.Time
	cleaned map[string]bool
	next    time.Time
}

func (t *Train) logf(format string, a ...any) {
	if t.Log != nil {
		t.mu.Lock()
		fmt.Fprintf(t.Log, format+"\n", a...)
		t.mu.Unlock()
	}
}

func (t *Train) ledger() TrainLedger {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.primary != nil {
		return t.primary
	}
	return t.Ledger
}

func (t *Train) actAs(l TrainLedger) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.primary = l
}

func (t *Train) remote() string { return cmp.Or(t.Remote, DefaultRemote) }

const DefaultRemote = "origin"

func (t *Train) lease() time.Duration { return cmp.Or(t.Lease, factory.LeaseSeconds*time.Second) }

func (t *Train) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

func (t *Train) snapshot() (*factory.State, error) {
	return t.ledger().Snapshot()
}

func (t *Train) due(at time.Time) {
	t.mu.Lock()
	if t.next.IsZero() || at.Before(t.next) {
		t.next = at
	}
	t.mu.Unlock()
}

func (t *Train) Next() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.next
}

// Sweep opens the candidates whose selection is due and works every
// unfinished, unheld candidate whose lease is free or this train's, each
// as far as it can go now.
func (t *Train) Sweep(ctx context.Context) error {
	t.mu.Lock()
	t.next = time.Time{}
	t.mu.Unlock()
	s, err := t.snapshot()
	if err != nil || s.Policy == nil {
		return err
	}
	pol, err := policy.Load(t.Control, s.Policy.Revision)
	if err != nil {
		return fmt.Errorf("applied policy %s: %w", short(s.Policy.Revision), err)
	}
	for _, name := range slices.Sorted(maps.Keys(s.Policy.Workflows)) {
		flow := s.Policy.Workflows[name]
		if !factory.IsTrain(flow) || s.Pending != nil {
			continue
		}
		for _, member := range t.waitingMembers(s, flow) {
			if t.candidate(s, name, member) != nil {
				continue
			}
			stories, _ := t.pick(s, flow, flow.Start, member)
			if len(stories) == 0 {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err() // stopped: open no candidate
			}
			asked := time.Now()
			it, err := t.ledger().OpenTrain(t.Actor, name, member, factory.TrainStep{Step: factory.StepSelect, Stories: stories})
			switch {
			case errors.Is(err, factory.ErrTrainLocked) || err != nil && strings.Contains(err.Error(), factory.ErrTrainLocked.Error()):
				t.logf("train %s/%s: %v", name, member, err)
			case err != nil:
				t.logf("train %s/%s: open: %v", name, member, err)
			default:
				t.logf("%s: opened the %s train of %s with %s", it.ID, name, member, strings.Join(stories, ", "))
				t.work(ctx, pol, it.ID, it.Epoch, asked)
			}
		}
	}
	if s, err = t.snapshot(); err != nil {
		return err
	}
	for _, it := range trainItems(s) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if it.Done && it.Train != nil && it.Train.Landed != "" {
			t.cleanup(s, pol, it)
			continue
		}
		if it.Train != nil && it.Train.Upgrade != nil {
			t.overdue(it) // awaits its upgrade: never claimed, its install never rerun
			continue
		}
		if !trainActive(s, it) {
			continue
		}
		if l := it.Lease; l != nil && l.Until > t.now().UnixMilli() {
			t.due(time.UnixMilli(l.Until))
			continue // a live lease is its holder's, whoever asks (same actor name included)
		}
		t.mu.Lock()
		last := t.waited[it.ID]
		t.mu.Unlock()
		if retry := cmp.Or(t.RetryWait, time.Minute); !last.IsZero() && time.Since(last) < retry {
			t.due(last.Add(retry))
			continue
		}
		flow := s.Policy.Workflows[it.Workflow]
		if st := flow.Stations[it.Station]; st.Action == "select" {
			if stories, _ := t.pick(s, flow, it.Station, it.Member); len(stories) == 0 {
				continue // nothing due: no claim
			}
		}
		asked := time.Now()
		claimed, err := t.ledger().ClaimTrain(t.Actor, it.ID)
		if err != nil {
			t.logf("%s: claim: %v", it.ID, err)
			continue
		}
		t.work(ctx, pol, claimed.ID, claimed.Epoch, asked)
	}
	return nil
}

// trainItems lists the items on train workflows, by ID.
func trainItems(s *factory.State) []*factory.Item {
	var out []*factory.Item
	for _, it := range s.Items {
		if flow, ok := s.Policy.Workflows[it.Workflow]; ok && factory.IsTrain(flow) {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b *factory.Item) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func trainActive(s *factory.State, it *factory.Item) bool {
	if it.Station == "" || it.Done || it.Cancelled || it.Hold != nil || it.Train != nil && it.Train.Upgrade != nil {
		return false
	}
	flow := s.Policy.Workflows[it.Workflow]
	st := flow.Stations[it.Station]
	return factory.TrainStation(flow, st) && !st.Terminal
}

// candidate is the member's unfinished, unheld candidate on workflow.
func (t *Train) candidate(s *factory.State, workflow, member string) *factory.Item {
	for _, it := range trainItems(s) {
		if it.Workflow == workflow && it.Member == member && it.Station != "" && !it.Done && !it.Cancelled && it.Hold == nil {
			return it
		}
	}
	return nil
}

// waitingMembers are the members with an item at flow's select station
// (on the selected workflow, when the rule names one).
func (t *Train) waitingMembers(s *factory.State, flow kernel.Flow) []string {
	sel := factory.TrainSelection(flow)
	seen := map[string]bool{}
	for _, it := range s.Items {
		if factory.Selects(sel, it) && !it.Done && !it.Cancelled {
			seen[it.Member] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// pick applies the select rule at station at of flow for member: the
// eligible items oldest first; a fresh candidate needs min of them or the
// oldest to have waited max_wait, a replacement for a held candidate goes
// ahead with what there is. It says why when nothing is due.
func (t *Train) pick(s *factory.State, flow kernel.Flow, at, member string) ([]string, string) {
	sel := flow.Stations[at].Select
	carried := s.TrainCarrying()
	type waiting struct {
		id  string
		seq uint64
		at  time.Time
	}
	var ready []waiting
	for _, it := range s.Items {
		if !factory.Selects(sel, it) || it.Member != member ||
			it.Done || it.Cancelled || it.Hold != nil || it.Lease != nil || it.Git == nil || it.Git.Pushed == "" || carried[it.ID] != "" {
			continue
		}
		seq, when := s.Arrived(it.ID)
		ready = append(ready, waiting{it.ID, seq, when})
	}
	if len(ready) == 0 {
		return nil, "no item waits at " + sel.Station
	}
	slices.SortFunc(ready, func(a, b waiting) int {
		if a.seq != b.seq {
			return cmp.Compare(a.seq, b.seq)
		}
		return strings.Compare(a.id, b.id)
	})
	replacement := false
	for _, it := range s.Items {
		if it.Workflow == flow.Name && it.Member == member && it.Hold != nil && !it.Cancelled && !it.Done {
			replacement = true
		}
	}
	due := replacement || len(ready) >= max(sel.Min, 1)
	if !due && sel.MaxWait != "" {
		if d, err := time.ParseDuration(sel.MaxWait); err == nil && !ready[0].at.IsZero() {
			due = t.now().Sub(ready[0].at) >= d
			if !due {
				t.due(ready[0].at.Add(d))
			}
		}
	}
	if !due {
		return nil, fmt.Sprintf("%d of min %d waiting; the oldest since %s (max_wait %s)", len(ready), sel.Min, ready[0].at.UTC().Format(time.RFC3339), cmp.Or(sel.MaxWait, "none"))
	}
	if sel.Max > 0 && len(ready) > sel.Max {
		ready = ready[:sel.Max]
	}
	out := make([]string, len(ready))
	for i, w := range ready {
		out[i] = w.id
	}
	return out, ""
}

// trainLease is this driver's count of a train lease it holds: the
// work's context is cancelled once the lease lapses (nine tenths of Lease
// after the last grant or renewal was asked for) or is fenced, so nothing
// runs on a lease another machine may have claimed.
type trainLease struct {
	t      *Train
	id     string
	epoch  uint64
	lapse  *time.Timer
	cancel context.CancelFunc
	// landing is set once this epoch asks to record its landing or a
	// post-land run: either may finish the candidate, which ends its lease
	// at the hub (factory's trainStep), so a renewal after it finds none.
	landing atomic.Bool
	ended   atomic.Bool
	endOnce sync.Once
}

// endedByLand stops counting the lease and logs, once, that the land
// ended it: a release, not a loss.
func (l *trainLease) endedByLand() {
	l.endedBy("land")
}

func (l *trainLease) endedBy(what string) {
	l.endOnce.Do(func() {
		l.ended.Store(true)
		l.lapse.Stop()
		l.t.logf("%s: train lease epoch %d released after %s", l.id, l.epoch, what)
	})
}

func (l *trainLease) emptiedOut() bool {
	s, err := l.t.snapshot()
	return err == nil && emptiedEnded(s.Items[l.id], l.epoch)
}

func emptiedEnded(it *factory.Item, epoch uint64) bool {
	return it != nil && it.Cancelled && it.Train != nil && it.Train.Emptied != "" && it.Epoch == epoch && it.Lease == nil
}

// landedOut reports whether the lease was ended by this epoch's own
// landing: it asked to record the land (or a post-land run) and the
// ledger has the candidate done, landed, and holding no lease of epoch.
func (l *trainLease) landedOut() bool {
	if !l.landing.Load() {
		return false
	}
	s, err := l.t.snapshot()
	if err != nil {
		return false
	}
	return landEnded(s.Items[l.id], l.epoch)
}

// landEnded reports whether epoch's own land (or post-land run) ended the
// lease: it is a landed, done candidate still at epoch (no later epoch
// claimed it) and holding no lease, as factory's trainStep leaves it when
// the land finishes it. A candidate a later epoch claimed and finished was
// not ended by this epoch: its renewal failing is a loss, not a release.
func landEnded(it *factory.Item, epoch uint64) bool {
	return it != nil && it.Done && it.Train != nil && it.Train.Landed != "" &&
		it.Epoch == epoch && it.Lease == nil
}

func (l *trainLease) granted(asked time.Time) {
	l.lapse.Reset(time.Until(asked.Add(l.t.lease() * 9 / 10)))
}

// renew extends the lease at the hub and counts it from when it asked.
func (l *trainLease) renew() error {
	asked := time.Now()
	if _, err := l.t.ledger().Renew(l.t.Actor, l.id, l.epoch); err != nil {
		return err
	}
	l.granted(asked)
	return nil
}

// work takes the candidate as far as it goes now under the lease of
// epoch (granted as asked at asked), renewing it meanwhile and releasing
// it after. The work stops when the lease is fenced or lapses unrenewed.
func (t *Train) work(ctx context.Context, pol *policy.Policy, id string, epoch uint64, asked time.Time) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l := &trainLease{t: t, id: id, epoch: epoch, cancel: cancel}
	t.logf("%s: train lease epoch %d acquired", id, epoch)
	l.lapse = time.AfterFunc(time.Until(asked.Add(t.lease()*9/10)), func() {
		t.logf("%s: train lease epoch %d lapsed unrenewed; its work stops", id, epoch)
		cancel()
	})
	defer l.lapse.Stop()
	done := make(chan struct{})
	var wg sync.WaitGroup
	var stopOnce sync.Once
	// stopRenewing ends the renewals and waits for the renewer to return:
	// after it no renewal can run on a lease the work ended.
	stopRenewing := func() { stopOnce.Do(func() { close(done); wg.Wait() }) }
	wg.Add(1)
	go func() {
		defer wg.Done()
		tick := time.NewTicker(cmp.Or(t.Tick, t.lease()/3))
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if err := l.renew(); err != nil {
				if errors.Is(err, factory.ErrFenced) || strings.Contains(err.Error(), "lease") || strings.Contains(err.Error(), "role") {
					// The landing that finished the candidate ended the
					// lease; the work needs it no more (cleanup runs
					// without), so renewing stops and the work, once it
					// has logged the landing, logs the release.
					if l.landedOut() || l.emptiedOut() {
						l.lapse.Stop()
						return
					}
					t.logf("%s: train lease epoch %d lost: %v", id, epoch, err)
					cancel()
					return
				}
				t.logf("%s: renewal of train epoch %d: %v", id, epoch, err)
			}
		}
	}()
	defer func() {
		stopRenewing()
		if l.ended.Load() {
			return
		}
		if s, err := t.ledger().Snapshot(); err == nil {
			if it := s.Items[id]; it != nil && it.Lease != nil && it.Lease.Epoch == epoch && it.Lease.Owner == t.Actor {
				if err := t.ledger().Release(t.Actor, id, epoch); err == nil {
					t.logf("%s: train lease epoch %d released", id, epoch)
				} else {
					t.due(time.UnixMilli(it.Lease.Until))
				}
			} else if l.landing.Load() && landEnded(it, epoch) {
				l.endedByLand()
			} else if emptiedEnded(it, epoch) {
				l.endedBy("the candidate emptied")
			}
		}
	}()
	for range 64 {
		if ctx.Err() != nil {
			return
		}
		s, err := t.snapshot()
		if err != nil {
			t.logf("%s: %v", id, err)
			return
		}
		if s.Policy != nil && s.Policy.Revision != pol.Revision {
			// A policy applied while the candidate ran: its gates, commands
			// and members are read from the applied revision, never a stale one.
			p, err := policy.Load(t.Control, s.Policy.Revision)
			if err != nil {
				t.logf("%s: applied policy %s: %v", id, short(s.Policy.Revision), err)
				return
			}
			pol = p
		}
		it := s.Items[id]
		if it == nil || !trainActive(s, it) || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Owner != t.Actor {
			if it != nil && it.Done && it.Train != nil && it.Train.Landed != "" {
				// The landing ended the lease: stop renewing it before the
				// cleanup, so no renewal finds it gone and calls it lost.
				stopRenewing()
				if l.landing.Load() && landEnded(it, epoch) {
					l.endedByLand()
				}
				t.cleanup(s, pol, it)
			}
			if emptiedEnded(it, epoch) {
				stopRenewing()
				t.logf("%s: closed as emptied: %s", id, it.Train.Emptied)
				l.endedBy("the candidate emptied")
			}
			return
		}
		x := &step{t: t, ctx: ctx, s: s, pol: pol, it: it, epoch: epoch, lease: l}
		x.flow = s.Policy.Workflows[it.Workflow]
		x.st = x.flow.Stations[it.Station]
		moved, err := x.run()
		if err != nil {
			t.logf("%s: at %s: %v", id, it.Station, err)
			return
		}
		if !moved {
			return
		}
	}
}

// step is one station's work on one candidate as the ledger had it.
type step struct {
	t     *Train
	ctx   context.Context
	s     *factory.State
	pol   *policy.Policy
	it    *factory.Item
	flow  kernel.Flow
	st    kernel.Station
	epoch uint64
	lease *trainLease

	checkout, root, main string
}

func (x *step) record(st factory.TrainStep) error {
	err := x.commit(st)
	if err == nil {
		x.t.logf("%s", stepLine(x.it.ID, x.it.Station, st))
	}
	return err
}

// commit records st under the train lease, without logging it.
func (x *step) commit(st factory.TrainStep) error {
	if err := x.ctx.Err(); err != nil {
		return fmt.Errorf("the train lease of epoch %d ended; nothing is recorded under it: %w", x.epoch, err)
	}
	if x.lease != nil && (st.Step == factory.StepLanded || st.Step == factory.StepRan) {
		x.lease.landing.Store(true) // set before asking: a renewal may race the hub's answer
	}
	return x.t.ledger().RecordTrain(x.t.Actor, x.it.ID, x.epoch, st)
}

// unchangedWait reports whether the candidate still waits exactly as it did
// (before, with the same start): the last record added nothing.
func (x *step) unchangedWait(before *factory.CheckWait) bool {
	if before == nil {
		return false
	}
	s, err := x.t.ledger().Snapshot()
	if err != nil {
		return false
	}
	now := s.Items[x.it.ID]
	return now != nil && before.Unchanged(now.CheckWait)
}

// stepLine is the serve log line of a recorded train step: the step, the
// station and, when it has one, the story or revision and the cause. A
// tested step says its verdict in plain words: pass, reject with the
// failing enforced gates, or wait with the waiting gate and its cause.
func stepLine(id, station string, st factory.TrainStep) string {
	line := fmt.Sprintf("%s: %s at %s", id, st.Step, station)
	if subject := cmp.Or(st.Story, short(st.Revision)); subject != "" {
		line += " " + subject
	}
	if st.Step == factory.StepTested {
		line += ": " + testedVerdict(st.Results)
	}
	if st.Cause != "" {
		line += " (" + st.Cause + ")"
	}
	return line
}

// testedVerdict states a tested step's gate results in plain words, as
// factory's trainTested reads them: a wait names the waiting gate and its
// cause; an enforced rejection rejects with the failing gates; otherwise a
// gate that is not enforced holds the candidate (as gate-failed when it
// rejected, as not-enforced when it passed), since a candidate lands only
// on an enforced pass; only an enforced pass of every gate passes.
func testedVerdict(results []factory.CheckResult) string {
	var waits, rejects, refused, unenforced []string
	for _, r := range results {
		if r.Mode != kernel.Enforce {
			unenforced = append(unenforced, fmt.Sprintf("%s (%s)", r.Gate, cmp.Or(string(r.Mode), "no mode")))
		}
		switch r.Result {
		case "wait":
			waits = append(waits, fmt.Sprintf("gate %s: %s", r.Gate, cmp.Or(r.Cause, "no cause given")))
		case "reject":
			if r.Mode == kernel.Enforce {
				rejects = append(rejects, r.Gate)
			} else {
				refused = append(refused, r.Gate)
			}
		}
	}
	switch {
	case len(waits) > 0:
		return "wait (" + strings.Join(waits, "; ") + ")"
	case len(rejects) > 0:
		return "reject (failing gates: " + strings.Join(rejects, ", ") + ")"
	case len(refused) > 0:
		return "hold as gate-failed (failing gates not enforced: " + strings.Join(refused, ", ") + "; a failing candidate never lands)"
	case len(unenforced) > 0:
		return "hold as not-enforced (gates not enforced: " + strings.Join(unenforced, ", ") + "; a candidate lands only on an enforced pass)"
	case len(results) == 0:
		return "no gates"
	}
	return "pass"
}

// landOutcome is a land command's result in plain words, never Go's <nil>.
func landOutcome(err error) string {
	if err == nil {
		return "ok"
	}
	return "failed: " + err.Error()
}

// space spaces this candidate's next attempt by RetryWait.
func (x *step) space() {
	x.t.mu.Lock()
	if x.t.waited == nil {
		x.t.waited = map[string]time.Time{}
	}
	now := time.Now()
	x.t.waited[x.it.ID] = now
	x.t.mu.Unlock()
	x.t.due(now.Add(cmp.Or(x.t.RetryWait, time.Minute)))
}

// wait records a wait once per cause and spaces this candidate's retries.
func (x *step) wait(cause, why string) (bool, error) {
	x.space()
	x.t.logf("%s: waits at %s: %s: %s", x.it.ID, x.it.Station, cause, why)
	return false, x.record(factory.TrainStep{Step: factory.StepWait, Cause: cause, Why: why})
}

func (x *step) hold(cause, why string, evidence any) (bool, error) {
	blob := ""
	if evidence != nil {
		b, _ := json.Marshal(evidence)
		blob, _ = x.t.ledger().PutBlob(b)
	}
	return true, x.record(factory.TrainStep{Step: factory.StepHold, Cause: cause, Why: why, Evidence: blob})
}

func (x *step) run() (bool, error) {
	x.t.mu.Lock()
	delete(x.t.waited, x.it.ID)
	x.t.mu.Unlock()
	if w := x.it.CheckWait; w != nil && w.Gate == "andon" {
		x.t.logf("%s: waits at %s on request %s", x.it.ID, x.it.Station, w.Cause)
		return false, nil
	}
	if x.st.Action != "select" && x.st.Action != "" || len(x.st.Gates) > 0 {
		checkout, root, err := trainPlace(x.t.Control, x.it.Member)
		if err != nil {
			return x.wait("place", err.Error())
		}
		x.checkout, x.root = checkout, root
		x.main = cmp.Or(x.pol.Members[x.it.Member].Main, "main")
	}
	switch {
	case x.st.Action == "select":
		stories, why := x.t.pick(x.s, x.flow, x.it.Station, x.it.Member)
		if len(stories) == 0 {
			x.t.logf("%s: at %s: %s", x.it.ID, x.it.Station, why)
			return false, nil
		}
		return true, x.record(factory.TrainStep{Step: factory.StepSelect, Stories: stories})
	case x.st.Action == "run":
		return x.postLand()
	case x.it.Train != nil && x.it.Train.Failed != "" && x.it.Train.Failed == x.it.Train.Revision:
		return x.isolate()
	case x.st.Action == "merge":
		return x.merge()
	case x.st.Action == "land" && (len(x.st.Gates) == 0 || x.it.Train.PassedOn(x.it.Station, x.s.Policy.Revision)):
		return x.land()
	case len(x.st.Gates) > 0:
		return x.test()
	case x.st.Wait != "":
		return false, nil
	}
	return x.hold("not-built", fmt.Sprintf("station %s declares action %q, which the train does not perform (it performs %s)",
		x.it.Station, x.st.Action, strings.Join(factory.TrainActions, ", ")), nil)
}

// trainPlace is the member's checkout and worktree root on this host.
func trainPlace(control, member string) (string, string, error) {
	local, err := policy.LoadLocal(control)
	if err != nil {
		return "", "", err
	}
	m := local.Members[member]
	if m.Checkout == "" && member == "self" {
		m.Checkout = control
	}
	if m.Checkout == "" || m.Worktrees == "" {
		return "", "", fmt.Errorf("member %s has no checkout or worktree root on this host; run satelle member add %s --checkout PATH --worktrees PATH", member, member)
	}
	return m.Checkout, m.Worktrees, nil
}

// identity is the environment every driver commit is made under: the
// author and committer are the [driver] git_name and git_email, or Satelle's
// default, never the host's git config (a person's identity must not sign an
// automated merge).
func identity(d kernel.Driver) []string {
	name, email := d.GitIdentity()
	return []string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_COMMITTER_NAME=" + name, "GIT_COMMITTER_EMAIL=" + email}
}

// identity is this step's driver commit environment under its policy.
func (x *step) identity() []string {
	if x.pol == nil {
		return identity(kernel.Driver{})
	}
	return identity(x.pol.Driver)
}

// tree makes dir a clean detached worktree of checkout at rev.
func tree(checkout, dir, rev string) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		_, err := gitx.Run(checkout, "worktree", "add", "--quiet", "--detach", dir, rev)
		return err
	}
	common, err := gitx.CommonDir(checkout)
	if err != nil {
		return err
	}
	if c, err := gitx.CommonDir(dir); err != nil || c != common {
		return fmt.Errorf("%s exists and is not a worktree of %s; move it aside", dir, checkout)
	}
	_, _ = gitx.Run(dir, "merge", "--abort")
	for _, args := range [][]string{{"reset", "--quiet", "--hard"}, {"clean", "-ffdxq"}, {"checkout", "--quiet", "--detach", rev}} {
		if _, err := gitx.Run(dir, args...); err != nil {
			return err
		}
	}
	return nil
}

// fetchMain fetches the member's main from the remote: its tip, and the
// object locally.
func (x *step) fetchMain() (string, error) {
	return gitx.Fetch(x.checkout, x.t.remote(), x.main)
}

// have makes sure rev is in the checkout, fetching branch if not.
func (x *step) have(rev, branch string) bool {
	if gitx.HasCommit(x.checkout, rev) {
		return true
	}
	_, _ = gitx.Run(x.checkout, "fetch", "--quiet", "--no-tags", x.t.remote(), "+refs/heads/"+branch+":refs/remotes/"+x.t.remote()+"/"+branch)
	return gitx.HasCommit(x.checkout, rev)
}

// build merges stories (their approved revisions, in order) onto base in
// dir. It returns the merged revision, or the story that could not merge
// with why and whether it was a conflict (else an infrastructure failure).
func (x *step) build(dir, base string, stories []string, revisions map[string]string) (rev, bad, why string, conflict bool, err error) {
	if err := tree(x.checkout, dir, base); err != nil {
		return "", "", "", false, err
	}
	env := x.identity()
	for _, id := range stories {
		r := revisions[id]
		if !x.have(r, itemBranch(x.s, id)) {
			return "", id, fmt.Sprintf("the approved revision %s of %s is neither in %s nor on %s", short(r), id, x.checkout, x.t.remote()), true, nil
		}
		title := id
		if it := x.s.Items[id]; it != nil && it.Fields["title"] != "" {
			title = id + ": " + it.Fields["title"]
		}
		out, err := gitx.Raw(dir, env, "merge", "--no-ff", "--no-edit", "-m", "Merge "+title, r)
		if err != nil {
			unmerged, _ := gitx.Run(dir, "diff", "--name-only", "--diff-filter=U")
			_, _ = gitx.Run(dir, "merge", "--abort")
			text := strings.TrimSpace(string(out) + "\n" + err.Error())
			if unmerged != "" || strings.Contains(text, "CONFLICT") {
				return "", id, fmt.Sprintf("%s conflicts with main and the stories merged before it:\n%s", id, text), true, nil
			}
			return "", id, text, false, nil
		}
	}
	rev, err = gitx.Commit(dir, "HEAD")
	return rev, "", "", false, err
}

// extract sends story out of the candidate with evidence as its finding.
// output, when given, is the plain failing text the story's rework sees
// (a gate rejection's own output is found by the ledger).
func (x *step) extract(story, cause, why string, evidence any, findings []factory.Finding, output string) (bool, error) {
	b, _ := json.Marshal(evidence)
	blob, err := x.t.ledger().PutBlob(b)
	if err != nil {
		return false, err
	}
	text := ""
	if output != "" {
		if text, err = x.t.ledger().PutBlob([]byte(output)); err != nil {
			return false, err
		}
	}
	if len(findings) == 0 {
		findings = []factory.Finding{{ID: x.it.Workflow + ":" + cause, Text: firstLine(why)}}
	}
	return true, x.record(factory.TrainStep{Step: factory.StepExtract, Story: story, Cause: cause, Why: why, Evidence: blob, Findings: findings, Output: text})
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// merge builds the candidate from the member's current main and pushes its
// branch so any machine can test and land it.
func (x *step) merge() (bool, error) {
	t := x.it.Train
	if t == nil || len(t.Stories) == 0 {
		return x.hold("empty", "the candidate carries no story to merge", nil)
	}
	base, err := x.fetchMain()
	if err != nil {
		return x.wait("fetch", fmt.Sprintf("the member main %s cannot be fetched from %s: %v", x.main, x.t.remote(), err))
	}
	if traced := x.s.TraceableMains(x.it.Member); len(traced) > 0 && !slices.Contains(traced, base) {
		commits, baseline, err := x.untraceable(traced, base)
		if err != nil {
			return x.wait("trace", fmt.Sprintf("the commits on %s since the last recorded landing %s cannot be listed: %v", x.main, short(traced[len(traced)-1]), err))
		}
		if len(commits) > 0 {
			x.t.logf("%s: main %s holds %d commit(s) no recorded landing produced", x.it.ID, short(base), len(commits))
			return true, x.record(factory.TrainStep{Step: factory.StepUntraceable, Base: base, Revision: baseline, Commits: commits})
		}
	}
	dir := filepath.Join(x.root, x.it.ID)
	rev, bad, why, conflict, err := x.build(dir, base, t.Stories, t.Revisions)
	switch {
	case err != nil:
		return x.wait("merge", err.Error())
	case bad != "" && conflict:
		return x.extract(bad, "conflict", why, map[string]any{"candidate": x.it.ID, "base": base, "story": bad,
			"approved": t.Revisions[bad], "merged_before": t.Stories[:slices.Index(t.Stories, bad)], "output": why}, nil, why)
	case bad != "":
		return x.wait("merge", why)
	}
	// Each build has its own ref, derived from the candidate and the
	// revision, pushed only where none exists: no ref is ever moved, so a
	// fenced or stale driver cannot overwrite what another pushed.
	branch := factory.TrainBranch(x.it.Kind, x.it.ID, rev)
	tip, err := gitx.RemoteTip(x.checkout, x.t.remote(), branch)
	switch {
	case err != nil:
		return x.wait("push", fmt.Sprintf("the candidate ref %s cannot be read on %s: %v", branch, x.t.remote(), err))
	case tip == rev:
		// pushed by an attempt that stopped before recording it
	case tip != "":
		return x.hold("candidate-ref", fmt.Sprintf("the candidate ref %s is on %s at %s, not at the build %s; a candidate ref is never moved", branch, x.t.remote(), short(tip), short(rev)), nil)
	default:
		if err := gitx.PushWithLease(x.checkout, x.t.remote(), branch, "", rev); err != nil {
			return x.wait("push", fmt.Sprintf("the candidate ref %s cannot be pushed: %v", branch, err))
		}
	}
	return true, x.record(factory.TrainStep{Step: factory.StepMerged, Base: base, Revision: rev, Branch: branch, Stories: t.Stories})
}

func (x *step) untraceable(traced []string, main string) ([]string, string, error) {
	args := []string{"rev-list", "--reverse", main}
	baseline := ""
	for _, rev := range traced {
		if gitx.HasCommit(x.checkout, rev) {
			args, baseline = append(args, "^"+rev), rev
		}
	}
	if baseline == "" {
		return nil, "", fmt.Errorf("no recorded landing (%s) is in %s", strings.Join(shorts(traced), ", "), x.checkout)
	}
	out, err := gitx.Run(x.checkout, args...)
	if err != nil || out == "" {
		return nil, baseline, err
	}
	return strings.Split(out, "\n"), baseline, nil
}

func shorts(revs []string) []string {
	out := make([]string, len(revs))
	for i, r := range revs {
		out[i] = short(r)
	}
	return out
}

// gates runs the station's check gates on revision (built on base). They
// queue for the host gate slot with train priority, ahead of story checks,
// so queued story gates cannot starve the train.
func (x *step) gates(base, revision string) ([]factory.CheckResult, error) {
	for _, g := range x.st.Gates {
		if k := x.pol.Gates[g].Kind; k != "check" {
			return nil, fmt.Errorf("gate %s is a %s; a train station runs check gates only in this build", g, k)
		}
	}
	// A train gate that times out while its host is over its pressure
	// limit waits and runs again, as a story's check does.
	host, _ := os.Hostname()
	// The host settings are read when the pressure is sampled; a file
	// that cannot be read leaves only the policy's limits, as admission does.
	ctx := pressureContext(x.ctx, cmp.Or(host, "this host"), func() []string {
		local, err := policy.LoadHostSettings(x.t.Control)
		if err != nil {
			x.t.logf("%s: gate pressure: %v; the policy's pressure limits apply", x.it.ID, err)
		}
		return overLimits(x.pol, local.Driver)
	})
	return gate.Evaluate(gate.WithQuarantine(gate.WithPriority(ctx, gate.PriorityTrain), gate.QuarantineFor(x.s, x.it), false), x.t.ledger(), x.t.Control, x.it, x.pol, x.st.Gates, base, revision, false)
}

// gatesKeyed is gates queued under key: a probe keeps one place by it
// while its rebuilt revision changes from sweep to sweep.
func (x *step) gatesKeyed(key, base, revision string) ([]factory.CheckResult, error) {
	ctx := x.ctx
	defer func() { x.ctx = ctx }()
	x.ctx = gate.WithQueueKey(ctx, key)
	return x.gates(base, revision)
}

// test runs the station's gates on the candidate revision and records them.
func (x *step) test() (bool, error) {
	t := x.it.Train
	if t == nil || t.Revision == "" {
		return true, x.record(factory.TrainStep{Step: factory.StepRebuild, Cause: "no candidate revision"})
	}
	if !x.have(t.Revision, t.Branch) {
		return true, x.record(factory.TrainStep{Step: factory.StepRebuild, Cause: "the candidate revision " + short(t.Revision) + " is not on " + x.t.remote()})
	}
	results, err := x.gates(t.Base, t.Revision)
	if err != nil {
		if strings.Contains(err.Error(), "check gates only") {
			return x.hold("not-built", err.Error(), nil)
		}
		return x.wait("gates", err.Error())
	}
	for _, r := range results {
		if r.Result == "wait" {
			return false, x.testedWait(results, r)
		}
	}
	return true, x.record(factory.TrainStep{Step: factory.StepTested, Results: results})
}

// testedWait records the tested step of a suite in which r waits: the step
// keeps the gate's wait, and the retry is spaced here, with no second wait
// overwriting it. The same wait again records nothing (the factory keeps
// the wait already recorded) and is not logged again.
func (x *step) testedWait(results []factory.CheckResult, r factory.CheckResult) error {
	before := x.it.CheckWait
	step := factory.TrainStep{Step: factory.StepTested, Results: results}
	x.space()
	if err := x.commit(step); err != nil || x.unchangedWait(before) {
		return err
	}
	x.t.logf("%s", stepLine(x.it.ID, x.it.Station, step))
	if r.Slots != nil {
		x.t.logf("%s: waits at %s: gate %s waits (%s on %s)", x.it.ID, x.it.Station, r.Gate, r.Cause, r.Slots)
		return nil
	}
	x.t.logf("%s: waits at %s: gate %s waits (%s)", x.it.ID, x.it.Station, r.Gate, r.Cause)
	return nil
}

func passed(results []factory.CheckResult) (bool, bool) {
	ok, wait := true, false
	for _, r := range results {
		switch r.Result {
		case "wait":
			wait = true
		case "reject":
			if r.Mode == kernel.Enforce {
				ok = false
			}
		}
	}
	return ok, wait
}

func (x *step) isolate() (bool, error) {
	t := x.it.Train
	failing := x.failure()
	if x.st.Rounds > 0 && x.it.Rejections[x.it.Station] >= x.st.Rounds {
		return x.hold("rounds", fmt.Sprintf("%d extractions at %s reached its rounds (%d); the candidate still fails", x.it.Rejections[x.it.Station], x.it.Station, x.st.Rounds), failing)
	}
	if len(t.Stories) == 1 && len(t.AloneProbes()) == 0 {
		return x.extract(t.Stories[0], "gates", fmt.Sprintf("candidate %s (%s) fails %s with only %s in it", x.it.ID, short(t.Revision), x.it.Station, t.Stories[0]),
			map[string]any{"candidate": x.it.ID, "revision": t.Revision, "base": t.Base, "failing": failing}, failing.Findings, "")
	}
	recorded := map[string]factory.TrainProbe{}
	for _, p := range t.ProbesOf() {
		recorded[p.Label()] = p
	}
	var without []factory.TrainProbe
	for i, id := range t.Stories {
		rest := append(slices.Clone(t.Stories[:i]), t.Stories[i+1:]...)
		without = append(without, factory.TrainProbe{Without: id, Stories: rest, Failed: t.Revision})
	}
	probes, moved, done, err := x.runProbes(without, recorded)
	if !done {
		return moved, err
	}
	var culprits []string
	for _, p := range probes {
		if p.Result == "pass" {
			culprits = append(culprits, p.Without)
		}
	}
	evidence := map[string]any{"candidate": x.it.ID, "revision": t.Revision, "base": t.Base, "failing": failing, "probes": probes}
	switch {
	case len(culprits) == 1:
		x.removeProbeTree()
		return x.extract(culprits[0], "gates", fmt.Sprintf("candidate %s (%s) fails %s; rebuilt without %s it passes", x.it.ID, short(t.Revision), x.it.Station, culprits[0]),
			evidence, failing.Findings, "")
	case len(culprits) > 1:
		x.removeProbeTree()
		return x.hold("ambiguous", fmt.Sprintf("candidate %s fails %s and no single story is to blame (%d of %d rebuilds without one story pass)", x.it.ID, x.it.Station, len(culprits), len(t.Stories)), evidence)
	}
	var alone []factory.TrainProbe
	for _, id := range t.Stories {
		alone = append(alone, factory.TrainProbe{Alone: id, Stories: []string{id}, Failed: t.Revision})
	}
	solos, moved, done, err := x.runProbes(alone, recorded)
	if !done {
		return moved, err
	}
	x.removeProbeTree()
	for _, p := range recorded {
		if p.Alone != "" && !slices.Contains(t.Stories, p.Alone) {
			solos = append(solos, p)
		}
	}
	evidence["alone"] = solos
	if shared := factory.SharedFailures(solos); len(shared) > 0 {
		return x.hold("base", fmt.Sprintf("candidate %s fails %s and every story rebuilt alone on the base %s fails it too (%s): the base is the cause, so no story is extracted",
			x.it.ID, x.it.Station, short(t.Base), strings.Join(shared, ", ")), evidence)
	}
	for _, id := range t.Stories {
		i := slices.IndexFunc(solos, func(p factory.TrainProbe) bool { return p.Alone == id })
		if i < 0 || !solos[i].FailsAlone() {
			continue
		}
		p := solos[i]
		return x.extractAlone(p, evidence)
	}
	return x.hold("interaction", fmt.Sprintf("candidate %s fails %s and no single story is to blame (0 of %d rebuilds without one story pass, and every story passes alone on the base %s)",
		x.it.ID, x.it.Station, len(t.Stories), short(t.Base)), evidence)
}

func (x *step) extractAlone(p factory.TrainProbe, evidence map[string]any) (bool, error) {
	t := x.it.Train
	what := cmp.Or(strings.Join(p.Failing, ", "), p.Why, "its gates reject it")
	why := fmt.Sprintf("candidate %s (%s) fails %s; rebuilt alone on the base %s, %s fails it too: %s", x.it.ID, short(t.Revision), x.it.Station, short(t.Base), p.Alone, what)
	var findings []factory.Finding
	for _, name := range p.Failing {
		findings = append(findings, factory.Finding{ID: x.it.Workflow + ":alone", Text: fmt.Sprintf("%s fails with %s alone on the base %s", name, p.Alone, short(t.Base))})
	}
	evidence["story"] = p.Alone
	b, _ := json.Marshal(evidence)
	blob, err := x.t.ledger().PutBlob(b)
	if err != nil {
		return false, err
	}
	if len(findings) == 0 {
		findings = []factory.Finding{{ID: x.it.Workflow + ":alone", Text: firstLine(why)}}
	}
	return true, x.record(factory.TrainStep{Step: factory.StepExtract, Story: p.Alone, Cause: "gates", Why: why, Evidence: blob, Findings: findings, Probe: &p})
}

func (x *step) runProbes(specs []factory.TrainProbe, recorded map[string]factory.TrainProbe) (probes []factory.TrainProbe, moved, done bool, err error) {
	kept := x.reserveProbes(specs, recorded)
	defer kept.stop()
	for _, p := range specs {
		if r, ok := recorded[p.Label()]; ok {
			probes = append(probes, r)
			continue
		}
		moved, waited, err := x.probe(&p, kept)
		if waited || err != nil {
			return nil, moved, false, err
		}
		probes = append(probes, p)
	}
	return probes, false, true, nil
}

func (x *step) removeProbeTree() {
	_, _ = gitx.Run(x.checkout, "worktree", "remove", "--force", filepath.Join(x.root, x.it.ID+"-probe"))
}

func (x *step) probe(p *factory.TrainProbe, kept *probePlaces) (moved, waited bool, err error) {
	t := x.it.Train
	dir := filepath.Join(x.root, x.it.ID+"-probe")
	rev, bad, why, _, err := x.build(dir, t.Base, p.Stories, t.Revisions)
	kept.drop(p.Label())
	switch {
	case err != nil:
		moved, err = x.wait("isolate", fmt.Sprintf("rebuilding %s: %v", p.Label(), err))
		return moved, true, err
	case bad != "":
		p.Result, p.Why = "unbuilt", why
		x.forgetProbe(*p)
		return true, false, x.record(factory.TrainStep{Step: factory.StepProbed, Story: p.Story(), Probe: p})
	}
	p.Revision = rev
	results, err := x.gatesKeyed(probeKey(x.it.ID, t.Revision, *p), t.Base, rev)
	if err != nil {
		moved, err = x.wait("isolate", err.Error())
		return moved, true, err
	}
	ok, wait := passed(results)
	if wait {
		moved, err = x.probeWait(*p, results)
		return moved, true, err
	}
	p.Result = map[bool]string{true: "pass", false: "reject"}[ok]
	p.Failing = factory.FailingTests(results)
	for _, r := range results {
		p.Outputs = append(p.Outputs, r.Gate+"="+r.Result+" "+r.Output)
	}
	return true, false, x.record(factory.TrainStep{Step: factory.StepProbed, Story: p.Story(), Revision: rev, Probe: p, Results: results})
}

func probeKey(candidate, failed string, p factory.TrainProbe) string {
	if p.Alone != "" {
		return candidate + "@" + failed + "-alone-" + p.Alone
	}
	return candidate + "@" + failed + "-without-" + p.Without
}

// probeResources are the slots the station's command checks queue on.
func (x *step) probeResources() []string {
	var out []string
	for _, g := range x.st.Gates {
		d := x.pol.Gates[g]
		if d.Kind == "check" && d.Builtin == "" && !slices.Contains(out, d.Resource) {
			out = append(out, d.Resource)
		}
	}
	return out
}

// reserveProbes keeps a place in the gate queue for every probe still to
// run, in order, with the train's priority, and renews those places while
// the earlier probes run (a probe's check may outlast gate.QueueKeep), until
// the probe's own turn comes (drop) or the pass ends (stop). The place the
// candidate's own run of the failed revision kept, if it ever gave one up,
// is given up: that run is over, and a train's kept place holds story
// checks back.
func (x *step) reserveProbes(specs []factory.TrainProbe, recorded map[string]factory.TrainProbe) *probePlaces {
	t := x.it.Train
	k := &probePlaces{ctx: x.ctx, resources: x.probeResources(), keys: map[string]string{}, done: make(chan struct{}), logf: x.t.logf, id: x.it.ID}
	for _, resource := range k.resources {
		_ = gate.Forget(x.ctx, resource, gate.QueueKey(x.it.ID, t.Revision))
	}
	for _, p := range specs {
		if _, done := recorded[p.Label()]; !done {
			k.order = append(k.order, p.Label())
			k.keys[p.Label()] = probeKey(x.it.ID, t.Revision, p)
		}
	}
	k.renew()
	if every := gate.QueueKeep / 3; every > 0 && len(k.resources) > 0 && len(k.order) > 0 {
		k.wg.Add(1)
		go k.loop(every)
	}
	return k
}

// probePlaces are the reserved gate queue places of the probes of one
// isolation pass still to run, renewed until each probe's turn.
type probePlaces struct {
	ctx       context.Context
	resources []string
	id        string
	logf      func(string, ...any)
	done      chan struct{}
	wg        sync.WaitGroup
	mu        sync.Mutex
	order     []string
	keys      map[string]string
}

func (k *probePlaces) loop(every time.Duration) {
	defer k.wg.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-k.done:
			return
		case <-k.ctx.Done():
			return
		case <-tick.C:
			k.renew()
		}
	}
}

// renew keeps the place of every probe still to run for gate.QueueKeep
// from now, in order.
func (k *probePlaces) renew() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, label := range k.order {
		for _, resource := range k.resources {
			if err := gate.Reserve(k.ctx, resource, gate.Ticket{Priority: gate.PriorityTrain, Key: k.keys[label]}); err != nil {
				k.logf("%s: reserving the gate place of the probe %s: %v", k.id, label, err)
			}
		}
	}
}

func (k *probePlaces) drop(label string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.order = slices.DeleteFunc(k.order, func(s string) bool { return s == label })
}

// stop ends the renewals. The places still reserved stay kept for
// gate.QueueKeep, for the next sweep's pass.
func (k *probePlaces) stop() {
	close(k.done)
	k.wg.Wait()
}

// forgetProbe gives up the reserved places of a probe that runs no gates.
func (x *step) forgetProbe(p factory.TrainProbe) {
	for _, resource := range x.probeResources() {
		_ = gate.Forget(x.ctx, resource, probeKey(x.it.ID, x.it.Train.Revision, p))
	}
}

func (x *step) probeWait(p factory.TrainProbe, results []factory.CheckResult) (bool, error) {
	story, alone := p.Story(), p.Alone != ""
	var w factory.CheckResult
	for _, r := range results {
		if r.Result == "wait" {
			w = r
			break
		}
	}
	why := fmt.Sprintf("the probe %s waits: gate %s: %s", p.Label(), w.Gate, cmp.Or(w.Cause, "no cause given"))
	if w.Slots != nil {
		why += " on " + w.Slots.String()
	}
	since := time.Time{}
	if cw := x.it.CheckWait; cw != nil && cw.Gate == "" && cw.Cause == "isolate" && x.it.Train.Probing == story && x.it.Train.ProbingAlone == alone {
		since = cw.Since
	}
	x.space()
	x.t.logf("%s: waits at %s: isolate: %s", x.it.ID, x.it.Station, why)
	err := x.commit(factory.TrainStep{Step: factory.StepWait, Cause: "isolate", Story: story, Alone: alone, Why: why})
	if err != nil || x.it.Train.Starved != nil {
		return false, err
	}
	timeout := factory.GatesTimeout(x.pol.Gates, x.st.Gates)
	if since.IsZero() {
		x.t.due(x.t.now().Add(timeout))
		return false, nil
	}
	waited := x.t.now().Sub(since)
	if waited < timeout {
		x.t.due(since.Add(timeout))
		return false, nil
	}
	holder := "nobody (the slot was free when looked at)"
	def := x.pol.Gates[w.Gate]
	if held, err := gate.SlotHolders(x.ctx, def.Resource, def.Slots()); err != nil {
		holder = "unknown: " + err.Error()
	} else if len(held) > 0 {
		names := make([]string, len(held))
		for i, h := range held {
			names[i] = h.String()
		}
		holder = strings.Join(names, "; ")
	}
	starved := factory.TrainStep{Step: factory.StepStarved, Story: story, Alone: alone, Holder: holder,
		Why: fmt.Sprintf("the probe %s has waited %s for the gate slot, past its gates' timeout %s, with no result; the slot is held by %s", p.Label(), waited.Round(time.Second), timeout, holder)}
	if err := x.commit(starved); err != nil {
		return false, err
	}
	x.t.logf("%s: starved at %s: %s", x.it.ID, x.it.Station, starved.Why)
	return false, nil
}

// failing is the rejected gate results recorded on the candidate revision.
type failing struct {
	Gates    []string          `json:"gates"`
	Outputs  []string          `json:"outputs"`
	Findings []factory.Finding `json:"findings,omitempty"`
}

func (x *step) failure() failing {
	var f failing
	events := x.s.ItemEvents(x.it.ID)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != x.it.ID || e.Operation != factory.OpGateResult {
			continue
		}
		var r factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) != nil || r.Revision != x.it.Train.Revision {
			break
		}
		if r.Result == "reject" {
			f.Gates = append(f.Gates, r.Gate)
			f.Outputs = append(f.Outputs, r.Output)
			f.Findings = append(f.Findings, r.Findings...)
		}
	}
	return f
}

// land fast-forwards the member main to the candidate revision with the
// member's declared land command, refused unless the remote main is still
// the candidate's base; a main already at the revision is a landing to
// record (a driver stopped between push and record).
func (x *step) land() (bool, error) {
	t := x.it.Train
	for _, gated := range factory.GatedStations(x.flow, x.it.Station) {
		if !t.PassedOn(gated, x.s.Policy.Revision) {
			return true, x.record(factory.TrainStep{Step: factory.StepRebuild,
				Cause: fmt.Sprintf("the candidate revision has no enforced pass of the gates of %s under the applied policy %s", gated, short(x.s.Policy.Revision))})
		}
	}
	tip, err := x.fetchMain()
	if err != nil {
		return x.wait("fetch", fmt.Sprintf("the member main %s cannot be fetched from %s: %v", x.main, x.t.remote(), err))
	}
	if landed, _ := x.contains(tip, t.Revision); landed {
		return x.landed(tip, true, "")
	}
	if tip != t.Base {
		return true, x.record(factory.TrainStep{Step: factory.StepRebuild, Cause: fmt.Sprintf("main moved from %s to %s", short(t.Base), short(tip))})
	}
	// Another machine may have built and tested the candidate: fetch its
	// revision from its ref before judging it.
	if !x.have(t.Revision, t.Branch) {
		return true, x.record(factory.TrainStep{Step: factory.StepRebuild, Cause: fmt.Sprintf("the candidate revision %s is neither in %s nor on %s", short(t.Revision), x.checkout, x.t.remote())})
	}
	if ok, err := gitx.IsAncestor(x.checkout, t.Base, t.Revision); err != nil || !ok {
		return x.hold("not-fast-forward", fmt.Sprintf("the candidate revision %s does not descend from its base %s", short(t.Revision), short(t.Base)), nil)
	}
	command := strings.TrimSpace(x.pol.Members[x.it.Member].Commands[x.st.Command])
	if x.st.Command == "" || command == "" {
		return x.hold("no-land-command", fmt.Sprintf("station %s names no land command member %s declares", x.it.Station, x.it.Member), nil)
	}
	// The land command runs only under a lease renewed just now, so it
	// cannot run while another machine may hold the candidate.
	if err := x.ctx.Err(); err != nil {
		return false, err
	}
	if err := x.lease.renew(); err != nil {
		return false, fmt.Errorf("the train lease could not be renewed before landing; not landing: %w", err)
	}
	out, runErr := x.runLand(command)
	after, err := x.fetchMain()
	if err != nil {
		return x.wait("fetch", fmt.Sprintf("after the land command the member main cannot be fetched: %v", err))
	}
	if landed, _ := x.contains(after, t.Revision); landed {
		return x.landed(after, false, out)
	}
	if after != t.Base {
		return true, x.record(factory.TrainStep{Step: factory.StepRebuild, Cause: fmt.Sprintf("main moved from %s to %s while landing", short(t.Base), short(after))})
	}
	blob, _ := x.t.ledger().PutBlob([]byte(out))
	why := "the land command left main at the base"
	if runErr != nil {
		why = "the land command failed: " + runErr.Error()
	}
	// The next attempt waits for a later sweep (RetryWait), not this loop.
	err = x.record(factory.TrainStep{Step: factory.StepFailed, Cause: "land", Why: why, Evidence: blob})
	x.space()
	return false, err
}

// contains reports whether main tip has the candidate revision: equal, or
// a descendant (someone built on the landed main before it was recorded).
func (x *step) contains(tip, rev string) (bool, error) {
	if tip == rev {
		return true, nil
	}
	if rev == "" || !gitx.HasCommit(x.checkout, rev) {
		return false, nil
	}
	return gitx.IsAncestor(x.checkout, rev, tip)
}

func (x *step) landed(tip string, repaired bool, output string) (bool, error) {
	t := x.it.Train
	blob := ""
	if output != "" {
		blob, _ = x.t.ledger().PutBlob([]byte(output))
	}
	why := "main is at " + short(tip)
	if repaired {
		why = "main already contains the candidate revision: a landing pushed but not recorded"
	}
	if err := x.record(factory.TrainStep{Step: factory.StepLanded, Revision: t.Revision, Repaired: repaired, Why: why, Evidence: blob}); err != nil {
		return false, err
	}
	x.closePullRequests(tip)
	return true, nil
}

// postLand runs a post-land station's command (action = "run") once the
// candidate has landed: the member's declared command, in the member
// checkout, under a lease renewed just now, with the land command's
// placeholders and environment (runCommand). Its output is stored as an
// evidence blob either way. Exit 0 records the ran step, which moves the
// candidate to its next station (cleanup follows at the terminal one); a
// failure records a failed step, which holds the candidate past the
// station's rounds. Nothing here reverts the landing: the stories stay done.
func (x *step) postLand() (bool, error) {
	t := x.it.Train
	if t == nil || t.Landed == "" {
		return x.hold("not-landed", fmt.Sprintf("post-land station %s is reached before the candidate landed", x.it.Station), nil)
	}
	command := strings.TrimSpace(x.pol.Members[x.it.Member].Commands[x.st.Command])
	if x.st.Command == "" || command == "" {
		return x.hold("no-command", fmt.Sprintf("post-land station %s names no command member %s declares (command %q)", x.it.Station, x.it.Member, x.st.Command), nil)
	}
	if lacks := lacking(x.pol.Members[x.it.Member].Needs, os.Getenv("PATH")); len(lacks) > 0 {
		return x.wait("programs", fmt.Sprintf("this host lacks %s, which member %s needs; the post-land command %s runs on a host that has them", strings.Join(lacks, ", "), x.it.Member, x.st.Command))
	}
	if err := x.ctx.Err(); err != nil {
		return false, err
	}
	if !x.have(t.Landed, x.main) {
		return x.wait("landed", fmt.Sprintf("the landed revision %s is neither in %s nor on %s", short(t.Landed), x.checkout, x.t.remote()))
	}
	dir := filepath.Join(x.root, x.it.ID)
	if err := tree(x.checkout, dir, t.Landed); err != nil {
		return x.wait("checkout", fmt.Sprintf("a checkout of %s at the landed %s cannot be made at %s: %v", x.it.Member, short(t.Landed), dir, err))
	}
	if err := x.lease.renew(); err != nil {
		return false, fmt.Errorf("the train lease could not be renewed before the post-land command; not running it: %w", err)
	}
	out, runErr := x.runCommandIn(dir, command, "post-land command "+x.st.Command+" at "+x.it.Station)
	if x.ctx.Err() != nil {
		return false, x.ctx.Err()
	}
	blob, err := x.t.ledger().PutBlob([]byte(out))
	if err != nil {
		return x.wait("evidence", fmt.Sprintf("the output of the post-land command %s cannot be stored: %v", x.st.Command, err))
	}
	if runErr == nil {
		ran := factory.TrainStep{Step: factory.StepRan, Revision: t.Landed, Evidence: blob,
			Why: fmt.Sprintf("post-land command %s exited 0 on the landed %s", x.st.Command, short(t.Landed))}
		if factory.SettlesOnUpgrade(x.st) {
			return x.settleUpgrade(ran)
		}
		return true, x.record(ran)
	}
	// The next attempt waits for a later sweep (RetryWait), not this loop.
	err = x.record(factory.TrainStep{Step: factory.StepFailed, Cause: "post-land", Evidence: blob,
		Why: fmt.Sprintf("post-land command %s failed on the landed %s: %v (the landing and its stories stand)%s", x.st.Command, short(t.Landed), runErr, lastLines(out, tailLines))})
	x.space()
	return false, err
}

// settleUpgrade records the passing install step of a settle = "upgrade"
// station with the digest of the executable it installed (Bin) and the one
// the driver runs: equal, nothing new was installed and the candidate moves
// on now; otherwise it awaits driver.upgraded (or driver.rolled-back) for
// that digest at this station, and this pass ends.
func (x *step) settleUpgrade(ran factory.TrainStep) (bool, error) {
	if x.t.Bin == "" || x.t.Running == nil || x.t.Running() == "" {
		return x.hold("upgrade", fmt.Sprintf("station %s settles on the upgrade its command installs, but this driver does not know the executable it runs (no self-reload)", x.it.Station), nil)
	}
	installed, err := Digest(x.t.Bin)
	if err != nil {
		return x.wait("upgrade", fmt.Sprintf("the executable %s the install command %s installs cannot be read: %v", x.t.Bin, x.st.Command, err))
	}
	ran.Installed, ran.Running = installed, x.t.Running()
	if installed == ran.Running {
		ran.Why += fmt.Sprintf(" and installed nothing new (%.12s is the build the driver runs)", installed)
		return true, x.record(ran)
	}
	ran.Why += fmt.Sprintf(" and installed %.12s; awaiting driver.upgraded for it (the driver runs %.12s)", installed, ran.Running)
	if err := x.record(ran); err != nil {
		return false, err
	}
	x.t.due(x.t.now().Add(factory.WaitBound))
	x.t.logf("%s: awaits the upgrade to %.12s at %s; satelle serve re-executes into it between sweeps", x.it.ID, installed, x.it.Station)
	return false, nil
}

// overdue holds a candidate whose upgrade is still awaited past the
// infrastructure bound (factory.WaitBound) as infrastructure naming the
// digest; the ledger checks the bound again on its own clock.
func (t *Train) overdue(it *factory.Item) {
	u := it.Train.Upgrade
	if it.Hold != nil || it.Done {
		return
	}
	if bound := time.UnixMilli(u.Since).Add(factory.WaitBound); t.now().Before(bound) {
		t.due(bound)
		return
	}
	held, err := t.ledger().HoldOverdueUpgrade(t.Actor, it.ID)
	switch {
	case err != nil:
		t.logf("%s: the overdue upgrade to %.12s: %v", it.ID, u.Digest, err)
	case held:
		t.logf("%s: held as infrastructure: the upgrade to %s was not settled within %s", it.ID, u.Digest, factory.WaitBound)
	}
}

func landVars(it *factory.Item, remote, main string) policy.LandVars {
	return policy.LandVars{SHA: it.Train.Revision, Main: main, Remote: remote, Base: it.Train.Base, Item: it.ID, Branch: it.Train.Branch}
}

// runLand runs the member's land command in the member checkout. A command
// that names {scripts} or SATELLE_SCRIPTS gets the applied policy
// revision's .satelle/scripts, read from the control repository's object
// database into a private directory removed when the command ends: never
// the control repository's working tree, which a factory's member
// checkout does not have and a joined machine has at another path.
func (x *step) runLand(command string) (string, error) {
	return x.runCommand(command, "land command")
}

// runCommand runs a member command of a train station (land, or a
// post-land station's) in the member checkout: the land placeholders
// ({sha}, {main}, {remote}, {base}, {item}, {branch}, and {scripts} from the
// applied policy's Git objects) and the SATELLE_* environment. what names
// it in the serve log.
func (x *step) runCommand(command, what string) (string, error) {
	return x.runCommandIn(x.checkout, command, what)
}

func (x *step) runCommandIn(dir, command, what string) (string, error) {
	vars := landVars(x.it, x.t.remote(), x.main)
	if policy.UsesScripts(command) {
		scripts, err := policy.MaterialiseScripts(x.t.Control, x.pol.Revision)
		if err != nil {
			x.t.logf("%s: %s %q not run: %v", x.it.ID, what, command, err)
			return "", fmt.Errorf("scripts of the applied policy %s: %w", short(x.pol.Revision), err)
		}
		defer scripts.Remove()
		vars.Scripts = scripts.Dir
	}
	expanded := vars.Expand(command)
	cmd := exec.CommandContext(x.ctx, "sh", "-c", expanded)
	cmd.Dir = dir
	// The lease ending kills the command and everything it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "SATELLE_") && !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			env = append(env, kv)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(x.pol.Members[x.it.Member].Env)) {
		env = append(env, key+"="+x.pol.Members[x.it.Member].Env[key])
	}
	cmd.Env = append(env, vars.Env()...)
	cmd.Env = append(cmd.Env, "SATELLE_CHECKOUT="+x.checkout)
	// The install contract (satelle help release) finds the driver's
	// runtime (an unsettled driver-upgrade.json) and executable here.
	if x.t.Control != "" {
		cmd.Env = append(cmd.Env, "SATELLE_CONTROL="+x.t.Control)
	}
	if x.t.Bin != "" {
		cmd.Env = append(cmd.Env, "SATELLE_DRIVER_BIN="+x.t.Bin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	// A station command (an install, a smoke run) is a gate process too:
	// below satelle serve's priority, so it cannot starve the hub client.
	err := gate.RunLowered(cmd)
	x.t.logf("%s: %s %q: %s", x.it.ID, what, expanded, landOutcome(err))
	return out.String(), err
}

func shellQuote(s string) string { return policy.ShellQuote(s) }

// cleanup removes a landed candidate's story worktrees and branches (local
// and, when still at the approved revision, remote) and its own worktree
// and branch. It is best effort and runs once per landed candidate per
// driver process; what it cannot remove is logged and left.
func (t *Train) cleanup(s *factory.State, pol *policy.Policy, it *factory.Item) {
	if it.Train.Cleaned {
		return
	}
	t.mu.Lock()
	if t.cleaned == nil {
		t.cleaned = map[string]bool{}
	}
	if t.cleaned[it.ID] {
		t.mu.Unlock()
		return
	}
	t.cleaned[it.ID] = true
	t.mu.Unlock()
	mark := t.cleanedMark(it.ID)
	if _, err := os.Stat(mark); err == nil {
		t.recordCleaned(it.ID)
		return
	}
	checkout, root, err := trainPlace(t.Control, it.Member)
	if err != nil {
		return
	}
	defer t.recordCleaned(it.ID)
	defer t.markCleaned(it.ID, mark)
	landed := it.Train.Landed
	remove := func(dir string, force ...string) {
		if _, err := os.Stat(dir); err != nil {
			return
		}
		if _, err := gitx.Run(checkout, append(append([]string{"worktree", "remove"}, force...), dir)...); err != nil {
			t.logf("%s: %s kept: %v", it.ID, dir, err)
		}
	}
	// A remote branch is deleted only when the caller names the commit it
	// must still be at, and never a member's main.
	protected := map[string]bool{"": true, "HEAD": true, "main": true}
	for _, m := range pol.Members {
		protected[cmp.Or(m.Main, "main")] = true
	}
	deleteRemote := func(branch, at string) {
		if at == "" || protected[branch] {
			t.logf("%s: remote branch %q not deleted: it is protected or no expected commit is known", it.ID, branch)
			return
		}
		tip, err := gitx.RemoteTip(checkout, t.remote(), branch)
		if err != nil || tip == "" || tip != at {
			return
		}
		if _, err := gitx.Run(checkout, "push", "--porcelain", "--no-follow-tags", "--force-with-lease=refs/heads/"+branch+":"+tip, t.remote(), ":refs/heads/"+branch); err != nil {
			t.logf("%s: remote branch %s kept: %v", it.ID, branch, err)
		}
	}
	runtime := filepath.Join(t.Control, ".satelle", "runtime")
	for _, id := range it.Train.Stories {
		remove(filepath.Join(root, id))
		branch := itemBranch(s, id)
		if tip, err := gitx.Commit(checkout, "refs/heads/"+branch); err == nil {
			if ok, _ := gitx.IsAncestor(checkout, tip, landed); ok {
				_, _ = gitx.Run(checkout, "branch", "--quiet", "-D", branch)
			} else {
				t.logf("%s: local %s kept: it has commits the landing does not", it.ID, branch)
			}
		}
		// Only a story the landing finished, on the branch the hub
		// recorded for it, at its approved revision.
		if story := s.Items[id]; story != nil && story.Done && story.Git != nil && (story.Git.Branch == "" || story.Git.Branch == branch) {
			deleteRemote(branch, it.Train.Revisions[id])
		}
		if l, err := worktree.Read(runtime, id); err == nil {
			_ = worktree.Remove(runtime, id, l.Epoch)
		}
	}
	remove(filepath.Join(root, it.ID), "--force")
	// The candidate's own refs, each at the build it was pushed for.
	for _, ref := range slices.Sorted(maps.Keys(it.Train.Refs)) {
		if factory.TrainBranchOf(it.Kind, it.ID, ref) {
			deleteRemote(ref, it.Train.Refs[ref])
		}
	}
	_, _ = gitx.Run(checkout, "worktree", "prune")
	t.logf("%s: cleaned the landed stories' worktrees and branches", it.ID)
}

func (t *Train) recordCleaned(id string) {
	if t.Ledger == nil {
		return
	}
	if err := t.ledger().TrainCleaned(t.Actor, id); err != nil {
		t.logf("%s: train.cleaned not recorded: %v", id, err)
		t.mu.Lock()
		delete(t.cleaned, id)
		t.mu.Unlock()
	}
}

func (t *Train) cleanedMark(id string) string {
	return filepath.Join(t.Control, ".satelle", "runtime", "trains", "cleaned", id)
}

func (t *Train) markCleaned(id, mark string) {
	if err := os.MkdirAll(filepath.Dir(mark), 0o700); err != nil {
		t.logf("%s: the cleaned mark cannot be kept: %v", id, err)
		return
	}
	if err := os.WriteFile(mark, nil, 0o600); err != nil {
		t.logf("%s: the cleaned mark cannot be kept: %v", id, err)
	}
}

// itemBranch is the branch the hub recorded for a carried item.
func itemBranch(s *factory.State, id string) string {
	if it := s.Items[id]; it != nil && it.Git != nil && it.Git.Branch != "" {
		return it.Git.Branch
	}
	return gitx.StoryBranch(id)
}

const tailLines = 20

func lastLines(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if strings.TrimSpace(out) == "" {
		return ""
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return "; its last lines:\n" + strings.Join(lines, "\n")
}

func lacking(needs []string, path string) []string {
	var out []string
	for _, program := range needs {
		if !onPath(program, path) {
			out = append(out, program)
		}
	}
	return out
}
