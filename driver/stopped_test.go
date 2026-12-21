package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	remote "github.com/orbelle/satelle/v2/pool"
	"github.com/orbelle/satelle/v2/tui"
)

type fakeClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.at }

func (c *fakeClock) pass(d time.Duration) { c.mu.Lock(); c.at = c.at.Add(d); c.mu.Unlock() }

func ownerRequestsFactory(t *testing.T) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{}
	p.Name = "demo"
	p.Members = map[string]kernel.Member{"self": {}}
	p.RequestDeclarations.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"person-act": {Mode: "person", Role: "owner", Version: 1}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, "0123456789abcdef0123456789abcdef01234567", nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func stoppedDriver(t *testing.T, f Ledger, probe func() error) (*Driver, *fakeClock, *bytes.Buffer) {
	t.Helper()
	control := t.TempDir()
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{at: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	log := &bytes.Buffer{}
	return &Driver{Control: control, Factory: f, Log: log, Clock: clock.now, Hub: probe}, clock, log
}

func stoppedRequests(t *testing.T, f *factory.Factory) []*factory.Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []*factory.Item
	for _, it := range s.Items {
		if it.Kind == factory.RequestKind && it.Andon != nil && strings.HasPrefix(it.Andon.Cause, factory.FactoryStoppedCause) {
			out = append(out, it)
		}
	}
	return out
}

func spellEvents(t *testing.T, f *factory.Factory) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpFactoryStopped {
			out = append(out, e)
		}
	}
	return out
}

func statusLines(t *testing.T, f *factory.Factory, d *Driver) string {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := frame.Build(s, frame.Settings{Now: d.now()})
	fr.Stopped = StoppedSpellIn(d.runtime())
	return strings.Join(tui.Render(fr, tui.View{}, 200, 0), "\n")
}

