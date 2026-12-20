package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/tui"
)

// buildRepos is a control repository whose applied policy (rev) declares
// member app, app's checkout on this host with three commits on main, and
// the driver's runtime record naming commit as the build serve runs.
type buildRepos struct {
	t            *testing.T
	control, app string
	rev          string
	commits      []string // app's main, oldest first
	side         string   // a commit after main on another branch
	servePID     int
}

func (b *buildRepos) git(dir string, args ...string) string {
	b.t.Helper()
	cmd := gitCmd(dir, args...)
	cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newBuildRepos(t *testing.T, driverTable string) *buildRepos {
	t.Helper()
	b := &buildRepos{t: t, control: testutil.TempDir(t), app: testutil.TempDir(t)}
	b.git(b.control, "init", "-q", "-b", "main")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(b.control, ".satelle", "satelle.toml"), "name = \"factory\"\nmode = \"observe\"\n"+
		"[members.app]\norigin = \"git@example.com:app.git\"\nmain = \"main\"\n"+driverTable)
	b.git(b.control, "add", ".satelle/satelle.toml")
	b.git(b.control, "commit", "-q", "-m", "policy")
	b.rev = b.git(b.control, "rev-parse", "HEAD")
	write(filepath.Join(b.control, ".satelle", "members.local.toml"), fmt.Sprintf("[members.app]\ncheckout = %q\nworktrees = %q\n", b.app, filepath.Join(b.app, "..", "wt")))
	b.git(b.app, "init", "-q", "-b", "main")
	for i := range 3 {
		write(filepath.Join(b.app, "f.txt"), fmt.Sprint(i))
		b.git(b.app, "add", ".")
		b.git(b.app, "commit", "-q", "-m", fmt.Sprint("c", i))
		b.commits = append(b.commits, b.git(b.app, "rev-parse", "HEAD"))
	}
	b.git(b.app, "checkout", "-q", "-b", "landed")
	write(filepath.Join(b.app, "g.txt"), "landed")
	b.git(b.app, "add", ".")
	b.git(b.app, "commit", "-q", "-m", "landed")
	b.side = b.git(b.app, "rev-parse", "HEAD")
	b.git(b.app, "checkout", "-q", "main")
	return b
}

func (b *buildRepos) runtime(commit string, pid int) {
	b.t.Helper()
	b.runtimeOf(driver.Build{Version: "2.0.0-test", Commit: commit}, pid)
}

