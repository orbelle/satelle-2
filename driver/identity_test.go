package driver

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

// humanRepo is a checkout whose repository git config names a person, with
// main at base and a story commit on its own branch.
func humanRepo(t *testing.T) (checkout, base, story string) {
	t.Helper()
	checkout = testutil.TempDir(t)
	git := func(args ...string) string {
		t.Helper()
		out, err := gitx.Run(checkout, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git("init", "--quiet", "-b", "main")
	git("config", "user.name", "Human Owner")
	git("config", "user.email", "owner@example.com")
	git("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(checkout, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "--quiet", "-m", "base")
	base = git("rev-parse", "HEAD")
	git("checkout", "--quiet", "-b", "story/sto_1")
	if err := os.WriteFile(filepath.Join(checkout, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "b.txt")
	git("commit", "--quiet", "-m", "story work")
	story = git("rev-parse", "HEAD")
	git("checkout", "--quiet", "main")
	return checkout, base, story
}

// mergeIdentity builds a one-story candidate under driver d and returns the
// merge commit's author and committer.
func mergeIdentity(t *testing.T, d kernel.Driver) (author, committer string) {
	t.Helper()
	checkout, base, story := humanRepo(t)
	pol := &policy.Policy{}
	pol.Driver = d
	x := &step{t: &Train{}, s: &factory.State{Items: map[string]*factory.Item{}}, pol: pol, checkout: checkout}
	dir := filepath.Join(testutil.TempDir(t), "cnd_1")
	rev, bad, why, _, err := x.build(dir, base, []string{"sto_1"}, map[string]string{"sto_1": story})
	if err != nil || bad != "" {
		t.Fatalf("build: %v %s %s", err, bad, why)
	}
	author, err = gitx.Run(dir, "log", "-1", "--format=%an <%ae>", rev)
	if err != nil {
		t.Fatal(err)
	}
	committer, err = gitx.Run(dir, "log", "-1", "--format=%cn <%ce>", rev)
	if err != nil {
		t.Fatal(err)
	}
	return author, committer
}

// AC1: with a human user.name and user.email in the repository's git config
// and no driver identity declared, the candidate merge commit is authored and
// committed as the default Satelle <satelle@localhost>, not the person.
func TestCandidateMergeUsesDefaultDriverIdentity(t *testing.T) {
	author, committer := mergeIdentity(t, kernel.Driver{})
	want := "Satelle <satelle@localhost>"
	if author != want || committer != want {
		t.Fatalf("AC1: author %q committer %q, want %q for both", author, committer, want)
	}
}

// AC2: a [driver] git_name and git_email are the author and committer of the
// driver's commits whatever the host's git config says.
func TestCandidateMergeUsesConfiguredDriverIdentity(t *testing.T) {
	author, committer := mergeIdentity(t, kernel.Driver{GitName: "Factory Bot", GitEmail: "bot@factory.example"})
	want := "Factory Bot <bot@factory.example>"
	if author != want || committer != want {
		t.Fatalf("AC2: author %q committer %q, want %q for both", author, committer, want)
	}
}

// AC1, AC2: the commit environment always carries the identity, configured
// or default; a step without a policy falls back to the default.
func TestIdentityEnvironment(t *testing.T) {
	got := identity(kernel.Driver{GitName: "N", GitEmail: "n@x"})
	want := []string{"GIT_AUTHOR_NAME=N", "GIT_AUTHOR_EMAIL=n@x", "GIT_COMMITTER_NAME=N", "GIT_COMMITTER_EMAIL=n@x"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("AC2: %v", got)
		}
	}
	if env := (&step{}).identity(); env[0] != "GIT_AUTHOR_NAME=Satelle" || env[1] != "GIT_AUTHOR_EMAIL=satelle@localhost" {
		t.Fatalf("AC1: %v", env)
	}
}
