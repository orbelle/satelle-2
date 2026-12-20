package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/tui"
)

const serveStandIn = "SATELLE_TEST_SERVE_STAND_IN"

func runStandInServe(dir string) int {
	claim, err := driver.ClaimServe(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer claim.Release()
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

func startServe(t *testing.T, control string, args ...string) int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := &exec.Cmd{Path: exe, Args: append([]string{"satelle", "serve"}, args...),
		Env: append(os.Environ(), serveStandIn+"="+filepath.Join(control, ".satelle", "runtime")), Stderr: os.Stderr}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("the stand-in serve did not claim %s: %q %v", control, line, err)
	}
	return cmd.Process.Pid
}

func (b *buildRepos) serve(build driver.Build) int {
	b.t.Helper()
	pid := startServe(b.t, b.control)
	b.runtimeOf(build, pid)
	return pid
}

func (b *buildRepos) live() int {
	b.t.Helper()
	if b.servePID == 0 {
		b.servePID = startServe(b.t, b.control)
	}
	return b.servePID
}

func otherCheckout(t *testing.T, name string, build driver.Build) (string, int) {
	t.Helper()
	control := testutil.TempDir(t)
	if err := os.MkdirAll(filepath.Join(control, ".satelle", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(control, ".satelle", "satelle.toml"), []byte(fmt.Sprintf("name = %q\nmode = \"observe\"\n", name)), 0o644); err != nil {
		t.Fatal(err)
	}
	pid := startServe(t, control)
	host, _ := os.Hostname()
	data, _ := json.Marshal(driver.Runtime{PID: pid, Host: host, Started: "2026-12-20T00:00:00Z", Path: "/opt/satelle", Build: build})
	if err := os.WriteFile(driver.RuntimeFile(control), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return control, pid
}

func joinedState(b *buildRepos) *factory.State {
	host, _ := os.Hostname()
	s := b.state()
	s.Drivers = map[string]*factory.DriverReport{host: {Host: host, Holder: "driver", MaxParallel: 2, At: time.Now().UnixMilli()}}
	return s
}

func hostStatus(t *testing.T, s *factory.State, project string) (frame.Frame, string) {
	t.Helper()
	driverCache.Lock()
	driverCache.key = ""
	driverCache.Unlock()
	fr, err := monitorFrame(s, project, "")
	if err != nil {
		t.Fatal(err)
	}
	return fr, strings.Join(tui.Status(fr, 400), "\n")
}

func TestAC1StatusFindsTheFactorysServeRunningFromAnotherCheckoutOnThisHost(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b := newBuildRepos(t, "")
	b.runtimeOf(driver.Build{Version: "2.2.107", Commit: b.commits[0], Kind: "release"}, 1<<30)
	_, pid := otherCheckout(t, "factory", driver.Build{Version: "2.2.150", Commit: b.commits[2], Kind: "release"})
	fr, text := hostStatus(t, joinedState(b), b.project())
	if fr.Driver == nil || !fr.Driver.Running || fr.Driver.PID != pid || fr.Driver.Version != "2.2.150" || fr.Driver.Role != "joined" {
		t.Fatalf("AC1: the serve of another checkout of the factory: %+v", fr.Driver)
	}
	if len(fr.Warnings) != 0 || strings.Contains(text, "stopped") {
		t.Fatalf("AC1: a running serve is reported stopped: %+v\n%s", fr.Warnings, text)
	}
	if want := fmt.Sprintf("driver 2.2.150 %.7s release build (running pid %d, joined)", b.commits[2], pid); !strings.Contains(text, want) {
		t.Fatalf("AC1: status lacks %q:\n%s", want, text)
	}
	host, _ := os.Hostname()
	s := joinedState(b)
	s.DriverLease = &factory.DriverLease{Epoch: 3, Holder: "driver", Host: host, Version: "2.2.150", Until: time.Now().Add(time.Minute).UnixMilli()}
	if fr, text := hostStatus(t, s, b.project()); fr.Driver == nil || fr.Driver.Role != "primary" || !strings.Contains(text, fmt.Sprintf("(running pid %d, primary)", pid)) {
		t.Fatalf("AC1: the primary's role: %+v\n%s", fr.Driver, text)
	}
}

func TestAC1StatusPrefersTheServeOfItsOwnCheckout(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b := newBuildRepos(t, "")
	otherCheckout(t, "factory", driver.Build{Version: "2.2.149", Kind: "release"})
	pid := b.serve(driver.Build{Version: "2.2.150", Commit: b.commits[2], Kind: "release"})
	if fr, _ := hostStatus(t, joinedState(b), b.project()); fr.Driver == nil || fr.Driver.PID != pid || fr.Driver.Version != "2.2.150" {
		t.Fatalf("AC1: the checkout's own serve: %+v", fr.Driver)
	}
}

func TestAC2StatusReportsTheServeStoppedWhenNoServeOfTheFactoryRunsOnThisHost(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b := newBuildRepos(t, "")
	otherCheckout(t, "another-factory", driver.Build{Version: "2.2.150", Kind: "release"})
	fr, text := hostStatus(t, joinedState(b), b.project())
	if fr.Driver != nil {
		t.Fatalf("AC2: another factory's serve is taken for this one's: %+v", fr.Driver)
	}
	host, _ := os.Hostname()
	want := fmt.Sprintf("this host (%s) is joined but its satelle serve is stopped; start it: satelle serve", host)
	if len(fr.Warnings) != 1 || fr.Warnings[0].Line() != want || !strings.Contains(text, want) {
		t.Fatalf("AC2: want %q: %+v\n%s", want, fr.Warnings, text)
	}
}

func TestAC3StatusIgnoresADriverRecordWhosePIDIsNotARunningServe(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	b := newBuildRepos(t, "")
	host, _ := os.Hostname()
	want := fmt.Sprintf("this host (%s) is joined but its satelle serve is stopped; start it: satelle serve", host)
	for name, pid := range map[string]int{"a process that is gone": 1 << 30, "a live process that is no serve": os.Getpid()} {
		b.runtimeOf(driver.Build{Version: "2.2.107", Commit: b.commits[0], Kind: "release"}, pid)
		fr, text := hostStatus(t, joinedState(b), b.project())
		if fr.Driver != nil || strings.Contains(text, "2.2.107") {
			t.Fatalf("AC3: %s: the record is not ignored: %+v\n%s", name, fr.Driver, text)
		}
		if len(fr.Warnings) != 1 || fr.Warnings[0].Line() != want {
			t.Fatalf("AC3: %s: %+v", name, fr.Warnings)
		}
	}
	drain := startServe(t, b.control+"-drain", "--drain")
	b.runtimeOf(driver.Build{Version: "2.2.107", Kind: "release"}, drain)
	if fr, _ := hostStatus(t, joinedState(b), b.project()); fr.Driver != nil {
		t.Fatalf("AC3: satelle serve --drain is taken for the serve: %+v", fr.Driver)
	}
}