func TestAC5AC1AC2AC4ADriverAgainstATimingOutHubShowsTheBannerRaisesOneRequestAndRecordsTheSpell(t *testing.T) {
	f := ownerRequestsFactory(t)
	var down atomic.Bool
	down.Store(true)
	var answered atomic.Int64
	timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	var clock *fakeClock
	d, clock, log := stoppedDriver(t, f, func() error {
		if down.Load() {
			return timeout
		}
		answered.CompareAndSwap(0, clock.now().UnixMilli())
		return nil
	})
	sweep := func(n int) {
		for range n {
			_ = d.Sweep(context.Background())
			clock.pass(15 * time.Second)
		}
	}
	sweep(8)
	if StoppedSpellIn(d.runtime()) != nil {
		t.Fatalf("AC1: the factory is shown stopped before the hub was silent for %s", StoppedHubSilence)
	}
	sweep(1)
	sp := StoppedSpellIn(d.runtime())
	if sp == nil || len(sp.Causes) != 1 || sp.Causes[0] != factory.StoppedHubSilent {
		t.Fatalf("AC1: after the hub was silent for %s the spell is %+v", StoppedHubSilence, sp)
	}
	failing, err := time.Parse(time.RFC3339, sp.Evidence.HubFailingSince)
	stopped, _ := time.Parse(time.RFC3339, sp.Since)
	if err != nil || stopped.Sub(failing) < StoppedHubSilence || !strings.Contains(sp.Reason, "failing since "+sp.Evidence.HubFailingSince) {
		t.Fatalf("AC2/AC3: the spell does not carry when the hub began failing apart from when the factory stopped: %+v", sp)
	}
	out := statusLines(t, f, d)
	for _, want := range []string{"FACTORY STOPPED since " + sp.Since, "no hub command has succeeded", "stopped: 0 sessions, 0 reviews, 0 trains"} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC1/AC5: status lacks %q:\n%s", want, out)
		}
	}
	since, _ := time.Parse(time.RFC3339, sp.Since)
	for clock.now().Sub(since) < StoppedRequestAfter-15*time.Second {
		sweep(1)
	}
	if n := len(stoppedRequests(t, f)); n != 0 {
		t.Fatalf("AC2: %d requests raised before the spell lasted %s", n, StoppedRequestAfter)
	}
	sweep(4)
	reqs := stoppedRequests(t, f)
	if len(reqs) != 1 {
		t.Fatalf("AC2/AC5: %d requests raised after the spell lasted %s, want 1", len(reqs), StoppedRequestAfter)
	}
	req := reqs[0].Andon
	if req.Role != factory.OwnerRole || req.Kind != "action" || req.Policy != "person-act" || !strings.Contains(req.Question, "no hub command has succeeded") {
		t.Fatalf("AC2: the request is not an action for the owner with the reason: %+v", req)
	}
	if evidence := strings.Join(req.Evidence, "\n"); !strings.Contains(evidence, "hub median latency") || !strings.Contains(evidence, "re-claimed 0 times") {
		t.Fatalf("AC2: the request lacks the evidence: %q", evidence)
	}
	sweep(10)
	if n := len(stoppedRequests(t, f)); n != 1 {
		t.Fatalf("AC2/AC5: %d requests for one spell, want 1", n)
	}
	down.Store(false)
	for answered.Load() == 0 || clock.now().Sub(time.UnixMilli(answered.Load())) < StoppedClearAfter-15*time.Second {
		sweep(1)
	}
	if StoppedSpellIn(d.runtime()) == nil {
		t.Fatalf("AC4: the banner went before the condition was clear for %s", StoppedClearAfter)
	}
	if n := len(spellEvents(t, f)); n != 0 {
		t.Fatalf("AC4: the spell was recorded before it ended (%d events)", n)
	}
	sweep(2)
	if sp := StoppedSpellIn(d.runtime()); sp != nil {
		t.Fatalf("AC4: the banner stays after the condition was clear for %s: %+v", StoppedClearAfter, sp)
	}
	if out := statusLines(t, f, d); strings.Contains(out, "FACTORY STOPPED") {
		t.Fatalf("AC4: status still shows the banner:\n%s", out)
	}
	sweep(10)
	events := spellEvents(t, f)
	if len(events) != 1 {
		t.Fatalf("AC4/AC5: the spell is recorded %d times, want once\n%s", len(events), log)
	}
	ev := events[0].Evidence
	for _, want := range []string{`"since":"` + sp.Since + `"`, `"until":"`, `"causes":["` + factory.StoppedHubSilent + `"]`, `"request":"` + reqs[0].ID + `"`} {
		if !strings.Contains(ev, want) {
			t.Fatalf("AC4: the recorded spell lacks %s: %s", want, ev)
		}
	}
	if again, err := f.RecordFactorySpell(factory.StoppedSpell{Since: sp.Since, Until: "later"}); again || err != nil {
		t.Fatalf("AC4: the spell was recorded again: %v %v", again, err)
	}
}

func TestAC1LeaseChurnAndASessionStoppedAtItsCachedExpiryStopTheFactoryWithWhatIsStopped(t *testing.T) {
	d, clock, _ := stoppedDriver(t, ownerRequestsFactory(t), func() error { return nil })
	for range StoppedChurnCount - 1 {
		d.noteReclaim()
		clock.pass(time.Minute)
	}
	d.watchStopped()
	if sp := StoppedSpellIn(d.runtime()); sp != nil {
		t.Fatalf("AC1: %d re-claims stop the factory: %+v", StoppedChurnCount-1, sp)
	}
	d.noteReclaim()
	d.own = map[string]*owned{"sto_a": nil}
	d.held = map[string]heldResults{"sto_b": {}}
	d.training = true
	d.watchStopped()
	sp := StoppedSpellIn(d.runtime())
	if sp == nil || sp.Causes[0] != factory.StoppedLeaseChurn || sp.Evidence.LeaseReclaims != StoppedChurnCount {
		t.Fatalf("AC1: %d re-claims in %s do not stop the factory: %+v", StoppedChurnCount, StoppedChurnWindow, sp)
	}
	if sp.Stopped != (factory.StoppedWork{Sessions: 1, Reviews: 1, Trains: 1}) {
		t.Fatalf("AC1: what is stopped is %+v", sp.Stopped)
	}
	if !strings.Contains(sp.Line(), "stopped: 1 session, 1 review, 1 train") || !strings.Contains(sp.Line(), "lost and re-claimed its lease 3 times") {
		t.Fatalf("AC1: the banner reads %q", sp.Line())
	}

	e, _, _ := stoppedDriver(t, ownerRequestsFactory(t), func() error { return nil })
	e.noteExpired("sto_c")
	e.watchStopped()
	sp = StoppedSpellIn(e.runtime())
	if sp == nil || sp.Causes[0] != factory.StoppedSessionExpiry || !strings.Contains(sp.Reason, "sto_c") {
		t.Fatalf("AC1: a session stopped at its cached lease expiry does not stop the factory: %+v", sp)
	}
}

