package driver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixtureSource is one program linked in several modes (-X main.mode):
// "panic" panics in init, "flags" rejects serve's flags, "exit1" exits 1
// at once, "hang" never returns, "good" (the previous build) writes the
// file $GUARD_MARKER names and exits 0, "selftest" passes serve
// --self-test.
const fixtureSource = `package main

import (
	"flag"
	"os"
	"time"
)

var mode string

func init() {
	if mode == "panic" {
		panic("a build that panics in init")
	}
}

func main() {
	switch mode {
	case "flags":
		flag.CommandLine.Parse(os.Args[1:])
		flag.Parse()
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		fs.Parse(os.Args[2:])
	case "exit1":
		os.Exit(1)
	case "hang":
		for {
			time.Sleep(time.Hour)
		}
	case "good":
		os.WriteFile(os.Getenv("GUARD_MARKER"), []byte("the previous build runs\n"), 0o600)
	case "selftest":
		if len(os.Args) > 2 && os.Args[1] == "serve" && os.Args[2] == "--self-test" {
			println("self-test: passed")
			return
		}
		os.Exit(9)
	}
}
`

var (
	fixtureOnce sync.Once
	fixtureDir  string
	fixtureErr  error
)

// fixtureBuild is the fixture executable of mode (built once per mode).
func fixtureBuild(t *testing.T, mode string) string {
	t.Helper()
	fixtureOnce.Do(func() {
		fixtureDir, fixtureErr = os.MkdirTemp("", "satelle-guard-fixtures-")
		if fixtureErr != nil {
			return
		}
		src := filepath.Join(fixtureDir, "src")
		if fixtureErr = os.MkdirAll(src, 0o755); fixtureErr != nil {
			return
		}
		if fixtureErr = os.WriteFile(filepath.Join(src, "go.mod"), []byte("module fixture\n\ngo 1.21\n"), 0o644); fixtureErr != nil {
			return
		}
		fixtureErr = os.WriteFile(filepath.Join(src, "main.go"), []byte(fixtureSource), 0o644)
	})
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	out := filepath.Join(fixtureDir, mode)
	if _, err := os.Stat(out); err == nil {
		return out
	}
	cmd := exec.Command("go", "build", "-o", out, "-ldflags", "-X main.mode="+mode, ".")
	cmd.Dir = filepath.Join(fixtureDir, "src")
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off", "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the %s fixture: %v\n%s", mode, err, b)
	}
	return out
}

// removeGuardFixtures removes the fixture executables the guard tests
// built; the package's TestMain (serveclaim_test.go) calls it after the run.
func removeGuardFixtures() {
	if fixtureDir != "" {
		os.RemoveAll(fixtureDir)
	}
}

func guardScript(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "scripts", "upgrade-guard.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	tmp := to + ".tmp"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, to); err != nil {
		t.Fatal(err)
	}
}

// unit plays the user unit of docs/RUN.md around the executable bin:
// Restart=always, WatchdogSec (watchdog: a run that outlives it is killed,
// as systemd kills a build that stops pinging), ExecStopPost and
// ExecStartPre running the guard on file. The first run is the
// re-execution into the new build, which is no service start (no
// ExecStartPre); every later run is a service start. It returns the
// executables' digests in the order they ran.
func unit(t *testing.T, bin, file, marker string, watchdog time.Duration, starts int) []string {
	t.Helper()
	guard := guardScript(t)
	sh := func(env []string, args ...string) {
		cmd := exec.Command("sh", append([]string{guard}, args...)...)
		cmd.Env = append(os.Environ(), env...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("guard %v: %v\n%s", args, err, b)
		}
	}
	var ran []string
	for start := range starts {
		if start > 0 {
			sh(nil, "start", file) // ExecStartPre
		}
		digest, err := Digest(bin)
		if err != nil {
			t.Fatal(err)
		}
		ran = append(ran, digest)
		ctx, cancel := context.WithTimeout(context.Background(), watchdog)
		cmd := exec.CommandContext(ctx, bin, "serve", "--interval", "5s")
		cmd.Env = append(os.Environ(), "GUARD_MARKER="+marker)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err = cmd.Run()
		watchdogFired := ctx.Err() != nil
		cancel()
		var env []string
		var exitErr *exec.ExitError
		switch {
		case watchdogFired:
			env = []string{"SERVICE_RESULT=watchdog", "EXIT_CODE=killed", "EXIT_STATUS=ABRT"}
		case errors.As(err, &exitErr):
			env = []string{"SERVICE_RESULT=exit-code", "EXIT_CODE=exited", fmt.Sprintf("EXIT_STATUS=%d", exitErr.ExitCode())}
		case err != nil:
			t.Fatal(err)
		default:
			env = []string{"SERVICE_RESULT=success", "EXIT_CODE=exited", "EXIT_STATUS=0"}
		}
		if _, err := os.Stat(marker); err == nil {
			return ran // the previous build runs: the unit stays up
		}
		sh(env, "stopped", file) // ExecStopPost
	}
	return ran
}

