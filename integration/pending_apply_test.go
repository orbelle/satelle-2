package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const pendingWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, gates = ["scope", "unit"], return = "code", rounds = 3, next = "done" }
done = { terminal = true }
`

const pendingGates = "[gates]\nscope = { kind = \"check\", builtin = \"scope\" }\nunit = { kind = \"check\", command = \"unit\", timeout = \"5m\", mode = \"enforce\" }\n"

const pendingAgents = `[agents.dev]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]
suited_to = ["code"]
`

const checkedWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", task = "code", worktree = true, gates = ["scope"], return = "code", rounds = 3, next = "unit" }
unit = { gates = ["unit"], return = "code", rounds = 3, next = "done" }
done = { terminal = true }
`

func pendingRepo(t *testing.T) *rebaseFixture {
	t.Helper()
	return pendingRepoWith(t, pendingWorkflow)
}

func pendingRepoWith(t *testing.T, workflow string) *rebaseFixture {
	t.Helper()
	x := rebaseRepoWith(t, workflow, map[string]string{
		"check.sh":             "#!/bin/sh\nsleep 1\n",
		".satelle/agents.toml": pendingAgents,
		".satelle/gates.toml":  pendingGates,
	}, nil)
	x.d.ApplySource = func(rev string) factory.PolicySource {
		return func(kernel.Authority, string) (kernel.Process, string, error) {
			p, err := policy.Load(x.repo, rev)
			if err != nil {
				return kernel.Process{}, "", err
			}
			return p.Process, rev, nil
		}
	}
	return x
}

func (x *rebaseFixture) presentOnly(title string) string {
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
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt-"+id), id, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree("dev", id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(w.Path, id+".txt"), title+"\n")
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
	git(t, x.repo, "fetch", "-q", "origin", w.Branch)
	return id
}

func (x *rebaseFixture) commitPolicy(msg string, files map[string]string) string {
	t := x.t
	t.Helper()
	for name, body := range files {
		writeFile(t, filepath.Join(x.repo, name), body)
	}
	git(t, x.repo, "add", ".")
	git(t, x.repo, "commit", "-q", "-m", msg)
	return strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
}

func containsAll(text string, ids []string) bool {
	for _, id := range ids {
		if !strings.Contains(text, id) {
			return false
		}
	}
	return true
}

