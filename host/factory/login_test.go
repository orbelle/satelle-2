package factory_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestAProfileThatPrintsOrHangsDoesNoHarm(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", os.Getenv("PATH"))
	shell := filepath.Join(dir, "shell")
	t.Setenv("SHELL", shell)
	is := func(text string) {
		hosttest.Must(t, os.WriteFile(shell+".new", []byte("#!/bin/sh\n"+text), 0o755))
		hosttest.Must(t, os.Rename(shell+".new", shell))
	}
	const last = "while test \"$1\" != -c; do shift; done\neval \"$2\"\necho goodbye\n"
	p := factory.Programs{First: "/usr/bin:/bin"}
	if !p.Stale() {
		t.Error("a PATH that was never read is taken for known")
	}
	is("echo welcome\necho noise >&2\nPATH=" + dir + ":/gone:$PATH\nexport PATH\n" + last)
	hosttest.Must(t, p.Learn(t.Context()))
	if got := os.Getenv("PATH"); got != dir+":/gone:/usr/bin:/bin" || p.Stale() {
		t.Errorf("the PATH is %s", got)
	}
	hosttest.Must(t, p.Learn(t.Context()))
	if got := os.Getenv("PATH"); got != dir+":/gone:/usr/bin:/bin" {
		t.Errorf("read twice, the PATH is %s", got)
	}
	is("exit 3\n")
	hosttest.Holds(t, p.Learn(t.Context()), "exit status 3")
	is("sleep 300 &\necho $! > " + dir + "/child\nsleep 300\n")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	hosttest.Holds(t, p.Learn(ctx), "did not say its PATH")
	if got := os.Getenv("PATH"); got != dir+":/gone:/usr/bin:/bin" {
		t.Errorf("a shell that fails changed the PATH to %s", got)
	}
	p.There = append(p.There, "/gone")
	if !p.Stale() {
		t.Error("a folder that is gone does not make it look again")
	}
}
