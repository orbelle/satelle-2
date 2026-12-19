package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func hostAsset() string {
	return release.Asset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
}

type updateHost struct {
	t        *testing.T
	dir, bin string
	env      []string
}

func newUpdateHost(t *testing.T, assets, base string) *updateHost {
	t.Helper()
	dir, err := filepath.EvalSymlinks(testutil.TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	h := &updateHost{t: t, dir: dir, bin: filepath.Join(dir, "satelle"),
		env: []string{"SATELLE_RELEASE_BASE=" + base, "XDG_CACHE_HOME=" + t.TempDir(), "HOME=" + t.TempDir()}}
	copyExecutable(t, filepath.Join(assets, hostAsset()), h.bin)
	return h
}

func (h *updateHost) run(args ...string) (int, string) {
	h.t.Helper()
	cmd := exec.Command(h.bin, args...)
	cmd.Dir = h.dir
	cmd.Env = commandEnv(h.t, h.env...)
	out, err := cmd.CombinedOutput()
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		h.t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

func (h *updateHost) files() []string {
	h.t.Helper()
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		h.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (h *updateHost) version(path string) string {
	h.t.Helper()
	out, err := fixtureCommand(h.t, path, "version").Output()
	if err != nil {
		h.t.Fatalf("%s version: %v", path, err)
	}
	return strings.TrimSpace(string(out))
}

func releaseLine(version, commit string) string {
	return fmt.Sprintf("satelle %s (schema 3) commit %s release", version, commit)
}

func bothReleases(t *testing.T) *releaseServer {
	t.Helper()
	latest := fixtureRelease(t)
	older := olderRelease(t)
	return serveReleases(t, fixtureVersion, map[string]string{fixtureVersion: latest, olderVersion: older})
}

func TestAC3UpdateCheckReportsHowFarBehindAndChangesNothing(t *testing.T) {
	srv := bothReleases(t)
	h := newUpdateHost(t, olderAssets, srv.URL+"/releases")
	before := readBytes(t, h.bin)
	code, out := h.run("update", "--check")
	for _, want := range []string{"installed " + olderVersion, "latest    " + fixtureVersion, "behind by 2 versions: satelle update"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3: output lacks %q:\n%s", want, out)
		}
	}
	if code != 1 {
		t.Fatalf("AC3: exit %d when behind, want 1\n%s", code, out)
	}
	if !bytes.Equal(readBytes(t, h.bin), before) || !slices.Equal(h.files(), []string{"satelle"}) {
		t.Fatalf("AC3: --check changed the install: %v", h.files())
	}
	for _, p := range srv.asked() {
		if strings.Contains(p, "/download/") {
			t.Fatalf("AC3: --check downloaded %s", p)
		}
	}

	current := newUpdateHost(t, releaseAssets, srv.URL+"/releases")
	code, out = current.run("update", "--check")
	if code != 0 || !strings.Contains(out, "installed "+fixtureVersion) || !strings.Contains(out, "current: no newer release") {
		t.Fatalf("AC3: a current install: exit %d\n%s", code, out)
	}
}

func TestAC4UpdateVerifiesSelfTestsAndKeepsThePreviousBuild(t *testing.T) {
	srv := bothReleases(t)
	h := newUpdateHost(t, olderAssets, srv.URL+"/releases")
	older := readBytes(t, h.bin)
	code, out := h.run("update")
	if code != 0 {
		t.Fatalf("AC4: update: exit %d\n%s", code, out)
	}
	for _, want := range []string{
		"downloaded " + hostAsset() + " of v" + fixtureVersion + ", verified against SHA256SUMS",
		"self-test passed: " + releaseLine(fixtureVersion, releaseCommit),
		"updated " + h.bin + " from " + olderVersion + " to " + fixtureVersion,
		"the previous build is kept as " + h.bin + ".prev",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC4: output lacks %q:\n%s", want, out)
		}
	}
	if got := h.version(h.bin); got != releaseLine(fixtureVersion, releaseCommit) {
		t.Fatalf("AC4: installed %q", got)
	}
	if !bytes.Equal(readBytes(t, h.bin+".prev"), older) || !slices.Equal(h.files(), []string{"satelle", release.Guard, "satelle.prev"}) {
		t.Fatalf("AC4: the old build is not kept as .prev: %v", h.files())
	}
	if code, out := h.run("update"); code != 0 || !strings.Contains(out, "nothing to do") {
		t.Fatalf("AC4: a current update: exit %d\n%s", code, out)
	}

	for _, tc := range []struct {
		name, base, want string
		args             []string
	}{
		{"checksum mismatch", srv.URL + "/tampered/releases", "checksum mismatch", nil},
		{"failed self-test", srv.URL + "/selftest-fails/releases", "self-test failed", nil},
		{"failed download", srv.URL + "/releases", "download of " + srv.URL + "/releases/download/v9.9.9/SHA256SUMS failed", []string{"--to", "9.9.9"}},
		{"unreachable releases", "http://127.0.0.1:1/releases", "latest release", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newUpdateHost(t, olderAssets, tc.base)
			before := readBytes(t, h.bin)
			code, out := h.run(append([]string{"update"}, tc.args...)...)
			if code == 0 || !strings.Contains(out, tc.want) || !strings.Contains(out, "nothing changed") {
				t.Fatalf("AC4: %s: exit %d\n%s", tc.name, code, out)
			}
			if !bytes.Equal(readBytes(t, h.bin), before) || !slices.Equal(h.files(), []string{"satelle"}) {
				t.Fatalf("AC4: %s changed the install: %v", tc.name, h.files())
			}
		})
	}
}