func TestAC3ASlowHubIsMeasuredAndReportedSlowNotOK(t *testing.T) {
	var d *Driver
	var clock *fakeClock
	d, clock, _ = stoppedDriver(t, ownerRequestsFactory(t), func() error {
		clock.pass(3 * time.Second)
		return nil
	})
	for range 5 {
		if ok, err := d.reachable(context.Background()); !ok || err != nil {
			t.Fatalf("AC3: a slow hub that answers is unreachable: %v", err)
		}
		d.watchStopped()
		clock.pass(5 * time.Second)
	}
	l, ok := HubLatencyIn(d.runtime())
	if !ok || l.MedianMS != 3000 || !l.Slow() {
		t.Fatalf("AC3: the hub's median latency is %+v", l)
	}
	if sp := StoppedSpellIn(d.runtime()); sp != nil {
		t.Fatalf("AC3: a slow hub that answers stops the factory: %+v", sp)
	}
	fr := frame.Frame{Factory: "demo", Mode: "observe", View: "all", Hub: frame.Hub{OK: true, SlowMedianMS: l.MedianMS}}
	header := tui.Render(fr, tui.View{}, 120, 0)[0]
	if !strings.Contains(header, "hub slow 3s") || strings.Contains(header, "hub ok") {
		t.Fatalf("AC3: the header reads %q", header)
	}
	fast := HubLatency{MedianMS: 1500, Samples: 4}
	if fast.Slow() {
		t.Fatal("AC3: a median under 2s is slow")
	}
}

type slowLeaseLedger struct {
	Ledger
	clock *fakeClock
}

func (l slowLeaseLedger) ClaimDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error) {
	l.clock.pass(3 * time.Second)
	return l.Ledger.ClaimDriver(actor, c)
}

func (l slowLeaseLedger) RenewDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error) {
	l.clock.pass(3 * time.Second)
	return l.Ledger.RenewDriver(actor, c)
}

