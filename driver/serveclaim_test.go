package driver

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	claimHelperDir   = "SATELLE_TEST_CLAIM_DIR"
	claimHelperPhase = "SATELLE_TEST_CLAIM_PHASE"
)

// TestMain runs the helper serve instead of the tests when the claim tests
// start this binary as one (SATELLE_TEST_CLAIM_DIR set). The helper is not a
// test of its own, so a normal run neither runs nor skips it.
func TestMain(m *testing.M) {
	if dir := os.Getenv(claimHelperDir); dir != "" {
		serveClaimHelper(dir)
		os.Exit(0)
	}
	if err := testutil.DisableGitFsync(); err != nil {
		panic(err)
	}
	code := testutil.Main(m)
	removeGuardFixtures()
	os.Exit(code)
}

// serveClaimHelper is the serve the claim tests run in another process: it
// claims the factory runtime dir, says so, and on "exec" re-executes itself
// through Reloader.execImage (the reload's exec), after which it takes the
// claim up again.
func serveClaimHelper(dir string) {
	c, err := ClaimServe(dir)
	if err != nil {
		fmt.Printf("refused %v\n", err)
		os.Exit(3)
	}
	in := bufio.NewReader(os.Stdin)
	if os.Getenv(claimHelperPhase) == "reexec" {
		flags, _ := unix.FcntlInt(c.file.Fd(), unix.F_GETFD, 0)
		_, inEnv := os.LookupEnv(serveLockEnv)
		fmt.Printf("reclaimed %d inherited=%v cloexec=%v env=%v\n", os.Getpid(), c.Inherited, flags&unix.FD_CLOEXEC != 0, inEnv)
		_, _ = in.ReadString('\n')
		os.Exit(0)
	}
	fmt.Printf("claimed %d\n", os.Getpid())
	if line, _ := in.ReadString('\n'); strings.TrimSpace(line) != "exec" {
		select {} // held until killed
	}
	self, err := os.Executable()
	if err != nil {
		os.Exit(5)
	}
	env := append(os.Environ(), claimHelperPhase+"=reexec")
	r := &Reloader{Path: self, Args: os.Args, Env: env, Claim: c}
	fmt.Printf("exec failed: %v\n", r.execImage())
	os.Exit(4)
}

// claimHelper is a running serveClaimHelper.
type claimHelper struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
	done  chan struct{}
}

func startClaimHelper(t *testing.T, dir string) *claimHelper {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), claimHelperDir+"="+dir)
	cmd.Stderr = os.Stderr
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
	h := &claimHelper{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout), done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(h.done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-h.done
	})
	return h
}

func (h *claimHelper) line(t *testing.T) string {
	t.Helper()
	got := make(chan string, 1)
	go func() { l, _ := h.out.ReadString('\n'); got <- strings.TrimSpace(l) }()
	select {
	case l := <-got:
		return l
	case <-time.After(30 * time.Second):
		t.Fatal("the helper serve said nothing")
		return ""
	}
}

func refusedBy(t *testing.T, dir string, pid int) {
	t.Helper()
	c, err := ClaimServe(dir)
	var serving *ServingError
	if !errors.As(err, &serving) || serving.PID != pid {
		c.Release()
		t.Fatalf("a second claim: %v, want refused by pid %d", err, pid)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("pid %d", pid)) {
		t.Fatalf("refusal does not name the pid: %v", err)
	}
}

// AC1: a claim held by a running serve refuses every other claim on the
// factory, naming the holder's pid, until it is released.
func TestServeClaimRefusesASecondServe(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	c, err := ClaimServe(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ServeLockFile)); strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("serve.lock holds %q", b)
	}
	refusedBy(t, dir, os.Getpid())
	refusedBy(t, dir, os.Getpid()) // the refused claim changes nothing
	c.Release()
	again, err := ClaimServe(dir)
	if err != nil {
		t.Fatalf("claim after release: %v", err)
	}
	again.Release()

	// Another process's claim refuses this one.
	h := startClaimHelper(t, dir)
	l := h.line(t)
	pid, _ := strconv.Atoi(strings.TrimPrefix(l, "claimed "))
	if pid != h.cmd.Process.Pid {
		t.Fatalf("helper: %q", l)
	}
	refusedBy(t, dir, pid)
}

