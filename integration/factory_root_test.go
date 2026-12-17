package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func memberBeside(t *testing.T, c *cli, repo string) string {
	t.Helper()
	docs := filepath.Join(filepath.Dir(repo), "docs")
	if err := os.MkdirAll(filepath.Join(docs, "guide", "deep"), 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, docs, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(docs, "guide", "README.md"), "docs\n")
	commit(t, docs, "init")
	c.expect(0, repo, "member", "add", "docs", "--checkout", docs, "--worktrees", docs+"-wt")
	return docs
}

func statusFrame(t *testing.T, c *cli, dir string, args ...string) frame.Frame {
	t.Helper()
	var fr frame.Frame
	out := c.expect(0, dir, append(args, "status", "--json")...)
	if err := json.Unmarshal([]byte(out), &fr); err != nil {
		t.Fatalf("status --json in %s: %v %s", dir, err, out)
	}
	return fr
}

func TestAC1AReadCommandInAMemberCheckoutOrUnderItNamesTheFactoryAndTheMember(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, _, _ := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	control := firstLine(c.expect(0, repo, "status"))
	if !strings.HasPrefix(control, "app  policy ") {
		t.Fatalf("the control checkout's first line is unchanged: %q", control)
	}
	for _, dir := range []string{docs, filepath.Join(docs, "guide"), filepath.Join(docs, "guide", "deep")} {
		line := firstLine(c.expect(0, dir, "status"))
		if !strings.HasPrefix(line, "app  member docs  policy ") {
			t.Fatalf("status in %s: first line %q", dir, line)
		}
		if fr := statusFrame(t, c, dir); fr.Factory != "app" || fr.Member != "docs" || len(fr.Stories) == 0 {
			t.Fatalf("status --json in %s: factory %q member %q, %d stories", dir, fr.Factory, fr.Member, len(fr.Stories))
		}
	}
	if line := firstLine(c.expect(0, docs, "tui", "--once")); !strings.HasPrefix(line, "app  member docs  policy ") {
		t.Fatalf("tui --once in the member checkout: first line %q", line)
	}
}

func TestAC2AStoryWorktreeOfAMemberOrOfTheControlRepositoryResolvesToTheSameFactory(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, root, ids := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	want := statusFrame(t, c, repo)
	c.expect(0, repo, "open", ids[0], "--no-launch")
	opened := filepath.Join(root, ids[0])
	docsWorktree := filepath.Join(docs+"-wt", "sto_handmade")
	git(t, docs, "worktree", "add", "-q", "-b", "story/handmade", docsWorktree)
	controlWorktree := filepath.Join(root, "handmade")
	git(t, repo, "worktree", "add", "-q", "-b", "story/control-handmade", controlWorktree)
	for dir, member := range map[string]string{opened: "self", docsWorktree: "docs", controlWorktree: "self"} {
		fr := statusFrame(t, c, dir)
		if fr.Factory != want.Factory || fr.Member != member || len(fr.Stories) != len(want.Stories) {
			t.Fatalf("status in %s: factory %q member %q %d stories, want %q member %s %d stories",
				dir, fr.Factory, fr.Member, len(fr.Stories), want.Factory, member, len(want.Stories))
		}
		if line := firstLine(c.expect(0, dir, "status")); !strings.HasPrefix(line, "app  member "+member+"  policy ") {
			t.Fatalf("status in %s: first line %q", dir, line)
		}
	}
}

func TestAC3ADirectoryNoFactoryGovernsIsRefusedNamingItAndTheRootFlag(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, _, _ := worktreeRepoWith(t, c, nil)
	stray := filepath.Join(testutil.TempDir(t), "stray")
	if err := os.Mkdir(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, stray, "init", "-q", "-b", "main")
	plain := testutil.TempDir(t)
	for _, dir := range []string{stray, plain} {
		out := c.expect(1, dir, "status")
		if !strings.Contains(out, "no factory governs "+dir) || !strings.Contains(out, "--root DIR") {
			t.Fatalf("status in %s: %s", dir, out)
		}
	}
	if fr := statusFrame(t, c, stray, "--root", repo); fr.Factory != "app" {
		t.Fatalf("--root names the factory: %+v", fr.Factory)
	}
}

func TestAC4ACheckoutTwoControlRepositoriesListIsRefusedNamingBoth(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, _, _ := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	other, _, _ := appliedRepo(t, c)
	before := statusFrame(t, c, docs)
	if before.Member != "docs" {
		t.Fatalf("one listing resolves: %+v", before.Member)
	}
	c.expect(0, other, "member", "add", "docs", "--checkout", docs, "--worktrees", docs+"-wt")
	for _, dir := range []string{docs, filepath.Join(docs, "guide")} {
		out := c.expect(2, dir, "status")
		if !strings.Contains(out, "listed by 2 control repositories") || !strings.Contains(out, repo+" (member docs)") || !strings.Contains(out, other+" (member docs)") {
			t.Fatalf("status in %s names both control repositories: %s", dir, out)
		}
	}
	if fr := statusFrame(t, c, docs, "--root", other); fr.Factory != "app" {
		t.Fatalf("--root picks one: %q", fr.Factory)
	}
}