func TestAC3SlowLeaseClaimsAndRenewalsCountTheirRealDurationSoTheHubStaysSlow(t *testing.T) {
	f := ownerRequestsFactory(t)
	var d *Driver
	var clock *fakeClock
	d, clock, _ = stoppedDriver(t, f, func() error {
		clock.pass(3 * time.Second)
		return nil
	})
	d.Factory = slowLeaseLedger{Ledger: f, clock: clock}
	d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
	d.Tick = time.Nanosecond
	for range 4 {
		if ok, err := d.reachable(context.Background()); !ok || err != nil {
			t.Fatalf("AC3: a slow hub that answers is unreachable: %v", err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if !d.lead(s) {
			t.Fatal("AC3: the driver does not hold its lease")
		}
		d.watchStopped()
		clock.pass(5 * time.Second)
	}
	l, ok := HubLatencyIn(d.runtime())
	if !ok || l.Samples != 8 || l.MedianMS != 3000 || !l.Slow() {
		t.Fatalf("AC3: lease claims and renewals pull the median down: %+v", l)
	}
}

func TestAC4ASessionStoppedAtItsCachedExpiryClearsTwoMinutesAfterItAndIsRecordedOnce(t *testing.T) {
	f := ownerRequestsFactory(t)
	d, clock, log := stoppedDriver(t, f, func() error { return nil })
	expiredAt := clock.now()
	d.noteExpired("sto_c")
	for clock.now().Sub(expiredAt) < StoppedClearAfter {
		d.watchStopped()
		if StoppedSpellIn(d.runtime()) == nil {
			t.Fatalf("AC4: the banner went %s after the session expired, before the condition was clear for %s", clock.now().Sub(expiredAt), StoppedClearAfter)
		}
		clock.pass(15 * time.Second)
	}
	d.watchStopped()
	if sp := StoppedSpellIn(d.runtime()); sp != nil {
		t.Fatalf("AC4: the banner stays %s after the only session expiry: %+v", clock.now().Sub(expiredAt), sp)
	}
	for range 10 {
		d.watchStopped()
		clock.pass(15 * time.Second)
	}
	events := spellEvents(t, f)
	if len(events) != 1 {
		t.Fatalf("AC4: the spell is recorded %d times, want once\n%s", len(events), log)
	}
	until := rfc3339(expiredAt.Add(StoppedClearAfter))
	for _, want := range []string{`"since":"` + rfc3339(expiredAt) + `"`, `"until":"` + until + `"`, `"causes":["` + factory.StoppedSessionExpiry + `"]`} {
		if !strings.Contains(events[0].Evidence, want) {
			t.Fatalf("AC4: the recorded spell lacks %s: %s", want, events[0].Evidence)
		}
	}
}

type timingOutLeaseLedger struct {
	Ledger
	clock *fakeClock
	down  *atomic.Bool
}

func (l timingOutLeaseLedger) ClaimDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error) {
	if l.down.Load() {
		l.clock.pass(10 * time.Second)
		return factory.DriverLease{}, fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	}
	return l.Ledger.ClaimDriver(actor, c)
}

func (l timingOutLeaseLedger) RenewDriver(actor string, c factory.DriverClaim) (factory.DriverLease, error) {
	if l.down.Load() {
		l.clock.pass(10 * time.Second)
		return factory.DriverLease{}, fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	}
	return l.Ledger.RenewDriver(actor, c)
}

func TestAC2TimedOutLeaseClaimsAndRenewalsCountTheirDurationInTheHubLatencyEvidence(t *testing.T) {
	f := ownerRequestsFactory(t)
	d, clock, _ := stoppedDriver(t, f, func() error { return nil })
	var down atomic.Bool
	d.Factory = timingOutLeaseLedger{Ledger: f, clock: clock, down: &down}
	d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
	d.Tick = time.Nanosecond
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !d.lead(s) {
		t.Fatal("AC2: the driver does not claim its lease")
	}
	down.Store(true)
	time.Sleep(time.Millisecond)
	if !d.lead(s) {
		t.Fatal("AC2: a timed-out renewal drops the lease at once")
	}
	d.mu.Lock()
	d.lease = nil
	d.mu.Unlock()
	if d.lead(s) {
		t.Fatal("AC2: a timed-out claim leads")
	}
	d.watchStopped()
	l, ok := HubLatencyIn(d.runtime())
	if !ok || l.Samples != 3 || l.MedianMS != 10000 {
		t.Fatalf("AC2: timed-out lease claims and renewals are missing from the hub latency evidence: %+v", l)
	}
}

func TestAC1AHubThatAnswersReadsButTimesOutItsCommandsStopsTheFactoryAfterTwoMinutes(t *testing.T) {
	f := ownerRequestsFactory(t)
	d, clock, log := stoppedDriver(t, f, func() error { return nil })
	var down atomic.Bool
	down.Store(true)
	d.Factory = timingOutLeaseLedger{Ledger: f, clock: clock, down: &down}
	d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
	d.Tick = time.Nanosecond
	start := clock.now()
	for clock.now().Sub(start) < StoppedHubSilence+time.Minute {
		if ok, err := d.reachable(context.Background()); !ok || err != nil {
			t.Fatalf("AC1: a hub whose reads answer is unreachable: %v", err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if d.lead(s) {
			t.Fatal("AC1: a timed-out lease claim leads")
		}
		d.watchStopped()
		clock.pass(5 * time.Second)
	}
	sp := StoppedSpellIn(d.runtime())
	if sp == nil || !slices.Contains(sp.Causes, factory.StoppedHubSilent) {
		t.Fatalf("AC1: reads answering while every hub command times out keep the factory shown running: %+v\n%s", sp, log)
	}
}

func TestAC2TheRequestCarriesASessionStoppedAtItsCachedExpiryEarlyInTheSpell(t *testing.T) {
	f := ownerRequestsFactory(t)
	timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	d, clock, log := stoppedDriver(t, f, func() error { return timeout })
	d.noteExpired("sto_c")
	start := clock.now()
	for clock.now().Sub(start) < StoppedRequestAfter+30*time.Second {
		_ = d.Sweep(context.Background())
		clock.pass(15 * time.Second)
	}
	reqs := stoppedRequests(t, f)
	if len(reqs) != 1 {
		t.Fatalf("AC2: %d requests raised, want 1\n%s", len(reqs), log)
	}
	if evidence := strings.Join(reqs[0].Andon.Evidence, "\n"); !strings.Contains(evidence, "sto_c") {
		t.Fatalf("AC2: the request omits the session stopped at its cached lease expiry: %q", evidence)
	}
	if sp := StoppedSpellIn(d.runtime()); sp == nil || !slices.Contains(sp.Evidence.StoppedSessions, "sto_c") {
		t.Fatalf("AC2: the spell's evidence dropped the stopped session: %+v", sp)
	}
}

func TestAC4AServeRestartedHealthyRemovesTheStoppedBannerLeftByTheLastRun(t *testing.T) {
	d, _, _ := stoppedDriver(t, ownerRequestsFactory(t), func() error { return nil })
	stale := factory.StoppedSpell{Since: "2026-12-18T08:00:00Z", Reason: "no hub command has succeeded", Causes: []string{factory.StoppedHubSilent}}
	b, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.runtime(), StoppedFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	d.watchStopped()
	if sp := StoppedSpellIn(d.runtime()); sp != nil {
		t.Fatalf("AC4: a healthy serve keeps the last run's banner: %+v", sp)
	}
}

func TestAC1AC4AHubWhoseReadsRecoverWhileItsCommandsStillTimeOutKeepsTheSilenceFromTheFirstFailedProbe(t *testing.T) {
	f := ownerRequestsFactory(t)
	var probeDown atomic.Bool
	probeDown.Store(true)
	timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	d, clock, log := stoppedDriver(t, f, func() error {
		if probeDown.Load() {
			return timeout
		}
		return nil
	})
	var down atomic.Bool
	down.Store(true)
	d.Factory = timingOutLeaseLedger{Ledger: f, clock: clock, down: &down}
	d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
	d.Tick = time.Nanosecond
	start := clock.now()
	var shown time.Time
	for clock.now().Sub(start) < StoppedHubSilence+5*time.Minute {
		if clock.now().Sub(start) >= 90*time.Second {
			probeDown.Store(false)
		}
		if ok, _ := d.reachable(context.Background()); ok {
			s, err := f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			if d.lead(s) {
				t.Fatal("AC1: a timed-out lease claim leads")
			}
		}
		d.watchStopped()
		sp := StoppedSpellIn(d.runtime())
		switch {
		case sp != nil && shown.IsZero():
			shown = clock.now()
		case sp == nil && !shown.IsZero():
			t.Fatalf("AC4: the banner cleared at %s with no hub command ever succeeding\n%s", clock.now().Sub(start), log)
		}
		clock.pass(5 * time.Second)
	}
	if shown.IsZero() || shown.Sub(start) > StoppedHubSilence+15*time.Second {
		t.Fatalf("AC1: the banner showed at %s after the first failed probe, want about %s\n%s", shown.Sub(start), StoppedHubSilence, log)
	}
	if ev := spellEvents(t, f); len(ev) != 0 {
		t.Fatalf("AC4: %d spell ends recorded while no hub command succeeded", len(ev))
	}
}

type erringLeaseLedger struct {
	Ledger
	err error
}

func (l erringLeaseLedger) ClaimDriver(string, factory.DriverClaim) (factory.DriverLease, error) {
	return factory.DriverLease{}, l.err
}

func (l erringLeaseLedger) RenewDriver(string, factory.DriverClaim) (factory.DriverLease, error) {
	return factory.DriverLease{}, l.err
}

func TestAC1LeaseCommandsTheHubRejectsWithAnErrorAreNotTheHubAnswering(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		stopped bool
	}{
		{"internal error", remote.RemoteError{StatusCode: 500, Message: "internal error"}, true},
		{"invalid reply", fmt.Errorf("hub 200 OK: invalid reply: %w", io.ErrUnexpectedEOF), true},
		{"protocol mismatch", fmt.Errorf("protocol mismatch: client %d, hub %d", hub.Protocol, hub.Protocol+1), true},
		{"lease held elsewhere", fmt.Errorf("%w by bob on host other at epoch 7", factory.ErrDriverHeld), false},
		{"epoch fenced", fmt.Errorf("%w (%w): the driver lease is at epoch 8", factory.ErrFenced, factory.ErrDriverFenced), false},
		// Review of d590ab1f, finding 7: a hub that sheds the renewal is
		// busy, and answering.
		{"hub busy", busyHub(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := ownerRequestsFactory(t)
			d, clock, log := stoppedDriver(t, f, func() error { return nil })
			d.Factory = erringLeaseLedger{Ledger: f, err: tc.err}
			d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
			d.Tick = time.Nanosecond
			start := clock.now()
			for clock.now().Sub(start) < StoppedHubSilence+30*time.Second {
				if ok, err := d.reachable(context.Background()); !ok || err != nil {
					t.Fatalf("AC1: a hub whose reads answer is unreachable: %v", err)
				}
				s, err := f.Snapshot()
				if err != nil {
					t.Fatal(err)
				}
				d.lead(s)
				d.watchStopped()
				clock.pass(5 * time.Second)
			}
			sp := StoppedSpellIn(d.runtime())
			if stopped := sp != nil && slices.Contains(sp.Causes, factory.StoppedHubSilent); stopped != tc.stopped {
				t.Fatalf("AC1: after %v the factory shows stopped=%v, want %v: %+v\n%s", tc.err, stopped, tc.stopped, sp, log)
			}
		})
	}
}

func TestAC4ACommandFailureClearsOnceTheHubAnswersProbesWithoutALeaseCommandToProveIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		once bool
	}{{"no driver lease", false}, {"one pass", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := ownerRequestsFactory(t)
			timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
			var down atomic.Bool
			down.Store(true)
			d, clock, log := stoppedDriver(t, f, func() error {
				if down.Load() {
					return timeout
				}
				return nil
			})
			if tc.once {
				d.Once = true
				d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
			}
			start := clock.now()
			for clock.now().Sub(start) < StoppedHubSilence+time.Minute {
				_, _ = d.reachable(context.Background())
				d.noteHub(timeout)
				d.watchStopped()
				clock.pass(5 * time.Second)
			}
			if sp := StoppedSpellIn(d.runtime()); sp == nil || !slices.Contains(sp.Causes, factory.StoppedHubSilent) {
				t.Fatalf("AC1: failing hub commands did not stop the factory: %+v\n%s", sp, log)
			}
			down.Store(false)
			recovered := clock.now()
			for StoppedSpellIn(d.runtime()) != nil {
				if clock.now().Sub(recovered) > StoppedClearAfter+2*time.Minute {
					t.Fatalf("AC4: the banner stays %s after the hub answers again\n%s", clock.now().Sub(recovered), log)
				}
				_, _ = d.reachable(context.Background())
				d.watchStopped()
				clock.pass(5 * time.Second)
			}
			if ev := spellEvents(t, f); len(ev) != 1 {
				t.Fatalf("AC4: %d spells recorded once the hub answers again, want 1", len(ev))
			}
		})
	}
}

