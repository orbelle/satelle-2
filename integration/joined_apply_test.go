package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
)

func (m *machine) serveOnce(t *testing.T) string {
	t.Helper()
	p := m.serve(t, "--once")
	if err := p.exit(t, 90*time.Second); err != nil {
		t.Fatalf("%s: serve --once: %v\n%s", m.name, err, p.out.String())
	}
	return p.out.String()
}

func scopePolicies(t *testing.T, s *factory.State, id, host string) []string {
	t.Helper()
	var out []string
	for _, e := range gateResults(t, s, id, "scope") {
		var r struct{ Policy string }
		if err := json.Unmarshal([]byte(e.Evidence), &r); err != nil {
			t.Fatal(err)
		}
		if e.Host == host {
			out = append(out, r.Policy)
		}
	}
	return out
}

func TestAC1AC2AC3TheJoinedPrimaryFetchesAndAppliesAPendingPolicyAndTheOtherHostGatesUnderIt(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a, b := j.leased(j.machine(t, "machine-a")), j.leased(j.machine(t, "machine-b"))
	a.d.Installed = func([]string) bool { return false }
	id := j.x.story(t, "waits for the apply", "work")
	a.sweep(t, t.Context())
	j.sweepUntil(t, a, id+" at code", func(s *factory.State) bool { return s.Items[id].Station == "code" })
	j.sweepUntil(t, b, id+" presented by machine B's session", presentedAt(id, 1))
	a.d.ReleaseLease()

	v1 := j.state(t).Policy.Revision
	gates := filepath.Join(j.x.project, "gates.toml")
	before, err := os.ReadFile(gates)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, gates, strings.Replace(string(before), `command = "unit", mode = "enforce" }`, `command = "unit", mode = "enforce", timeout = "6m" }`, 1))
	v2 := commit(t, j.x.repo, "policy v2")
	git(t, j.x.repo, "push", "-q", "origin", "main")
	j.x.c.expect(0, j.x.repo, "-actor", j.owner, "policy", "apply", "HEAD", "--when-clear")
	if p := j.state(t).Pending; p == nil || p.Revision != v2 || len(p.Waits) != 1 || p.Waits[0] != id {
		t.Fatalf("the when-clear apply of %s is not pending on %s: %+v", v2, id, p)
	}
	if err := j.f.Park(j.owner, id, "clears the pending apply"); err != nil {
		t.Fatal(err)
	}
	if gitx.HasCommit(a.dir, v2) {
		t.Fatal("machine A's control checkout already holds the pending revision")
	}

	origin := strings.TrimSpace(git(t, a.dir, "remote", "get-url", "origin"))
	git(t, a.dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	out := a.serveOnce(t)
	if s := j.state(t); s.Pending == nil || s.Policy.Revision != v1 || !strings.Contains(out, "the pending apply needs the revision "+v2) || !strings.Contains(out, "the pending apply keeps waiting") {
		t.Fatalf("AC2: a control checkout that cannot fetch %s does not keep waiting naming it: pending %+v policy %s\n%s", v2, s.Pending, s.Policy.Revision, out)
	}

	git(t, a.dir, "remote", "set-url", "origin", origin)
	out = a.serveOnce(t)
	s := j.state(t)
	if s.Pending != nil || s.Policy.Revision != v2 {
		t.Fatalf("AC1: the joined primary did not apply the pending %s: pending %+v policy %s\n%s", v2, s.Pending, s.Policy.Revision, out)
	}
	if !strings.Contains(out, "fetched the pending revision") || !gitx.HasCommit(a.dir, v2) {
		t.Fatalf("AC2: machine A applied without fetching %s into its control checkout\n%s", v2, out)
	}
	applied := opsOfEvents(s.Events, "policy.apply")
	if last := applied[len(applied)-1]; last.Subject != v2 || last.Host != a.name {
		t.Fatalf("AC1: the last policy.apply is %s from %q, want %s from %s", last.Subject, last.Host, v2, a.name)
	}

	if err := j.f.Unpark(j.owner, id, "gates under the applied policy"); err != nil {
		t.Fatal(err)
	}
	s = j.sweepUntil(t, b, id+"'s scope gate on machine B", func(s *factory.State) bool { return len(scopePolicies(t, s, id, b.name)) != 0 })
	if got := scopePolicies(t, s, id, b.name); len(got) != 1 || got[0] != v2 || !b.d.Primary() {
		t.Fatalf("AC3: machine B ran the scope gate under %v (primary %v), want %s\n%s", got, b.d.Primary(), v2, b.log.String())
	}
}
