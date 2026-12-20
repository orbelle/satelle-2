package driver

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

type hubOfCommandSet struct {
	*factory.Factory
	commands int
	down     error
	probes   int
}

func (h *hubOfCommandSet) refuses(op string) error {
	if needs := hub.Needs(op); h.commands < needs {
		return hub.UpgradeError{Op: op, Protocol: 3, Commands: h.commands, Needs: needs, Refusal: "unknown command " + op}
	}
	return nil
}

func (h *hubOfCommandSet) HubAccepts(op string) error {
	h.probes++
	if h.down != nil {
		return h.down
	}
	return h.refuses(op)
}

func (h *hubOfCommandSet) ApplyPending(load factory.PolicySource) (factory.ApplyReport, error) {
	if err := h.refuses(hub.OpApplyPending); err != nil {
		return factory.ApplyReport{}, err
	}
	return h.Factory.ApplyPending(load)
}

func (h *hubOfCommandSet) RaiseApplyStalled(st factory.StalledApply) (string, bool, error) {
	if err := h.refuses(hub.OpApplyStalled); err != nil {
		return "", false, err
	}
	return h.Factory.RaiseApplyStalled(st)
}

func ownerRequests(p kernel.Process) kernel.Process {
	p.RequestDeclarations.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"person-act": {Mode: factory.FactoryStoppedPerson, Role: factory.OwnerRole, Version: 1}}
	return p
}

func stalledStoryAtUnit(t *testing.T) (*factory.Factory, string, factory.PolicySource) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	applyProcess(t, f, ownerRequests(reconcileProcess(3)), revA)
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Upgrade the hub", Body: "## Intent\nupgrade\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	it, err := f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	n := it.Lease.Epoch
	for _, step := range []func() error{
		func() error { return f.RecordWorktree("dev", id, n, "story/"+id, revA) },
		func() error { return f.Push("dev", id, n, "", revC) },
		func() error { return f.PushConfirmed("dev", id, n, revC) },
		func() error { _, err := f.Present("dev", id, n, revC); return err },
		func() error { s, _ := f.Snapshot(); return f.AdvanceUngated(s, id) },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	next := ownerRequests(reconcileProcess(4))
	next.Gates["unit"] = kernel.Gate{Kind: "check", Command: "unit", Mode: kernel.Enforce, Timeout: "6m"}
	source := func(kernel.Authority, string) (kernel.Process, string, error) { return next, revB, nil }
	rep, err := f.ApplyPolicyWhen("bob", factory.ApplyRequest{WhenClear: true}, source)
	if err != nil || rep.Pending == nil || len(rep.Pending.Waits) != 1 || rep.Pending.Waits[0] != id {
		t.Fatalf("when-clear with %s at unit: %+v %v", id, rep.Pending, err)
	}
	return f, id, source
}

func stalledRequests(s *factory.State) []*factory.Item {
	var out []*factory.Item
	for _, it := range s.Items {
		if it.Kind == factory.RequestKind && it.Andon != nil && slices.ContainsFunc(it.Andon.Evidence, func(e string) bool { return strings.Contains(e, factory.ApplyStalledCause) }) {
			out = append(out, it)
		}
	}
	return out
}

func TestAC1APendingApplyTheHubRefusesPausesNoGateRun(t *testing.T) {
	f, id, source := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.CommandSet}
	ledger.commands = hub.Needs(hub.OpApplyPending) - 1
	var log strings.Builder
	d := &Driver{Factory: ledger, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	if d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC1: applied through a hub of command set %d\n%s", ledger.commands, log.String())
	}
	s, _ := f.Snapshot()
	if s.Pending == nil {
		t.Fatalf("AC1: the refused apply was dropped\n%s", log.String())
	}
	if d.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC1: the unit run of %s is paused for an apply the hub refuses\n%s", id, log.String())
	}
	if w := s.Items[id].CheckWait; w != nil {
		t.Fatalf("AC1: %s waits %+v", id, w)
	}
}

func TestAC1APendingApplyWhoseApplicationFailsPausesNoGateRun(t *testing.T) {
	f, id, _ := stalledStoryAtUnit(t)
	var log strings.Builder
	broken := func(kernel.Authority, string) (kernel.Process, string, error) {
		return kernel.Process{}, "", errors.New("the control checkout cannot read the revision")
	}
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return broken }}
	if d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC1: applied with a source that fails\n%s", log.String())
	}
	s, _ := f.Snapshot()
	if s.Pending == nil || d.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC1: pending %+v; the unit run of %s is paused for an apply that fails\n%s", s.Pending, id, log.String())
	}
	if reqs := stalledRequests(s); len(reqs) != 1 || !strings.Contains(reqs[0].Andon.Question, "cannot complete") || !strings.Contains(reqs[0].Andon.Question, "Repair: ") {
		t.Fatalf("AC1: requests %d: %+v", len(reqs), reqs[0].Andon)
	}
}