func TestAC1AC4AProbeThatTimesOutOnceThenAnswersWhileNoLeaseCommandRunsNeverStopsTheFactory(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	var probes atomic.Int64
	d, clock, log := stoppedDriver(t, f, func() error {
		if probes.Add(1) == 1 {
			return timeout
		}
		return nil
	})
	d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
	start := clock.now()
	for clock.now().Sub(start) < StoppedHubSilence+StoppedRequestAfter+time.Minute {
		_ = d.Sweep(context.Background())
		if sp := StoppedSpellIn(d.runtime()); sp != nil {
			t.Fatalf("AC1: one probe timeout with the hub answering since shows the factory stopped at %s: %+v\n%s", clock.now().Sub(start), sp, log)
		}
		clock.pass(15 * time.Second)
	}
	if probes.Load() < 3 {
		t.Fatalf("the hub was probed %d times", probes.Load())
	}
	if reqs := stoppedRequests(t, f); len(reqs) != 0 {
		t.Fatalf("AC2: %d requests raised for a hub that answers", len(reqs))
	}
}

func TestAC1AC4TheDriverReReportsOnlyWhenASpellStartsGetsItsRequestOrEnds(t *testing.T) {
	f := ownerRequestsFactory(t)
	timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	var down atomic.Bool
	d, clock, log := stoppedDriver(t, f, func() error {
		if down.Load() {
			return timeout
		}
		return nil
	})
	mark := clock.now().Add(-time.Second)
	pass := func() (reset bool, sp *factory.StoppedSpell) {
		d.mu.Lock()
		d.reported = mark
		d.mu.Unlock()
		_, _ = d.reachable(context.Background())
		d.watchStopped()
		d.mu.Lock()
		reset = d.reported.IsZero()
		d.mu.Unlock()
		return reset, StoppedSpellIn(d.runtime())
	}
	if reset, _ := pass(); reset {
		t.Fatal("AC1: the first runtime write reset the driver's once-a-minute report")
	}
	down.Store(true)
	var prev *factory.StoppedSpell
	var resets []string
	reasonChanged, ended := false, false
	start := clock.now()
	for !ended {
		if clock.now().Sub(start) > StoppedHubSilence+StoppedRequestAfter+StoppedClearAfter+5*time.Minute {
			t.Fatalf("the spell never ran its course; resets %v\n%s", resets, log)
		}
		if prev != nil && prev.Request != "" {
			down.Store(false)
		}
		reset, sp := pass()
		var want string
		switch {
		case prev == nil && sp != nil:
			want = "start"
		case prev != nil && sp == nil:
			want, ended = "end", true
		case prev != nil && sp.Request != prev.Request:
			want = "request"
		case prev != nil && sp.Reason != prev.Reason:
			reasonChanged = true
		}
		if reset != (want != "") {
			t.Fatalf("AC1: at %s the report reset is %v, want a reset only at a spell's start, request or end (%q)", clock.now().Sub(start), reset, want)
		}
		if reset {
			resets = append(resets, want)
		}
		prev = sp
		clock.pass(5 * time.Second)
	}
	if !slices.Equal(resets, []string{"start", "request", "end"}) {
		t.Fatalf("AC1: the report reset at %v, want start, request and end", resets)
	}
	if !reasonChanged {
		t.Fatal("AC1: the spell's reason never changed, so routine updates went untested")
	}
}

