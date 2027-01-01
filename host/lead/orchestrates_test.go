package lead_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestOnlyASessionOutsideOfSatelleIsHeard(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit(factory.ConfigFile, "[machine]\n", "[session]\ngone_after = \"1h\"\n[machine]\n")
	hosttest.Git(t, w.Root, "commit", "--quiet", "--all", "-m", "Say how long a session counts")
	w.ApplyNow()
	for _, a := range factory.Adapters {
		for _, marker := range a.Markers {
			t.Setenv(marker, "")
		}
	}
	for _, name := range []string{"SATELLE_FACTORY", "SATELLE_ITEM", "SATELLE_GATE", "SATELLE_SESSION"} {
		t.Setenv(name, "")
	}
	hears := func(t *testing.T, want bool) {
		t.Helper()
		done, err := lead.HearSession(t.Context(), w.Root, false)
		hosttest.Must(t, err)
		done()
		at, err := w.SessionHeard()
		hosttest.Must(t, err)
		if at.IsZero() == want {
			t.Errorf("a session was heard at %s", at)
		}
		os.Remove(w.Runtime(factory.SessionFile))
	}
	t.Run("a person", func(t *testing.T) { hears(t, false) })
	t.Setenv("CLAUDECODE", "1")
	t.Run("a session", func(t *testing.T) { hears(t, true) })
	for _, mark := range []string{"SATELLE_ITEM", "SATELLE_GATE", "SATELLE_SESSION"} {
		t.Run(mark, func(t *testing.T) {
			t.Setenv(mark, "1")
			hears(t, false)
		})
	}
	for _, kind := range []string{factory.OfScript, factory.OfGate, factory.OfAgent} {
		t.Run("under a registered "+kind, func(t *testing.T) {
			file, _, err := w.Registered(kind, "")
			hosttest.Must(t, err)
			hosttest.Must(t, factory.Register(file))
			hears(t, false)
			hosttest.Must(t, os.Remove(file))
		})
	}
}

func TestASessionIsGoneOnlyOnceItsWholeTimeIsOver(t *testing.T) {
	testutil.Beside(t)
	const after = engine.Duration(time.Hour)
	heard := time.Now()
	end := heard.Add(time.Hour)
	if o := query.Orchestrating(heard, after, end); !o.There || !o.Heard.Equal(heard) || o.GoneAfter != after {
		t.Errorf("at the end of its time it is %+v", o)
	}
	if o := query.Orchestrating(heard, after, end.Add(time.Nanosecond)); o.There || !o.Heard.Equal(heard) {
		t.Errorf("after its time it is %+v", o)
	}
	if o := query.Orchestrating(time.Time{}, after, end); o.There || o.Heard != nil {
		t.Errorf("when none was heard it is %+v", o)
	}
	f := &lead.Factory{Factory: &share.Factory{Factory: &work.Factory{Factory: &factory.Factory{Root: t.TempDir()}}}}
	hosttest.Must(t, os.MkdirAll(f.Runtime(), 0o700))
	hosttest.Must(t, f.HearSession(heard))
	hosttest.Must(t, f.HearSession(heard.Add(-time.Minute)))
	if at, err := f.SessionHeard(); err != nil || !at.Equal(heard) {
		t.Errorf("after an earlier time it was heard at %s and not at %s: %v", at, heard, err)
	}
}

func TestAMachineThatWasRemovedCountsAsGoneForWhoOrchestrates(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewTrial(t)
	hosttest.Write(t, filepath.Join(w.Root, factory.Folder, "workflows/tidy.toml"), `name = "tidy"
start = "clean"

[steps.clean]
agent = "writer"
pass = "cleaned"

[steps.cleaned]
end = true

[schedules.tidy]
workflow = "tidy"
every = "24h"
on = "machine"
repository = "child"
`)
	hosttest.Git(t, w.Root, "add", "--all")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Tidy")
	w.ApplyNow()
	_, err := w.Book.StartSchedule("tidy", "host 2", []string{"host 1", "host 2"}, func() (string, error) { return w.NewID("tsk") }, hosttest.Conductor)
	hosttest.Must(t, err)
	home, attic := cloud.Host{ID: 1, Machine: "home", This: true, Prime: true, Serves: true}, cloud.Host{ID: 2, Machine: "attic", Serves: true}
	for _, c := range []struct {
		hosts []cloud.Host
		gone  []string
	}{{[]cloud.Host{home, attic}, nil}, {[]cloud.Host{home}, []string{"host 2"}}} {
		hosttest.Must(t, w.SetJoined(func(*factory.Membership) *factory.Membership {
			return &factory.Membership{Server: "http://127.0.0.1:1", Name: "trial", Hosts: c.hosts}
		}))
		p, err := w.Presence()
		hosttest.Must(t, err)
		if !slices.Equal(p.Gone, c.gone) {
			t.Errorf("with %d machines in the list, %q are gone and not %q", len(c.hosts), p.Gone, c.gone)
		}
	}
}