func TestAC2ARefusedApplyKeepsItsStoriesAtApplyWaitingAndRaisesOneAndonNamingTheCauseAndRepair(t *testing.T) {
	f, _, source := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.Needs(hub.OpApplyPending) - 1}
	var log strings.Builder
	d := &Driver{Factory: ledger, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	for range 3 {
		if d.applyPending(&policy.Policy{}) {
			t.Fatalf("AC2: applied through a hub of command set %d\n%s", ledger.commands, log.String())
		}
	}
	s, _ := f.Snapshot()
	wait := d.pendingApplyWait(s)
	if !strings.Contains(wait, "cannot complete") || !strings.Contains(wait, hub.OpApplyPending) || !strings.Contains(wait, "upgrade the hub") {
		t.Fatalf("AC2: a story at apply waits %q", wait)
	}
	reqs := stalledRequests(s)
	if len(reqs) != 1 {
		t.Fatalf("AC2: %d andon requests for one refused apply\n%s", len(reqs), log.String())
	}
	q := reqs[0].Andon
	if !strings.Contains(q.Question, hub.OpApplyPending) || !strings.Contains(q.Question, fmt.Sprintf("upgrade the hub to a build that serves command set %d", hub.Needs(hub.OpApplyPending))) ||
		!strings.Contains(q.Question, "satelle policy apply --cancel") || q.Role != factory.OwnerRole || reqs[0].Done {
		t.Fatalf("AC2: request %+v", q)
	}
}

func TestAC3OnceTheHubAcceptsTheCommandThePendingApplyPausesAgainAndApplies(t *testing.T) {
	f, id, source := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.Needs(hub.OpApplyPending) - 1}
	var log strings.Builder
	d := &Driver{Factory: ledger, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	if d.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC3: paused while the hub refuses\n%s", log.String())
	}
	ledger.commands = hub.CommandSet
	d.checking = map[string]bool{id: true}
	if d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: applied with the changed unit run of %s in flight\n%s", id, log.String())
	}
	s, _ = f.Snapshot()
	if !d.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC3: the unit run of %s is not paused once the hub accepts the command\n%s", id, log.String())
	}
	if w := d.pendingApplyWait(s); strings.Contains(w, "cannot complete") {
		t.Fatalf("AC3: a story at apply still waits %q", w)
	}
	d.checking = nil
	if !d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: the apply waited with nothing in flight once the hub accepts it\n%s", log.String())
	}
	if s, _ = f.Snapshot(); s.Policy.Revision != revB || s.Pending != nil {
		t.Fatalf("AC3: policy %s pending %+v\n%s", s.Policy.Revision, s.Pending, log.String())
	}
}

func TestAC1AC3AStalledApplyStaysStalledWhileTheHubCannotBeReadAndProceedsOnceItAccepts(t *testing.T) {
	f, id, source := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.Needs(hub.OpApplyPending) - 1}
	var log strings.Builder
	d := &Driver{Factory: ledger, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	d.checking = map[string]bool{id: true}
	d.applyPending(&policy.Policy{})
	ledger.commands = hub.CommandSet
	ledger.down = errors.New("hub unreachable: dial tcp: connection refused")
	for range 2 {
		if d.applyPending(&policy.Policy{}) {
			t.Fatalf("AC1: applied while the hub cannot be read\n%s", log.String())
		}
		s, _ := f.Snapshot()
		if d.pausedForApply(s, s.Items[id]) {
			t.Fatalf("AC1: the unit run of %s is paused while the hub that refused the apply cannot be read\n%s", id, log.String())
		}
	}
	if strings.Contains(log.String(), "the hub accepts "+hub.OpApplyPending) {
		t.Fatalf("AC3: an unreadable hub was taken to accept %s\n%s", hub.OpApplyPending, log.String())
	}
	ledger.down = nil
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	if !d.pausedForApply(s, s.Items[id]) || !strings.Contains(log.String(), "the hub accepts "+hub.OpApplyPending) {
		t.Fatalf("AC3: the unit run of %s is not paused once the hub is read and accepts the command\n%s", id, log.String())
	}
}

