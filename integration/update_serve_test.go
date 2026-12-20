package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (x *driverFixture) servingBuild(t *testing.T, serve *serveProc, version string) driver.Runtime {
	t.Helper()
	within(t, 60*time.Second, "serve to run "+version, serve.out.String, func() bool {
		r, err := driver.ReadRuntime(x.repo)
		return err == nil && r.Version == version && r.Alive()
	})
	r, _ := driver.ReadRuntime(x.repo)
	return r
}

func TestAC3UpdateMovesTheServeRunningTheBinaryItReplaces(t *testing.T) {
	srv := bothReleases(t)
	x := releaseDriverRepo(t, srv, olderAssets)
	x.c.env = append(x.c.env, "XDG_CONFIG_HOME="+testutil.TempDir(t))
	serve := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	r := x.servingBuild(t, serve, olderVersion)
	if r.Kind != release.BuildRelease {
		t.Fatalf("AC1: the runtime record names build kind %q, want %q", r.Kind, release.BuildRelease)
	}
	status := x.c.expect(0, x.repo, "status")
	if want := []string{fmt.Sprintf("driver %s %.7s release build (running pid %d, primary)", olderVersion, olderCommit, r.PID), fmt.Sprintf("2 releases behind release %s", fixtureVersion)}; !strings.Contains(status, want[0]) || !strings.Contains(status, want[1]) {
		t.Fatalf("AC1: status lacks %q:\n%s", want, status)
	}

	out := x.c.expect(0, x.repo, "update")
	want := fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (%s, release build): it reloads onto %s between sweeps through its binary reload",
		r.PID, x.repo, x.c.bin, olderVersion, fixtureVersion)
	if !strings.Contains(out, want) {
		t.Fatalf("AC3: update lacks %q:\n%s", want, out)
	}
	moved := x.servingBuild(t, serve, fixtureVersion)
	if moved.PID != r.PID || !moved.Reexec || moved.Kind != release.BuildRelease || !serve.running() {
		t.Fatalf("AC3: the serve did not reload in place: %+v\n%s", moved, serve.out.String())
	}
	status = x.c.expect(0, x.repo, "status")
	if want := []string{fmt.Sprintf("driver %s %.7s release build (running pid %d, primary)", fixtureVersion, releaseCommit, moved.PID), fmt.Sprintf("latest release %s", fixtureVersion)}; !strings.Contains(status, want[0]) || !strings.Contains(status, want[1]) {
		t.Fatalf("AC3: status after the reload lacks %q:\n%s", want, status)
	}
	x.c.expect(0, x.repo, "serve", "--drain")
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, serve.out.String())
	}
}

func TestAC2UpdateNamesTheStepThatMovesAServeOnAnotherBinary(t *testing.T) {
	srv := bothReleases(t)
	config := testutil.TempDir(t)
	x := releaseDriverRepo(t, srv, olderAssets)
	x.c.env = append(x.c.env, "XDG_CONFIG_HOME="+config)
	serve := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	r := x.servingBuild(t, serve, olderVersion)

	h := newUpdateHost(t, olderAssets, srv.URL+"/releases")
	h.env = append(h.env, "XDG_CONFIG_HOME="+config)
	code, out := h.run("update")
	want := fmt.Sprintf("satelle update: satelle serve (pid %d) for %s runs %s (%s, release build), not %s, so this update does not move it: run satelle serve --drain in %s, then start %s serve there once it has stopped",
		r.PID, x.repo, x.c.bin, olderVersion, h.bin, x.repo, h.bin)
	if code != 0 || !strings.Contains(out, want) {
		t.Fatalf("AC2: update exit %d lacks %q:\n%s", code, want, out)
	}
	if got := h.version(h.bin); !strings.HasPrefix(got, "satelle "+fixtureVersion+" ") {
		t.Fatalf("AC2: the updated binary reports %q", got)
	}
	if again, _ := driver.ReadRuntime(x.repo); again.Version != olderVersion || again.PID != r.PID {
		t.Fatalf("AC2: the serve on another binary moved: %+v", again)
	}

	x.c.expect(0, x.repo, "serve", "--drain")
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("AC2: serve exited %v\n%s", err, serve.out.String())
	}
	c := *x.c
	c.bin = h.bin
	moved := &driverFixture{c: &c, repo: x.repo, project: x.project, agentDir: x.agentDir, wtRoot: x.wtRoot}
	next := moved.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	started := moved.servingBuild(t, next, fixtureVersion)
	status := moved.c.expect(0, x.repo, "status")
	if want := []string{fmt.Sprintf("driver %s %.7s release build (running pid %d, primary)", fixtureVersion, releaseCommit, started.PID), fmt.Sprintf("latest release %s", fixtureVersion)}; !strings.Contains(status, want[0]) || !strings.Contains(status, want[1]) {
		t.Fatalf("AC2: status after the step lacks %q:\n%s", want, status)
	}
	moved.c.expect(0, x.repo, "serve", "--drain")
	if err := next.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, next.out.String())
	}
}
