package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
)

func TestAStoryGoesFromStoryNewToACommitOnMain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("Add the part one", part("one", "9", "2"))
	w.serve()
	w.at("done", id)
	want := []string{"plan", "code", "unit-tests", "code", "unit-tests", "pr", "approval", "approved", "done"}
	if got := w.moves(id); !slices.Equal(got, want) {
		t.Fatalf("the story went %v", got)
	}
	if got := w.onMain("parts/one"); got != "2" {
		t.Fatalf("main holds %s", got)
	}
	if log := w.git(w.child, "log", "--format=%s by %an", "main"); !strings.Contains(log, "Merge "+id) || strings.Count(log, "by Satelle") != 2 {
		t.Fatalf("main holds these commits:\n%s", log)
	}
	if n := strings.Count(w.read("notes"), "published "); n != 1 {
		t.Fatalf("published %d times", n)
	}
	if lacks := w.lacksForWork(); len(lacks) != 0 {
		t.Errorf("the machine lacks %+v", lacks)
	}
	if now := w.ok("status"); strings.Contains(now, "tool ") {
		t.Errorf("status of a factory without a list names a tool:\n%s", now)
	}
	shown := w.ok("story", "show", id)
	for _, text := range []string{"Add the part one", "The child needs the part one.", "unit", "review finds nothing wrong"} {
		if !strings.Contains(shown, text) {
			t.Errorf("story show does not hold %q:\n%s", text, shown)
		}
	}
	w.until("the worktrees are removed", func() bool {
		return strings.Count("\n"+w.git(w.child, "worktree", "list", "--porcelain"), "\nworktree ") == 1
	})
	w.stop()
	for _, ref := range strings.Fields(w.git(w.child, "for-each-ref", "--format=%(refname)")) {
		if files := w.git(w.child, "ls-tree", "-r", "--name-only", ref); strings.Contains(files, ".satelle") {
			t.Errorf("%s of the child holds the substrate:\n%s", ref, files)
		}
	}
	if _, err := os.Stat(filepath.Join(w.child, ".satelle")); !os.IsNotExist(err) {
		t.Errorf("the folder of the child holds the substrate: %v", err)
	}
}

func TestAReleaseOfThreeSendsOneBackAndLandsTheOtherTwo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", `start = "auto"`, `start = "person"`)
	one := w.story("Part one", part("one", "2", "2"))
	two := w.story("Part two", part("two", "3", "3"))
	big := w.story("Part big", strings.ReplaceAll(part("big", "50", "4"), "grep -qx 4 parts/big", "test -s parts/big"))
	w.serve()
	w.at("approved", one, two, big)
	w.until("the queue is offered", func() bool {
		return slices.ContainsFunc(w.status().Person, func(l factory.Line) bool { return l.Do == "start release" })
	})
	task := w.ok("start", "release")
	if got := w.items()[task].Carries; len(got) != 3 {
		t.Fatalf("the release carries %v", got)
	}
	w.at("done", one, two, task)
	if one, two, big := w.onMain("parts/one"), w.onMain("parts/two"), w.onMain("parts/big"); one != "2" || two != "3" || big != "missing" {
		t.Fatalf("main holds %s, %s and %s", one, two, big)
	}
	w.at("approved", big)
	if got := w.moves(big); !slices.Equal(got[len(got)-5:], []string{"code", "unit-tests", "pr", "approval", "approved"}) {
		t.Fatalf("the story at fault went %v", got)
	}
	if out := w.ok("log", big); !strings.Contains(out, "the parts add up to 51, and only 10 fit") {
		t.Fatalf("the story does not say why it came back:\n%s", out)
	}
	w.until("the queue is offered again", func() bool {
		return slices.ContainsFunc(w.status().Person, func(l factory.Line) bool { return l.Do == "start release" })
	})
	again := w.ok("start", "release")
	w.at("done", big, again)
	if got := w.onMain("parts/big"); got != "4" {
		t.Fatalf("main holds %s", got)
	}
	w.stop()
}

func TestStoriesOfTwoRepositoriesInOneQueueAreReleasedInATaskForEach(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", `start = "auto"`, `start = "person"`)
	twin := filepath.Join(filepath.Dir(w.child), "twin")
	w.must(os.CopyFS(twin, os.DirFS("testdata/child")))
	w.commit(twin, "The twin")
	w.edit("satelle.toml", "[repositories.factory]", "[repositories.twin]\npath = \"../twin\"\nbranch = \"main\"\n\n[repositories.factory]")
	w.commit(w.factory, "A second repository")
	w.ok("apply")
	one := w.story("Part one", part("one", "2", "2"))
	two := w.story("Part two", part("two", "3", "3"), `repository = "twin"`)
	w.serve()
	w.at("approved", one, two)
	var released []string
	for range 2 {
		w.until("the queue is offered", func() bool {
			return slices.ContainsFunc(w.status().Person, func(l factory.Line) bool { return l.Do == "start release" })
		})
		task := w.ok("start", "release")
		carries := w.items()[task].Carries
		if len(carries) != 1 {
			t.Fatalf("the release carries %v", carries)
		}
		released = append(released, carries...)
		w.at("done", task, carries[0])
	}
	if !slices.Contains(released, one) || !slices.Contains(released, two) {
		t.Fatalf("the releases carried %v", released)
	}
	for path, want := range map[string][2]string{"parts/one": {"2", "missing"}, "parts/two": {"missing", "3"}} {
		if got := [2]string{w.onMain(path), w.onMainOf(twin, path)}; got != want {
			t.Errorf("main of the child and of the twin hold %v at %s", got, path)
		}
	}
	w.stop()
}