func TestAC5AWriteFromAMemberCheckoutActsOnTheResolvedFactoryAndAReadSeesIt(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, _, _ := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	id := strings.TrimSpace(c.expect(0, filepath.Join(docs, "guide"), "story", "new", writeTemp(t, "+++\ntitle = \"Raised from the member\"\nmember = \"docs\"\n+++\n")))
	if !strings.HasPrefix(id, "sto_") {
		t.Fatalf("story new from the member checkout: %q", id)
	}
	for _, dir := range []string{repo, docs} {
		if out := c.expect(0, dir, "show", id); !strings.Contains(out, "Raised from the member") {
			t.Fatalf("show %s in %s: %s", id, dir, out)
		}
	}
	found := false
	for _, s := range statusFrame(t, c, docs).Stories {
		found = found || s.ID == id
	}
	if !found {
		t.Fatalf("status from the member checkout lacks %s", id)
	}
}

func doctorControl(t *testing.T, c *cli, dir string, args ...string) string {
	t.Helper()
	_, out, errOut := c.exec(dir, "", nil, append(args, "factory", "doctor", "--json")...)
	var r doctorJSON
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Boundary == nil {
		t.Fatalf("factory doctor --json in %s: %v\n%s%s", dir, err, out, errOut)
	}
	return r.Boundary.Control
}

func TestAC1AC2ConstitutionAndFactoryDoctorInAMemberCheckoutOrAStoryWorktreeResolveToTheFactory(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, root, _ := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	docsWorktree := filepath.Join(docs+"-wt", "sto_handmade")
	git(t, docs, "worktree", "add", "-q", "-b", "story/handmade", docsWorktree)
	controlWorktree := filepath.Join(root, "handmade")
	git(t, repo, "worktree", "add", "-q", "-b", "story/control-handmade", controlWorktree)
	want := c.expect(0, repo, "constitution")
	for _, dir := range []string{docs, filepath.Join(docs, "guide", "deep"), docsWorktree, controlWorktree} {
		if got := c.expect(0, dir, "constitution"); got != want {
			t.Fatalf("constitution in %s:\n%s\nwant\n%s", dir, got, want)
		}
		if got := doctorControl(t, c, dir); got != repo {
			t.Fatalf("factory doctor in %s inspects %s, want %s", dir, got, repo)
		}
	}
}

func TestAC3RootNamesTheFactoryEvenInsideAStoryWorktreeOrAMemberCheckout(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, root, _ := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	controlWorktree := filepath.Join(root, "handmade")
	git(t, repo, "worktree", "add", "-q", "-b", "story/control-handmade", controlWorktree)
	stray := filepath.Join(testutil.TempDir(t), "stray")
	if err := os.Mkdir(stray, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, stray, "init", "-q", "-b", "main")
	for _, dir := range []string{controlWorktree, docs} {
		for _, args := range [][]string{{"constitution"}, {"factory", "doctor"}, {"sync"}, {"pull"}, {"whoami"}} {
			got, out, errOut := c.exec(dir, "", nil, append([]string{"--root", stray}, args...)...)
			if got == 0 || !strings.Contains(out+errOut, "no factory governs "+stray) || !strings.Contains(out+errOut, "--root DIR") {
				t.Fatalf("--root %s %v in %s: exit %d\n%s%s", stray, args, dir, got, out, errOut)
			}
		}
	}
	if got := doctorControl(t, c, stray, "--root", docs); got != repo {
		t.Fatalf("factory doctor --root at the member checkout inspects %s, want %s", got, repo)
	}
	c.expect(0, stray, "--root", controlWorktree, "constitution")
}

func TestAC4ConstitutionAndFactoryDoctorRefuseACheckoutTwoControlRepositoriesList(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, _, _, _ := worktreeRepoWith(t, c, nil)
	docs := memberBeside(t, c, repo)
	other, _, _ := appliedRepo(t, c)
	c.expect(0, other, "member", "add", "docs", "--checkout", docs, "--worktrees", docs+"-wt")
	for _, args := range [][]string{{"constitution"}, {"factory", "doctor"}} {
		out := c.expect(2, docs, args...)
		if !strings.Contains(out, "listed by 2 control repositories") || !strings.Contains(out, repo+" (member docs)") || !strings.Contains(out, other+" (member docs)") {
			t.Fatalf("%v in the member checkout names both control repositories: %s", args, out)
		}
	}
}
