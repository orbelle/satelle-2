package host

import (
	"strconv"
	"syscall"
	"testing"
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
