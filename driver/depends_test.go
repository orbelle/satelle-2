package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const dependsFlowTOML = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "queue"

[stations]
queue = { wait = "the operator", next = "done" }
done = { terminal = true }
`

func dependsControl(t *testing.T) (*factory.Factory, string) {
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
		"workflows/delivery.toml": dependsFlowTOML,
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

func dependsRaise(t *testing.T, f *factory.Factory, source, body string) string {
	t.Helper()
	st, err := factory.ParseStory([]byte("+++\ntitle = \"" + source + "\"\n+++\n## Description\n" + source + "\n" + body))
	if err != nil {
		t.Fatal(err)
	}
	st.Source = source
	r, err := f.NewStory("bob", st)
	if err != nil {
		t.Fatal(err)
	}
	if r.Item.AwaitsConfirmation() {
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
	}
	return r.ID
}

func dependsWait(t *testing.T, f *factory.Factory, id string) *factory.Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Items[id]
}

func TestAC1AC2TheSweepKeepsADependentStoryAtItsStartUntilItsDependencyIsDone(t *testing.T) {
	f, control := dependsControl(t)
	dep := dependsRaise(t, f, "dep.md", "")
	main := dependsRaise(t, f, "main.md", "\n## Depends on\ndep.md\n")
	var log syncLog
	d := &Driver{Factory: f, Control: control, Log: &log}
	if err := d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	it := dependsWait(t, f, main)
	if it.Station != "queue" || it.Hold != nil || it.CheckWait == nil || !strings.Contains(it.CheckWait.Cause, dep) || len(it.CheckWait.WaitsFor) != 1 {
		t.Fatalf("AC1: main at %q, hold %+v, wait %+v\n%s", it.Station, it.Hold, it.CheckWait, log.String())
	}
	if w := dependsWait(t, f, dep).CheckWait; w == nil || w.Cause != "waits for the operator" {
		t.Fatalf("the dependency is not placed as any other: %+v", w)
	}
	if err := f.Park("bob", dep, "closing"); err != nil {
		t.Fatal(err)
	}
	if err := f.CloseStory("bob", dep, strings.Repeat("c", 40), "landed"); err != nil {
		t.Fatal(err)
	}
	if err := d.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	it = dependsWait(t, f, main)
	if it.Station != "queue" || it.Hold != nil || it.CheckWait == nil || it.CheckWait.Cause != "waits for the operator" || len(it.CheckWait.WaitsFor) != 0 {
		t.Fatalf("AC2: main at %q, hold %+v, wait %+v\n%s", it.Station, it.Hold, it.CheckWait, log.String())
	}
}

func TestAC3TheSweepHoldsAStoryWhoseDependencyWasCancelled(t *testing.T) {
	f, control := dependsControl(t)
	dep := dependsRaise(t, f, "dep.md", "")
	main := dependsRaise(t, f, "main.md", "\n## Depends on\ndep.md\n")
	if err := f.CancelStory("bob", dep, "dropped", ""); err != nil {
		t.Fatal(err)
	}
	var log syncLog
	if err := (&Driver{Factory: f, Control: control, Log: &log}).Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	it := dependsWait(t, f, main)
	if it.Hold == nil || it.Hold.Obligation != factory.DependencyCancelled || !strings.Contains(it.Hold.Evidence, dep) {
		t.Fatalf("AC3: hold %+v\n%s", it.Hold, log.String())
	}
}
