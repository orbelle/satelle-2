package replica

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/pool"
)

type driverLedger interface {
	Snapshot() (*factory.State, error)
	PutBlob(data []byte) (string, error)
	Claim(actor string, c factory.Claim) (*factory.Item, error)
	Renew(actor, id string, epoch uint64) (*factory.Item, error)
	Release(actor, id string, epoch uint64) error
	RecordWorktree(actor, id string, epoch uint64, branch, base string) error
	RecordLaunch(id string, epoch uint64, run factory.Run, evidence any) error
	SetRunState(id string, epoch uint64, state string, group int, why string) (bool, error)
	AdoptRun(id string, epoch uint64, driver, why string) error
	Lapse(id string, epoch uint64, cause string, redispatch int, evidence map[string]any) (bool, error)
	LapseUnavailable(id string, epoch uint64, u factory.Unavailable, decl kernel.Unavailability, evidence map[string]any) (factory.Unavailable, error)
	DriverWait(id, station, cause string) (bool, error)
	DriverWaitQuota(id, station, why, reset string) (bool, error)
	DriverHold(id, station, cause string) (bool, error)
	LaunchHold(id, station, why string, detail map[string]any) (bool, error)
	ReleaseLaunchHold(id, why string) (bool, error)
	AdvanceUngated(before *factory.State, id string) error
}

var (
	_ driverLedger = (*factory.Factory)(nil)
	_ driverLedger = (*Store)(nil)
)

var base = strings.Repeat("b", 40)

type drivenLedger struct {
	f   *factory.Factory
	now *atomic.Int64
	id  string
}

func newDrivenLedger(t *testing.T) *drivenLedger {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	check(t, err)
	for name, roles := range map[string][]string{
		"driver": {factory.DriverRole}, "driver2": {factory.DriverRole}, "both": {factory.DriverRole, "developer"}, "agent": {"developer"}, "lazy": {"worker"},
	} {
		check(t, f.AddPrincipal("bob", name, kernel.Principal{Roles: roles}))
	}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	})
	check(t, err)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "driven"})
	check(t, err)
	_, err = f.ConfirmStory("bob", r.ID)
	check(t, err)
	x := &drivenLedger{f: f, now: &atomic.Int64{}, id: r.ID}
	x.now.Store(time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC).UnixMilli())
	f.Clock = func() time.Time { return time.UnixMilli(x.now.Load()) }
	return x
}