func TestAReleaseNamedByItsScriptIsShownByNameAndToldToItsReviewer(t *testing.T) {
	t.Parallel()
	w := newWorld(t,
		"scripts/merge-candidate", "set -- $SATELLE_CARRIED_REVISIONS", "printf 'The first release\\n\\nIt brings the part one.\\n' > \"$SATELLE_WORDING\"\nset -- $SATELLE_CARRIED_REVISIONS",
		"workflows/release.toml", `gates = ["integration"]`, `gates = ["integration", "review"]`,
		"workflows/release.toml", `command = "deploy"`, `person = "owner"`,
		"workflows/release.toml", `gates = ["healthy"]`, "")
	id := w.story("Part one", part("one", "2", "2"))
	w.serve()
	task := ""
	w.until("the release waits for its owner", func() bool {
		for _, r := range w.items() {
			if r.Queue != "" && r.Step == "deploy" {
				task = r.ID
			}
		}
		return task != "" && slices.ContainsFunc(w.status().Person, func(l factory.Line) bool { return l.Item == task })
	})
	line := func(args ...string) string {
		t.Helper()
		out := w.ok(args...)
		for l := range strings.Lines(out) {
			if f := strings.Fields(l); len(f) != 0 && f[0] == task {
				return l
			}
		}
		t.Fatalf("%v has no line of %s:\n%s", args, task, out)
		return ""
	}
	if got := line("story", "ls"); !strings.Contains(got, "The first release ("+id+")") {
		t.Errorf("the list says %q", got)
	}
	if got := line("status"); !strings.Contains(got, "The first release") || strings.Contains(got, id) {
		t.Errorf("status says %q", got)
	}
	shown := w.ok("story", "show", task)
	if !strings.HasPrefix(shown, task+"  The first release\n") || !strings.Contains(shown, "\nIt brings the part one.\n") || !regexp.MustCompile(`(?m)^\s*carries\s+`+id+`$`).MatchString(shown) {
		t.Errorf("the task is shown as\n%s", shown)
	}
	prompts, err := filepath.Glob(filepath.Join(w.stage, "sessions", "*.prompt"))
	w.must(err)
	told := 0
	for _, file := range prompts {
		text := w.read("sessions/" + filepath.Base(file))
		if !strings.Contains(text, "- item: "+task+"\n") {
			continue
		}
		told++
		if !strings.Contains(text, "# The first release\n\nIt brings the part one.\n") {
			t.Errorf("the reviewer of the release is told\n%s", text)
		}
	}
	if told != 1 {
		t.Errorf("%d agents judged the release", told)
	}
	w.ok("answer", task, "deploy", "yes", "it", "runs")
	w.at("done", id, task)
	w.stop()
}

func TestAReleaseTakesAlongAStoryThatWaitsAndLandsBoth(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", `start = "auto"`, `start = "person"`, "workflows/factory.toml", "max = 5", "max = 1")
	w.edit("workflows/release.toml", `start = "merge"`, `start = "gather"`)
	w.edit("workflows/release.toml", "[steps.merge]", "[steps.gather]\ncommand = \"gather\"\npass = \"merge\"\nfail = \"blocked\"\n\n[steps.merge]")
	w.script(w.path("scripts/gather"), `cat "$STAGE/along" > "$SATELLE_TAKE_ALONG"`)
	w.commit(w.factory, "A release gathers what belongs to it")
	w.ok("apply")
	w.serve()
	one := w.story("Part one", part("one", "2", "2"))
	w.at("approved", one)
	two := w.story("Part two", part("two", "3", "3"))
	w.at("approved", two)
	w.write(filepath.Join(w.stage, "along"), two+" it belongs to the same work\n")
	w.until("the queue is offered", func() bool {
		return slices.ContainsFunc(w.status().Person, func(l factory.Line) bool { return l.Do == "start release" })
	})
	task := w.ok("start", "release")
	w.at("done", one, two, task)
	if one, two := w.onMain("parts/one"), w.onMain("parts/two"); one != "2" || two != "3" {
		t.Fatalf("main holds %s and %s", one, two)
	}
	for id := range w.items() {
		if id != one && id != two && id != task {
			t.Errorf("%s was made too", id)
		}
	}
	if !slices.ContainsFunc(w.entries(task, "finished"), func(e entry) bool {
		return strings.Contains(string(e.Evidence), two) && strings.Contains(string(e.Evidence), "it belongs to the same work")
	}) {
		t.Errorf("the log of %s does not say why it took %s along", task, two)
	}
	w.stop()
}

func TestAnArticleHasNoRepositoryAndIsSignedOffByAPersonAndFromOutside(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.story("On ledgers", "Say what a ledger is.\nmake attachments/article.txt A ledger only grows. | A ledger only grows, still.", `category = "article"`)
	w.serve()
	w.until("the editor is asked", func() bool { return len(w.status().Person) == 1 })
	asked := w.status().Person[0]
	if asked.Item != id || asked.Do != "answer "+id+" editor yes|no REASON" {
		t.Fatalf("%+v", asked)
	}
	w.refused("asks nobody about legal", "answer", id, "legal", "yes", "fine")
	w.ok("answer", id, "editor", "yes", "it", "reads", "well")
	w.until("the lawyer is asked", func() bool { return w.read("legal-asked") != "" })
	w.write(w.stage+"/legal-answer", "yes\n")
	w.at("done", id)
	if got := w.read("published.txt"); got != "A ledger only grows.\n" {
		t.Fatalf("published %q", got)
	}
	if got := w.read("legal-asked"); !strings.Contains(w.ok("story", "show", id), strings.TrimSpace(got)) {
		t.Fatalf("the hash of the files is not the revision: %s", got)
	}
	w.stop()
}
