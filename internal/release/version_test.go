package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) *repo {
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=F", "GIT_AUTHOR_EMAIL=f@example.com", "GIT_COMMITTER_NAME=F", "GIT_COMMITTER_EMAIL=f@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) commit(msg string) string {
	r.git("commit", "-q", "--allow-empty", "-m", msg)
	return r.git("rev-parse", "HEAD")
}

func (r *repo) line(line string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, ".version"), []byte("satelle-hub.version: "+line+"\n"), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", ".version")
	return r.commit("the line " + line)
}

func (r *repo) describe(branch string) Stamp {
	r.t.Helper()
	s, err := Describe(r.dir, Line{2, 1}, branch)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func TestAC1VersionCountsTheFirstParentsOfTheReleasedBranchSinceItsLineBegan(t *testing.T) {
	r := newRepo(t)
	r.line("2.0")
	r.commit("before")
	r.git("checkout", "-q", "-b", "story/line")
	r.line("2.1")
	r.commit("more of the story that begins the line")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "2.1 begins", "story/line")
	start := r.git("rev-parse", "HEAD")
	if s := r.describe("main"); s != (Stamp{"2.1.0", start, true}) {
		t.Fatalf("AC1: the commit that began the line: %+v", s)
	}
	r.commit("landing 1")
	r.git("checkout", "-q", "-b", "story/x")
	r.commit("story work 1")
	story := r.commit("story work 2")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "landing 2", "story/x")
	landed := r.git("rev-parse", "HEAD")
	if s := r.describe("main"); s != (Stamp{"2.1.2", landed, true}) {
		t.Fatalf("AC1: two landings, one of them a merge of two commits: %+v", s)
	}
	r.git("checkout", "-q", story)
	if s := r.describe("main"); s != (Stamp{"2.1.1-dev", story, false}) {
		t.Fatalf("AC1: a story commit that was merged is not a landing: %+v", s)
	}
	r.git("checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(r.dir, ".version"), []byte("# a note\nsatelle-hub.version: 2.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git("add", ".version")
	noted := r.commit("a note in .version does not begin a line")
	if s := r.describe("main"); s != (Stamp{"2.1.3", noted, true}) {
		t.Fatalf("AC1: an edit of .version that keeps the line: %+v", s)
	}
	r.line("2.2")
	r.git("checkout", "-q", landed)
	if s := r.describe("main"); s != (Stamp{"2.1.2", landed, true}) {
		t.Fatalf("AC1: an earlier commit once the next line has begun: %+v", s)
	}
	if tags := r.git("tag"); tags != "" {
		t.Fatalf("AC1: the count made or needed a tag: %s", tags)
	}
}

func TestAC1VersionCountsOnTheBranchThatIsGiven(t *testing.T) {
	r := newRepo(t)
	r.line("2.0")
	r.git("checkout", "-q", "-b", "other")
	r.line("2.1")
	landed := r.commit("landing 1")
	if s := r.describe("other"); s != (Stamp{"2.1.1", landed, true}) {
		t.Fatalf("AC1: on the branch other: %+v", s)
	}
	if s := r.describe("main"); s != (Stamp{"2.1.0-dev", landed, false}) {
		t.Fatalf("AC1: main has not begun the line: %+v", s)
	}
	if _, err := Describe(r.dir, Line{2, 1}, "gone"); err == nil || !strings.Contains(err.Error(), "branch gone") {
		t.Fatalf("AC1: a branch that is not there: %v", err)
	}
	r.git("update-ref", "refs/remotes/origin/other", landed)
	r.commit("not pushed")
	if s := r.describe("other"); s.OnBranch || s.Version != "2.1.1-dev" {
		t.Fatalf("AC1: a commit that origin does not hold: %+v", s)
	}
}

func TestAC1AShallowCloneIsNotCounted(t *testing.T) {
	r := newRepo(t)
	r.line("2.1")
	r.commit("landing 1")
	shallow := filepath.Join(t.TempDir(), "shallow")
	r.git("clone", "-q", "--depth", "1", "file://"+r.dir, shallow)
	if s, err := Describe(shallow, Line{2, 1}, "main"); err == nil || !strings.Contains(err.Error(), "--unshallow") {
		t.Fatalf("AC1: a shallow clone counts as %+v (%v)", s, err)
	}
}

func TestAC3ParseAndBehind(t *testing.T) {
	for in, want := range map[string]string{"2.1.5": "2.1.5", "v2.1.5": "2.1.5", "2.1.5-dev": "2.1.5-dev", "2.0.0-dev": "2.0.0-dev"} {
		v, ok := Parse(in)
		if !ok || v.String() != want {
			t.Errorf("AC3: Parse(%q) = %v %v", in, v, ok)
		}
	}
	for _, bad := range []string{"", "2.1", "x.y.z", "2.1.5 extra"} {
		if _, ok := Parse(bad); ok {
			t.Errorf("AC3: Parse(%q) accepted", bad)
		}
	}
	v := func(s string) Version { p, _ := Parse(s); return p }
	for _, c := range []struct {
		installed, latest string
		behind            int
	}{
		{"2.1.3", "2.1.5", 2}, {"2.1.5", "2.1.5", 0}, {"2.1.6", "2.1.5", 0}, {"2.1.5-dev", "2.1.5", 0},
		{"2.1.90", "2.2.3", 4}, {"2.0.0-dev", "2.1.0", 1},
	} {
		if got := Behind(v(c.installed), v(c.latest)); got != c.behind {
			t.Errorf("AC3: Behind(%s, %s) = %d, want %d", c.installed, c.latest, got, c.behind)
		}
	}
}
