package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAC2ThePublishWorkflowTagsTheDispatchedCommit(t *testing.T) {
	t.Parallel()
	build := mustRead(t, filepath.Join(repoRoot(t), "scripts", "release", "build.sh"))
	tag := mustRead(t, filepath.Join(repoRoot(t), "scripts", "release", "tag.sh"))
	cli := mustRead(t, filepath.Join(repoRoot(t), ".github", "workflows", "cli-release.yml"))
	if !strings.Contains(build, `go run ./cmd/dist -version -main "$MAIN"`) || !strings.Contains(build, `git -C "$ROOT" worktree add --quiet --detach "$SRC" "$COMMIT"`) {
		t.Error("AC2: scripts/release/build.sh does not build the given commit")
	}
	if !strings.Contains(tag, `git -C "$ROOT" push --quiet "$REMOTE" "$COMMIT:refs/tags/$TAG"`) || !strings.Contains(cli, `[ "$built" = "$GITHUB_REF_NAME" ]`) {
		t.Error("AC2: scripts/release/tag.sh does not tag the given commit, or cli-release.yml does not release that tag")
	}
}