func hostGuardAsset() string {
	return release.GuardAsset(release.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
}

func TestAC2AC5UpdateInstallsTheVerifiedGuardAndKeepsThePrevious(t *testing.T) {
	srv := bothReleases(t)
	h := newUpdateHost(t, olderAssets, srv.URL+"/releases")
	guard := filepath.Join(h.dir, release.Guard)
	writeFile(t, guard, "#!/bin/sh\n# the older guard\nexit 0\n")
	older := readBytes(t, guard)
	code, out := h.run("update")
	if code != 0 {
		t.Fatalf("AC2: update: exit %d\n%s", code, out)
	}
	for _, want := range []string{
		"downloaded " + hostGuardAsset() + " of v" + fixtureVersion + ", verified against SHA256SUMS",
		"installed the upgrade guard " + guard,
		"the previous guard is kept as " + guard + ".prev",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC2: output lacks %q:\n%s", want, out)
		}
	}
	if !bytes.Equal(readBytes(t, guard), readBytes(t, filepath.Join(releaseAssets, hostGuardAsset()))) {
		t.Fatal("AC2: the installed guard is not the release's guard")
	}
	if fi, err := os.Stat(guard); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("AC2: the guard is not executable: %v", err)
	}
	if !bytes.Equal(readBytes(t, guard+".prev"), older) {
		t.Fatal("AC2: the previous guard is not kept as .prev")
	}
	if want := []string{"satelle", release.Guard, release.Guard + ".prev", "satelle.prev"}; !slices.Equal(h.files(), want) {
		t.Fatalf("AC2: files %v, want %v", h.files(), want)
	}
	code, out = h.run("update", "--rollback")
	if code != 0 || !strings.Contains(out, "restored "+guard+" from "+guard+".prev") || !bytes.Equal(readBytes(t, guard), older) {
		t.Fatalf("AC2: --rollback did not restore the guard with the build: exit %d\n%s", code, out)
	}

	tampered := newUpdateHost(t, olderAssets, srv.URL+"/guard-tampered/releases")
	before := readBytes(t, tampered.bin)
	code, out = tampered.run("update")
	if code == 0 || !strings.Contains(out, "checksum mismatch for "+hostGuardAsset()) || !strings.Contains(out, "nothing changed") {
		t.Fatalf("AC2: a tampered guard: exit %d\n%s", code, out)
	}
	if !bytes.Equal(readBytes(t, tampered.bin), before) || !slices.Equal(tampered.files(), []string{"satelle"}) {
		t.Fatalf("AC2: a tampered guard changed the install: %v", tampered.files())
	}
}

