package host

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheKeyThatStopsServeDoesNotReachItsGitCalls(t *testing.T) {
	out, err := tree{dir: t.TempDir()}.line(t.Context(), "-c", "alias.group=!ps -o pgid= -p $$", "group")
	must(t, err)
	group, err := strconv.Atoi(out)
	must(t, err)
	if group == syscall.Getpgrp() {
		t.Fatal("git is in the process group of serve, so that Ctrl-C ends it before serve knows that it stops")
	}
}

func TestAStoppedGitCallEndsWithWhatItStarted(t *testing.T) {
	testutil.OnTheRealClock(t, "a git process is held or stopped while it runs", testutil.Alone)

	begun := filepath.Join(t.TempDir(), "begun")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := tree{dir: t.TempDir()}.git(ctx, "-c", "alias.hold=!touch '"+begun+"'; sleep 20; :", "hold")
		ended <- err
	}()
	stopsOnce(t, begun, ended, stop)
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("a stopped git call ended without an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a stopped git call waits for what it started")
	}
}

func TestAGitCallThatIsStoppedWhileItWritesABranchLeavesNoLock(t *testing.T) {
	for name, call := range map[string]func(ctx context.Context, repo tree, options ...string) error{
		"update-ref": func(ctx context.Context, repo tree, options ...string) error {
			_, err := repo.feed(ctx, "update refs/satelle/tip/one HEAD\n", append(options, "update-ref", "--stdin")...)
			return err
		},
		"fetch": func(ctx context.Context, repo tree, options ...string) error {
			_, err := repo.git(ctx, append(options, "fetch", "--quiet", "--no-write-fetch-head", ".", "+HEAD:refs/satelle/new/one")...)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.OnTheRealClock(t, "a git process is held or stopped while it runs", testutil.Alone)

			dir, hooks := t.TempDir(), t.TempDir()
			begun := filepath.Join(hooks, "begun")
			git(t, dir, "init", "--quiet")
			git(t, dir, "-c", "user.name=ann", "-c", "user.email=ann@example.com", "commit", "--quiet", "--allow-empty", "-m", "one")
			must(t, os.WriteFile(filepath.Join(hooks, "reference-transaction"), []byte("#!/bin/sh\n[ \"$1\" = prepared ] || exit 0\ntouch '"+begun+"'\nsleep 1\n"), 0o755))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			ended := make(chan error, 1)
			go func() { ended <- call(ctx, tree{dir: dir}, "-c", "core.hooksPath="+hooks) }()
			stopsOnce(t, begun, ended, stop)
			<-ended
			if err := call(t.Context(), tree{dir: dir}); err != nil {
				t.Fatalf("after a stopped call the same call fails: %v", err)
			}
		})
	}
}

func stopsOnce(t *testing.T, begun string, ended <-chan error, stop func()) {
	t.Helper()
	for {
		if _, err := os.Stat(begun); err == nil {
			stop()
			return
		}
		select {
		case err := <-ended:
			t.Fatalf("git ended before it was stopped: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
