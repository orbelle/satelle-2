//go:build perf

package lead_test

import (
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

const (
	keepsFor    = 5 * time.Minute
	takenOver   = 32
	holdsItsRun = "#!/bin/sh\nwhile :; do sleep 1; done\n"
)

func fullProcessors(t *testing.T) {
	t.Helper()
	for range runtime.NumCPU() * 5 / 2 {
		loop := exec.CommandContext(t.Context(), "sh", "-c", "while :; do :; done")
		hosttest.Must(t, loop.Start())
		t.Cleanup(func() { loop.Wait() })
	}
}

func TestAMachineThatBecomesPrimeWithFullProcessorsKeepsTheLead(t *testing.T) {
	wait, err := time.ParseDuration(cmp.Or(os.Getenv("TAKEOVER_GIT_WAIT"), "1s"))
	hosttest.Must(t, err)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewSmall(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "small"), holdsItsRun)
	hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "Hold")
	w.Published()
	a, b := s.PairOf(w)
	hosttest.Git(t, b.Root, "remote", "set-url", "origin", hosttest.Git(t, a.Root, "remote", "get-url", "origin"))
	revisions := a.RaisedLongAgo(takenOver)
	a.ServeNow()
	a.Says("this machine is prime under number")
	a.SentAll()
	a.Stop()
	fullProcessors(t)
	path := os.Getenv("PATH")
	if wait > 0 {
		b.GitWaits(wait)
	}
	b.ServeNow()
	b.Until("it is named prime", func() bool { at := b.At(); return at.Led() })
	lead := s.Lead()
	a.ServeNow()
	a.Says("(machine 2) is prime under number")
	for over := time.After(keepsFor); over != nil; {
		s.StillLeads(lead, b)
		select {
		case <-over:
			over = nil
		case <-time.After(time.Second):
		}
	}
	if !b.MayAct() {
		t.Errorf("it has not taken over:\n%s", b.Said.String())
	}
	t.Setenv("PATH", path)
	for id, revision := range revisions {
		p, err := b.Place(t.Context(), id)
		hosttest.Must(t, err)
		if err := b.HasWork(t.Context(), p, revision); err != nil {
			t.Error(err)
		}
	}
}