func TestAC1AnotherGateHostPausesNoGateRunForAnApplyTheHubRefuses(t *testing.T) {
	f, id, source := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.Needs(hub.OpApplyPending) - 1}
	var log strings.Builder
	primary := &Driver{Factory: ledger, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	primary.applyPending(&policy.Policy{})
	gateHost := &Driver{Factory: ledger, Log: &log}
	s, _ := f.Snapshot()
	if gateHost.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC1: a gate host that is not primary pauses the unit run of %s for an apply the hub refuses\n%s", id, log.String())
	}
	ledger.commands = hub.CommandSet
	if fresh := (&Driver{Factory: ledger, Log: &log}); !fresh.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC3: a gate host does not pause the unit run of %s once the hub accepts the command\n%s", id, log.String())
	}
}

func TestAC1AnotherGateHostPausesNoGateRunForAnApplyWhoseApplicationFails(t *testing.T) {
	f, id, _ := stalledStoryAtUnit(t)
	var log strings.Builder
	broken := func(kernel.Authority, string) (kernel.Process, string, error) {
		return kernel.Process{}, "", errors.New("the control checkout cannot read the revision")
	}
	primary := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return broken }}
	primary.applyPending(&policy.Policy{})
	gateHost := &Driver{Factory: f, Log: &log}
	s, _ := f.Snapshot()
	if gateHost.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC1: a gate host that is not primary pauses the unit run of %s for an apply whose application fails\n%s", id, log.String())
	}
}