// AC8 (story 13): the guard script (POSIX sh, run as ExecStopPost and
// ExecStartPre) restores satelle.prev over the executable at the service
// start after the new build died, without running the new build again,
// and marks the attempt rolled back with the exit status the service
// reported. Fixture builds that panic in init, reject their flags, exit 1
// at once and hang each end with the previous build running, each run
// exactly once.
func TestTheGuardRestoresThePreviousBuildOfABuildThatCannotRun_AC8(t *testing.T) {
	prevBuild := fixtureBuild(t, "good")
	prevDigest, _ := Digest(prevBuild)
	for _, tc := range []struct {
		mode, status string
	}{
		{"panic", "exit-code: exited 2"},
		{"flags", "exit-code: exited 2"},
		{"exit1", "exit-code: exited 1"},
		{"hang", "watchdog: killed ABRT"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "satelle")
			copyFile(t, prevBuild, bin+PrevSuffix) // the install contract keeps the previous build
			copyFile(t, fixtureBuild(t, tc.mode), bin)
			newDigest, _ := Digest(bin)
			control := t.TempDir()
			a := Attempt{State: AttemptPending, From: prevDigest, To: newDigest, Path: bin, Prev: bin + PrevSuffix,
				Candidate: "cnd_12345678", Deadline: time.Now().Add(2 * time.Minute).Format(time.RFC3339Nano), Health: "2m0s"}
			if err := writeJSON(UpgradeFile(control), a); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(t.TempDir(), "prev-runs")
			ran := unit(t, bin, UpgradeFile(control), marker, 2*time.Second, 4)
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("the previous build is not running after %d run(s)", len(ran))
			}
			if got, _ := Digest(bin); got != prevDigest {
				t.Fatal("the executable is not the previous build")
			}
			news := 0
			for _, d := range ran {
				if d == newDigest {
					news++
				}
			}
			if news != 1 || len(ran) != 2 {
				t.Fatalf("runs %d, of the new build %d: the guard must restore without running it again", len(ran), news)
			}
			got, err := ReadAttempt(control)
			if err != nil || got == nil {
				t.Fatalf("attempt %v %v", got, err)
			}
			if got.State != AttemptRolledBack || got.Status != tc.status || got.To != newDigest || got.Candidate != "cnd_12345678" {
				t.Fatalf("attempt after the guard: %+v", got)
			}
			if _, err := os.Stat(bin + PrevSuffix); err != nil {
				t.Fatal("the guard consumed satelle.prev")
			}
		})
	}
}

