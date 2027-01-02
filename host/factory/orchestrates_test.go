package factory_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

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
