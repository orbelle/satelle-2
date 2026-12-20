package driver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

type unreadLaunchLedger struct {
	Ledger
}

func (l unreadLaunchLedger) RecordLaunch(id string, epoch uint64, run factory.Run, evidence any) error {
	if err := l.Ledger.RecordLaunch(id, epoch, run, evidence); err != nil {
		return err
	}
	return &hub.AcceptedError{Op: factory.OpLaunch, Seq: 39819, Err: fmt.Errorf("%w: Get /v1/events?after=39817: %w", hub.ErrUnreachable, context.DeadlineExceeded)}
}

func claimedForLaunch(t *testing.T) (*factory.Factory, *fakeClock, string, uint64) {
	t.Helper()
	clock := &fakeClock{at: time.Date(2026, 12, 20, 3, 4, 33, 0, time.UTC)}
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	f.Clock = clock.now
	for _, p := range []struct {
		name, role string
	}{{"claude", "developer"}, {"driver-a", factory.DriverRole}} {
		if err := f.AddPrincipal("bob", p.name, kernel.Principal{Roles: []string{p.role}}); err != nil {
			t.Fatal(err)
		}
	}
	applyProcess(t, f, reconcileProcess(3), revA)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Slow hub", Body: "## Intent\nlaunch\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	it, err := f.Claim("driver-a", factory.Claim{Item: r.ID, For: "claude", Selection: `{"chosen":"claude"}`})
	if err != nil {
		t.Fatal(err)
	}
	return f, clock, r.ID, it.Lease.Epoch
}

func claims(t *testing.T, f *factory.Factory, id string) int {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range s.ItemEvents(id) {
		if e.Operation == factory.OpClaim {
			n++
		}
	}
	return n
}

func TestAC1AC3AnAcceptedLaunchWhoseReadTimesOutStartsUnderTheSameClaimOnceTheReadIsRetried(t *testing.T) {
	f, _, id, epoch := claimedForLaunch(t)
	var pulls atomic.Int32
	log := &bytes.Buffer{}
	d := &Driver{Control: t.TempDir(), Factory: unreadLaunchLedger{f}, Log: log, Tick: 10 * time.Millisecond, Pull: func(context.Context) error {
		if pulls.Add(1) < 3 {
			return fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded)
		}
		return nil
	}}
	k := &keeper{gone: make(chan struct{})}
	dir := t.TempDir()
	testutil.Reap(t, dir)
	worked := filepath.Join(dir, "worked")
	plan := Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "touch " + worked}}
	record := func(Plan) error {
		return d.recordLaunch(context.Background(), k, id, epoch, func() error {
			return d.Factory.RecordLaunch(id, epoch, factory.Run{Session: id + "-1", Launcher: kernel.Headless, Dir: dir}, nil)
		})
	}
	p, _, out, err := launch(context.Background(), plan, nil, dir, nil, os.Stderr, record, noRegister)
	if err != nil || out != started {
		t.Fatalf("AC1: the accepted launch did not start: %v %v\n%s", out, err, log)
	}
	<-p.exited
	if _, err := os.Stat(worked); err != nil {
		t.Fatalf("AC1: the session did not run: %v", err)
	}
	if n := pulls.Load(); n != 3 {
		t.Fatalf("AC1: the read was tried %d times, want it retried until it answered (3)", n)
	}
	if n := claims(t, f, id); n != 1 {
		t.Fatalf("AC1: %d claims, want the one claim the launch was accepted under", n)
	}
	s, _ := f.Snapshot()
	if it := s.Items[id]; it.Lease == nil || it.Lease.Epoch != epoch || it.Run == nil || it.Run.Epoch != epoch {
		t.Fatalf("AC1: the session is not under the accepted launch's epoch %d: %+v", epoch, it)
	}
	text := log.String()
	if !strings.Contains(text, "the session is waiting for the hub") {
		t.Fatalf("AC3: the log does not say the session waits for the hub:\n%s", text)
	}
	if strings.Contains(text, "could not start") {
		t.Fatalf("AC3: the log says the session could not start:\n%s", text)
	}
}

func TestAC2AnAcceptedLaunchTheHostGaveUpOnIsRecordedNotStartedNotAbsent(t *testing.T) {
	f, clock, id, epoch := claimedForLaunch(t)
	log := &bytes.Buffer{}
	d := &Driver{Control: t.TempDir(), Factory: unreadLaunchLedger{f}, Log: log, Clock: clock.now, Tick: 10 * time.Millisecond, Host: "nuc",
		Pull: func(context.Context) error { return fmt.Errorf("%w: %w", hub.ErrUnreachable, context.DeadlineExceeded) }}
	k := &keeper{gone: make(chan struct{})}
	go func() { time.Sleep(50 * time.Millisecond); close(k.gone) }()
	err := d.recordLaunch(context.Background(), k, id, epoch, func() error {
		return d.Factory.RecordLaunch(id, epoch, factory.Run{Session: id + "-1", Launcher: kernel.Headless, Driver: d.id()}, nil)
	})
	if !hub.AcceptedUnread(err) {
		t.Fatalf("AC2: giving up returned %v, want the accepted launch's unread error", err)
	}
	var causes []string
	d.gaveUpOnHub(context.Background(), k, id, epoch, err, func(cause, why string, _ map[string]any) { causes = append(causes, cause) })
	if len(causes) != 1 || causes[0] != factory.LapseExpired {
		t.Fatalf("AC2: the lease that ended while the session waited settled as %v", causes)
	}
	clock.pass(factory.LeaseSeconds*time.Second + time.Minute)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	d.settleStale(context.Background(), s, clock.now().UnixMilli())
	s, _ = f.Snapshot()
	if r := s.Items[id].Run; r == nil || r.State != factory.RunStopped {
		t.Fatalf("AC2: the session is not recorded stopped: %+v", r)
	}
	var whys []string
	for _, e := range s.ItemEvents(id) {
		if e.Operation == factory.OpRunState {
			whys = append(whys, e.Evidence)
		}
	}
	joined := strings.Join(whys, "\n")
	if !strings.Contains(joined, notStartedUnread) {
		t.Fatalf("AC2: the session is not recorded as not started:\n%s", joined)
	}
	if strings.Contains(joined, "absent") || strings.Contains(log.String(), "absent") {
		t.Fatalf("AC2: the session is recorded absent with a lapsed lease:\n%s\n%s", joined, log)
	}
}