// AC8 (story 13): the guard leaves anything but a pending attempt alone,
// and marks an attempt whose previous build is missing unrestorable
// without failing the service start.
func TestTheGuardLeavesSettledAttemptsAlone_AC8(t *testing.T) {
	guard := guardScript(t)
	run := func(args ...string) string {
		out, err := exec.Command("sh", append([]string{guard}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("guard %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	control := t.TempDir()
	run("start", UpgradeFile(control)) // no attempt: nothing to do
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle")
	copyFile(t, fixtureBuild(t, "exit1"), bin)
	before, _ := os.ReadFile(bin)
	a := Attempt{State: AttemptRolledBack, From: strings.Repeat("1", 64), To: strings.Repeat("2", 64), Path: bin, Prev: bin + PrevSuffix}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	run("start", UpgradeFile(control))
	if got, _ := ReadAttempt(control); got.State != AttemptRolledBack {
		t.Fatalf("a settled attempt changed: %+v", got)
	}
	a.State = AttemptPending
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	out := run("start", UpgradeFile(control))
	got, _ := ReadAttempt(control)
	after, _ := os.ReadFile(bin)
	if got.State != AttemptUnrestorable || !strings.Contains(got.Reason, "no previous build") || !bytes.Equal(before, after) || !strings.Contains(out, "unguarded") {
		t.Fatalf("missing previous build: %+v\n%s", got, out)
	}
}

// AC9 (story 13): with an unsettled attempt the reference install script
// refuses to replace satelle.prev, exits non-zero and names the pending
// attempt; without one it builds the landed revision in a clean detached
// checkout, runs the staged build's serve --self-test, places the guard
// beside the executable and renames the build into place keeping
// satelle.prev. A staged build that fails its self-test installs nothing.
func TestTheReferenceInstallRefusesWhileAnAttemptIsPending_AC9(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "scripts", "install-landed.sh"))
	if err != nil {
		t.Fatal(err)
	}
	control := t.TempDir()
	dir := t.TempDir()
	bin := filepath.Join(dir, "satelle")
	copyFile(t, fixtureBuild(t, "good"), bin)
	copyFile(t, fixtureBuild(t, "exit1"), bin+PrevSuffix)
	prevBefore, _ := os.ReadFile(bin + PrevSuffix)
	a := Attempt{State: AttemptPending, From: strings.Repeat("1", 64), To: strings.Repeat("2", 64), Path: bin, Prev: bin + PrevSuffix}
	if err := writeJSON(UpgradeFile(control), a); err != nil {
		t.Fatal(err)
	}
	// The member checkout: a repository holding the guard script.
	member := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.email", "f@example.com"}, {"config", "user.name", "F"}} {
		if out, err := exec.Command("git", append([]string{"-C", member}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(member, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, guardScript(t), filepath.Join(member, "scripts", "upgrade-guard.sh"))
	cmd := exec.Command("git", "-C", member, "add", "-A")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", member, "commit", "-qm", "landed").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	shaOut, _ := exec.Command("git", "-C", member, "rev-parse", "HEAD").Output()
	sha := strings.TrimSpace(string(shaOut))
	install := func(build string) (int, string) {
		cmd := exec.Command("sh", script, sha)
		cmd.Dir = member
		// As the train runs a post-land command: under the candidate's
		// SATELLE_ITEM (the real build's self-test runs there too; see
		// integration TestServeSelfTestChecksTheBuildReadOnly_AC1).
		cmd.Env = append(os.Environ(), "SATELLE_ITEM=can_0001", "SATELLE_CONTROL="+control, "SATELLE_DRIVER_BIN="+bin, "SATELLE_BUILD="+build)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode(), string(out)
	}
	build := "cp " + fixtureBuild(t, "selftest") + ` "$1"`
	code, out := install(build)
	if code == 0 || !strings.Contains(out, "refused") || !strings.Contains(out, UpgradeFile(control)) || !strings.Contains(out, "unsettled") {
		t.Fatalf("install with a pending attempt: exit %d\n%s", code, out)
	}
	if after, _ := os.ReadFile(bin + PrevSuffix); !bytes.Equal(prevBefore, after) {
		t.Fatal("satelle.prev was replaced while an attempt was pending")
	}
	if err := os.Remove(UpgradeFile(control)); err != nil {
		t.Fatal(err)
	}
	running, _ := os.ReadFile(bin)
	code, out = install("cp " + fixtureBuild(t, "exit1") + ` "$1"`) // fails its self-test
	if after, _ := os.ReadFile(bin); code == 0 || !bytes.Equal(after, running) || !strings.Contains(out, "self-test") {
		t.Fatalf("a staged build failing its self-test: exit %d\n%s", code, out)
	}
	code, out = install(build)
	if code != 0 {
		t.Fatalf("install: exit %d\n%s", code, out)
	}
	staged, _ := os.ReadFile(fixtureBuild(t, "selftest"))
	if now, _ := os.ReadFile(bin); !bytes.Equal(now, staged) {
		t.Fatal("the staged build is not in place")
	}
	if prev, _ := os.ReadFile(bin + PrevSuffix); !bytes.Equal(prev, running) {
		t.Fatal("the running build was not kept as satelle.prev")
	}
	if fi, err := os.Stat(filepath.Join(dir, GuardName)); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("the guard is not placed beside the executable: %v", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".satelle.staged.*"))
	if len(leftovers) != 0 {
		t.Fatalf("staging left %v", leftovers)
	}
}
