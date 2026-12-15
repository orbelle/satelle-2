package gate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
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
// when set, otherwise os.UserCacheDir()/satelle/gate.lock. It is the default
// host check slot, shared by command checks that declare no resource.
func LockPath() (string, error) {
	return slotPath("gate.lock")
}

// ResourceLockPath returns the lock file of a named check resource, beside the
// default host check slot (gate-<resource>.lock). An empty resource is the
// default slot, LockPath.
func ResourceLockPath(resource string) (string, error) {
	if resource == "" {
		return LockPath()
	}
	if !kernel.ValidResource(resource) {
		return "", fmt.Errorf("invalid gate resource %q", resource)
	}
	return slotPath("gate-" + resource + ".lock")
}

func slotPath(name string) (string, error) {
	if dir := strings.TrimSpace(os.Getenv(LockDirEnv)); dir != "" {
		return filepath.Join(dir, name), nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "satelle", name), nil
}

// Acquire takes one slot in the active scope (LockPath). Closing the handle
// (including on crash) releases it. Never lock the ledger while queued or while
// running a check. Waits at most QueueWait before returning ErrQueueWait.
func Acquire(ctx context.Context) (*os.File, error) {
	return AcquireWithin(ctx, QueueWait)
}

// AcquireWithin is Acquire bounded by wait (a non-positive wait bounds only by ctx).
func AcquireWithin(ctx context.Context, wait time.Duration) (*os.File, error) {
	return AcquireResourceWithin(ctx, "", wait)
}

// AcquireResource takes the slot of a command check's named resource (the
// default host check slot when resource is empty), waiting at most QueueWait.
// Checks on distinct resources never wait for one another.
func AcquireResource(ctx context.Context, resource string) (*os.File, error) {
	return AcquireResourceWithin(ctx, resource, QueueWait)
}

// AcquireResourceWithin is AcquireResource bounded by wait.
func AcquireResourceWithin(ctx context.Context, resource string, wait time.Duration) (*os.File, error) {
	path, err := ResourceLockPath(resource)
	if err != nil {
		return nil, err
	}
	return acquireAny(ctx, []string{path}, wait)
}

// ReviewLockPaths returns the n review slot files (review-0.lock ...) beside
// the host check slot. They are separate from every check slot: a review run
// never holds or waits on gate.lock.
func ReviewLockPaths(n int) ([]string, error) {
	n = max(n, 1)
	paths := make([]string, n)
	for i := range paths {
		path, err := slotPath(fmt.Sprintf("review-%d.lock", i))
		if err != nil {
			return nil, err
		}
		paths[i] = path
	}
	return paths, nil
}

// AcquireReview takes one of n review slots ([driver] max_reviewers), so at
// most n judge or approval runs proceed at once on this host. Waits at most
// QueueWait before returning ErrQueueWait.
func AcquireReview(ctx context.Context, n int) (*os.File, error) {
	return AcquireReviewWithin(ctx, n, QueueWait)
}

// AcquireReviewWithin is AcquireReview bounded by wait.
func AcquireReviewWithin(ctx context.Context, n int, wait time.Duration) (*os.File, error) {
	paths, err := ReviewLockPaths(n)
	if err != nil {
		return nil, err
	}
	return acquireAny(ctx, paths, wait)
}

// acquireAny takes the first free lock among paths, polling until one is free,
// ctx ends or wait (when positive) passes.
func acquireAny(ctx context.Context, paths []string, wait time.Duration) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(paths[0]), 0700); err != nil {
		return nil, err
	}
	var deadline <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		deadline = timer.C
	}
	for ctx.Err() == nil {
		for _, path := range paths {
			file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
			if err != nil {
				return nil, err
			}
			ok, err := tryLock(file)
			if err != nil {
				file.Close()
				return nil, err
			}
			if ok {
				return file, nil
			}
			file.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline:
			return nil, fmt.Errorf("%w: waited %s for %s", ErrQueueWait, wait, strings.Join(paths, ", "))
		case <-time.After(25 * time.Millisecond):
		}
	}
	return nil, ctx.Err()
}
