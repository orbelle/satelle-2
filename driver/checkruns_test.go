package driver

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const fakeGH = `#!/bin/sh
dir=%q
echo "$*" >> "$dir/calls"
case "$1 $2" in
"auth status")
	if [ -e "$dir/signed-out" ]; then echo "You are not logged into any GitHub hosts. To log in, run: gh auth login" >&2; exit 1; fi
	;;
"pr list")
	cat "$dir/pulls"
	;;
"run list")
	wf=; br=
	while [ $# -gt 0 ]; do
		case "$1" in
		--workflow) wf=$2; shift ;;
		--branch) br=$2; shift ;;
		esac
		shift
	done
	f="$dir/runs/$wf@$(echo "$br" | tr / _)"
	if [ -e "$f" ]; then cat "$f"; else echo '[]'; fi
	;;
"run view")
	cat "$dir/log-$3"
	;;
esac
`

type ghFixture struct {
	t   *testing.T
	dir string
	bin string
}

func newGHFixture(t *testing.T) ghFixture {
	t.Helper()
	dir := testutil.TempDir(t)
	g := ghFixture{t: t, dir: dir, bin: filepath.Join(dir, "gh")}
	g.write("gh", fmt.Sprintf(fakeGH, dir))
	if err := os.Chmod(g.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "runs"), 0o700); err != nil {
		t.Fatal(err)
	}
	g.write("pulls", "[]")
	return g
}

func (g ghFixture) write(name, body string) {
	g.t.Helper()
	if err := os.WriteFile(filepath.Join(g.dir, name), []byte(body), 0o600); err != nil {
		g.t.Fatal(err)
	}
}

func (g ghFixture) run(workflow, branch string, id int64, conclusion, sha string) {
	g.write(filepath.Join("runs", workflow+"@"+strings.ReplaceAll(branch, "/", "_")),
		fmt.Sprintf(`[{"databaseId":%d,"attempt":1,"conclusion":%q,"headSha":%q,"url":"https://github.com/orbelle/app/actions/runs/%d"}]`, id, conclusion, sha, id))
}

func (g ghFixture) calls() string {
	b, _ := os.ReadFile(filepath.Join(g.dir, "calls"))
	return string(b)
}

func checkedPolicy() *policy.Policy {
	return &policy.Policy{Process: kernel.Process{Repository: kernel.Repository{Members: map[string]kernel.Member{
		"app": {Origin: "git@github.com:orbelle/app.git", Main: "main", Checks: []string{"Regression", "Native platform checks"}},
		"lib": {Origin: "git@example.com:lib.git", Main: "main"},
	}}}}
}

func checkRunEvents(t *testing.T, f *factory.Factory) []factory.Event {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var out []factory.Event
	for _, e := range s.Events {
		if e.Operation == factory.OpCheckRun {
			out = append(out, e)
		}
	}
	return out
}

func checkDriver(t *testing.T, g ghFixture, log *strings.Builder) (*Driver, *factory.Factory) {
	t.Helper()
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	return &Driver{Factory: f, Control: t.TempDir(), Log: log, GH: g.bin, CheckEvery: time.Nanosecond}, f
}

func sweepChecks(d *Driver, pol *policy.Policy) {
	d.watchChecks(context.Background(), pol)
	d.wg.Wait()
}

