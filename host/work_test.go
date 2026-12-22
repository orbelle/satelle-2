package host

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAStoryHasABranchAndAWorktreeOfItsOwn(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	q := w.story("sto_2", "child")
	write(t, filepath.Join(p.dir, "parts/one"), "2\n")
	if exists(filepath.Join(q.dir, "parts/one")) || exists(filepath.Join(w.child, "parts/one")) {
		t.Fatal("two stories share a folder")
	}
	if got := git(t, p.dir, "symbolic-ref", "HEAD"); got != "refs/heads/satelle/sto_1" {
		t.Fatalf("the worktree is on %s", got)
	}
	must(t, os.RemoveAll(q.dir))
	_, err := w.made(t.Context(), "sto_2")
	must(t, err)
	if !exists(filepath.Join(q.dir, "check.sh")) {
		t.Fatal("a worktree that was lost is not made again")
	}
	must(t, w.Book.Create("sto_3", engine.Created{Title: "a story", Repository: "moon"}, ann))
	_, err = w.made(t.Context(), "sto_3")
	holds(t, err, "targets repository moon, and satelle.toml does not hold it")
}

func TestTheChangeIsTheSameAfterARebaseAndAnotherAfterAnyEdit(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	if r := w.revision("sto_1"); r.Change != "" || len(r.Paths) != 0 {
		t.Fatalf("a story with no change has one: %+v", r)
	}
	write(t, filepath.Join(p.dir, "check.sh"), strings.Replace(read(t, p.dir, "check.sh"), "only 10 fit", "ten fit", 1))
	write(t, filepath.Join(p.dir, "a file\nwith lines"), "x\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Change")
	before := w.revision("sto_1")
	if !slices.Equal(before.Paths, []string{"a file\nwith lines", "check.sh"}) || before.ID != git(t, p.dir, "rev-parse", "HEAD") {
		t.Fatalf("%+v", before)
	}
	write(t, filepath.Join(w.child, "check.sh"), "# a line above\n"+read(t, w.child, "check.sh"))
	git(t, w.child, "commit", "--quiet", "-am", "Another")
	if r := w.revision("sto_1"); r.Change != before.Change {
		t.Fatal("the change of a story moved with its base")
	}
	git(t, p.dir, "rebase", "--quiet", "main")
	after := w.revision("sto_1")
	if after.ID == before.ID || after.Change != before.Change || !slices.Equal(after.Paths, before.Paths) {
		t.Fatalf("after a rebase %+v, before it %+v", after, before)
	}
	seen := map[string]bool{after.Change: true}
	for what, act := range map[string]func(){
		"a space": func() { write(t, filepath.Join(p.dir, "a file\nwith lines"), "x \n") },
		"a mode":  func() { must(t, os.Chmod(filepath.Join(p.dir, "check.sh"), 0o755)) },
		"a byte":  func() { write(t, filepath.Join(p.dir, "image"), "\x00\x01") },
	} {
		act()
		git(t, p.dir, "add", "--all")
		git(t, p.dir, "commit", "--quiet", "-m", what)
		if r := w.revision("sto_1"); seen[r.Change] {
			t.Errorf("%s does not count as a change", what)
		} else {
			seen[r.Change] = true
		}
	}
	landed := w.revision("sto_1")
	git(t, w.child, "merge", "--quiet", "--ff-only", landed.ID)
	if r := w.revision("sto_1"); r.Change != landed.Change || r.ID != landed.ID {
		t.Fatal("the change of a story is gone once it has landed")
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	must(t, err)
	return string(data)
}

func TestWhatAnAgentWroteOutsideIsUndoneAndTheRestIsCommitted(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	begun := w.revision("sto_1").ID
	start := p.start(1)
	must(t, p.begin(t.Context(), start, begun))
	write(t, filepath.Join(p.dir, "parts/one"), "2\n")
	write(t, filepath.Join(p.dir, "locked/file"), "x\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "The agent's own")
	must(t, os.Remove(filepath.Join(p.dir, "check.sh")))
	write(t, filepath.Join(p.dir, "parts/two"), "3\n")
	must(t, p.begin(t.Context(), start, git(t, p.dir, "rev-parse", "HEAD")))
	outside, err := p.keep(t.Context(), start, []string{"parts"}, "A story\n")
	must(t, err)
	if slices.Sort(outside); !slices.Equal(outside, []string{"check.sh", "locked/file"}) {
		t.Fatalf("outside: %v", outside)
	}
	if got := w.revision("sto_1").Paths; !slices.Equal(got, []string{"parts/one", "parts/two"}) {
		t.Fatalf("the branch holds %v", got)
	}
	if got := git(t, p.dir, "status", "--porcelain"); got != "" {
		t.Fatalf("this is left over: %s", got)
	}
	if got := git(t, p.dir, "log", "-1", "--format=%an %s"); got != "Satelle A story" {
		t.Fatalf("the commit is by %s", got)
	}
}

func TestAnItemWithNoRepositoryHasFilesAndTheirHash(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "")
	empty := w.revision("sto_1")
	must(t, p.begin(t.Context(), p.start(1), empty.ID))
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "x\n")
	write(t, filepath.Join(p.dir, "other.txt"), "x\n")
	outside, err := p.keep(t.Context(), p.start(1), []string{"attachments"}, "A story\n")
	if err != nil || !slices.Equal(outside, []string{"other.txt"}) {
		t.Fatalf("%v %v", outside, err)
	}
	one := w.revision("sto_1")
	if one.ID == empty.ID || !slices.Equal(one.Paths, []string{"attachments/a.txt"}) {
		t.Fatalf("%+v", one)
	}
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "y\n")
	if w.revision("sto_1").ID == one.ID {
		t.Fatal("the hash does not follow the files")
	}
	write(t, filepath.Join(p.dir, "attachments/a.txt"), "x\n")
	if w.revision("sto_1").ID != one.ID {
		t.Fatal("the same files have another hash")
	}
}

