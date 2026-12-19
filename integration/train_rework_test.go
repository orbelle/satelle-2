package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

// S22 rework round 1: the review's must-fix items on real Git.

// Must-fix 1: the release-train pack's integration gate is enforced, so a
// repository in observe still extracts a failing story and never lands it.
func TestReleaseTrainPackEnforcesIntegration(t *testing.T) {
	t.Parallel()
	dir, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	p, err := policy.LoadFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if g := p.Gates["integration"]; g.Kind != "check" || g.Mode != kernel.Enforce {
		t.Fatalf("the pack's integration gate: %+v", g)
	}
}

// Must-fix 1: a policy applied after the candidate passed voids the pass.
// The driver reloads the applied policy, rebuilds, retests under it and
// lands only on that enforced pass.
func TestTrainRetestsUnderAPolicyAppliedSinceItPassed(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	applied := ""
	changing := &killAt{TrainLedger: x.f, after: func(step factory.TrainStep) {
		if step.Step != factory.StepTested || applied != "" {
			return
		}
		toml := filepath.Join(x.repo, ".satelle", "satelle.toml")
		body, _ := os.ReadFile(toml)
		writeFile(t, toml, strings.Replace(string(body), "integration = \"sh check.sh\"", "integration = \"sh check.sh && echo policy-two\"", 1))
		git(t, x.repo, "commit", "-q", "-am", "a second policy")
		applied = strings.TrimSpace(git(t, x.repo, "rev-parse", "HEAD"))
		if _, err := x.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
			p, err := policy.Load(x.repo, applied)
			if err != nil {
				return kernel.Process{}, "", err
			}
			return p.Process, applied, nil
		}); err != nil {
			t.Fatal(err)
		}
	}}
	x.sweep(x.train(changing, "satelle", x.repo))
	s := x.state(x.f)
	c := candidates(s)[0]
	x.landedOnce(s, c, a)
	results := events(s, c.ID, factory.OpGateResult)
	if len(results) != 2 {
		t.Fatalf("%d integration runs, want the first and the retest under the new policy\n%s", len(results), x.logged())
	}
	var last factory.CheckResult
	_ = json.Unmarshal([]byte(results[1].Evidence), &last)
	if last.Policy != applied || !strings.Contains(last.Command, "policy-two") || last.Revision != c.Train.Landed {
		t.Fatalf("the landed revision's pass is not under the applied policy %s: %+v", applied, last)
	}
	if p := c.Train.Passed["integration-tests"]; p.Policy != applied || p.Revision != c.Train.Landed {
		t.Fatalf("pass %+v", p)
	}
}

// hubDown is the ledger as a driver sees it when the hub stops answering
// renewals (from the start, or once down is set).
type hubDown struct {
	driver.TrainLedger
	down  atomic.Bool
	after func(factory.TrainStep)
}

func (h *hubDown) Renew(actor, id string, epoch uint64) (*factory.Item, error) {
	if h.down.Load() {
		return nil, errors.New("hub unreachable: connection refused")
	}
	return h.TrainLedger.Renew(actor, id, epoch)
}

func (h *hubDown) RecordTrain(actor, id string, epoch uint64, step factory.TrainStep) error {
	err := h.TrainLedger.RecordTrain(actor, id, epoch, step)
	if err == nil && h.after != nil {
		h.after(step)
	}
	return err
}

// Must-fix 5: the land command runs only right after a successful renewal.
// The hub stops answering after the candidate passed: nothing lands; once
// it answers again the candidate lands.
func TestTrainRenewsRightBeforeLanding(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	before := x.remoteMain()
	h := &hubDown{TrainLedger: x.f}
	h.after = func(step factory.TrainStep) {
		if step.Step == factory.StepTested {
			h.down.Store(true)
		}
	}
	x.sweep(x.train(h, "satelle", x.repo))
	if got := x.remoteMain(); got != before {
		t.Fatalf("landed (main %s) without renewing the lease\n%s", got, x.logged())
	}
	if c := candidates(x.state(x.f))[0]; c.Done || c.Station != "release" {
		t.Fatalf("candidate at %s done %v", c.Station, c.Done)
	}
	h.down.Store(false)
	x.sweep(x.train(h, "satelle", x.repo))
	s := x.state(x.f)
	x.landedOnce(s, candidates(s)[0], a)
}

