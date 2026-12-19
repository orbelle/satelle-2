//go:build !race

package driver

import (
	"context"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestAC1AnExitedSessionsLeftoversAreTermedThenKilledAfterFiveSeconds(t *testing.T) {
	dir := testutil.TempDir(t)
	script := `sleep 600 > /dev/null 2>&1 & echo $! > grouped.tmp && mv grouped.tmp grouped
bash -c 'set -m; (trap "touch termed" TERM; while :; do sleep 0.1; done) > /dev/null 2>&1 & echo $!' > stubborn.tmp && mv stubborn.tmp stubborn`
	var group int
	p, out, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", script}}, dir, nil, os.Stderr,
		func(g int) error { group = g; return nil })
	if err != nil || out != started {
		t.Fatalf("start: %v %v", out, err)
	}
	grouped, stubborn := readPid(t, filepath.Join(dir, "grouped")), readPid(t, filepath.Join(dir, "stubborn"))
	<-p.exited
	gs, ss := procStat(grouped), procStat(stubborn)
	if len(gs) < 4 || len(ss) < 4 || gs[2] != strconv.Itoa(group) || ss[2] == strconv.Itoa(group) || ss[3] != strconv.Itoa(group) {
		t.Fatalf("AC1: the session (group %d) left %v and %v", group, gs, ss)
	}
	began := time.Now()
	st, ended := reapSession(context.Background(), group)
	took := time.Since(began)
	if st != absent || alive(grouped) || alive(stubborn) {
		t.Fatalf("AC1: after the reap the session is %v, sleep alive %v, stubborn alive %v", st, alive(grouped), alive(stubborn))
	}
	if _, err := os.Stat(filepath.Join(dir, "termed")); err != nil {
		t.Fatal("AC1: the stubborn process was not sent SIGTERM")
	}
	if took < stopGrace || took > stopGrace+2*time.Second {
		t.Fatalf("AC1: a process that ignored SIGTERM was killed after %s, want %s and then SIGKILL", took, stopGrace)
	}
	if !slices.Contains(ended, "sleep") || !slices.Contains(ended, "bash") {
		t.Fatalf("AC1: ended %v", ended)
	}
}

func TestAC1ASessionWhoseLeftoversHeedSIGTERMEndsWithoutTheGrace(t *testing.T) {
	dir := testutil.TempDir(t)
	var group int
	p, out, err := start(context.Background(), Plan{Launcher: kernel.Headless, Start: []string{"sh", "-c", "sleep 600 > /dev/null 2>&1 & echo $! > bg.tmp && mv bg.tmp bg"}},
		dir, nil, os.Stderr, func(g int) error { group = g; return nil })
	if err != nil || out != started {
		t.Fatalf("start: %v %v", out, err)
	}
	bg := readPid(t, filepath.Join(dir, "bg"))
	<-p.exited
	began := time.Now()
	st, ended := reapSession(context.Background(), group)
	if st != absent || alive(bg) || time.Since(began) >= stopGrace || !slices.Equal(ended, []string{"sleep"}) {
		t.Fatalf("AC1: %v after %s, ended %v", st, time.Since(began), ended)
	}
	if st, ended := reapSession(context.Background(), group); st != absent || ended != nil {
		t.Fatalf("AC1: a session with nothing left ended %v (%v)", ended, st)
	}
}