func TestWritesCoverWhatTheyName(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"**", "a/b/c.go", true},
		{"src", "src/a/b.go", true},
		{"src", "src2/a.go", false},
		{"src/*.go", "src/a.go", true},
		{"src/*.go", "src/a/b.go", false},
		{"src/**", "src/a/b.go", true},
		{"**/x.go", "x.go", true},
		{"**/x.go", "a/b/x.go", true},
		{"a.go", "abgo", false},
		{"a?.go", "ab.go", true},
		{".satelle/**", "satelle/x", false},
	} {
		if got := within([]string{c.pattern}, c.path); got != c.want {
			t.Errorf("%s over %s: %v", c.pattern, c.path, got)
		}
	}
	if within(nil, "a") {
		t.Error("no writes let a write through")
	}
}

func TestATaskOverTwoRepositoriesCouldNotBeDone(t *testing.T) {
	w := newTrial(t)
	w.apply()
	w.story("sto_1", "child")
	w.story("sto_2", "factory")
	events, err := w.store.Read(0)
	must(t, err)
	made := engine.Created{Queue: "release", Workflow: "release", Carries: []engine.Carried{{Item: "sto_1"}, {Item: "sto_2"}}}
	for _, id := range []string{"tsk_1", "tsk_2"} {
		c := made
		if id == "tsk_2" {
			c.Carries = c.Carries[:1]
		}
		events = record(t, events, id, c)
	}
	must(t, w.store.Append(events[len(events)-2:]))
	due, err := w.Book.Due()
	if err != nil || len(due) == 0 {
		t.Fatal(err)
	}
	_, err = w.place(t.Context(), "tsk_1")
	holds(t, err, "carries items of more than one repository (child, factory)")
	p, err := w.place(t.Context(), "tsk_2")
	if err != nil || p.repository.Path != w.child {
		t.Fatalf("%+v %v", p, err)
	}
}

func record(t *testing.T, events []ledger.Event, id string, c engine.Created) []ledger.Event {
	t.Helper()
	applied, _, err := engine.Fold(events)
	must(t, err)
	c.Version = applied.Current
	text, err := json.Marshal(c)
	must(t, err)
	last := events[len(events)-1]
	return ledger.Append(events, ledger.Event{At: last.At, Host: last.Host, Actor: satelle.Name, ActorKind: satelle.Kind, Subject: id,
		Station: applied.Sets[c.Version].Workflows[c.Workflow].Start, Operation: engine.OpCreated, Evidence: string(text)})
}