func TestAC1AJoinedDriverHoldingItsLeaseStopsTheFactoryWhenItsSessionCommandsTimeOutWhileReadsAnswer(t *testing.T) {
	f := ownerRequestsFactory(t)
	timeout := fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
	d, clock, log := stoppedDriver(t, f, func() error { return nil })
	d.AtEpoch = func(n uint64) Ledger { return f.AtDriverEpoch(n) }
	d.Tick = time.Hour
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !d.lead(s) {
		t.Fatalf("the driver did not claim its lease\n%s", log)
	}
	start := clock.now()
	var shown time.Time
	for clock.now().Sub(start) < StoppedHubSilence+time.Minute && shown.IsZero() {
		if ok, err := d.reachable(context.Background()); !ok || err != nil {
			t.Fatalf("AC1: a hub whose reads answer is unreachable: %v", err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if !d.lead(s) {
			t.Fatal("AC1: a driver whose lease is fresh stopped leading")
		}
		if clock.now().Sub(start)%(30*time.Second) == 0 {
			d.noteHub(timeout)
		}
		d.watchStopped()
		if sp := StoppedSpellIn(d.runtime()); sp != nil && slices.Contains(sp.Causes, factory.StoppedHubSilent) {
			shown = clock.now()
		}
		clock.pass(5 * time.Second)
	}
	if shown.IsZero() || shown.Sub(start) > StoppedHubSilence+15*time.Second {
		t.Fatalf("AC1: session commands timing out under a held lease while reads answer showed no stop within %s (shown at %s)\n%s", StoppedHubSilence+15*time.Second, shown.Sub(start), log)
	}
}
