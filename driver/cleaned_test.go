package driver

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/policy"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestAC6TheCleanedMarkOfALandedCandidateSurvivesAReload(t *testing.T) {
	control := testutil.TempDir(t)
	gitIn(t, control, "init", "-q", "-b", "main")
	gitIn(t, control, "commit", "-q", "--allow-empty", "-m", "landed")
	landed := gitIn(t, control, "rev-parse", "HEAD")
	wt := filepath.Join(testutil.TempDir(t), "wt")
	if err := os.MkdirAll(filepath.Join(control, ".satelle"), 0o700); err != nil {
		t.Fatal(err)
	}
	local := fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", control, wt)
	if err := os.WriteFile(filepath.Join(control, ".satelle", "members.local.toml"), []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	story := "sto_cleaned"
	branch := "story/" + story
	s := &factory.State{Items: map[string]*factory.Item{}}
	cnd := &factory.Item{ID: "cnd_landed", Member: "self", Done: true, Train: &factory.Train{Landed: landed, Stories: []string{story}}}
	s.Items[cnd.ID] = cnd
	pol := &policy.Policy{}

	gitIn(t, control, "branch", branch)
	var first bytes.Buffer
	(&Train{Control: control, Log: &first}).cleanup(s, pol, cnd)
	if !strings.Contains(first.String(), "cnd_landed: cleaned the landed stories' worktrees and branches") {
		t.Fatalf("AC6: the first cleanup did not run:\n%s", first.String())
	}
	if out := gitIn(t, control, "branch", "--list", branch); out != "" {
		t.Fatalf("AC6: the first cleanup kept %s", branch)
	}

	gitIn(t, control, "branch", branch)
	var reloaded bytes.Buffer
	(&Train{Control: control, Log: &reloaded}).cleanup(s, pol, cnd)
	if reloaded.Len() != 0 {
		t.Fatalf("AC6: a cleanup after the reload was logged:\n%s", reloaded.String())
	}
	if out := gitIn(t, control, "branch", "--list", branch); out == "" {
		t.Fatalf("AC6: a cleanup after the reload removed %s", branch)
	}
}