func (x *drivenLedger) serve(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(hub.NewHandler(x.f))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (x *drivenLedger) ops(t *testing.T, after uint64) []string {
	t.Helper()
	s, err := x.f.Snapshot()
	check(t, err)
	var out []string
	for _, e := range s.Events[after:] {
		out = append(out, e.Operation)
	}
	return out
}

func (x *drivenLedger) item(t *testing.T) *factory.Item {
	t.Helper()
	s, err := x.f.Snapshot()
	check(t, err)
	return s.Items[x.id]
}

func head(t *testing.T, f *factory.Factory) uint64 {
	t.Helper()
	s, err := f.Snapshot()
	check(t, err)
	return s.Sequence
}

func status(err error) int {
	var re pool.RemoteError
	if errors.As(err, &re) {
		return re.StatusCode
	}
	return 0
}

func drive(t *testing.T, l driverLedger, x *drivenLedger) {
	t.Helper()
	claimed, err := l.Claim("agent", factory.Claim{Item: x.id, Selection: `{"agent":"agent","rule":"first"}`})
	check(t, err)
	e := claimed.Epoch
	check(t, l.RecordWorktree("agent", x.id, e, "story/"+x.id, base))
	prompt, err := l.PutBlob([]byte("the brief"))
	check(t, err)
	check(t, l.RecordLaunch(x.id, e, factory.Run{Session: "s1", Launcher: "child", Dir: "/w", Driver: "nuc:1:t"},
		map[string]any{"agent": "agent", "prompt": prompt}))
	if _, err := l.SetRunState(x.id, e, factory.RunLive, 4242, ""); err != nil {
		t.Fatal(err)
	}
	check(t, l.AdoptRun(x.id, e, "nuc:2:t", "restarted"))
	if _, err := l.Renew("agent", x.id, e); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetRunState(x.id, e, factory.RunStopped, 0, "gone"); err != nil {
		t.Fatal(err)
	}
	x.now.Add(301_000)
	if _, err := l.Lapse(x.id, e, factory.LapseExpired, 2, map[string]any{"why": "expired"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DriverWait(x.id, "code", "no agent yet"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DriverWaitQuota(x.id, "code", "every agent is cooling", "2026-12-17T12:00:00Z"); err != nil {
		t.Fatal(err)
	}
	claimed, err = l.Claim("agent", factory.Claim{Item: x.id, Selection: `{"agent":"agent","rule":"again"}`})
	check(t, err)
	output, err := l.PutBlob([]byte("You have hit your usage limit"))
	check(t, err)
	u, err := l.LapseUnavailable(x.id, claimed.Epoch, factory.Unavailable{Agent: "agent", Cause: kernel.CauseQuota, Output: output, Exit: 1},
		kernel.Unavailability{}, map[string]any{"why": "usage limit"})
	check(t, err)
	if u.Until == "" || u.Role != "performer" {
		t.Fatalf("unavailable record: %+v", u)
	}
	if _, err := l.LaunchHold(x.id, "code", "launch failed", map[string]any{"output": output}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReleaseLaunchHold(x.id, "the agent's executable changed"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DriverHold(x.id, "code", "not built"); err != nil {
		t.Fatal(err)
	}
}

func TestAC2AC3JoinedDriverRecordsWhatALocalDriverRecords(t *testing.T) {
	local, remote := newDrivenLedger(t), newDrivenLedger(t)
	url := remote.serve(t)
	d := join(t, remote.f, url, "driver")
	d.Origin.Host = "nuc"
	from, fromRemote := head(t, local.f), head(t, remote.f)
	drive(t, local.f, local)
	drive(t, d, remote)
	want, got := local.ops(t, from), remote.ops(t, fromRemote)
	if !slices.Equal(want, got) {
		t.Fatalf("a joined driver recorded\n%v\na local driver\n%v", got, want)
	}
	for _, op := range []string{factory.OpSelected, factory.OpClaim, factory.OpWorktree, factory.OpLaunch, factory.OpRunState,
		factory.OpLapse, factory.OpUnavailable, factory.OpHold} {
		if !slices.Contains(got, op) {
			t.Fatalf("%s missing from %v", op, got)
		}
	}
	if it := remote.item(t); it.Hold == nil || it.Hold.Evidence != "not built" {
		t.Fatalf("driver.hold at the hub: %+v", it.Hold)
	}
}

func TestAC3ClaimCarriesTheSelectionAndThePrincipalItIsFor(t *testing.T) {
	x := newDrivenLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	d.Origin.Host = "nuc-driver"
	from := head(t, x.f)
	claimed, err := d.Claim("agent", factory.Claim{Item: x.id, Selection: `{"agent":"agent"}`})
	check(t, err)
	l := claimed.Lease
	if l.Owner != "agent" || l.Dispatcher != "driver" || l.Host != "nuc-driver" || !l.Dispatched {
		t.Fatalf("dispatched lease: %+v", l)
	}
	s, err := x.f.Snapshot()
	check(t, err)
	evs := s.Events[from:]
	if len(evs) != 2 || evs[0].Operation != factory.OpSelected || evs[0].Evidence != `{"agent":"agent"}` ||
		evs[1].Operation != factory.OpClaim || evs[1].Actor != "driver" || !strings.Contains(evs[1].Evidence, `"for":"agent"`) {
		t.Fatalf("claim events: %+v", evs)
	}
	check(t, d.RecordLaunch(x.id, claimed.Epoch, factory.Run{Session: "s1", Launcher: "child"}, map[string]any{"agent": "agent"}))
	if wrote, err := d.SetRunState(x.id, claimed.Epoch, factory.RunLive, 77, ""); err != nil || !wrote {
		t.Fatalf("dispatched session.state: %v %v", wrote, err)
	}
	if r := x.item(t).Run; r == nil || r.State != factory.RunLive || r.Group != 77 || r.Dispatcher != "driver" || r.Interactive {
		t.Fatalf("dispatched run: %+v", r)
	}
}

func TestAC4DriverActsOnTheLeasesItDispatchedOnly(t *testing.T) {
	x := newDrivenLedger(t)
	url := x.serve(t)
	d, d2 := join(t, x.f, url, "driver"), join(t, x.f, url, "driver2")
	if _, err := d.Claim("lazy", factory.Claim{Item: x.id, Selection: "{}"}); err == nil || !strings.Contains(err.Error(), "lacks role developer") {
		t.Fatalf("claim for a principal without the station's role: %v", err)
	}
	if _, err := d.Claim("ghost", factory.Claim{Item: x.id, Selection: "{}"}); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("claim for an undeclared principal: %v", err)
	}
	claimed, err := d.Claim("agent", factory.Claim{Item: x.id, Selection: "{}"})
	check(t, err)
	e := claimed.Epoch
	check(t, d2.Sync(t.Context(), false))
	refused := func(what string, err error) {
		t.Helper()
		if status(err) != 409 || !strings.Contains(err.Error(), factory.ErrFenced.Error()) {
			t.Fatalf("%s on a lease driver2 did not dispatch: %v", what, err)
		}
	}
	_, err = d2.Renew("agent", x.id, e)
	refused("renew", err)
	refused("worktree", d2.RecordWorktree("agent", x.id, e, "story/"+x.id, base))
	refused("session.launch", d2.RecordLaunch(x.id, e, factory.Run{Session: "s"}, map[string]any{}))
	refused("release", d2.Release("agent", x.id, e))

	if _, err := d.Renew("agent", x.id, e); err != nil {
		t.Fatalf("renew by the dispatcher: %v", err)
	}
	check(t, d.RecordWorktree("agent", x.id, e, "story/"+x.id, base))
	check(t, d.RecordLaunch(x.id, e, factory.Run{Session: "s"}, map[string]any{}))
	_, err = d2.SetRunState(x.id, e, factory.RunLive, 9, "")
	refused("session.state", err)
	if _, err := d.SetRunState(x.id, e, factory.RunStopped, 0, "gone"); err != nil {
		t.Fatalf("session.state by the dispatcher: %v", err)
	}
	check(t, d.Release("agent", x.id, e))
	_, err = d.Renew("agent", x.id, e)
	refused("renew after release", err)
	refused("release after release", d.Release("agent", x.id, e))

	orphan := hub.Command{Op: "lease.orphan", Item: x.id, Epoch: e, Revision: base, Branch: "orphan/" + x.id}
	c2, err := d2.remote.client()
	check(t, err)
	if _, err := c2.Command(context.Background(), orphan); err == nil {
		t.Fatal("lease.orphan by a driver that did not dispatch the lease")
	}
	c, err := d.remote.client()
	check(t, err)
	if _, err := c.Command(context.Background(), orphan); err != nil {
		t.Fatalf("lease.orphan by the dispatcher: %v", err)
	}
}

func TestAC4DispatchedLaunchNeedsTheLeaseTheCallerDispatched(t *testing.T) {
	x := newDrivenLedger(t)
	url := x.serve(t)
	d, both := join(t, x.f, url, "driver"), join(t, x.f, url, "both")
	claimed, err := d.Claim("both", factory.Claim{Item: x.id, Selection: "{}"})
	check(t, err)
	check(t, both.Sync(t.Context(), false))
	err = both.RecordLaunch(x.id, claimed.Epoch, factory.Run{Session: "s"}, map[string]any{})
	if status(err) != 409 || !strings.Contains(err.Error(), factory.ErrFenced.Error()) {
		t.Fatalf("dispatched session.launch by the lease's owner, not its dispatcher: %v", err)
	}
	if r := x.item(t).Run; r != nil {
		t.Fatalf("a run recorded for a launch the hub refused: %+v", r)
	}
	check(t, d.Release("both", x.id, claimed.Epoch))

	own, err := both.Claim("both", factory.Claim{Item: x.id})
	check(t, err)
	if own.Lease.Dispatcher != "" {
		t.Fatalf("an undispatched lease: %+v", own.Lease)
	}
	err = both.RecordLaunch(x.id, own.Epoch, factory.Run{Session: "s"}, map[string]any{})
	if status(err) != 409 || !strings.Contains(err.Error(), factory.ErrFenced.Error()) {
		t.Fatalf("dispatched session.launch on a lease nobody dispatched: %v", err)
	}
}

func TestAC5PreconditionsTravelAsValuesAndTheHubChecksThem(t *testing.T) {
	x := newDrivenLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	claimed, err := d.Claim("agent", factory.Claim{Item: x.id, Selection: "{}"})
	check(t, err)
	e, tip := claimed.Epoch, strings.Repeat("c", 40)
	check(t, d.RecordWorktree("agent", x.id, e, "story/"+x.id, base))
	check(t, x.f.Push("agent", x.id, e, "", tip))
	check(t, x.f.PushConfirmed("agent", x.id, e, tip))
	_, err = x.f.Present("agent", x.id, e, tip)
	check(t, err)
	check(t, d.Sync(t.Context(), false))
	before, err := d.Snapshot()
	check(t, err)
	pre := factory.PreconditionOf(before, x.id)
	if pre.Epoch != e || pre.Presented != tip || pre.Policy != strings.Repeat("a", 40) || pre.Item == "" {
		t.Fatalf("precondition values: %+v", pre)
	}
	if _, err := x.f.DriverWait(x.id, "code", "changed meanwhile"); err != nil {
		t.Fatal(err)
	}
	err = d.AdvanceUngated(before, x.id)
	if status(err) != 409 || !strings.Contains(err.Error(), "check inputs changed") {
		t.Fatalf("a stale precondition at the hub: %v", err)
	}
	if err := x.f.AdvanceUngated(before, x.id); err == nil || !strings.Contains(err.Error(), "check inputs changed") {
		t.Fatalf("the same stale precondition locally: %v", err)
	}
	check(t, d.Sync(t.Context(), false))
	fresh, err := d.Snapshot()
	check(t, err)
	check(t, d.AdvanceUngated(fresh, x.id))
	if it := x.item(t); it.Station != "done" || !it.Done {
		t.Fatalf("advanced: %s %v", it.Station, it.Done)
	}
}

func TestAC7ALapseIsSeenByTheOtherReplicaAndFencedWhenSentAgain(t *testing.T) {
	x := newDrivenLedger(t)
	url := x.serve(t)
	d, d2 := join(t, x.f, url, "driver"), join(t, x.f, url, "driver2")
	claimed, err := d.Claim("agent", factory.Claim{Item: x.id, Selection: "{}"})
	check(t, err)
	e := claimed.Epoch
	x.now.Add(301_000)
	if _, err := d.Lapse(x.id, e, factory.LapseExpired, 1, nil); err != nil {
		t.Fatal(err)
	}
	check(t, d2.Sync(t.Context(), false))
	s, err := d2.Snapshot()
	check(t, err)
	events := s.ItemEvents(x.id)
	last := events[len(events)-1]
	if seq, _ := s.Head(); last.Sequence != seq || last.Operation != factory.OpLapse || last.Subject != x.id || last.Epoch != e || s.Items[x.id].Lease != nil {
		t.Fatalf("driver2's pull: %+v", last)
	}
	for _, r := range []*Store{d2, d} {
		_, err := r.Lapse(x.id, e, factory.LapseExpired, 1, nil)
		if status(err) != 409 || !strings.Contains(err.Error(), factory.ErrFenced.Error()) {
			t.Fatalf("lapse of %s at %d again by %s: %v", x.id, e, r.Principal, err)
		}
	}
}

func TestAC8ReplicaUploadsEvidenceBeforeTheCommandNamesIt(t *testing.T) {
	x := newDrivenLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	output := []byte("exec: claude: not found")
	sum, err := d.PutBlob(output)
	check(t, err)
	if got, err := x.f.Blob(sum); err != nil || string(got) != string(output) {
		t.Fatalf("the hub holds the evidence before the command: %q %v", got, err)
	}
	unheld := factory.BlobDigest([]byte("never uploaded"))
	_, err = d.LaunchHold(x.id, "code", "launch failed", map[string]any{"output": unheld})
	if status(err) != 409 || !strings.Contains(err.Error(), "does not hold") {
		t.Fatalf("a command naming a blob the hub does not hold: %v", err)
	}
	if wrote, err := d.LaunchHold(x.id, "code", "launch failed", map[string]any{"output": sum}); err != nil || !wrote {
		t.Fatalf("launch hold naming uploaded evidence: %v %v", wrote, err)
	}
	if h := x.item(t).Hold; h == nil || !strings.Contains(h.Evidence, sum) {
		t.Fatalf("hold: %+v", h)
	}
	if got, err := d.Blob(sum); err != nil || string(got) != string(output) {
		t.Fatalf("blob read back through the replica: %q %v", got, err)
	}
}

func TestAC1AJoinedDriverWithNothingPendingAppliesNothing(t *testing.T) {
	x := newDrivenLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	if _, err := d.ApplyPending(nil); !errors.Is(err, factory.ErrNoPendingApply) {
		t.Fatalf("pending apply from a joined driver with nothing pending: %v", err)
	}
	if d.Now().IsZero() {
		t.Fatal("no clock")
	}
}

func TestAC2JoinedDriverRecordsItsSelfUpdateAtTheHub(t *testing.T) {
	x := newDrivenLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	s, err := x.f.Snapshot()
	check(t, err)
	after := uint64(len(s.Events))
	check(t, d.RecordDriverUpdated(factory.DriverUpdated{From: "v2.1.0", To: "v2.1.1", Path: "/usr/local/bin/satelle"}))
	if ops := x.ops(t, after); !slices.Equal(ops, []string{factory.OpDriverUpdated}) {
		t.Fatalf("driver.updated from a joined driver: %v", ops)
	}
	s, err = x.f.Snapshot()
	check(t, err)
	e := s.Events[len(s.Events)-1]
	var u factory.DriverUpdated
	check(t, json.Unmarshal([]byte(e.Evidence), &u))
	if u.From != "v2.1.0" || u.To != "v2.1.1" || u.Host == "" {
		t.Fatalf("driver.updated evidence at the hub: %+v", u)
	}
	lazy := join(t, x.f, x.serve(t), "lazy")
	if err := lazy.RecordDriverUpdated(factory.DriverUpdated{From: "v2.1.0", To: "v2.1.1"}); err == nil || !strings.Contains(err.Error(), "driver") {
		t.Fatalf("driver.updated without role driver: %v", err)
	}
}

func TestAC3JoinedDriverRecordsAFailedCheckRunOnceAtTheHub(t *testing.T) {
	x := newDrivenLedger(t)
	d := join(t, x.f, x.serve(t), "driver")
	s, err := x.f.Snapshot()
	check(t, err)
	after := uint64(len(s.Events))
	run := factory.CheckRun{Member: "app", Workflow: "Native platform checks", Branch: "story/x", Pull: 4, Run: 88, Attempt: 1,
		Conclusion: "failure", Failing: []string{"TestA"}}
	for range 2 {
		if _, err := d.RecordCheckRun(run); err != nil {
			t.Fatal(err)
		}
	}
	if ops := x.ops(t, after); !slices.Equal(ops, []string{factory.OpCheckRun}) {
		t.Fatalf("AC3: check.run from a joined driver: %v", ops)
	}
	s, err = x.f.Snapshot()
	check(t, err)
	if got := s.CheckFailures(); len(got) != 1 || got[0].Run != 88 || got[0].Pull != 4 {
		t.Fatalf("AC3: failures at the hub: %+v", got)
	}
	lazy := join(t, x.f, x.serve(t), "lazy")
	if _, err := lazy.RecordCheckRun(run); err == nil || !strings.Contains(err.Error(), "driver") {
		t.Fatalf("check.run without role driver: %v", err)
	}
}

func reviewedLedger(t *testing.T) (*factory.Factory, []string) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	check(t, err)
	check(t, f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole}}))
	repeat := 2
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Gates: []string{"unit"}, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "test", map[string]kernel.Member{"self": {}}
	proc.Gates = map[string]kernel.Gate{"unit": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "present"}}}}
	proc.Kaizen = &kernel.KaizenSettings{Skill: "kaizen-review", Roster: "kaizen", Repeat: &repeat, Workflow: "test"}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	})
	check(t, err)
	var ids []string
	for _, title := range []string{"reviewed", "failed"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		check(t, err)
		_, err = f.ConfirmStory("bob", r.ID)
		check(t, err)
		s, err := f.Snapshot()
		check(t, err)
		out, err := f.PutBlob([]byte("unit output"))
		check(t, err)
		check(t, f.RecordChecks(s, r.ID, []factory.CheckResult{{Kind: "check", Gate: "unit", Result: "pass", Policy: strings.Repeat("a", 40),
			Output: out, GateDigest: factory.BlobDigest([]byte("unit"))}}))
		ids = append(ids, r.ID)
	}
	s, err := f.Snapshot()
	check(t, err)
	if due := s.ImprovementsDue(); !slices.Equal(due, ids) {
		t.Fatalf("improvement reviews due %v, want %v", due, ids)
	}
	return f, ids
}

