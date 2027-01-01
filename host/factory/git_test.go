package factory_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestTheKeyThatStopsServeDoesNotReachItsGitCalls(t *testing.T) {
	out, err := factory.Tree{Dir: t.TempDir()}.Line(t.Context(), "-c", "alias.group=!ps -o pgid= -p $$", "group")
	hosttest.Must(t, err)
	group, err := strconv.Atoi(out)
	hosttest.Must(t, err)
	if group == syscall.Getpgrp() {
		t.Fatal("git is in the process group of serve, so that Ctrl-C ends it before serve knows that it stops")
	}
}

func TestAStoppedGitCallEndsWithWhatItStarted(t *testing.T) {
	begun := filepath.Join(t.TempDir(), "begun")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := factory.Tree{Dir: t.TempDir()}.Git(ctx, "-c", "alias.hold=!touch '"+begun+"'; sleep 20; :", "hold")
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
	for name, call := range map[string]func(ctx context.Context, repo factory.Tree, options ...string) error{
		"update-ref": func(ctx context.Context, repo factory.Tree, options ...string) error {
			_, err := repo.Feed(ctx, "update refs/satelle/tip/one HEAD\n", append(options, "update-ref", "--stdin")...)
			return err
		},
		"fetch": func(ctx context.Context, repo factory.Tree, options ...string) error {
			_, err := repo.Git(ctx, append(options, "fetch", "--quiet", "--no-write-fetch-head", ".", "+HEAD:refs/satelle/new/one")...)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, hooks := t.TempDir(), t.TempDir()
			begun := filepath.Join(hooks, "begun")
			hosttest.Git(t, dir, "init", "--quiet")
			hosttest.Git(t, dir, "-c", "user.name=ann", "-c", "user.email=ann@example.com", "commit", "--quiet", "--allow-empty", "-m", "one")
			hosttest.Must(t, os.WriteFile(filepath.Join(hooks, "reference-transaction"), []byte("#!/bin/sh\n[ \"$1\" = prepared ] || exit 0\ntouch '"+begun+"'\nsleep 1\n"), 0o755))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			ended := make(chan error, 1)
			go func() { ended <- call(ctx, factory.Tree{Dir: dir}, "-c", "core.hooksPath="+hooks) }()
			stopsOnce(t, begun, ended, stop)
			<-ended
			if err := call(t.Context(), factory.Tree{Dir: dir}); err != nil {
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