func TestAC2TheStalledApplysAndonIsRaisedWhenTheDriverAlreadyHasItsCapOfOpenRequests(t *testing.T) {
	f, _, _ := stalledStoryAtUnit(t)
	for i := range 3 {
		if _, err := f.Ask("satelle", factory.AskFile{Kind: "action", Policy: "person-act", Question: fmt.Sprintf("open request %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	var log strings.Builder
	broken := func(kernel.Authority, string) (kernel.Process, string, error) {
		return kernel.Process{}, "", errors.New("the control checkout cannot read the revision")
	}
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return broken }}
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	if reqs := stalledRequests(s); len(reqs) != 1 {
		t.Fatalf("AC2: %d stalled-apply requests with the driver's open requests at their cap\n%s", len(reqs), log.String())
	}
}

func TestAC1AC3AnApplyWaitingOnAGateHostsRunInFlightIsNotStalled(t *testing.T) {
	f, id, source := stalledStoryAtUnit(t)
	var log strings.Builder
	d := &Driver{Factory: f, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	limit := 1
	s, _ := f.Snapshot()
	report := func(checking ...string) {
		t.Helper()
		if err := f.ReportDriver("satelle", factory.DriverClaim{Host: "gate-a", MaxParallel: &limit, Pending: s.Pending.Seq, Checking: checking}); err != nil {
			t.Fatal(err)
		}
	}
	report(id)
	if d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: applied while gate-a runs the changed unit gate of %s\n%s", id, log.String())
	}
	s, _ = f.Snapshot()
	if d.applyStalled(s) || len(stalledRequests(s)) != 0 || !d.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC3: a wait for gate-a's run in flight was taken as a stall\n%s", log.String())
	}
	report()
	if !d.applyPending(&policy.Policy{}) {
		t.Fatalf("AC3: the apply waited once gate-a reported no changed run in flight\n%s", log.String())
	}
}

func brokenSource(kernel.Authority, string) (kernel.Process, string, error) {
	return kernel.Process{}, "", errors.New("the control checkout cannot read the revision")
}

func TestAC1AC2AJoinedDriverRaisesTheStalledApplysAndonAtTheHubWhenItAlreadyHasItsCapOfOpenRequests(t *testing.T) {
	t.Setenv("SATELLE_TOKEN_FILE", "")
	f, id, _ := stalledStoryAtUnit(t)
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if _, err := f.Ask("driver", factory.AskFile{Kind: "action", Policy: "person-act", Question: fmt.Sprintf("open request %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "driver")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	if err := replica.Join(t.Context(), dir, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	joined, err := replica.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	joined.Timeout = time.Minute
	var log strings.Builder
	d := &Driver{Factory: joined, Actor: "driver", Control: testutil.TempDir(t), Log: &log, ApplySource: func(string) factory.PolicySource { return brokenSource }}
	d.applyPending(&policy.Policy{})
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	reqs := stalledRequests(s)
	if len(reqs) != 1 || !strings.Contains(reqs[0].Andon.Question, "cannot read the revision") || !strings.Contains(reqs[0].Andon.Question, "Repair: ") {
		t.Fatalf("AC2: %d stalled-apply requests at the hub from a joined driver with its cap of open requests\n%s", len(reqs), log.String())
	}
	if gateHost := (&Driver{Factory: f, Log: &log}); gateHost.pausedForApply(s, s.Items[id]) {
		t.Fatalf("AC1: another gate host pauses the unit run of %s for the apply the joined driver could not apply\n%s", id, log.String())
	}
}

func TestAC1AC2AnApplicationFailureAfterAHubRefusalRaisesItsOwnAndonAndPausesNoGateRun(t *testing.T) {
	f, id, _ := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.Needs(hub.OpApplyPending) - 1}
	var log strings.Builder
	d := &Driver{Factory: ledger, Control: testutil.TempDir(t), Log: &log, ApplySource: func(string) factory.PolicySource { return brokenSource }}
	d.applyPending(&policy.Policy{})
	ledger.commands = hub.CommandSet
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	reqs := stalledRequests(s)
	if len(reqs) != 2 || !slices.ContainsFunc(reqs, func(it *factory.Item) bool { return strings.Contains(it.Andon.Question, "cannot read the revision") }) {
		t.Fatalf("AC2: no andon names the application failure that followed the hub refusal: %d requests\n%s", len(reqs), log.String())
	}
	for _, host := range []*Driver{{Factory: ledger, Log: &log}, {Factory: f, Log: &log}} {
		if host.pausedForApply(s, s.Items[id]) {
			t.Fatalf("AC1: a gate host or restarted primary pauses the unit run of %s for an apply whose application fails\n%s", id, log.String())
		}
	}
}

func TestAC3AHubRefusalAfterAnApplicationFailurePausesAgainOnceTheHubAccepts(t *testing.T) {
	f, id, _ := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.CommandSet}
	var log strings.Builder
	d := &Driver{Factory: ledger, Control: testutil.TempDir(t), Log: &log, ApplySource: func(string) factory.PolicySource { return brokenSource }}
	d.applyPending(&policy.Policy{})
	ledger.commands = hub.Needs(hub.OpApplyPending) - 1
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	if reqs := stalledRequests(s); len(reqs) != 2 {
		t.Fatalf("AC2: %d andon requests for an application failure then a hub refusal\n%s", len(reqs), log.String())
	}
	ledger.commands = hub.CommandSet
	d.checking = map[string]bool{id: true}
	d.applyPending(&policy.Policy{})
	s, _ = f.Snapshot()
	for _, host := range []*Driver{d, {Factory: ledger, Log: &log}} {
		if !host.pausedForApply(s, s.Items[id]) {
			t.Fatalf("AC3: the unit run of %s is not paused once the hub accepts the command\n%s", id, log.String())
		}
	}
}

func TestAC2AHubRefusalIsNamedEvenWhenTheControlCheckoutCannotFetchTheRevision(t *testing.T) {
	f, _, source := stalledStoryAtUnit(t)
	control := testutil.TempDir(t)
	gitIn(t, control, "init", "-q", "-b", "main")
	ledger := &hubOfCommandSet{Factory: f, commands: hub.Needs(hub.OpApplyPending) - 1, down: errors.New("hub unreachable: dial tcp: connection refused")}
	var log strings.Builder
	d := &Driver{Factory: ledger, Control: control, Log: &log, ApplySource: func(string) factory.PolicySource { return source }}
	d.applyPending(&policy.Policy{})
	s, _ := f.Snapshot()
	wait := d.pendingApplyWait(s)
	if !strings.Contains(wait, hub.OpApplyPending) || !strings.Contains(wait, "upgrade the hub") || strings.Contains(wait, "cannot fetch") {
		t.Fatalf("AC2: a story at apply waits %q\n%s", wait, log.String())
	}
	reqs := stalledRequests(s)
	if len(reqs) != 1 || !strings.Contains(reqs[0].Andon.Question, hub.OpApplyPending) || strings.Contains(reqs[0].Andon.Question, "cannot fetch") {
		t.Fatalf("AC2: %d requests\n%s", len(reqs), log.String())
	}
}

func TestAC1AC3AGateHostReadsAHubThatCannotBeReadAtMostOnceInItsFreshness(t *testing.T) {
	f, id, _ := stalledStoryAtUnit(t)
	ledger := &hubOfCommandSet{Factory: f, commands: hub.CommandSet, down: errors.New("hub unreachable: dial tcp: i/o timeout")}
	var log strings.Builder
	gateHost := &Driver{Factory: ledger, Log: &log}
	s, _ := f.Snapshot()
	for range 5 {
		if !gateHost.pausedForApply(s, s.Items[id]) {
			t.Fatalf("AC3: a hub that cannot be read was taken to refuse the apply\n%s", log.String())
		}
	}
	if ledger.probes != 1 {
		t.Fatalf("AC1: the gate host read a hub that cannot be read %d times in %s", ledger.probes, hubProbeFresh)
	}
}
