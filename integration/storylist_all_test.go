package integration

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestAC6StoryListAllFiltersFinishedStoriesFromTheHubsFullFold(t *testing.T) {
	c := newCLI(t)
	repo, project, _, _ := worktreeRepo(t, c)
	dir := filepath.Join(project, "runtime")
	owner := snapshotOf(t, project).Events[0].Actor
	url, ca, stop := startHub(t, c, repo, dir, "")
	root := testutil.TempDir(t)
	joined := filepath.Join(root, "joined")
	git(t, root, "clone", "-q", filepath.Join(filepath.Dir(repo), "origin.git"), joined)
	token := strings.TrimSpace(c.expect(0, repo, "hub", "token", "add", owner))
	c.expect(0, joined, "hub", "join", url, "--token", token, "--ca", ca)

	live := strings.TrimSpace(c.run(joined, true, "+++\ntitle='Live'\ncategory='bug'\ntags=['ac6']\n+++\n## Intent\nlive\n", "story", "new", "-"))
	gone := strings.TrimSpace(c.run(joined, true, "+++\ntitle='Gone'\ncategory='bug'\ntags=['ac6']\n+++\n## Intent\ngone\n", "story", "new", "-"))
	c.expect(0, joined, "story", "cancel", gone, "--why", "superseded")
	c.expect(0, joined, "sync")

	_, out, errOut := c.exec(joined, "", nil, "story", "list", "--tag", "ac6")
	if !strings.Contains(out, live) || strings.Contains(out, gone) || !strings.Contains(errOut, "finished stories are filtered with --all") {
		t.Fatalf("AC6: a tag on the replica matches active stories only:\n%s\n%s", out, errOut)
	}
	_, out, _ = c.exec(joined, "", nil, "story", "list", "--category", "bug", "--state", "cancelled")
	if strings.Contains(out, gone) {
		t.Fatalf("AC6: a category on the replica matched a finished story:\n%s", out)
	}
	if out := c.expect(0, joined, "story", "list"); !strings.Contains(out, gone) || !strings.Contains(out, live) {
		t.Fatalf("AC6: the unfiltered listing lost a story:\n%s", out)
	}
	all := c.expect(0, joined, "story", "list", "--all", "--tag", "ac6")
	if !strings.Contains(all, live) || !strings.Contains(all, gone) || strings.Contains(all, "filtered with --all") {
		t.Fatalf("AC6: --all lists finished stories from the hub's fold:\n%s", all)
	}
	cancelled := c.expect(0, joined, "story", "list", "--all", "--category", "bug", "--state", "cancelled")
	if !strings.Contains(cancelled, gone) || strings.Contains(cancelled, live) {
		t.Fatalf("AC6: --all filters by category and state:\n%s", cancelled)
	}
	if hub := c.expect(0, repo, "story", "list", "--tag", "ac6"); !strings.Contains(hub, gone) || strings.Contains(hub, "filtered with --all") {
		t.Fatalf("AC6: on the hub host the store holds everything:\n%s", hub)
	}

	stop()
	if out := c.expect(1, joined, "story", "list", "--all"); !strings.Contains(out, "hub is unreachable") {
		t.Fatalf("AC6: --all offline:\n%s", out)
	}
}