func TestAC1AC2JoinedDriverRecordsTheImprovementReviewAtTheHub(t *testing.T) {
	f, ids := reviewedLedger(t)
	x := &drivenLedger{f: f}
	joined := join(t, f, x.serve(t), "driver")
	lease, err := joined.ClaimDriver("", factory.DriverClaim{Host: "machine-a"})
	check(t, err)
	d := joined.AtDriverEpoch(lease.Epoch)
	after := head(t, f)
	wrote, err := d.RecordImprovementWait(ids[0], "timeout", "gemini: slow")
	check(t, err)
	again, err := d.RecordImprovementWait(ids[0], "timeout", "gemini: slow")
	check(t, err)
	if !wrote || again {
		t.Fatalf("AC2: improvement.wait wrote %v then %v", wrote, again)
	}
	output, err := d.PutBlob([]byte(`{"change":false}`))
	check(t, err)
	out, err := d.RecordImprovement(ids[0], factory.ImprovementReport{Agent: "gemini", Family: "google", Output: output})
	check(t, err)
	if out.Outcome != factory.ImprovementNone {
		t.Fatalf("AC1: outcome from the hub %+v", out)
	}
	check(t, d.RecordImprovementFailure(ids[1], factory.ImprovementFailure{Agent: "gemini", Family: "google", Cause: "reply", Reason: "no JSON", Output: output}))
	want := []string{factory.OpImprovementWait, factory.OpImprovementFinding, factory.OpImprovementFailed}
	if ops := x.ops(t, after); !slices.Equal(ops, want) {
		t.Fatalf("improvement review from a joined driver: %v, want %v", ops, want)
	}
	s, err := f.Snapshot()
	check(t, err)
	if due := s.ImprovementsDue(); len(due) != 0 {
		t.Fatalf("AC1: reviews still due %v", due)
	}
	for _, id := range ids {
		if it := s.Items[id]; !it.Done {
			t.Fatalf("AC2: %s is not done: %+v", id, it)
		}
	}
	if _, err := d.RecordImprovement(ids[0], factory.ImprovementReport{Agent: "gemini"}); err == nil {
		t.Fatal("AC1: a second finding was recorded at the hub")
	}
}

func TestApprovalAC10JoinedDriverRecordsThePullRequestAtTheHub(t *testing.T) {
	f, ids := reviewedLedger(t)
	x := &drivenLedger{f: f}
	d := join(t, f, x.serve(t), "driver")
	after := head(t, f)
	body, err := d.PutBlob([]byte("approval record"))
	check(t, err)
	pr := factory.PullRequest{Action: "open", Revision: strings.Repeat("b", 40), Branch: "story/" + ids[0], Approval: 7, Body: body, Output: body}
	check(t, d.RecordPullRequest(ids[0], pr))
	if ops := x.ops(t, after); !slices.Equal(ops, []string{factory.OpPullRequest}) {
		t.Fatalf("pull request from a joined driver: %v", ops)
	}
	s, err := f.Snapshot()
	check(t, err)
	if got := s.PullRequests(ids[0]); len(got) != 1 || got[0] != pr {
		t.Fatalf("hub pull requests: %+v", got)
	}
}
