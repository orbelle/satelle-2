package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
)

func TestAC3AStoryWaitingAtLandLandsAfterAnotherStorysPolicyIsApplied(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := filepath.Join(t.TempDir(), "reviewer")
	if err := writeLocked(script, []byte("#!/bin/sh\nprintf '%s\\n' APPROVED\n"), 0700); err != nil {
		t.Fatal(err)
	}
	repo, project, root := substrateRepo(t, c, map[string]string{"grok": script})
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	first := raise(t, c, repo, "The first process change", "substrate")
	landStory(t, c, f, repo, project, root, first)
	git(t, repo, "push", "-q", "origin", "main")
	waiting := raise(t, c, repo, "The process change waiting at land", "substrate")
	presentStory(t, c, f, repo, project, root, waiting)
	before := snapshotOf(t, project)
	presented, ok := before.ReviewPresentation(waiting)
	if !ok || presented.Policy != before.Policy.Revision {
		t.Fatalf("%s has no reviewed revision under %s: %+v %v", waiting, before.Policy.Revision, presented, ok)
	}

	code, out, errOut := c.exec(repo, "", []string{"SATELLE_ITEM=" + first}, "policy", "apply", "HEAD")
	if code != 0 {
		t.Fatalf("apply %s: %d %s %s", first, code, out, errOut)
	}
	applied := snapshotOf(t, project).Policy.Revision
	if applied == before.Policy.Revision {
		t.Fatalf("the apply of %s left the policy at %s", first, applied)
	}
	if out := c.expect(2, repo, "land", waiting); !strings.Contains(out, "no reviewed revision to land") {
		t.Fatalf("land before the sweep: %s", out)
	}

	log := &syncBuffer{}
	d := &driver.Driver{Factory: f, Control: repo, Log: log, Installed: func([]string) bool { return false }, SlotDir: c.slots}
	if err := d.Sweep(t.Context()); err != nil {
		t.Fatalf("sweep: %v\n%s", err, log.String())
	}
	s := snapshotOf(t, project)
	got, ok := s.ReviewPresentation(waiting)
	if !ok || got.Policy != applied || got.Revision != presented.Revision || got.By != "satelle" || s.Items[waiting].Station != "land" {
		t.Fatalf("after the sweep %s at %s presents %+v %v\n%s", waiting, s.Items[waiting].Station, got, ok, log.String())
	}

	if out := c.expect(0, repo, "land", waiting); !strings.Contains(out, "landed "+waiting) {
		t.Fatalf("land after the sweep: %s", out)
	}
	s = snapshotOf(t, project)
	if s.Items[waiting].Station != "apply" || len(eventsOf(s, "item.land", waiting)) != 1 {
		t.Fatalf("%s after its land: %+v %v", waiting, s.Items[waiting], eventsOf(s, "item.land", waiting))
	}
}

func TestAC1AStationDeclaringACommandAndAWaitStillWaitsAtTheSweep(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := filepath.Join(t.TempDir(), "reviewer")
	if err := writeLocked(script, []byte("#!/bin/sh\nprintf '%s\\n' APPROVED\n"), 0700); err != nil {
		t.Fatal(err)
	}
	repo, project, root := substrateRepoWith(t, c, map[string]string{"grok": script}, func(project string) {
		path := filepath.Join(project, "workflows", "substrate.toml")
		flow := read(t, path)
		waiting := strings.Replace(flow, "command = \"land\"\n", "command = \"land\"\nwait = \"the owner's land\"\n", 1)
		if waiting == flow {
			t.Fatal("the substrate workflow declares no land command")
		}
		writeFile(t, path, waiting)
	})
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	id := raise(t, c, repo, "A process change at a land that waits", "substrate")
	presentStory(t, c, f, repo, project, root, id)

	log := &syncBuffer{}
	d := &driver.Driver{Factory: f, Control: repo, Log: log, Installed: func([]string) bool { return false }, SlotDir: c.slots}
	if err := d.Sweep(t.Context()); err != nil {
		t.Fatalf("sweep: %v\n%s", err, log.String())
	}
	s := snapshotOf(t, project)
	waits := eventsOf(s, factory.OpDriverWait, id)
	if s.Items[id].Station != "land" || len(waits) != 1 || !strings.Contains(waits[0], "waits for the owner's land") {
		t.Fatalf("%s at %s recorded waits %v\n%s", id, s.Items[id].Station, waits, log.String())
	}
}
