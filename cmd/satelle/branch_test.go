package main

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func TestAC3AStoryLandsOnTheBranchItsAgentChose(t *testing.T) {
	t.Parallel()
	const reason = "it is a fix for 1.2"
	w := newWorld(t,
		"workflows/delivery.toml", `skill = "plan"`, "skill = \"plan\"\nbranches = [\"release/*\"]",
		"scripts/land", `git -C "$SATELLE_REPOSITORY" merge --quiet --ff-only "$SATELLE_REVISION"`, `git push --quiet "$SATELLE_REPOSITORY" "$SATELLE_REVISION:refs/heads/$SATELLE_BASE"`)
	w.git(w.child, "checkout", "--quiet", "-b", "release/1.2")
	w.write(w.child+"/old", "1.2\n")
	w.commit(w.child, "An older version")
	w.git(w.child, "checkout", "--quiet", "main")
	w.write(w.child+"/new", "2.0\n")
	w.commit(w.child, "A newer version")
	w.git(w.child, "checkout", "--quiet", "--detach")
	main := w.git(w.child, "rev-parse", "main")
	w.serve()
	id := w.story("A fix", part("fix", "1", "2")+"\nbranch release/1.2 "+reason)
	w.at("done", id)
	if got := w.git(w.child, "rev-parse", "main"); got != main {
		t.Errorf("main went from %s to %s", main, got)
	}
	if files := strings.Fields(w.git(w.child, "ls-tree", "-r", "--name-only", "release/1.2")); !strings.Contains(strings.Join(files, " "), "parts/fix") || strings.Contains(strings.Join(files, " "), "new") {
		t.Errorf("the release branch holds %v", files)
	}
	recorded := false
	for _, e := range w.entries(id, "finished") {
		recorded = recorded || strings.Contains(string(e.Evidence), `"release/1.2"`) && strings.Contains(string(e.Evidence), reason)
	}
	if !recorded {
		t.Error("the ledger does not hold the branch and its reason")
	}
	if out := w.ok("story", "show", id); !strings.Contains(strings.Join(strings.Fields(out), " "), "branch release/1.2: "+reason) {
		t.Errorf("story show does not name the branch: %s", out)
	}
	var s shown
	w.json(&s, "story", "show", id)
	if s.Branch == nil || *s.Branch != (engine.Chosen{Name: "release/1.2", Reason: reason}) {
		t.Errorf("story show --json says %+v", s.Branch)
	}
	other := w.story("A part", part("one", "1", "2"))
	w.at("done", other)
	if got := w.onMain("parts/one"); got != "2" {
		t.Errorf("main holds %s", got)
	}
	head, _, _ := strings.Cut(w.ok("story", "show", other), "\nledger")
	if strings.Contains(head, "\n  branch ") {
		t.Errorf("story show names the default branch: %s", head)
	}
}
