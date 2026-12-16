package driver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// One satelle serve runs per factory per host. Its claim is an exclusive
// flock on the factory runtime's serve.lock, which holds the claimant's
// process ID. The kernel releases the lock when the process ends, however
// it ends (a SIGKILL included), so a stale file never blocks the next
// serve, and the file is never removed (removing a locked file lets two
// processes lock two different files of one name).
//
// A serve that re-executes itself (reload.go) keeps the claim: the lock's
// descriptor is passed through exec (close-on-exec cleared, its number in
// SATELLE_SERVE_LOCK_FD), so the lock is held throughout and the new image
// takes it up again in ClaimServe, with no window in which another serve
// could take it.

// ServeLockFile is the single-serve claim's file in the factory runtime.
const ServeLockFile = "serve.lock"

// serveLockEnv names the claim's descriptor across a re-execution.
const serveLockEnv = "SATELLE_SERVE_LOCK_FD"

// ServeClaim is this process's claim to be the one satelle serve of a
// factory on this host.
type ServeClaim struct {
	file *os.File
	path string
	// Inherited is set when the claim came through a re-execution.
	Inherited bool
}

// ServingError is the claim refused: another serve holds it.
type ServingError struct {
	PID  int // 0 when the holder has not recorded itself yet
	Path string
}

func (e *ServingError) Error() string {
	who := "another satelle serve"
	if e.PID > 0 {
		who = fmt.Sprintf("satelle serve (pid %d)", e.PID)
	}
	return fmt.Sprintf("%s already runs for this factory on this host (it holds %s)", who, e.Path)
}

// ClaimServe claims the factory whose runtime is dir for this process, or
// returns a *ServingError naming the serve that holds it. A claim passed
// through a re-execution of this process is taken up again.
func ClaimServe(dir string) (*ServeClaim, error) {
	path := filepath.Join(dir, ServeLockFile)
	if c := inheritedClaim(path); c != nil {
		return c, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("serve claim: %w", err)
	}
	c := &ServeClaim{file: f, path: path}
	if err := c.lock(); err != nil {
		f.Close()
		return nil, err
	}
	return c, nil
}

// inheritedClaim takes up the claim's descriptor an earlier image of this
// process passed through exec. Anything else in SATELLE_SERVE_LOCK_FD (no
// such descriptor, another file) is ignored and left alone.
func inheritedClaim(path string) *ServeClaim {
	v, ok := os.LookupEnv(serveLockEnv)
	if !ok {
		return nil
	}
	// Sessions this serve starts get its environment: they never see it.
	_ = os.Unsetenv(serveLockEnv)
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil
	}
	var held, named syscall.Stat_t
	if syscall.Fstat(fd, &held) != nil || syscall.Stat(path, &named) != nil || held.Dev != named.Dev || held.Ino != named.Ino {
		return nil
	}
	syscall.CloseOnExec(fd) // the sessions it starts must not hold the claim
	c := &ServeClaim{file: os.NewFile(uintptr(fd), path), path: path, Inherited: true}
	if c.lock() != nil {
		// Not the claim after all (another process holds the lock); the
		// fresh claim below refuses with its holder.
		_ = c.file.Close()
		return nil
	}
	return c
}

// lock takes the exclusive lock without waiting (on the inherited
// descriptor it is already held, and taking it again succeeds) and records
// this process in the file.
func (c *ServeClaim) lock() error {
	err := syscall.Flock(int(c.file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return &ServingError{PID: holder(c.path), Path: c.path}
	}
	if err != nil {
		return fmt.Errorf("serve claim %s: %w", c.path, err)
	}
	if err := c.file.Truncate(0); err != nil {
		return err
	}
	_, err = c.file.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return err
}

// holder reads the claimant's process ID, waiting briefly for a claimant
// that has just taken the lock to record itself.
func holder(path string) int {
	for range 20 {
		b, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0
}

// Release gives the claim up (the process ending does too).
func (c *ServeClaim) Release() {
	if c == nil || c.file == nil {
		return
	}
	_ = c.file.Truncate(0)
	_ = c.file.Close()
	c.file = nil
}

// inherit readies the claim to pass through exec: its descriptor stays
// open across exec and env names it. Until restore is called no process is
// forked (syscall.ForkLock), so no child of this one ever inherits the
// lock; restore undoes it when exec returns.
func (c *ServeClaim) inherit(env []string) ([]string, func(), error) {
	syscall.ForkLock.RLock()
	fd := int(c.file.Fd())
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
		syscall.ForkLock.RUnlock()
		return nil, nil, fmt.Errorf("keep the serve claim across exec: %w", err)
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, serveLockEnv+"=") {
			out = append(out, kv)
		}
	}
	out = append(out, serveLockEnv+"="+strconv.Itoa(fd))
	return out, func() {
		syscall.CloseOnExec(fd)
		syscall.ForkLock.RUnlock()
	}, nil
}
