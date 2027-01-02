package host

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAProfileThatPrintsOrHangsDoesNoHarm(t *testing.T) {
	testutil.OnTheRealClock(t, "it kills, starts or times real processes", testutil.Alone)

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", os.Getenv("PATH"))
	shell := filepath.Join(dir, "shell")
	t.Setenv("SHELL", shell)
	is := func(text string) {
		must(t, os.WriteFile(shell+".new", []byte("#!/bin/sh\n"+text), 0o755))
		must(t, os.Rename(shell+".new", shell))
	}
	const last = "while test \"$1\" != -c; do shift; done\neval \"$2\"\necho goodbye\n"
	p := programs{first: "/usr/bin:/bin"}
	if !p.stale() {
		t.Error("a PATH that was never read is taken for known")
	}
	is("echo welcome\necho noise >&2\nPATH=" + dir + ":/gone:$PATH\nexport PATH\n" + last)
	must(t, p.learn(t.Context()))
	if got := os.Getenv("PATH"); got != dir+":/gone:/usr/bin:/bin" || p.stale() {
		t.Errorf("the PATH is %s", got)
	}
	must(t, p.learn(t.Context()))
	if got := os.Getenv("PATH"); got != dir+":/gone:/usr/bin:/bin" {
		t.Errorf("read twice, the PATH is %s", got)
	}
	is("exit 3\n")
	holds(t, p.learn(t.Context()), "exit status 3")
	is("sleep 300 &\necho $! > " + dir + "/child\nsleep 300\n")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	holds(t, p.learn(ctx), "did not say its PATH")
	if got := os.Getenv("PATH"); got != dir+":/gone:/usr/bin:/bin" {
		t.Errorf("a shell that fails changed the PATH to %s", got)
	}
	p.there = append(p.there, "/gone")
	if !p.stale() {
		t.Error("a folder that is gone does not make it look again")
	}
}