func TestAC4UpdateNeverReplacesABuildFromSource(t *testing.T) {
	srv := bothReleases(t)
	c := newCLI(t)
	before := readBytes(t, c.bin)
	code, out, errOut := c.exec(t.TempDir(), "", []string{"SATELLE_RELEASE_BASE=" + srv.URL + "/releases", "XDG_CACHE_HOME=" + t.TempDir()}, "update")
	if code == 0 || !strings.Contains(errOut, "built from source") {
		t.Fatalf("AC4: a dev build: exit %d\n%s%s", code, out, errOut)
	}
	if !bytes.Equal(readBytes(t, c.bin), before) {
		t.Fatal("AC4: a dev build was replaced")
	}
}

func TestAC5UpdateToAVersionAndRollBack(t *testing.T) {
	srv := bothReleases(t)
	h := newUpdateHost(t, releaseAssets, srv.URL+"/releases")
	latest := readBytes(t, h.bin)
	if code, out := h.run("update", "--rollback"); code == 0 || !strings.Contains(out, "no previous build") || !bytes.Equal(readBytes(t, h.bin), latest) {
		t.Fatalf("AC5: rollback with no .prev: exit %d\n%s", code, out)
	}
	code, out := h.run("update", "--to", olderVersion)
	if code != 0 || !strings.Contains(out, "updated "+h.bin+" from "+fixtureVersion+" to "+olderVersion) || !strings.Contains(out, "verified against SHA256SUMS") ||
		!strings.Contains(out, "self-test passed: "+releaseLine(olderVersion, olderCommit)) {
		t.Fatalf("AC5: --to %s: exit %d\n%s", olderVersion, code, out)
	}
	if got := h.version(h.bin); got != releaseLine(olderVersion, olderCommit) || !bytes.Equal(readBytes(t, h.bin+".prev"), latest) {
		t.Fatalf("AC5: --to installed %q", got)
	}
	code, out = h.run("update", "--rollback")
	if code != 0 || !strings.Contains(out, "restored "+h.bin+" from "+h.bin+".prev ("+releaseLine(fixtureVersion, releaseCommit)+")") {
		t.Fatalf("AC5: --rollback: exit %d\n%s", code, out)
	}
	if got := h.version(h.bin); got != releaseLine(fixtureVersion, releaseCommit) || h.version(h.bin+".prev") != releaseLine(olderVersion, olderCommit) {
		t.Fatalf("AC5: after the rollback %q, .prev %q", got, h.version(h.bin+".prev"))
	}
	if code, out := h.run("update", "--to", "2.9"); code == 0 || !strings.Contains(out, "not a published version") {
		t.Fatalf("AC5: --to 2.9: exit %d\n%s", code, out)
	}
	before := readBytes(t, h.bin)
	if code, out := h.run("update", "--to", "v"); code == 0 || !strings.Contains(out, "not a published version") || !bytes.Equal(readBytes(t, h.bin), before) {
		t.Fatalf("AC5: --to v: exit %d\n%s", code, out)
	}
}

