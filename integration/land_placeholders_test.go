package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestAC2SatelleLandFastForwardsTheRemoteMainThroughLandSh(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	c := newCLI(t)
	t.Setenv("PATH", filepath.Dir(c.bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := filepath.Join(t.TempDir(), "reviewer")
	if err := writeLocked(script, []byte("#!/bin/sh\nprintf '%s\\n' APPROVED\n"), 0700); err != nil {
		t.Fatal(err)
	}
	fixtureLand := `land = "git fetch -q origin && git -c user.name=Fixture -c user.email=fixture@example.com merge --no-ff --no-edit origin/story/$1"`
	repo, project, root := substrateRepoWith(t, c, map[string]string{"grok": script}, func(project string) {
		settings := filepath.Join(project, "satelle.toml")
		text := read(t, settings)
		if !strings.Contains(text, fixtureLand) {
			t.Fatalf("the fixture's land command changed: %s", text)
		}
		writeFile(t, settings, strings.Replace(text, fixtureLand, `land = "sh {scripts}/land.sh {sha} {main} {remote}"`, 1))
		copyPolicyFile(t, "release-train", "scripts/land.sh", filepath.Join(project, "scripts", "land.sh"))
	})
	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	id := raise(t, c, repo, "Landed through land.sh", "substrate")
	presentStory(t, c, f, repo, project, root, id)
	reviewed := presentedOf(t, project, id).Revision
	localMain := strings.TrimSpace(git(t, repo, "rev-parse", "main"))
	if out := c.expect(0, repo, "land", id); !strings.Contains(out, "landed "+id+" at "+reviewed) {
		t.Fatalf("land: %s", out)
	}
	origin := filepath.Join(filepath.Dir(repo), "origin.git")
	if got := strings.TrimSpace(git(t, origin, "rev-parse", "refs/heads/main")); got != reviewed {
		t.Fatalf("the remote main is %s, want the reviewed revision %s", got, reviewed)
	}
	if got := strings.TrimSpace(git(t, repo, "rev-parse", "main")); got != localMain {
		t.Fatalf("the local main moved from %s to %s", localMain, got)
	}
	s := snapshotOf(t, project)
	if s.Items[id].Station != "apply" || len(eventsOf(s, "item.land", id)) != 1 || !strings.Contains(eventsOf(s, "item.land", id)[0], reviewed) {
		t.Fatalf("landing %s: %+v %v", reviewed, s.Items[id], eventsOf(s, "item.land", id))
	}
}
