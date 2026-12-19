package integration

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
)

const reviewThenRebaseWorkflow = `name = "delivery"
kind = "story"
prefix = "sto"
version = 1
start = "code"

[stations]
code = { role = "developer", agent = "author", task = "code", worktree = true, next = "review" }
review = { gates = ["cold"], return = "code", rounds = 3, next = "update" }
update = { action = "rebase", return = "code", rounds = 3, next = "approved" }
approved = { wait = "candidate", next = "done" }
done = { terminal = true }
`

func (x *rebaseFixture) codeRound(id, actor string, work func(tree string)) string {
	t := x.t
	t.Helper()
	claimed, err := x.f.Claim(actor, factory.Claim{Item: id})
	if err != nil {
		t.Fatal(err)
	}
	epoch, from := claimed.Lease.Epoch, claimed.Git.Pushed
	w, err := gitx.EnsureWorktree(x.dev, filepath.Join(x.root, "dev-wt"), id, "main", from)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordWorktree(actor, id, epoch, w.Branch, w.Base); err != nil {
		t.Fatal(err)
	}
	work(w.Path)
	rev := strings.TrimSpace(git(t, w.Path, "rev-parse", "HEAD"))
	if err := x.f.Push(actor, id, epoch, from, rev); err != nil {
		t.Fatal(err)
	}
	git(t, w.Path, "push", "-q", "origin", "HEAD:refs/heads/"+w.Branch)
	git(t, x.repo, "fetch", "-q", "origin", "refs/heads/"+w.Branch)
	if err := x.f.PushConfirmed(actor, id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.Present(actor, id, epoch, rev); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Run(gate.WithSlotDir(t.Context(), x.slots), x.f, x.repo, id, x.state().Items[id].Git.Base, rev); err != nil {
		t.Fatal(err)
	}
	if it := x.state().Items[id]; it.Station != "review" {
		t.Fatalf("%s at %s, not review\n%s", id, it.Station, x.log)
	}
	return rev
}

var wholeStoryDiff = regexp.MustCompile(`\nDiff [0-9a-f]{40}\.\.[0-9a-f]{40}:\n`)

func TestAC3AReviewedStoryThroughAConflictingUpdateGetsAResolutionOnlySecondReview(t *testing.T) {
	t.Parallel()
	x := rebaseRepoWith(t, reviewThenRebaseWorkflow, map[string]string{
		".satelle/agents.toml": `[agents]
author = { harness = "test", family = "A", launch = ["author", "{prompt}"] }
independent = { harness = "test", family = "C", launch = ["independent", "{prompt}"] }
[rosters]
review = ["independent"]
`,
		".satelle/gates.toml": `[gates]
cold = { kind = "judge", roster = "review", combine = "all", panel = 1, mode = "enforce", timeout = "1m" }
`,
	}, map[string]kernel.Principal{"author": {Roles: []string{"developer"}}})
	launcher := &approvingLauncher{env: commandEnv(t)}
	x.d.Judge = runnerJudge{f: x.f, control: x.repo, runner: judge.Runner{Launcher: launcher}}
	r, err := x.f.NewStory("bob", factory.StoryFile{Title: "Rename the app", Body: "## Intent\nRename the app\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	id := r.ID
	passed := x.codeRound(id, "author", func(tree string) {
		writeFile(t, filepath.Join(tree, "README.md"), "the story's app\n")
		writeFile(t, filepath.Join(tree, "feature.txt"), "WHOLE-STORY-FEATURE\n")
		git(t, tree, "add", ".")
		git(t, tree, "commit", "-q", "-m", "rename the app")
	})
	x.sweep()
	if it := x.state().Items[id]; it.Station != "update" || len(launcher.calls) != 1 {
		t.Fatalf("AC3: after the first review %s at %s with %d reviews\n%s", id, it.Station, len(launcher.calls), x.log)
	}
	if first := launcher.calls[0].prompt; strings.Contains(first, "Resolution review") || !strings.Contains(first, "+WHOLE-STORY-FEATURE") {
		t.Fatalf("AC3: the first review was not the whole review:\n%s", first)
	}
	main := x.advanceMain("README.md", "main's app\n")
	x.sweep()
	if it := x.state().Items[id]; it.Station != "code" || it.Rejections["update"] != 1 {
		t.Fatalf("AC3: the conflicting update left %s at %s, rejections %v\n%s", id, it.Station, it.Rejections, x.log)
	}
	resolved := x.codeRound(id, "author", func(tree string) {
		git(t, tree, "fetch", "-q", "origin", "main")
		merge := exec.Command("git", "-c", "user.name=Test", "-c", "user.email=test@example.org", "merge", "-q", "origin/main")
		merge.Dir, merge.Env = tree, commandEnv(t)
		if out, err := merge.CombinedOutput(); err == nil || !strings.Contains(string(out), "CONFLICT") {
			t.Fatalf("AC3: merging main did not conflict: %v %s", err, out)
		}
		writeFile(t, filepath.Join(tree, "README.md"), "the story's app, after main's app\n")
		git(t, tree, "add", "README.md")
		git(t, tree, "commit", "-q", "--no-edit")
	})
	x.sweep()
	if len(launcher.calls) != 2 {
		t.Fatalf("AC3: %d reviews after the resolution\n%s", len(launcher.calls), x.log)
	}
	second := launcher.calls[1]
	if second.head != resolved {
		t.Fatalf("AC3: the second review ran at %s, not %s", second.head, resolved)
	}
	for _, want := range []string{"Resolution review", "Earlier pass: gate cold passed " + passed, "Resolved files: README.md",
		"-<<<<<<< ", "+the story's app, after main's app"} {
		if !strings.Contains(second.prompt, want) {
			t.Fatalf("AC3: the second review prompt lacks %q:\n%s", want, second.prompt)
		}
	}
	if strings.Contains(second.prompt, "WHOLE-STORY-FEATURE") || wholeStoryDiff.MatchString(second.prompt) {
		t.Fatalf("AC3: the second review was given the whole story diff:\n%s", second.prompt)
	}
	var results []factory.CheckResult
	for _, e := range events(x.state(), id, factory.OpGateResult) {
		var res factory.CheckResult
		if e.Station == "review" && json.Unmarshal([]byte(e.Evidence), &res) == nil && res.Gate == "cold" {
			results = append(results, res)
		}
	}
	if len(results) != 2 || results[0].Resolves != "" || results[1].Resolves != passed || results[1].Revision != resolved || results[1].Result != "pass" {
		t.Fatalf("AC3: review results %+v, want a whole review then a resolution review of %s (main %s)", results, passed, main)
	}
}