func releaseDriverRepo(t *testing.T, srv *releaseServer, assets string) *driverFixture {
	t.Helper()
	x := driverRepo(t, false)
	host, err := filepath.EvalSymlinks(testutil.TempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	x.c.bin = filepath.Join(host, "satelle")
	copyExecutable(t, filepath.Join(assets, hostAsset()), x.c.bin)
	x.c.env = append(x.c.env, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	return x
}

func TestAC7StatusAndDoctorShowTheUpdateAndTheSessionStartDoesNot(t *testing.T) {
	srv := bothReleases(t)
	x := releaseDriverRepo(t, srv, olderAssets)
	want := fmt.Sprintf("satelle %s is installed, %s is the latest release (2 versions behind); update with: satelle update", olderVersion, fixtureVersion)
	if out := x.c.expect(0, x.repo, "status"); !strings.Contains(out, want) {
		t.Fatalf("AC7: status lacks %q:\n%s", want, out)
	}
	if _, out, errOut := x.c.exec(x.repo, "", nil, "doctor"); !strings.Contains(out, want) {
		t.Fatalf("AC7: doctor lacks %q:\n%s%s", want, out, errOut)
	}
	code, out, errOut := x.c.exec(x.repo, strings.ReplaceAll(mustRead(t, filepath.Join("testdata", "claude", "session_start.json")), "__CWD__", jsonEscaped(x.repo)),
		[]string{"CLAUDE_PROJECT_DIR=" + x.repo}, "hook", "claude", "SessionStart")
	if code != 0 || strings.Contains(out, "is the latest release") {
		t.Fatalf("AC3: the session-start context carries the update notice: exit %d\n%s%s", code, out, errOut)
	}
	latestAsked := func() int {
		n := 0
		for _, p := range srv.asked() {
			if p == "/releases/latest" {
				n++
			}
		}
		return n
	}
	if n := latestAsked(); n != 1 {
		t.Fatalf("AC7: the latest release was asked for %d times, want once (then cached)", n)
	}

	slow := releaseDriverRepo(t, srv, olderAssets)
	srv.setDelay(30 * time.Second)
	defer srv.setDelay(0)
	for _, args := range [][]string{{"status"}, {"doctor"}} {
		start := time.Now()
		slow.c.exec(slow.repo, "", nil, args...)
		if took := time.Since(start); testutil.Overran(took, release.CheckWait+3*time.Second) {
			t.Fatalf("AC7: satelle %v waited %s on a release host that does not answer", args, took)
		}
	}
	if n := latestAsked(); n != 2 {
		t.Fatalf("AC7: after a failed check the next command asked again (%d asks), want it cached", n)
	}
}

func driverUpdates(s *factory.State) []factory.DriverUpdated {
	var out []factory.DriverUpdated
	for _, e := range s.Events {
		if e.Operation != factory.OpDriverUpdated {
			continue
		}
		var u factory.DriverUpdated
		if json.Unmarshal([]byte(e.Evidence), &u) == nil {
			out = append(out, u)
		}
	}
	return out
}

func TestAC6ServeUpdatesItselfBetweenSweepsWithoutStoppingASession(t *testing.T) {
	srv := bothReleases(t)
	srv.setLatest(olderVersion)
	x := releaseDriverRepo(t, srv, olderAssets)
	writeFile(t, filepath.Join(x.project, "host.local.toml"), "[driver]\nupdate = \"release\"\nupdate_every = \"200ms\"\n")
	id := x.story(t, "in flight across the update", "await")
	serve := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	session := x.launchedAwait(t, serve, id)
	within(t, 30*time.Second, "a first look at the releases", serve.out.String, func() bool {
		return slices.Contains(srv.asked(), "/releases/latest")
	})
	if !strings.Contains(serve.out.String(), `[driver] update = "release"`) || len(driverUpdates(snapshotOf(t, x.project))) != 0 {
		t.Fatalf("AC6: serve updated with no newer release\n%s", serve.out.String())
	}
	pid := serve.cmd.Process.Pid

	srv.setLatest(fixtureVersion)
	within(t, 60*time.Second, "the driver to restart into "+fixtureVersion, serve.out.String, func() bool {
		r, err := driver.ReadRuntime(x.repo)
		return err == nil && r.Version == fixtureVersion && r.Reexec
	})
	r, _ := driver.ReadRuntime(x.repo)
	if r.PID != pid || !serve.running() {
		t.Fatalf("AC6: the driver is pid %d, serve %d running %v\n%s", r.PID, pid, serve.running(), serve.out.String())
	}
	updates := driverUpdates(snapshotOf(t, x.project))
	if len(updates) != 1 || updates[0].From != olderVersion || updates[0].To != fixtureVersion || updates[0].Path != x.c.bin || updates[0].Host == "" {
		t.Fatalf("AC6: driver.updated %+v\n%s", updates, serve.out.String())
	}
	if !bytes.Equal(readBytes(t, x.c.bin), readBytes(t, filepath.Join(releaseAssets, hostAsset()))) ||
		!bytes.Equal(readBytes(t, x.c.bin+".prev"), readBytes(t, filepath.Join(olderAssets, hostAsset()))) {
		t.Fatal("AC6: the installed file is not the new release with the old one kept as .prev")
	}
	if !running(session) {
		t.Fatalf("AC6: the session stopped across the update\n%s", serve.out.String())
	}
	if s := snapshotOf(t, x.project); len(lapsesOf(s, id)) != 0 || s.Items[id].Lease == nil {
		t.Fatalf("AC6: %s lapsed across the update", id)
	}
	writeFile(t, filepath.Join(x.agentDir, "go-"+id), "")
	x.c.expect(0, x.repo, "serve", "--drain")
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("AC6: serve exited %v\n%s", err, serve.out.String())
	}
	x.presentedOnce(t, id, serve.out.String())
	if n := len(driverUpdates(snapshotOf(t, x.project))); n != 1 {
		t.Fatalf("AC6: %d driver.updated events, want 1", n)
	}
}

func TestAC6ServeNeverUpdatesWithoutTheKeyOrFromSource(t *testing.T) {
	srv := bothReleases(t)
	x := releaseDriverRepo(t, srv, olderAssets)
	older := readBytes(t, x.c.bin)
	id := x.story(t, "worked by a release serve", "await")
	serve := x.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	x.launchedAwait(t, serve, id)
	writeFile(t, filepath.Join(x.agentDir, "go-"+id), "")
	x.c.expect(0, x.repo, "serve", "--drain")
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, serve.out.String())
	}
	if slices.Contains(srv.asked(), "/releases/latest") || !bytes.Equal(readBytes(t, x.c.bin), older) || len(driverUpdates(snapshotOf(t, x.project))) != 0 {
		t.Fatalf("AC6: with the key absent serve looked for or installed an update: %v\n%s", srv.asked(), serve.out.String())
	}

	dev := driverRepo(t, false)
	dev.c.env = append(dev.c.env, "SATELLE_RELEASE_BASE="+srv.URL+"/releases")
	writeFile(t, filepath.Join(dev.project, "host.local.toml"), "[driver]\nupdate = \"release\"\nupdate_every = \"100ms\"\n")
	built := readBytes(t, dev.c.bin)
	devID := dev.story(t, "worked by a serve built from source", "await")
	serve = dev.startServe(t, "--adopt-existing", "--interval", "100ms", "--tick", "200ms")
	dev.launchedAwait(t, serve, devID)
	writeFile(t, filepath.Join(dev.agentDir, "go-"+devID), "")
	dev.c.expect(0, dev.repo, "serve", "--drain")
	if err := serve.exit(t, 60*time.Second); err != nil {
		t.Fatalf("serve exited %v\n%s", err, serve.out.String())
	}
	if !strings.Contains(serve.out.String(), "built from source, and a build from source is never replaced") ||
		slices.Contains(srv.asked(), "/releases/latest") || !bytes.Equal(readBytes(t, dev.c.bin), built) {
		t.Fatalf("AC6: a build from source looked for or installed an update: %v\n%s", srv.asked(), serve.out.String())
	}

	bad := driverRepo(t, false)
	writeFile(t, filepath.Join(bad.project, "host.local.toml"), "[driver]\nupdate = \"always\"\n")
	if out := bad.c.expect(1, bad.repo, "serve", "--once"); !strings.Contains(out, `the only value is "release"`) {
		t.Fatalf("AC6: an unknown update value: %s", out)
	}
}
