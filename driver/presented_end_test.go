package driver

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

type exitedSessions struct {
	t *testing.T
	f *factory.Factory
}

func newExitedSessions(t *testing.T) *exitedSessions {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	applyProcess(t, f, reconcileProcess(3), revA)
	return &exitedSessions{t: t, f: f}
}

func (x *exitedSessions) exitedGroup() int {
	x.t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		x.t.Fatal(err)
	}
	return cmd.ProcessState.Pid()
}

func (x *exitedSessions) launched(title string) (string, uint64) {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	it, err := x.f.Claim("dev", factory.Claim{Item: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	group := x.exitedGroup()
	run := factory.Run{Session: r.ID + "-1", Launcher: "headless", Group: group}
	if err := x.f.RecordLaunch(r.ID, n, run, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.SetRunState(r.ID, n, factory.RunLive, group, "launched"); err != nil {
		t.Fatal(err)
	}
	return r.ID, n
}

func (x *exitedSessions) present(id string, n uint64) {
	t := x.t
	t.Helper()
	for _, step := range []func() error{
		func() error { return x.f.RecordWorktree("dev", id, n, "story/"+id, revA) },
		func() error { return x.f.Push("dev", id, n, "", revC) },
		func() error { return x.f.PushConfirmed("dev", id, n, revC) },
		func() error { _, err := x.f.Present("dev", id, n, revC); return err },
		func() error { s, _ := x.f.Snapshot(); return x.f.AdvanceUngated(s, id) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
}

func (x *exitedSessions) sweep(d *Driver, now time.Time) *factory.State {
	x.t.Helper()
	s, err := x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	d.settleStale(x.t.Context(), s, now.UnixMilli())
	s, err = x.f.Snapshot()
	if err != nil {
		x.t.Fatal(err)
	}
	return s
}

func endedWhy(t *testing.T, s *factory.State, id string, epoch uint64) []string {
	t.Helper()
	var whys []string
	for _, e := range s.ItemEvents(id) {
		if e.Operation != factory.OpRunState || e.Epoch != epoch {
			continue
		}
		var ev struct{ State, Why string }
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.State == factory.RunStopped {
			whys = append(whys, ev.Why)
		}
	}
	return whys
}

func TestAC1AC3ASessionThatPresentedAndExitedIsRecordedEndedAsPresentedAtItsRevision(t *testing.T) {
	x := newExitedSessions(t)
	id, n := x.launched("Present and exit")
	x.present(id, n)
	if it, _ := x.f.Snapshot(); it.Items[id].Lease != nil || it.Items[id].Run.State != factory.RunLive {
		t.Fatalf("AC1: the presented session is not left running without a lease: %+v %+v", it.Items[id].Lease, it.Items[id].Run)
	}
	var log strings.Builder
	d := &Driver{Factory: x.f, Log: &log}
	s := x.sweep(d, time.Now())

	whys := endedWhy(t, s, id, n)
	if len(whys) != 1 {
		t.Fatalf("AC1: the presented session was recorded ended %d times (%q), want once\n%s", len(whys), whys, log.String())
	}
	if !strings.HasPrefix(whys[0], "presented") || !strings.Contains(whys[0], short(revC)) {
		t.Errorf("AC1: recorded ended as %q, want presented at %s", whys[0], short(revC))
	}
	if r := s.Items[id].Run; r.State != factory.RunStopped {
		t.Errorf("AC1: the session is %s, want stopped", r.State)
	}

	if strings.Contains(log.String(), "lapsed") || strings.Contains(whys[0], "lapsed") || strings.Contains(whys[0], "absent") {
		t.Errorf("AC3: the watch line or ledger reports a lapse for a presented session:\n%s\n%q", log.String(), whys[0])
	}
	if !strings.Contains(log.String(), "recorded ended (presented") {
		t.Errorf("AC3: the watch line does not report the presentation:\n%s", log.String())
	}
	status, err := json.Marshal(frame.Build(s, frame.Settings{Now: time.Now()}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(status), "lapsed") {
		t.Errorf("AC3: satelle status reports a lapse: %s", status)
	}

	again := x.sweep(d, time.Now())
	if got := endedWhy(t, again, id, n); len(got) != 1 {
		t.Errorf("AC1: a later sweep recorded the presented session ended again: %q", got)
	}
}

func TestAC2ASessionGoneWithoutAPresentationIsRecordedAbsentOnceItsLeaseLapses(t *testing.T) {
	x := newExitedSessions(t)
	id, n := x.launched("Exit without presenting")
	var log strings.Builder
	d := &Driver{Factory: x.f, Log: &log}

	if whys := endedWhy(t, x.sweep(d, time.Now()), id, n); len(whys) != 0 {
		t.Fatalf("AC2: a session under a live lease was recorded ended: %q", whys)
	}
	lapsed := time.Now().Add(2 * factory.LeaseSeconds * time.Second)
	whys := endedWhy(t, x.sweep(d, lapsed), id, n)
	if len(whys) != 1 || whys[0] != "absent: its lease lapsed and no process of it remains on this host" {
		t.Fatalf("AC2: recorded ended as %q, want absent with a lapsed lease\n%s", whys, log.String())
	}
	if !strings.Contains(log.String(), "recorded ended (absent: its lease lapsed") {
		t.Errorf("AC2: the watch line does not report the lapse:\n%s", log.String())
	}
}