func (b *buildRepos) runtimeOf(build driver.Build, pid int) {
	b.t.Helper()
	host, _ := os.Hostname()
	data, _ := json.Marshal(driver.Runtime{PID: pid, Host: host, Started: "2026-12-16T00:00:00Z", Path: "/opt/satelle", Build: build})
	if err := os.MkdirAll(filepath.Dir(driver.RuntimeFile(b.control)), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(driver.RuntimeFile(b.control), data, 0o600); err != nil {
		b.t.Fatal(err)
	}
}

func (b *buildRepos) state() *factory.State {
	return &factory.State{Policy: &factory.AppliedPolicy{Revision: b.rev}, Items: map[string]*factory.Item{}}
}

func (b *buildRepos) project() string { return filepath.Join(b.control, ".satelle") }

// AC6: satelle status, status --json and tui show the build the local
// satelle serve runs (version, commit, running) from its runtime record and
// whether the member's main is ahead of it: the member is found by the
// checkout holding the build's commit, or named by [driver] member; main's
// tip is the furthest of the last landed revision, origin/main and main.
func TestStatusShowsTheDriverBuildAndWhetherMainIsAhead(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b := newBuildRepos(t, "")
	s := b.state()
	if d := driverBuild(s, b.project()); d != nil {
		t.Fatalf("a driver build without a runtime record: %+v", d)
	}
	b.runtime(b.commits[0], b.live())
	d := driverBuild(s, b.project())
	if d == nil || d.Version != "2.0.0-test" || d.Commit != b.commits[0] || !d.Running || d.Member != "app" ||
		d.State != frame.DriverBehind || d.Ahead != 2 || d.Main != b.commits[2] {
		t.Fatalf("behind by two: %+v", d)
	}
	b.runtime(b.commits[2], b.live())
	if d := driverBuild(s, b.project()); d.State != frame.DriverCurrent || d.Ahead != 0 {
		t.Fatalf("current: %+v", d)
	}
	// The last landing (on another ref here) counts as main's tip.
	s.Items["cnd_00000001"] = &factory.Item{ID: "cnd_00000001", Member: "app", Done: true, Train: &factory.Train{Landed: b.side}}
	s.Events = append(s.Events, factory.Event{Sequence: 9, Subject: "cnd_00000001", Operation: factory.OpTrainStep,
		Evidence: fmt.Sprintf(`{"step":"landed","revision":%q}`, b.side)})
	if d := driverBuild(s, b.project()); d.State != frame.DriverBehind || d.Ahead != 1 || d.Main != b.side {
		t.Fatalf("behind the last landing: %+v", d)
	}
	b.runtime(b.commits[0], 1<<30)
	if d := driverBuild(b.state(), b.project()); d != nil {
		t.Fatalf("a record of a gone process: %+v", d)
	}
	b.runtime("0123456789abcdef0123456789abcdef01234567", b.live())
	if d := driverBuild(b.state(), b.project()); d == nil || d.State != frame.DriverUnknown || d.Why == "" {
		t.Fatalf("unknown commit: %+v", d)
	}

	// status --json and the rendered header (status, tui --once) carry it.
	b.runtime(b.commits[0], b.live())
	fr, err := monitorFrame(b.state(), b.project(), "")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(fr)
	for _, want := range []string{`"driver":{`, `"commit":"` + b.commits[0] + `"`, `"running":true`, `"member":"app"`, `"ahead":2`, `"state":"behind"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("status --json lacks %s: %s", want, data)
		}
	}
	lines := tui.Status(fr, 200)
	want := fmt.Sprintf("driver 2.0.0-test %.7s unknown build (running pid %d, local)  latest release unknown  app main %.7s is 2 ahead", b.commits[0], b.live(), b.commits[2])
	if len(lines) < 2 || !strings.HasPrefix(lines[1], want) {
		t.Fatalf("header %q, want %q", lines[:2], want)
	}
}

// AC6: [driver] member names the member compared, whatever checkout holds
// the commit.
func TestStatusComparesTheDeclaredDriverMember(t *testing.T) {
	b := newBuildRepos(t, "[driver]\nmember = \"app\"\n")
	b.runtime(b.commits[1], b.live())
	if d := driverBuild(b.state(), b.project()); d.Member != "app" || d.State != frame.DriverBehind || d.Ahead != 1 {
		t.Fatalf("declared member: %+v", d)
	}
}

func TestAC3StatusShowsTheReloadHoldTheDriverRecorded(t *testing.T) {
	b := newBuildRepos(t, "")
	const diagnostic = `error: .satelle/workflows/release.toml:stations["approved-prs"].select.workflow: ambiguous selection`
	hold := &driver.ReloadHold{Path: "/opt/satelle", Digest: strings.Repeat("b", 64), Revision: b.rev, Diagnostic: diagnostic, Since: "2026-12-17T10:00:00Z"}
	host, _ := os.Hostname()
	data, _ := json.Marshal(driver.Runtime{PID: b.live(), Host: host, Started: "2026-12-16T00:00:00Z", Path: "/opt/satelle",
		Build: driver.Build{Version: "2.0.0-test", Commit: b.commits[2]}, ReloadHold: hold})
	if err := os.MkdirAll(filepath.Dir(driver.RuntimeFile(b.control)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driver.RuntimeFile(b.control), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if d := driverBuild(b.state(), b.project()); d == nil || d.ReloadHold != hold.Describe() {
		t.Fatalf("driver build %+v, want hold %q", d, hold.Describe())
	}
	fr, err := monitorFrame(b.state(), b.project(), "")
	if err != nil {
		t.Fatal(err)
	}
	if fr.Driver == nil || fr.Driver.ReloadHold != hold.Describe() {
		t.Fatalf("frame driver %+v", fr.Driver)
	}
	js, _ := json.Marshal(fr)
	if !strings.Contains(string(js), `"reload_hold":`) {
		t.Errorf("status --json lacks the reload hold: %s", js)
	}
	out := strings.Join(tui.Status(fr, 400), "\n")
	for _, want := range []string{"RELOAD HELD: reload held since 2026-12-17T10:00:00Z", "rejects the applied policy " + b.rev[:12], diagnostic, "keeps running its current build"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}

	b.runtime(b.commits[2], b.live())
	if d := driverBuild(b.state(), b.project()); d == nil || d.ReloadHold != "" {
		t.Fatalf("a runtime record without a hold shows one: %+v", d)
	}
}

func TestAC1AC4StatusComparesTheDriverWithTheLatestPublishedRelease(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, "/releases/tag/v2.0.5", http.StatusFound)
	}))
	defer srv.Close()
	b := newBuildRepos(t, "")
	header := func() (frame.Frame, string) {
		t.Helper()
		fr, err := monitorFrame(b.state(), b.project(), "")
		if err != nil {
			t.Fatal(err)
		}
		lines := tui.Status(fr, 200)
		if len(lines) < 2 {
			t.Fatalf("no header: %q", lines)
		}
		return fr, lines[1]
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(release.BaseEnv, "http://127.0.0.1:1/releases")
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, b.live())
	refreshLatest(context.Background(), b.project())
	fr, line := header()
	if want := fmt.Sprintf("driver 2.0.1 %.7s dev build (running pid %d, local)  latest release unknown", b.commits[2], b.live()); !strings.HasPrefix(line, want) {
		t.Fatalf("AC4: header %q, want %q", line, want)
	}
	if fr.Driver.Build != "dev" || fr.Driver.Latest != "" || fr.Driver.LatestWhy == "" {
		t.Fatalf("AC4: %+v", fr.Driver)
	}

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(release.BaseEnv, srv.URL+"/releases")
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, 1<<30)
	refreshLatest(context.Background(), b.project())
	if n := asked.Load(); n != 0 {
		t.Fatalf("AC1: with no live driver status asked for the latest release %d times", n)
	}
	b.runtimeOf(driver.Build{Version: "2.0.1", Commit: b.commits[2], Kind: "dev"}, b.live())
	refreshLatest(context.Background(), b.project())
	fr, line = header()
	if want := fmt.Sprintf("driver 2.0.1 %.7s dev build (running pid %d, local)  4 releases behind release 2.0.5", b.commits[2], b.live()); !strings.HasPrefix(line, want) {
		t.Fatalf("AC1: header %q, want %q", line, want)
	}
	data, _ := json.Marshal(fr)
	for _, want := range []string{`"build":"dev"`, `"latest":"2.0.5"`, `"releases_behind":4`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("AC1: status --json lacks %s: %s", want, data)
		}
	}

	b.runtimeOf(driver.Build{Version: "2.0.5", Commit: b.commits[2], Kind: "release"}, b.live())
	if _, line = header(); !strings.HasPrefix(line, fmt.Sprintf("driver 2.0.5 %.7s release build (running pid %d, local)  latest release 2.0.5", b.commits[2], b.live())) {
		t.Fatalf("AC1: a current release build: %q", line)
	}
}

func TestAC3AHostIsNotWarnedBehindAPrimaryRunningADevBuild(t *testing.T) {
	for _, tc := range []struct {
		build, primary string
		want           int
	}{
		{"2.2.123", "2.2.124-dev", 0},
		{"2.2.107", "2.2.123", 16},
		{"2.2.123", "2.2.123", 0},
		{"2.2.123-dev", "2.2.124", 1},
		{"unknown", "2.2.123", 0},
	} {
		if got := releasesBehindPrimary(tc.build, tc.primary); got != tc.want {
			t.Fatalf("AC3: %s against the primary's %s is %d releases behind, want %d", tc.build, tc.primary, got, tc.want)
		}
	}
}