func TestAC7ThreeStoriesOnASlowGateAndOneWhenClearApplyWithNoRetry(t *testing.T) {
	x := pendingRepo(t)
	c := newCLI(t)
	waiting := []string{x.presentOnly("one"), x.presentOnly("two"), x.presentOnly("three")}
	slices.Sort(waiting)
	v1 := x.state().Policy.Revision
	v2 := x.commitPolicy("policy v2", map[string]string{".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)})

	out := c.expect(2, x.repo, "-actor", "bob", "policy", "apply", "HEAD")
	if !strings.Contains(out, "--when-clear") || !strings.Contains(out, waiting[0]) {
		t.Fatalf("AC6: the plain apply's refusal:\n%s", out)
	}
	out = c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	s := x.state()
	if !strings.Contains(out, "policy apply of "+v2+" is pending") || s.Policy.Revision != v1 || s.Pending == nil || !slices.Equal(s.Pending.Waits, waiting) {
		t.Fatalf("AC1: when-clear:\n%s\npolicy %s pending %+v", out, s.Policy.Revision, s.Pending)
	}
	for _, id := range waiting {
		if !strings.Contains(out, id) {
			t.Fatalf("AC1: the pending apply does not name %s:\n%s", id, out)
		}
	}

	status := c.expect(0, x.repo, "status")
	show := c.expect(0, x.repo, "show", waiting[1])
	for _, text := range []string{status, show} {
		if !strings.Contains(text, "policy apply pending: "+v2[:12]) || !containsAll(text, waiting) || !strings.Contains(text, "gate runs it changes are paused for it, at delivery/code (changed gates: unit)") {
			t.Fatalf("AC3: status and show:\n%s", text)
		}
	}

	later := x.presentOnly("later")
	x.sweep()
	s = x.state()
	if s.Policy.Revision != v2 || s.Pending != nil {
		t.Fatalf("AC2: policy %s pending %+v after the first sweep with no changed gate run in flight\n%s", s.Policy.Revision, s.Pending, x.log)
	}
	var applied []factory.Event
	for _, e := range s.Events {
		if e.Operation == "policy.apply" {
			applied = append(applied, e)
		}
	}
	var ev struct {
		WaitedMS    *int64 `json:"waited_ms"`
		RequestedBy string `json:"requested_by"`
	}
	if len(applied) != 2 || applied[1].Subject != v2 || json.Unmarshal([]byte(applied[1].Evidence), &ev) != nil || ev.WaitedMS == nil || ev.RequestedBy != "bob" {
		t.Fatalf("AC2: applies %+v", applied)
	}
	if !strings.Contains(x.log.String(), "applied policy "+v2[:12]) {
		t.Fatalf("AC2: the apply is not logged:\n%s", x.log)
	}
	x.sweepToFixedPoint()
	s = x.state()
	for _, id := range append(slices.Clone(waiting), later) {
		got := gatePolicies(t, s, id)
		if it := s.Items[id]; it.Station != "done" || !slices.Equal(got["unit"], []string{v2 + ":pass"}) {
			t.Fatalf("%s at %s with gates %v, want unit once under %s\n%s", id, it.Station, got, v2[:12], x.log)
		}
	}
}

func TestAC4AnOverduePendingApplyRaisesOneAndonAndAnOwnerCancelsIt(t *testing.T) {
	x := pendingRepo(t)
	c := newCLI(t)
	stuck := x.presentOnly("stuck")
	v1 := x.state().Policy.Revision
	toml, err := os.ReadFile(filepath.Join(x.repo, ".satelle", "satelle.toml"))
	if err != nil {
		t.Fatal(err)
	}
	v2 := x.commitPolicy("policy v2", map[string]string{".satelle/satelle.toml": strings.Replace(
		string(toml), "mode = \"observe\"\n", "mode = \"observe\"\n[driver]\napply_wait = \"20m\"\n", 1),
		".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)})
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	x.d.ApplySource = nil
	x.f.Clock = func() time.Time { return time.Now().Add(31 * time.Minute) }
	x.sweep()
	x.sweep()
	s := x.state()
	var andons []factory.Event
	for _, e := range s.Events {
		if strings.HasPrefix(e.Operation, "andon.") {
			andons = append(andons, e)
		}
	}
	if len(andons) != 1 || andons[0].Operation != factory.OpApplyOverdue || !strings.Contains(andons[0].Evidence, stuck) {
		t.Fatalf("andons: %+v\n%s", andons, x.log)
	}
	if s.Pending == nil || s.Policy.Revision != v1 {
		t.Fatalf("the overdue apply stopped waiting: pending %+v policy %s", s.Pending, s.Policy.Revision)
	}
	if out := c.expect(0, x.repo, "status"); !strings.Contains(out, "overdue") {
		t.Fatalf("status of an overdue apply:\n%s", out)
	}

	second := x.presentOnly("second")
	c.expect(2, x.repo, "-actor", "dev", "policy", "apply", "--cancel")
	out := c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "--cancel", "--why", "the release first")
	if !strings.Contains(out, "cancelled the pending policy apply of "+v2) {
		t.Fatalf("cancel:\n%s", out)
	}
	x.sweep()
	s = x.state()
	if s.Pending != nil || s.Policy.Revision != v1 || s.Items[second].Station != "done" {
		t.Fatalf("after cancel: pending %+v policy %s; %s at %s\n%s", s.Pending, s.Policy.Revision, second, s.Items[second].Station, x.log)
	}
	if out := c.expect(0, x.repo, "status"); strings.Contains(out, "policy apply pending") {
		t.Fatalf("status after cancel:\n%s", out)
	}
}

func TestAC4APendingApplyThatClearsPastItsLimitAppliesWithNoAndon(t *testing.T) {
	x := pendingRepo(t)
	c := newCLI(t)
	stuck := x.presentOnly("stuck")
	v2 := x.commitPolicy("policy v2", map[string]string{".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)})
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	if err := x.f.Park("bob", stuck, "later"); err != nil {
		t.Fatal(err)
	}
	x.f.Clock = func() time.Time { return time.Now().Add(31 * time.Minute) }
	x.sweep()
	s := x.state()
	if s.Policy.Revision != v2 || s.Pending != nil {
		t.Fatalf("policy %s pending %+v\n%s", s.Policy.Revision, s.Pending, x.log)
	}
	for _, e := range s.Events {
		if strings.HasPrefix(e.Operation, "andon.") {
			t.Fatalf("an andon for a pending apply with nothing in its way: %+v\n%s", e, x.log)
		}
	}
}

func TestAC2APendingApplyWhoseSourceFailsKeepsWaiting(t *testing.T) {
	x := pendingRepo(t)
	c := newCLI(t)
	stuck := x.presentOnly("stuck")
	v1 := x.state().Policy.Revision
	v2 := x.commitPolicy("policy v2", map[string]string{".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)})
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	if err := x.f.Park("bob", stuck, "later"); err != nil {
		t.Fatal(err)
	}
	working := x.d.ApplySource
	x.d.ApplySource = func(string) factory.PolicySource {
		return func(kernel.Authority, string) (kernel.Process, string, error) {
			return kernel.Process{}, "", errors.New("fetch failed")
		}
	}
	x.sweep()
	s := x.state()
	if s.Pending == nil || s.Pending.Revision != v2 || s.Policy.Revision != v1 || !strings.Contains(x.log.String(), "keeps waiting: fetch failed") {
		t.Fatalf("a failed source dropped the pending apply: pending %+v policy %s\n%s", s.Pending, s.Policy.Revision, x.log)
	}
	x.d.ApplySource = working
	x.sweep()
	if s = x.state(); s.Policy.Revision != v2 || s.Pending != nil {
		t.Fatalf("policy %s pending %+v once the source reads\n%s", s.Policy.Revision, s.Pending, x.log)
	}
}

func TestAC4AnOverduePendingApplyWhoseSourceKeepsFailingRaisesOneAndon(t *testing.T) {
	x := pendingRepo(t)
	c := newCLI(t)
	stuck := x.presentOnly("stuck")
	v1 := x.state().Policy.Revision
	v2 := x.commitPolicy("policy v2", map[string]string{".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)})
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	if err := x.f.Park("bob", stuck, "later"); err != nil {
		t.Fatal(err)
	}
	x.d.ApplySource = func(string) factory.PolicySource {
		return func(kernel.Authority, string) (kernel.Process, string, error) {
			return kernel.Process{}, "", errors.New("fetch failed")
		}
	}
	x.f.Clock = func() time.Time { return time.Now().Add(31 * time.Minute) }
	x.sweep()
	x.sweep()
	s := x.state()
	var andons []factory.Event
	for _, e := range s.Events {
		if strings.HasPrefix(e.Operation, "andon.") {
			andons = append(andons, e)
		}
	}
	if len(andons) != 1 || andons[0].Operation != factory.OpApplyOverdue || !strings.Contains(andons[0].Evidence, "fetch failed") {
		t.Fatalf("andons: %+v\n%s", andons, x.log)
	}
	if s.Pending == nil || s.Pending.Revision != v2 || !s.Pending.Overdue || s.Policy.Revision != v1 {
		t.Fatalf("pending %+v policy %s\n%s", s.Pending, s.Policy.Revision, x.log)
	}
}

func TestAC4AnOverduePendingApplyWithNoSourceRaisesOneAndon(t *testing.T) {
	x := pendingRepo(t)
	c := newCLI(t)
	stuck := x.presentOnly("stuck")
	v1 := x.state().Policy.Revision
	x.commitPolicy("policy v2", map[string]string{".satelle/gates.toml": strings.Replace(pendingGates, "5m", "6m", 1)})
	c.expect(0, x.repo, "-actor", "bob", "policy", "apply", "HEAD", "--when-clear")
	if err := x.f.Park("bob", stuck, "later"); err != nil {
		t.Fatal(err)
	}
	x.d.ApplySource = nil
	x.f.Clock = func() time.Time { return time.Now().Add(31 * time.Minute) }
	x.sweep()
	x.sweep()
	s := x.state()
	if got := len(opsOfEvents(s.Events, factory.OpApplyOverdue)); got != 1 || s.Pending == nil || s.Policy.Revision != v1 {
		t.Fatalf("andons %d pending %+v policy %s\n%s", got, s.Pending, s.Policy.Revision, x.log)
	}
}

func opsOfEvents(events []factory.Event, op string) []factory.Event {
	var out []factory.Event
	for _, e := range events {
		if e.Operation == op {
			out = append(out, e)
		}
	}
	return out
}

var storyIDs = regexp.MustCompile(`sto_[0-9a-f]{8}`)

func (x *rebaseFixture) sweepToFixedPoint() {
	x.t.Helper()
	last := uint64(0)
	for range 12 {
		x.sweep()
		if seq := x.state().Sequence; seq == last {
			return
		}
		last = x.state().Sequence
	}
	x.t.Fatalf("no fixed point after 12 sweeps\n%s", x.log)
}

func gatePolicies(t *testing.T, s *factory.State, id string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, e := range events(s, id, factory.OpGateResult) {
		var ev struct{ Gate, Policy, Result string }
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		out[ev.Gate] = append(out[ev.Gate], ev.Policy+":"+ev.Result)
	}
	return out
}