// Must-fix 5: a lease the driver cannot renew lapses and stops the work in
// flight (here a slow integration run) at nine tenths of the lease: nothing
// is recorded under it and nothing lands.
func TestTrainWorkStopsWhenItsLeaseLapses(t *testing.T) {
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	x.approve(x.f, "Slow to test", map[string]string{"slow": "x\n"})
	before := x.remoteMain()
	h := &hubDown{TrainLedger: x.f}
	h.down.Store(true)
	tr := x.train(h, "satelle", x.repo)
	tr.Lease, tr.Tick = 1500*time.Millisecond, 100*time.Millisecond
	start := time.Now()
	x.sweep(tr)
	if took := time.Since(start); testutil.Overran(took, 15*time.Second) { // the slow check sleeps 30s: a wide margin on a loaded gate host
		t.Fatalf("the work ran %s past its lapsed lease\n%s", took, x.logged())
	}
	s := x.state(x.f)
	c := candidates(s)[0]
	for _, e := range events(s, c.ID, factory.OpTrainStep) {
		if strings.Contains(e.Evidence, "\"step\":\"tested\"") {
			t.Fatalf("a step was recorded after the lease lapsed: %s", e.Evidence)
		}
	}
	if len(events(s, c.ID, factory.OpGateResult)) != 0 || x.remoteMain() != before {
		t.Fatalf("the lapsed work went on\n%s", x.logged())
	}
	if !strings.Contains(x.logged(), "lapsed unrenewed") {
		t.Fatalf("no lapse logged\n%s", x.logged())
	}
}

// Must-fix 6: machine 1 merges and tests the candidate and stops before
// landing. Machine 2, whose clone never had the candidate revision, claims
// it once the lease lapses, fetches the revision from its ref and lands it
// as tested: no rebuild, no retest, no not-fast-forward hold.
func TestASecondMachineLandsACandidateTheFirstTested(t *testing.T) {
	t.Parallel()
	x := trainRepo(t, 1, "sh .satelle/scripts/land.sh {sha} {main} {remote}")
	f := x.ledger(filepath.Join(x.root, "hub"))
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	machine := func(name string) (*replica.Store, string) {
		if err := f.AddPrincipal("bob", name, kernel.Principal{Roles: []string{factory.DriverRole}}); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(x.root, name)
		git(t, x.root, "clone", "-q", x.origin, dir)
		writeFile(t, filepath.Join(dir, ".satelle", "members.local.toml"),
			fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", dir, dir+"-wt"))
		token, err := hub.AddToken(f, "bob", name)
		if err != nil {
			t.Fatal(err)
		}
		runtime := filepath.Join(dir, ".satelle", "runtime")
		if err := replica.Join(t.Context(), runtime, srv.URL, token); err != nil {
			t.Fatal(err)
		}
		st, err := replica.Open(runtime)
		if err != nil {
			t.Fatal(err)
		}
		return st, dir
	}
	s1, d1 := machine("m1")
	s2, d2 := machine("m2")
	a := x.approve(f, "Add a", map[string]string{"a.txt": "a\n"})
	m1 := &killAt{TrainLedger: s1}
	m1.after = func(step factory.TrainStep) {
		if step.Step == factory.StepTested {
			m1.dead.Store(true) // machine 1 stops here
		}
	}
	x.sweep(x.train(m1, "m1", d1))
	cs := candidates(x.state(f))
	if len(cs) != 1 {
		t.Fatalf("machine 1 opened %d candidates\n%s", len(cs), x.logged())
	}
	c := cs[0]
	if c.Station != "release" || c.Done || c.Train.Revision == "" {
		t.Fatalf("machine 1 did not stop after testing: %s\n%s", c.Station, x.logged())
	}
	if _, err := os.Stat(filepath.Join(d2, ".git")); err != nil || gitx.HasCommit(d2, c.Train.Revision) {
		t.Fatal("machine 2 already has the candidate revision")
	}
	x.now.Add(int64(factory.LeaseSeconds+1) * 1000)
	x.sweep(x.train(s2, "m2", d2))
	s := x.state(f)
	c = s.Items[c.ID]
	x.repo, x.wt = d2, d2+"-wt"
	x.landedOnce(s, c, a)
	if n := len(events(s, c.ID, factory.OpGateResult)); n != 1 {
		t.Fatalf("%d integration runs: machine 2 did not land the tested revision", n)
	}
	for _, e := range events(s, c.ID, factory.OpReturn) {
		t.Fatalf("the candidate was rebuilt: %s", e.Evidence)
	}
	if claims := events(s, c.ID, factory.OpTrainClaim); len(claims) != 1 || claims[0].Actor != "m2" {
		t.Fatalf("claims %+v", claims)
	}
}
