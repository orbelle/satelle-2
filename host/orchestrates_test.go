package host

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

func TestOnlyASessionOutsideOfSatelleIsHeard(t *testing.T) {
	w := newTrial(t)
	w.edit(configFile, "[machine]\n", "[session]\ngone_after = \"1h\"\n[machine]\n")
	git(t, w.Root, "commit", "--quiet", "--all", "-m", "Say how long a session counts")
	w.apply()
	for _, a := range adapters {
		for _, marker := range a.markers {
			t.Setenv(marker, "")
		}
	}
	for _, name := range []string{"SATELLE_FACTORY", "SATELLE_ITEM", "SATELLE_GATE", "SATELLE_SESSION"} {
		t.Setenv(name, "")
	}
	hears := func(t *testing.T, want bool) {
		t.Helper()
		done, err := HearSession(t.Context(), w.Root, false)
		must(t, err)
		done()
		at, err := w.sessionHeard()
		must(t, err)
		if at.IsZero() == want {
			t.Errorf("a session was heard at %s", at)
		}
		os.Remove(w.runtime(sessionFile))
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
	for _, kind := range []string{ofScript, ofGate, ofAgent} {
		t.Run("under a registered "+kind, func(t *testing.T) {
			file, _, err := w.registered(kind, "")
			must(t, err)
			must(t, register(file))
			hears(t, false)
			must(t, os.Remove(file))
		})
	}
}

func TestASessionIsGoneOnlyOnceItsWholeTimeIsOver(t *testing.T) {
	t.Parallel()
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
	f := &Factory{Root: t.TempDir()}
	must(t, os.MkdirAll(f.runtime(), 0o700))
	must(t, f.hearSession(heard))
	must(t, f.hearSession(heard.Add(-time.Minute)))
	if at, err := f.sessionHeard(); err != nil || !at.Equal(heard) {
		t.Errorf("after an earlier time it was heard at %s and not at %s: %v", at, heard, err)
	}
}

func TestAMachineThatWasRemovedCountsAsGoneForWhoOrchestrates(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	write(t, filepath.Join(w.Root, folder, "workflows/tidy.toml"), `name = "tidy"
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
	git(t, w.Root, "add", "--all")
	git(t, w.Root, "commit", "--quiet", "-m", "Tidy")
	w.apply()
	_, err := w.Book.StartSchedule("tidy", "host 2", []string{"host 1", "host 2"}, func() (string, error) { return w.NewID("tsk") }, conductor)
	must(t, err)
	home, attic := cloud.Host{ID: 1, Machine: "home", This: true, Prime: true, Serves: true}, cloud.Host{ID: 2, Machine: "attic", Serves: true}
	for _, c := range []struct {
		hosts []cloud.Host
		gone  []string
	}{{[]cloud.Host{home, attic}, nil}, {[]cloud.Host{home}, []string{"host 2"}}} {
		must(t, w.setJoined(func(*joined) *joined { return &joined{Server: "http://127.0.0.1:1", Name: "trial", Hosts: c.hosts} }))
		p, err := w.presence()
		must(t, err)
		if !slices.Equal(p.Gone, c.gone) {
			t.Errorf("with %d machines in the list, %q are gone and not %q", len(c.hosts), p.Gone, c.gone)
		}
	}
}
