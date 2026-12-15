package gate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LockDirEnv names an environment variable holding a directory for gate.lock.
// Setting it isolates a test or a nested gate from the host's default cache slot.
const LockDirEnv = "SATELLE_GATE_LOCK"

// ErrQueueWait reports that the gate queue slot stayed busy past its wait bound.
var ErrQueueWait = errors.New("gate queue slot busy")

// QueueWait bounds how long Acquire waits for the host gate slot before
// returning ErrQueueWait so the check records a queue wait instead of hanging.
var QueueWait = time.Minute

// LockPath returns the lock file for the active slot scope: SATELLE_GATE_LOCK/gate.lock
// when set, otherwise os.UserCacheDir()/satelle/gate.lock.
func LockPath() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(LockDirEnv)); dir != "" {
		return filepath.Join(dir, "gate.lock"), nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "satelle", "gate.lock"), nil
}

// Acquire takes one slot in the active scope (LockPath). Closing the handle
// (including on crash) releases it. Never lock the ledger while queued or while
// running a check. Waits at most QueueWait before returning ErrQueueWait.
func Acquire(ctx context.Context) (*os.File, error) {
	return AcquireWithin(ctx, QueueWait)
}

// AcquireWithin is Acquire bounded by wait (a non-positive wait bounds only by ctx).
func AcquireWithin(ctx context.Context, wait time.Duration) (*os.File, error) {
	path, err := LockPath()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	var deadline <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		deadline = timer.C
	}
	for ctx.Err() == nil {
		ok, err := tryLock(file)
		if err != nil {
			file.Close()
			return nil, err
		}
		if ok {
			return file, nil
		}
		select {
		case <-ctx.Done():
			file.Close()
			return nil, ctx.Err()
		case <-deadline:
			file.Close()
			return nil, fmt.Errorf("%w: waited %s for %s", ErrQueueWait, wait, path)
		case <-time.After(25 * time.Millisecond):
		}
	}
	file.Close()
	return nil, ctx.Err()
}