func TestAC3AFailedPullRequestCheckIsRecordedOnceForItsRunNotOncePerSweep(t *testing.T) {
	g := newGHFixture(t)
	g.write("pulls", `[{"number":12,"headRefName":"story/sto_1"}]`)
	g.run("Native platform checks", "story/sto_1", 501, "failure", "abc123def4567890")
	g.run("Native platform checks", "main", 400, "success", "0000000000000000")
	g.write("log-501", "native\tgo test\t2026-12-20T01:00:00Z --- FAIL: TestNativeA (0.01s)\nnative\tgo test\t--- FAIL: TestNativeB/sub (0.00s)\nnative\tgo test\t--- FAIL: TestNativeA (0.01s)\n")
	var log strings.Builder
	d, f := checkDriver(t, g, &log)
	pol := checkedPolicy()
	sweepChecks(d, pol)
	sweepChecks(d, pol)
	sweepChecks(d, pol)
	events := checkRunEvents(t, f)
	if len(events) != 1 {
		t.Fatalf("AC3: %d check.run events over three sweeps, want 1: %+v\n%s", len(events), events, log.String())
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	failures := s.CheckFailures()
	if len(failures) != 1 {
		t.Fatalf("AC3: failures %+v", failures)
	}
	r := failures[0]
	if r.Member != "app" || r.Workflow != "Native platform checks" || r.Branch != "story/sto_1" || r.Pull != 12 || r.Run != 501 ||
		r.Commit != "abc123def4567890" || r.URL != "https://github.com/orbelle/app/actions/runs/501" ||
		strings.Join(r.Failing, ",") != "TestNativeA,TestNativeB/sub" {
		t.Fatalf("AC3: the observation %+v", r)
	}
	if n := strings.Count(g.calls(), "run view 501"); n != 1 {
		t.Fatalf("AC3: the failed run's log was read %d times\n%s", n, g.calls())
	}
	if strings.Contains(g.calls(), "lib") || strings.Count(log.String(), "andon: check: ") != 1 {
		t.Fatalf("AC3: calls\n%s\nlog\n%s", g.calls(), log.String())
	}
	rows := frame.AttentionOf(frame.Build(s, frame.Settings{Now: time.Now()}), time.Now())
	found := false
	for _, a := range rows {
		if a.Kind == frame.AttentionCheck && strings.Contains(a.Cause, "pull request #12") && strings.Contains(a.Cause, "TestNativeA") {
			found = true
		}
	}
	if !found {
		t.Fatalf("AC3: attention %+v", rows)
	}

	g.write("pulls", "[]")
	sweepChecks(d, pol)
	if s, err = f.Snapshot(); err != nil {
		t.Fatal(err)
	}
	if failures := s.CheckFailures(); len(failures) != 0 || len(checkRunEvents(t, f)) != 2 {
		t.Fatalf("AC3: a closed pull request's failure is still listed: %+v", failures)
	}
}

func TestAC4GhNotSignedInIsReportedOnceAndTheDriverContinues(t *testing.T) {
	g := newGHFixture(t)
	g.write("signed-out", "")
	g.run("Regression", "main", 900, "failure", "fedcba9876543210")
	g.write("log-900", "--- FAIL: TestNightly (1.00s)\n")
	var log strings.Builder
	d, f := checkDriver(t, g, &log)
	pol := checkedPolicy()
	sweepChecks(d, pol)
	sweepChecks(d, pol)
	if n := strings.Count(log.String(), "gh is not signed in on this host"); n != 1 {
		t.Fatalf("AC4: the signed-out gh was reported %d times\n%s", n, log.String())
	}
	if strings.Contains(g.calls(), "run list") || len(checkRunEvents(t, f)) != 0 {
		t.Fatalf("AC4: runs were read while gh is signed out\n%s", g.calls())
	}
	if !strings.Contains(log.String(), "You are not logged into any GitHub hosts") {
		t.Fatalf("AC4: the report does not say why\n%s", log.String())
	}

	if err := os.Remove(filepath.Join(g.dir, "signed-out")); err != nil {
		t.Fatal(err)
	}
	sweepChecks(d, pol)
	events := checkRunEvents(t, f)
	if len(events) != 1 || !strings.Contains(events[0].Evidence, "TestNightly") {
		t.Fatalf("AC4: the driver did not continue once gh signed in: %+v\n%s", events, log.String())
	}
	if !strings.Contains(log.String(), "gh is signed in again") {
		t.Fatalf("AC4: log\n%s", log.String())
	}
}
