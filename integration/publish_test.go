package integration

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

const fakeGH = `#!/bin/sh
echo "$*" >> %[1]s/gh.log
n=$(cat %[1]s/dispatches 2>/dev/null || echo 0)
case "$1 $2" in
"workflow run") echo $((n + 1)) > %[1]s/dispatches ;;
"run list") echo 4100; i=1; while [ "$i" -le "$n" ]; do echo $((4241 + i)); i=$((i + 1)); done ;;
"run watch") echo "watching $3"; exit $(cat %[1]s/watch-status) ;;
esac
`

func publishRepo(t *testing.T, watchStatus int) (*trainFixture, string) {
	t.Helper()
	pack, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	release, _ := fs.ReadFile(pack, "workflows/release.toml")
	p, err := policy.LoadFS(pack)
	if err != nil {
		t.Fatal(err)
	}
	command := p.Members["self"].Commands["publish"]
	if command != "sh {scripts}/publish.sh {sha} {main}" {
		t.Fatalf("AC2: the pack's publish command is %q", command)
	}
	gh := t.TempDir()
	writeFile(t, filepath.Join(gh, "gh"), fmt.Sprintf(fakeGH, gh))
	if err := os.Chmod(filepath.Join(gh, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(gh, "watch-status"), fmt.Sprint(watchStatus))
	t.Setenv("PATH", gh+string(os.PathListSeparator)+os.Getenv("PATH"))
	x := trainRepoWith(t, 1, "sh {scripts}/land.sh {sha} {main} {remote}", fmt.Sprintf("publish = %q\n", command), func(string) string {
		return string(release)
	}, nil)
	return x, gh
}

func TestAC2TheReleaseTrainPublishesEachLandedCommit(t *testing.T) {
	x, gh := publishRepo(t, 0)
	tr := x.train(x.f, "satelle", x.repo)
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	s := x.state(x.f)
	c := candidates(s)[0]
	x.landedOnce(s, c, a)
	if c.Station != "done" {
		t.Fatalf("AC2: candidate at %s, not done\n%s", c.Station, x.logged())
	}
	log := mustRead(t, filepath.Join(gh, "gh.log"))
	if !strings.Contains(log, "workflow run release.yml --ref main -f commit="+c.Train.Landed+"\n") ||
		!strings.Contains(log, "run watch 4242 --exit-status") || strings.Contains(log, "run watch 4100") {
		t.Fatalf("AC2: gh was not asked to publish the landed %s and wait for its run:\n%s", c.Train.Landed, log)
	}
	steps := trainSteps(s, c.ID)
	last := steps[len(steps)-1]
	blob, err := x.f.Blob(fmt.Sprint(last["evidence"]))
	if last["step"] != factory.StepRan || err != nil || !strings.Contains(string(blob), "release.yml run 4242 published "+c.Train.Landed) {
		t.Fatalf("AC2: last step %v, evidence %q %v", last, blob, err)
	}
}

func TestAC2AFailedPublishIsRecordedWithoutUndoingTheLanding(t *testing.T) {
	x, _ := publishRepo(t, 1)
	tr := x.train(x.f, "satelle", x.repo)
	tr.RetryWait = time.Nanosecond
	a := x.approve(x.f, "Add a", map[string]string{"a.txt": "a\n"})
	x.sweep(tr)
	x.sweep(tr)
	s := x.state(x.f)
	c := candidates(s)[0]
	landed := c.Train.Landed
	if c.Hold == nil || c.Hold.Station != "publish" || !strings.Contains(c.Hold.Obligation, "post-land") {
		t.Fatalf("AC2: a failed publish past its rounds: at %s hold %+v\n%s", c.Station, c.Hold, x.logged())
	}
	if story := s.Items[a]; landed == "" || !story.Done || story.Revision != landed || x.remoteMain() != landed {
		t.Fatalf("AC2: the failed publish un-landed: story done %v at %s, origin main %s, landed %s", story.Done, story.Revision, x.remoteMain(), landed)
	}
	failed := 0
	for _, step := range trainSteps(s, c.ID) {
		if step["step"] != factory.StepFailed {
			continue
		}
		failed++
		if blob, err := x.f.Blob(fmt.Sprint(step["evidence"])); err != nil || !strings.Contains(string(blob), fmt.Sprintf("release.yml run %d failed, so %s is not published; the landing stands", 4241+failed, landed)) {
			t.Fatalf("AC2: failed step evidence %q %v", blob, err)
		}
	}
	if failed != 2 {
		t.Fatalf("AC2: %d failed publish steps, want 2", failed)
	}
}

func TestAC2ThePublishWorkflowTagsTheDispatchedCommit(t *testing.T) {
	t.Parallel()
	build := mustRead(t, filepath.Join(repoRoot(t), "scripts", "release", "build.sh"))
	tag := mustRead(t, filepath.Join(repoRoot(t), "scripts", "release", "tag.sh"))
	cli := mustRead(t, filepath.Join(repoRoot(t), ".github", "workflows", "cli-release.yml"))
	pack, err := fs.Sub(policy.Packs, "packs/release-train")
	if err != nil {
		t.Fatal(err)
	}
	script, _ := fs.ReadFile(pack, "scripts/publish.sh")
	if !strings.Contains(build, `go run ./cmd/dist -version -main "$MAIN"`) || !strings.Contains(build, `git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT"`) {
		t.Error("AC2: scripts/release/build.sh does not build the given commit")
	}
	if !strings.Contains(tag, `git -C "$ROOT" push --quiet "$REMOTE" "$COMMIT:refs/tags/$TAG"`) || !strings.Contains(cli, `[ "$built" = "$GITHUB_REF_NAME" ]`) {
		t.Error("AC2: scripts/release/tag.sh does not tag the given commit, or cli-release.yml does not release that tag")
	}
	for _, want := range []string{`title="Release $sha"`, `gh workflow run "$workflow" --ref "$main" -f commit="$sha"`, `workflow=${3:-release.yml}`} {
		if !strings.Contains(string(script), want) {
			t.Errorf("AC2: publish.sh lacks %q", want)
		}
	}
}