// AC2: a serve that re-executes itself (the reload's exec) keeps its claim
// through the exec: claims tried all the while are refused, the new image
// (same pid) takes the claim up from the inherited descriptor, marks it
// close-on-exec again and drops it from its environment, so its sessions
// never hold it. Once that serve ends, the claim is free.
func TestServeClaimSurvivesReexecution(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	h := startClaimHelper(t, dir)
	pid := h.cmd.Process.Pid
	if l := h.line(t); l != fmt.Sprintf("claimed %d", pid) {
		t.Fatalf("helper: %q", l)
	}
	var stop atomic.Bool
	var tries, taken atomic.Int64
	var other atomic.Value
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			tries.Add(1)
			c, err := ClaimServe(dir)
			var serving *ServingError
			switch {
			case err == nil:
				taken.Add(1)
				c.Release()
			case !errors.As(err, &serving):
				other.Store(err.Error())
			case serving.PID != 0 && serving.PID != pid:
				other.Store(fmt.Sprintf("refused by pid %d, not %d", serving.PID, pid))
			}
		}
	}()
	time.Sleep(20 * time.Millisecond)
	if _, err := io.WriteString(h.stdin, "exec\n"); err != nil {
		t.Fatal(err)
	}
	l := h.line(t)
	time.Sleep(20 * time.Millisecond)
	stop.Store(true)
	wg.Wait()
	if want := fmt.Sprintf("reclaimed %d inherited=true cloexec=true env=false", pid); l != want {
		t.Fatalf("after the exec: %q, want %q", l, want)
	}
	if n := taken.Load(); n != 0 || tries.Load() < 2 {
		t.Fatalf("another serve took the claim %d time(s) in %d tries around the exec", n, tries.Load())
	}
	if e := other.Load(); e != nil {
		t.Fatalf("a claim around the exec: %v", e)
	}
	refusedBy(t, dir, pid)
	_ = h.stdin.Close()
	select {
	case <-h.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the helper serve did not exit")
	}
	c, err := ClaimServe(dir)
	if err != nil {
		t.Fatalf("claim after the re-executed serve ended: %v", err)
	}
	c.Release()
}

// AC2: a failed exec leaves the claim held by this process, close-on-exec
// again, and the environment it would have passed names the descriptor.
func TestServeClaimAfterAFailedExec(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	c, err := ClaimServe(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	var env []string
	r := &Reloader{Path: "/nonexistent", Args: []string{"x"}, Env: []string{"A=1", serveLockEnv + "=99"}, Claim: c,
		Exec: func(_ string, _, e []string) error { env = e; return syscall.ENOENT }}
	if err := r.execImage(); !errors.Is(err, syscall.ENOENT) {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("A=1 %s=%d", serveLockEnv, c.file.Fd()); strings.Join(env, " ") != want {
		t.Fatalf("exec env %q, want %q", env, want)
	}
	if flags, _ := unix.FcntlInt(c.file.Fd(), unix.F_GETFD, 0); flags&unix.FD_CLOEXEC == 0 {
		t.Fatal("the claim's descriptor is no longer close-on-exec after the failed exec")
	}
	refusedBy(t, dir, os.Getpid())
	// The fork lock was given back: starting a process does not hang.
	if err := exec.Command("true").Run(); err != nil {
		t.Fatal(err)
	}
}

// AC3: a serve killed with SIGKILL leaves serve.lock naming it; the next
// claim succeeds and records its own pid.
func TestServeClaimAfterAKilledServe(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	h := startClaimHelper(t, dir)
	if l := h.line(t); !strings.HasPrefix(l, "claimed ") {
		t.Fatalf("helper: %q", l)
	}
	_ = h.cmd.Process.Signal(syscall.SIGKILL)
	<-h.done
	path := filepath.Join(dir, ServeLockFile)
	if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != strconv.Itoa(h.cmd.Process.Pid) {
		t.Fatalf("serve.lock after the kill: %q", b)
	}
	c, err := ClaimServe(dir)
	if err != nil {
		t.Fatalf("claim after a killed serve: %v", err)
	}
	defer c.Release()
	if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("serve.lock holds %q", b)
	}
}

// A SATELLE_SERVE_LOCK_FD that does not name the claim's file is ignored
// (and dropped from the environment): the claim is taken as usual.
func TestServeClaimIgnoresAForeignDescriptor(t *testing.T) {
	dir := filepath.Join(testutil.TempDir(t), "runtime")
	other, err := os.CreateTemp(t.TempDir(), "other")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	t.Setenv(serveLockEnv, strconv.Itoa(int(other.Fd())))
	c, err := ClaimServe(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	if c.Inherited {
		t.Fatal("a foreign descriptor was taken as the claim")
	}
	if _, ok := os.LookupEnv(serveLockEnv); ok {
		t.Fatal("SATELLE_SERVE_LOCK_FD left in the environment")
	}
	if _, err := other.Stat(); err != nil {
		t.Fatalf("the foreign descriptor was closed: %v", err)
	}
}
