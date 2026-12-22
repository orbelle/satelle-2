package host

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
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
	begun := filepath.Join(t.TempDir(), "begun")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := tree{dir: t.TempDir()}.git(ctx, "-c", "alias.hold=!touch '"+begun+"'; sleep 20; :", "hold")
		ended <- err
	}()
	for {
		if _, err := os.Stat(begun); err == nil {
			break
		}
		select {
		case err := <-ended:
			t.Fatalf("git ended before it was stopped: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	stop()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("a stopped git call ended without an error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a stopped git call waits for what it started")
	}
}
