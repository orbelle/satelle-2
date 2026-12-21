package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const placedFlowTOML = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "queue"

[stations]
queue = { gates = ["probe"], next = "review" }
review = { wait = "the operator", next = "done" }
done = { terminal = true }
`

func placedControl(t *testing.T) (*factory.Factory, string) {
	t.Helper()
	control := testutil.TempDir(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = control
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	files := map[string]string{
		"satelle.toml":            "name = \"demo\"\nmode = \"observe\"\n[members.self]\norigin = \"git@example.com:demo.git\"\n",
		"gates.toml":              "[gates]\nprobe = { kind = \"check\", builtin = \"fields\", fields = [{ field = \"title\", op = \"present\" }] }\n",
		"workflows/delivery.toml": placedFlowTOML,
	}
	for name, body := range files {
		path := filepath.Join(control, ".satelle", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".satelle")
	git("commit", "-q", "-m", "policy")
	rev := git("rev-parse", "HEAD")
	p, err := policy.Load(control, rev)
	if err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(testutil.TempDir(t), "demo", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return p.Process, rev, nil }); err != nil {
		t.Fatal(err)
	}
	return f, control
}

func TestAC1AC3TheSweepHoldsAStoryPastItsStartUntilItsLastDependencyIsDoneThenWorksIt(t *testing.T) {
	f, control := placedControl(t)
	main := dependsRaise(t, f, "main.md", "\n## Depends on\none.md\ntwo.md\n")
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log}
	sweep := func() *factory.Item {
		t.Helper()
		if err := d.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		d.Wait()
		return dependsWait(t, f, main)
	}
	for range 3 {
		if it := sweep(); it.Station == "review" {
			break
		}
	}
	if it := dependsWait(t, f, main); it.Station != "review" {
		t.Fatalf("main did not pass its start: at %q, wait %+v\n%s", it.Station, it.CheckWait, log.String())
	}
	one := dependsRaise(t, f, "one.md", "")
	two := dependsRaise(t, f, "two.md", "")
	deps := slices.Sorted(slices.Values([]string{one, two}))
	it := sweep()
	if it.Station != "review" || it.Hold != nil || it.CheckWait == nil || !slices.Equal(it.CheckWait.WaitsFor, deps) ||
		it.CheckWait.Cause != factory.DependencyWaitCause(deps) {
		t.Fatalf("AC1: main at %q, hold %+v, wait %+v\n%s", it.Station, it.Hold, it.CheckWait, log.String())
	}
	for _, dep := range deps {
		if err := f.Park("bob", dep, "closing"); err != nil {
			t.Fatal(err)
		}
		if err := f.CloseStory("bob", dep, strings.Repeat("c", 40), "landed"); err != nil {
			t.Fatal(err)
		}
		it = sweep()
		if dep != deps[len(deps)-1] && (it.CheckWait == nil || !slices.Equal(it.CheckWait.WaitsFor, []string{deps[1]})) {
			t.Fatalf("AC1: one dependency left, wait %+v\n%s", it.CheckWait, log.String())
		}
	}
	if it.Station != "review" || it.Hold != nil || it.CheckWait == nil || len(it.CheckWait.WaitsFor) != 0 || it.CheckWait.Cause != "waits for the operator" {
		t.Fatalf("AC3: the sweep did not work main once its last dependency was done: at %q, hold %+v, wait %+v\n%s", it.Station, it.Hold, it.CheckWait, log.String())
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	cleared := false
	for _, e := range s.ItemEvents(main) {
		if e.Operation == factory.OpDependencyCleared && e.Actor == "satelle" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("AC3: the sweep recorded no dependency clearance")
	}
}
