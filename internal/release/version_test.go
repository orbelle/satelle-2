package release

import (
	"os"
	"os/exec"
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

func (r *repo) describe(main string) Stamp {
	r.t.Helper()
	s, err := Describe(r.dir, Line{2, 1}, main)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func TestAC1VersionCountsFirstParentLandingsOfMainSinceTheTag(t *testing.T) {
	r := newRepo(t)
	r.commit("before")
	tagged := r.commit("2.1 begins")
	r.git("tag", "v2.1.0")
	if s := r.describe(""); s.Version != "2.1.0" || !s.OnMain || s.Commit != tagged {
		t.Fatalf("AC1: the tagged commit: %+v", s)
	}
	r.commit("landing 1")
	r.git("checkout", "-q", "-b", "story/x")
	story1 := r.commit("story work 1")
	story2 := r.commit("story work 2")
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--no-ff", "-m", "landing 2", "story/x")
	landed := r.git("rev-parse", "HEAD")
	s := r.describe("")
	if s.Version != "2.1.2" || !s.OnMain || s.Commit != landed || s.Main != "refs/heads/main" {
		t.Fatalf("AC1: two landings, one of them a merge of two story commits: %+v", s)
	}
	r.git("checkout", "-q", story2)
	if s := r.describe(""); s.Version != "2.1.1-dev" || s.OnMain || s.Commit != story2 {
		t.Fatalf("AC1: a story commit merged into main is not a landing: %+v", s)
	}
	r.git("checkout", "-q", story1)
	if s := r.describe("refs/heads/main"); s.Version != "2.1.1-dev" || s.OnMain {
		t.Fatalf("AC1: %+v", s)
	}
	r.git("checkout", "-q", "-b", "story/y", landed)
	r.commit("unlanded work")
	if s := r.describe(""); s.Version != "2.1.2-dev" || s.OnMain {
		t.Fatalf("AC1: a commit off main reports the version it builds on, with -dev: %+v", s)
	}
	if status := r.git("status", "--porcelain"); status != "" {
		t.Fatalf("AC1: describing changed the repository: %s", status)
	}
	r.git("tag", "-d", "v2.1.0")
	if _, err := Describe(r.dir, Line{2, 1}, ""); err == nil || !strings.Contains(err.Error(), "tag v2.1.0") {
		t.Fatalf("AC1: no tag: %v", err)
	}
}

func TestAC1VersionPrefersTheRemoteMain(t *testing.T) {
	r := newRepo(t)
	r.commit("2.1 begins")
	r.git("tag", "v2.1.0")
	first := r.commit("landing 1")
	r.commit("local only")
	r.git("update-ref", "refs/remotes/origin/main", first)
	if s := r.describe(""); s.Main != "refs/remotes/origin/main" || s.OnMain || s.Version != "2.1.1-dev" {
		t.Fatalf("AC1: %+v", s)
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
