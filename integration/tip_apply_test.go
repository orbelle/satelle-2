package integration

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

const tipWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 2
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, gates = ["scope", "policy"], return = "code", rounds = 3, next = "update" }
update = { command = "unit", gates = ["approve"], next = "apply" }
apply = { action = "apply", next = "done" }
done = { terminal = true }
`

const tipGates = "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\npolicy = { kind = \"check\", builtin = \"policy-validate\" }\n" +
	"approve = { kind = \"approval\", role = \"reviewer\" }\nunit = { kind = \"check\", command = \"unit\", timeout = \"5m\", mode = \"enforce\" }\n"

const tipAgents = pendingAgents + `
[agents.gem]
harness = "gemini"
family = "google"
launch = ["gemini", "-p", "{prompt}"]
`

func tipRepo(t *testing.T) *rebaseFixture {
	t.Helper()
	x := rebaseRepoWith(t, applyWaitWorkflow, map[string]string{".satelle/agents.toml": tipAgents},
		map[string]kernel.Principal{"gem": {Roles: []string{"reviewer"}}})
	x.advanceMain(".satelle/gates.toml", tipGates)
	x.advanceMain(".satelle/workflows/delivery.toml", tipWorkflow)
	x.d.ApplySource = x.loadSource
	return x
}

func (x *rebaseFixture) loadSource(rev string) factory.PolicySource {
	return func(kernel.Authority, string) (kernel.Process, string, error) {
		p, err := policy.Load(x.repo, rev)
		if err != nil {
			return kernel.Process{}, "", err
		}
		return p.Process, rev, nil
	}
}

func (x *rebaseFixture) landed(title string, files map[string]string) (string, string) {
	t := x.t
	t.Helper()
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: title, Body: "## Intent\n" + title + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	claimed, err := x.f.Claim("dev", factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch := claimed.Lease.Epoch
	git(t, x.dev, "fetch", "-q", "origin", "main")
	git(t, x.dev, "update-ref", "refs/heads/main", "refs/remotes/origin/main")
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt-"+id), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree("dev", id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		writeFile(t, filepath.Join(w.Path, name), body)
	}
	git(t, w.Path, "add", ".")
	git(t, w.Path, "commit", "-q", "-m", title)
	rev := strings.TrimSpace(git(t, w.Path, "rev-parse", "HEAD"))
	if err := x.f.Push("dev", id, epoch, "", rev); err != nil {
		t.Fatal(err)
	}
	git(t, w.Path, "push", "-q", "origin", "HEAD:refs/heads/"+w.Branch)
	if err := x.f.PushConfirmed("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present("dev", id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Run(gate.WithSlotDir(t.Context(), x.slots), x.f, x.repo, id, w.Base, rev); err != nil {
		t.Fatal(err)
	}
	git(t, x.other, "pull", "-q", "--ff-only", "origin", "main")
	git(t, x.other, "fetch", "-q", "origin", w.Branch)
	git(t, x.other, "merge", "-q", "--no-ff", "-m", "land "+id, "FETCH_HEAD")
	git(t, x.other, "push", "-q", "origin", "HEAD:refs/heads/main")
	merged := strings.TrimSpace(git(t, x.other, "rev-parse", "HEAD"))
	if err := x.f.RecordLanding("bob", id, 0, merged); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "apply" {
		t.Fatalf("%s at %s, not apply", id, it.Station)
	}
	return id, merged
}

func eventsNamed(s *factory.State, op string) []factory.Event {
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

func advancedUnder(t *testing.T, s *factory.State, id string) string {
	t.Helper()
	for _, e := range s.Events {
		if e.Operation != "item.advance" || e.Subject != id || e.Station != "done" {
			continue
		}
		var ev struct{ Policy string }
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		return ev.Policy
	}
	return ""
}

func TestAC1ALandedProcessStoryIsAppliedAtTheNextSweepWithoutAnyoneRunningPolicyApply(t *testing.T) {
	t.Parallel()
	x := tipRepo(t)
	id, tip := x.landed("a process change", map[string]string{"change.txt": "x\n"})
	x.sweep()
	s := x.state()
	pending := eventsNamed(s, factory.OpApplyPending)
	if len(pending) != 1 || pending[0].Subject != tip || pending[0].Actor != "satelle" {
		t.Fatalf("AC1: pending applies %+v, want one of %s by satelle\n%s", pending, tip, x.log)
	}
	if applies := eventsNamed(s, "policy.apply"); len(applies) != 2 || applies[1].Subject != tip || applies[1].Actor != "satelle" {
		t.Fatalf("AC1: applies %+v, want %s applied by satelle\n%s", applies, tip, x.log)
	}
	if it := s.Items[id]; !it.Done || s.Policy.Revision != tip || s.Pending != nil {
		t.Fatalf("AC1: %s at %s done %v; policy %s pending %+v\n%s", id, it.Station, it.Done, s.Policy.Revision, s.Pending, x.log)
	}
	x.sweep()
	if again := eventsNamed(x.state(), factory.OpApplyPending); len(again) != 1 {
		t.Fatalf("AC1: a later sweep recorded another pending apply: %+v", again)
	}
}

func TestAC2EveryStoryAtApplyWhoseLandingTheAppliedTipContainsMovesToDoneNamingIt(t *testing.T) {
	t.Parallel()
	x := tipRepo(t)
	first, _ := x.landed("first change", map[string]string{"first.txt": "1\n"})
	second, tip := x.landed("second change", map[string]string{"second.txt": "2\n"})
	x.sweep()
	s := x.state()
	if s.Policy.Revision != tip {
		t.Fatalf("AC2: applied %s, want main's tip %s\n%s", s.Policy.Revision, tip, x.log)
	}
	for _, id := range []string{first, second} {
		it := s.Items[id]
		if !it.Done || it.Station != "done" {
			t.Errorf("AC2: %s at %s, done %v\n%s", id, it.Station, it.Done, x.log)
		}
		if under := advancedUnder(t, s, id); under != tip {
			t.Errorf("AC2: %s moved to done naming %q, want %s", id, under, tip)
		}
	}
	if pending := eventsNamed(s, factory.OpApplyPending); len(pending) != 1 {
		t.Fatalf("AC2: %d pending applies recorded, want one carrying both", len(pending))
	}
}

func TestAC3AStoryLandingWhileAnApplyIsPendingMovesThePendingApplyToTheNewTip(t *testing.T) {
	t.Parallel()
	x := tipRepo(t)
	x.d.ApplySource = nil
	first, was := x.landed("first change", map[string]string{"first.txt": "1\n"})
	x.sweep()
	if p := x.state().Pending; p == nil || p.Revision != was || !slices.Equal(p.Items, []string{first}) {
		t.Fatalf("AC3: pending %+v, want %s carrying %s\n%s", p, was, first, x.log)
	}
	second, tip := x.landed("second change", map[string]string{"second.txt": "2\n"})
	x.sweep()
	s := x.state()
	if p := s.Pending; p == nil || p.Revision != tip || !slices.Equal(p.Items, slices.Sorted(slices.Values([]string{first, second}))) {
		t.Fatalf("AC3: pending %+v, want %s carrying %s and %s\n%s", p, tip, first, second, x.log)
	}
	if pending := eventsNamed(s, factory.OpApplyPending); len(pending) != 1 {
		t.Fatalf("AC3: a second pending apply was recorded: %+v", pending)
	}
	moved := eventsNamed(s, factory.OpApplyMoved)
	if len(moved) != 1 || moved[0].Subject != tip || !strings.Contains(moved[0].Evidence, was) {
		t.Fatalf("AC3: moves %+v, want one from %s to %s", moved, was, tip)
	}
	x.sweep()
	if again := eventsNamed(x.state(), factory.OpApplyMoved); len(again) != 1 {
		t.Fatalf("AC3: the pending apply moved again with main unchanged: %+v", again)
	}
	x.d.ApplySource = x.loadSource
	x.sweep()
	s = x.state()
	if s.Policy.Revision != tip || s.Pending != nil || !s.Items[first].Done || !s.Items[second].Done {
		t.Fatalf("AC3: policy %s pending %+v, %s done %v, %s done %v\n%s", s.Policy.Revision, s.Pending, first, s.Items[first].Done, second, s.Items[second].Done, x.log)
	}
}

func TestAC4AnInvalidTipRecordsNoApplyAndTheStoriesAtApplyWaitNamingTheValidationErrors(t *testing.T) {
	t.Parallel()
	x := tipRepo(t)
	broken := strings.Replace(tipWorkflow, `apply = { action = "apply", next = "done" }`, `apply = { action = "apply", next = "nowhere" }`, 1)
	id, tip := x.landed("a broken process change", map[string]string{".satelle/workflows/delivery.toml": broken})
	x.sweep()
	s := x.state()
	_, _, verr := policy.Validate(x.repo, tip, s.Authority)
	if verr == nil || !strings.Contains(verr.Error(), "nowhere") {
		t.Fatalf("AC4: the fixture's tip %s validates: %v", tip, verr)
	}
	if pending := eventsNamed(s, factory.OpApplyPending); len(pending) != 0 || s.Pending != nil {
		t.Fatalf("AC4: an apply of the invalid tip was recorded: %+v %+v", pending, s.Pending)
	}
	it := s.Items[id]
	if it.Station != "apply" || it.Done || it.CheckWait == nil {
		t.Fatalf("AC4: %s at %s done %v wait %+v\n%s", id, it.Station, it.Done, it.CheckWait, x.log)
	}
	if cause := it.CheckWait.Cause; !strings.Contains(cause, "satelle validate fails") || !strings.Contains(cause, verr.Error()) {
		t.Fatalf("AC4: the wait %q does not name the validation errors %q", cause, verr)
	}
	if s.Policy.Revision == tip {
		t.Fatalf("AC4: the invalid tip %s was applied", tip)
	}
}

type joinedTip struct {
	store *replica.Store
	d     *driver.Driver
	log   *strings.Builder
}

func (x *rebaseFixture) joined() *joinedTip {
	t := x.t
	t.Helper()
	if err := x.f.AddPrincipal("bob", "driver-a", kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
		t.Fatal(err)
	}
	token, err := hub.AddToken(x.f, "bob", "driver-a")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(hub.Server{Factory: x.f, Auth: hub.TokenFiles{Dir: x.f.Dir}})
	t.Cleanup(srv.Close)
	dir := filepath.Join(x.root, "machine-a")
	git(t, x.root, "clone", "-q", x.origin, dir)
	runtime := filepath.Join(dir, ".satelle", "runtime")
	if err := replica.Join(t.Context(), runtime, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	store, err := replica.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	store.Origin = factory.Origin{Host: "machine-a"}
	j := &joinedTip{store: store, log: &strings.Builder{}}
	j.d = &driver.Driver{Factory: store, Control: dir, Log: j.log, Host: "machine-a", Installed: func([]string) bool { return false }, SlotDir: x.slots}
	return j
}

func (j *joinedTip) sweep(t *testing.T) {
	t.Helper()
	if err := j.store.Sync(t.Context(), false); err != nil {
		t.Fatalf("sync: %v\n%s", err, j.log)
	}
	if err := j.d.Sweep(t.Context()); err != nil {
		t.Fatalf("sweep: %v\n%s", err, j.log)
	}
}

func TestAC1AC3AJoinedPrimaryRecordsAndMovesTheTipApplyAtTheHubBoundToTheTreeItUploaded(t *testing.T) {
	t.Parallel()
	x := tipRepo(t)
	j := x.joined()
	first, was := x.landed("first change", map[string]string{"first.txt": "1\n"})
	j.sweep(t)
	s := x.state()
	pending := eventsNamed(s, factory.OpApplyPending)
	if len(pending) != 1 || pending[0].Subject != was || pending[0].Actor != "satelle" || s.Pending == nil || s.Pending.Tree == "" ||
		!slices.Equal(s.Pending.Items, []string{first}) {
		t.Fatalf("AC1: pending events %+v, pending %+v, want %s carrying %s bound to an uploaded tree\n%s", pending, s.Pending, was, first, j.log)
	}
	var ev struct{ Tree string }
	if err := json.Unmarshal([]byte(pending[0].Evidence), &ev); err != nil || ev.Tree != s.Pending.Tree {
		t.Fatalf("AC1: the pending event names tree %q, want %q: %v", ev.Tree, s.Pending.Tree, err)
	}
	j.sweep(t)
	if again := eventsNamed(x.state(), factory.OpApplyMoved); len(again) != 0 {
		t.Fatalf("AC1: a sweep with main unchanged moved the pending apply: %+v", again)
	}
	second, tip := x.landed("second change", map[string]string{"second.txt": "2\n"})
	j.sweep(t)
	s = x.state()
	want := slices.Sorted(slices.Values([]string{first, second}))
	if p := s.Pending; p == nil || p.Revision != tip || p.Tree == "" || !slices.Equal(p.Items, want) {
		t.Fatalf("AC3: pending %+v, want %s carrying %v bound to a tree\n%s", p, tip, want, j.log)
	}
	if moved := eventsNamed(s, factory.OpApplyMoved); len(moved) != 1 || moved[0].Subject != tip || !strings.Contains(moved[0].Evidence, was) {
		t.Fatalf("AC3: moves %+v, want one from %s to %s", moved, was, tip)
	}
	if n := len(eventsNamed(s, factory.OpApplyPending)); n != 1 {
		t.Fatalf("AC3: %d pending applies recorded, want one", n)
	}
}

func TestAC4AnInvalidTipAfterAPendingApplyLeavesEveryStoryAtApplyWaitingNamingTheValidationErrors(t *testing.T) {
	t.Parallel()
	x := tipRepo(t)
	x.d.ApplySource = nil
	first, was := x.landed("first change", map[string]string{"first.txt": "1\n"})
	x.sweep()
	if p := x.state().Pending; p == nil || p.Revision != was {
		t.Fatalf("AC4: pending %+v, want %s\n%s", p, was, x.log)
	}
	broken := strings.Replace(tipWorkflow, `apply = { action = "apply", next = "done" }`, `apply = { action = "apply", next = "nowhere" }`, 1)
	second, tip := x.landed("a broken process change", map[string]string{".satelle/workflows/delivery.toml": broken})
	x.sweep()
	s := x.state()
	_, _, verr := policy.Validate(x.repo, tip, s.Authority)
	if verr == nil {
		t.Fatalf("AC4: the fixture's tip %s validates", tip)
	}
	if moved := eventsNamed(s, factory.OpApplyMoved); len(moved) != 0 || s.Pending == nil || s.Pending.Revision != was {
		t.Fatalf("AC4: the invalid tip %s was recorded: moves %+v pending %+v", tip, moved, s.Pending)
	}
	for _, id := range []string{first, second} {
		it := s.Items[id]
		if it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, "satelle validate fails") || !strings.Contains(it.CheckWait.Cause, verr.Error()) {
			t.Errorf("AC4: %s waits %+v, want the validation errors %q\n%s", id, it.CheckWait, verr, x.log)
		}
	}
}
