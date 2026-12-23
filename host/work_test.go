package host

import (
	"context"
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

func TestAC1AStoryGivenAnotherRepositoryIsWorkedOnThere(t *testing.T) {
	for what, c := range map[string]struct {
		from  string
		older bool
	}{
		"a worktree":                        {"child", false},
		"a worktree of an older Satelle":    {"child", true},
		"a folder of files":                 {"", false},
		"a folder of files of an older one": {"", true},
	} {
		t.Run(what, func(t *testing.T) {
			w := newTrial(t)
			w.apply()
			p := w.story("sto_1", c.from)
			w.revision("sto_1")
			if c.older {
				write(t, p.dir+".ready", "")
			}
			must(t, w.Book.Reword("sto_1", engine.Created{Title: "a story", Repository: "factory"}, ann))
			r := w.revision("sto_1")
			if !exists(filepath.Join(p.dir, folder, configFile)) || exists(filepath.Join(p.dir, "check.sh")) || r.ID != git(t, w.Root, "rev-parse", "HEAD") {
				t.Fatalf("it is still worked on in the repository it had: %+v", r)
			}
			if got := git(t, w.child, "worktree", "list"); strings.Contains(got, "sto_1") {
				t.Fatalf("the repository it had still holds its worktree: %s", got)
			}
		})
	}
}

func TestAWorktreeThatIsRightIsNotMadeAgain(t *testing.T) {
	w := newTrial(t)
	w.apply()
	for id, repository := range map[string]string{"sto_1": "child", "sto_2": ""} {
		p := w.story(id, repository)
		write(t, filepath.Join(p.dir, "kept"), "x\n")
		w.revision(id)
		write(t, p.dir+".ready", "")
		w.revision(id)
		w.revision(id)
		if !exists(filepath.Join(p.dir, "kept")) {
			t.Errorf("the folder of %s was made again", id)
		}
	}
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
	w.commitChild(map[string]string{"parts/base": "1\n1\n"})
	git(t, p.dir, "merge", "--quiet", "main")
	begun := w.revision("sto_1").ID
	was := read(t, p.dir, "check.sh")
	w.commitChild(map[string]string{"check.sh": was + "true\n"})
	start := p.start(1)
	must(t, p.begin(t.Context(), start, begun))
	write(t, filepath.Join(p.dir, "parts/one"), "2\n")
	write(t, filepath.Join(p.dir, "locked/file"), "x\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "The agent's own")
	must(t, os.Remove(filepath.Join(p.dir, "check.sh")))
	write(t, filepath.Join(p.dir, "parts/two"), "3\n")
	must(t, p.begin(t.Context(), start, git(t, p.dir, "rev-parse", "HEAD")))
	outside, clashed, err := p.keep(t.Context(), start, []string{"parts"}, "A story\n")
	must(t, err)
	if len(clashed) != 0 || read(t, p.dir, "check.sh") != was || p.within(t.Context(), "main", "HEAD") {
		t.Fatalf("a commit of the target branch that was not taken in counts: %v", clashed)
	}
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

func (w *trial) commitChild(files map[string]string) {
	w.t.Helper()
	for name, text := range files {
		write(w.t, filepath.Join(w.child, name), text)
	}
	git(w.t, w.child, "add", "--all")
	git(w.t, w.child, "commit", "--quiet", "-m", "Another story")
}

func (w *trial) judged(at engine.Revision) engine.Report {
	w.t.Helper()
	r, err := w.perform(w.t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
		Attempt: 1, Revision: at, Writes: []string{"parts"}, Source: git(w.t, w.Root, "rev-parse", "HEAD")})
	must(w.t, err)
	return r
}

func (w *trial) stepBegun(files map[string]string) (place, engine.Revision) {
	w.t.Helper()
	w.apply()
	w.commitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nlast\n", "alone": "x\n", "dropped": "x\n", "parts/both": "x\n"})
	p := w.story("sto_1", "child")
	if len(files) != 0 {
		for name, text := range files {
			write(w.t, filepath.Join(p.dir, name), text)
		}
		git(w.t, p.dir, "add", "--all")
		git(w.t, p.dir, "commit", "--quiet", "-m", "An earlier step")
	}
	at := w.revision("sto_1")
	must(w.t, p.begin(w.t.Context(), p.start(1), at.ID))
	return p, at
}

func TestWhatCameFromTheTargetBranchDuringAStepStaysAsGitMergedIt(t *testing.T) {
	const story, both = "story\n2\n3\n4\n5\nlast\n", "story\n2\n3\n4\n5\nmain\n"
	for what, c := range map[string]struct {
		files map[string]string
		takes func(t *testing.T, p place)
		own   []string
	}{
		"merged and committed": {map[string]string{"shared": story}, func(t *testing.T, p place) {
			git(t, p.dir, "merge", "--quiet", "--no-edit", "main")
		}, []string{"shared"}},
		"merged and not committed": {map[string]string{"shared": story}, func(t *testing.T, p place) {
			git(t, p.dir, "merge", "--quiet", "--no-commit", "main")
		}, []string{"shared"}},
		"rebased": {map[string]string{"shared": story}, func(t *testing.T, p place) {
			git(t, p.dir, "rebase", "--quiet", "main")
		}, []string{"shared"}},
		"a story with no change": {nil, func(t *testing.T, p place) {
			git(t, p.dir, "merge", "--quiet", "--ff-only", "main")
		}, nil},
		"a conflict that the agent may resolve": {map[string]string{"shared": story, "parts/both": "story\n"}, func(t *testing.T, p place) {
			if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
				t.Fatal("there is no conflict")
			}
			write(t, filepath.Join(p.dir, "parts/both"), "resolved\n")
		}, []string{"parts/both", "shared"}},
	} {
		t.Run(what, func(t *testing.T) {
			w := newTrial(t)
			p, at := w.stepBegun(c.files)
			must(t, os.Remove(filepath.Join(w.child, "dropped")))
			w.commitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nmain\n", "alone": "main\n", "added": "main\n", "parts/both": "main\n"})
			c.takes(t, p)
			if r := w.judged(at); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			if !p.within(t.Context(), "main", "HEAD") {
				t.Fatal("the branch does not hold the target branch")
			}
			list, err := p.git(t.Context(), "diff", "-z", "--name-only", "--no-renames", "main", "HEAD")
			must(t, err)
			if got := names(list); !slices.Equal(got, c.own) {
				t.Errorf("the branch differs from the target branch in %q and not in %q", got, c.own)
			}
			if slices.Contains(c.own, "shared") && read(t, p.dir, "shared") != both {
				t.Errorf("shared holds %q", read(t, p.dir, "shared"))
			}
			if slices.Contains(c.own, "parts/both") && read(t, p.dir, "parts/both") != "resolved\n" {
				t.Errorf("parts/both holds %q", read(t, p.dir, "parts/both"))
			}
			if got := git(t, p.dir, "status", "--porcelain"); got != "" {
				t.Errorf("this is left over: %s", got)
			}
		})
	}
}

func TestWhatAnAgentWroteOutsideIsUndoneToTheMergeWithoutIt(t *testing.T) {
	w := newTrial(t)
	p, at := w.stepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
	w.commitChild(map[string]string{"shared": "first\n2\n3\n4\n5\nmain\n", "added": "main\n", "parts/both": "main\n"})
	write(t, filepath.Join(p.dir, "shared"), "story\n2\n3\n4\n5\nagent\n")
	git(t, p.dir, "commit", "--quiet", "-am", "The agent's own")
	if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
		t.Fatal("there is no conflict")
	}
	write(t, filepath.Join(p.dir, "shared"), "story\n2\n3\n4\n5\nresolved\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Merge")
	write(t, filepath.Join(p.dir, "alone"), "agent\n")
	must(t, os.Remove(filepath.Join(p.dir, "added")))
	write(t, filepath.Join(p.dir, "parts/both"), "x\n")
	r := w.judged(at)
	if r.Verdict != engine.Failed || r.Reason != "the agent wrote outside what the step lets it write, and that was undone: added, alone, shared" {
		t.Fatalf("%+v", r)
	}
	for name, want := range map[string]string{"shared": "story\n2\n3\n4\n5\nmain\n", "alone": "x\n", "added": "main\n", "parts/both": "x\n"} {
		if got := read(t, p.dir, name); got != want {
			t.Errorf("%s holds %q and not %q", name, got, want)
		}
	}
	if !p.within(t.Context(), "main", "HEAD") || git(t, p.dir, "status", "--porcelain") != "" {
		t.Error("the branch does not hold the target branch, or something is left over")
	}
}

func TestAStepGoesBackToItsStartWhenGitCannotMergeAFileItMayNotWrite(t *testing.T) {
	for what, resolved := range map[string]bool{"the agent resolved it": true, "the agent left it": false} {
		t.Run(what, func(t *testing.T) {
			w := newTrial(t)
			p, at := w.stepBegun(map[string]string{"shared": "story\n2\n3\n4\n5\nlast\n"})
			base := p.ref(t.Context(), p.base())
			w.commitChild(map[string]string{"shared": "main\n2\n3\n4\n5\nlast\n", "added": "main\n"})
			if _, err := p.git(t.Context(), "merge", "--quiet", "--no-edit", "main"); err == nil {
				t.Fatal("there is no conflict")
			}
			if resolved {
				write(t, filepath.Join(p.dir, "shared"), "both\n2\n3\n4\n5\nlast\n")
				git(t, p.dir, "add", "--all")
				git(t, p.dir, "commit", "--quiet", "-m", "Merge")
				w.revision("sto_1")
				if p.ref(t.Context(), p.base()) == base {
					t.Fatal("the base has not moved")
				}
			}
			write(t, filepath.Join(p.dir, "parts/both"), "agent\n")
			write(t, filepath.Join(p.dir, "parts/new"), "agent\n")
			r := w.judged(at)
			if r.Verdict != engine.Failed || r.Reason != "what came from the target branch conflicts in files that the step may not write: shared; "+
				"the branch is back at the revision the step started on, and what was written in the step is gone" {
				t.Fatalf("%+v", r)
			}
			if git(t, p.dir, "rev-parse", "HEAD") != at.ID || git(t, p.dir, "symbolic-ref", "HEAD") != "refs/heads/"+p.branch() {
				t.Error("the branch is not at the revision that the step started on")
			}
			if got := git(t, p.dir, "status", "--porcelain"); got != "" || exists(filepath.Join(p.dir, "parts/new")) || read(t, p.dir, "parts/both") != "x\n" {
				t.Errorf("this is left over: %s", got)
			}
			if got := w.revision("sto_1"); p.ref(t.Context(), p.base()) != base || got.Change != at.Change || !slices.Equal(got.Paths, at.Paths) {
				t.Errorf("the change of the story is %+v and was %+v", got, at)
			}
		})
	}
}

func TestACommandStartsFromWhatIsCommitted(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	write(t, filepath.Join(p.dir, ".gitignore"), "cache\n")
	git(t, p.dir, "add", "--all")
	git(t, p.dir, "commit", "--quiet", "-m", "Ignore the cache")
	source := git(t, w.Root, "rev-parse", "HEAD")
	started := make(chan struct{}, 2)
	run := func(command string) engine.Report {
		return w.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			started <- struct{}{}
			return w.command(ctx, a)
		}).Run(t.Context(), engine.Action{Item: "sto_1", Command: command, Source: source})
	}
	dirty := func() {
		write(t, filepath.Join(p.dir, "check.sh"), "exit 0\n")
		write(t, filepath.Join(p.dir, "new/one"), "x\n")
		write(t, filepath.Join(p.dir, "cache/one"), "x\n")
		write(t, git(t, p.dir, "rev-parse", "--path-format=absolute", "--git-path", "index.lock"), "")
	}
	dirty()
	must(t, os.Remove(git(t, p.dir, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")))
	must(t, p.unlock(t.Context()))
	dirty()
	if r := run("vet"); r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	if exists(filepath.Join(p.dir, "new")) || read(t, p.dir, "check.sh") != read(t, w.child, "check.sh") {
		t.Error("the command judged what is not committed")
	}
	if !exists(filepath.Join(p.dir, "cache/one")) {
		t.Error("the build cache is gone")
	}
	turns := &turn{}
	first, second := 0, 0
	one, err := turns.command(func() error { first++; return nil })
	must(t, err)
	two, err := turns.command(func() error { second++; return nil })
	must(t, err)
	one()
	two()
	three, err := turns.command(func() error { first++; return nil })
	must(t, err)
	three()
	if first != 2 || second != 0 {
		t.Errorf("the worktree was put back %d times for a first command and %d for a second beside it", first, second)
	}
}

func TestAWorktreeThatStaysIsToldOnce(t *testing.T) {
	w := newTrial(t)
	w.apply()
	p := w.story("sto_1", "child")
	must(t, w.Book.Move("sto_1", "blocked", "", "stop", ann))
	w.edit("workflows/delivery.toml", "gates = [\"cancel-review\"]", "")
	git(t, w.Root, "commit", "--quiet", "-am", "Cancel without a review")
	w.apply()
	must(t, w.Book.Move("sto_1", engine.Prior, "", "again", ann))
	must(t, w.Book.Move("sto_1", "cancelled", "", "drop it", ann))
	write(t, filepath.Join(p.dir, "left"), "x\n")
	var said []string
	tell := once(func(s string) { said = append(said, s) })
	w.tidy(t.Context(), tell)
	w.tidy(t.Context(), tell)
	if len(said) != 1 || !strings.HasPrefix(said[0], "the worktree of sto_1 stays: ") {
		t.Fatalf("%q", said)
	}
	must(t, os.Remove(filepath.Join(p.dir, "left")))
	w.tidy(t.Context(), tell)
	if exists(p.dir) || len(said) != 1 {
		t.Fatalf("%q", said)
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
	outside, _, err := p.keep(t.Context(), p.start(1), []string{"attachments"}, "A story\n")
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
		{"**", "a\nb", true},
		{"src", "src/a\nb", true},
		{"src/*", "src/a\nb", true},
		{".satelle/**", "satelle/x", false},
	} {
		if got := covers([]string{c.pattern}, c.path); got != c.want {
			t.Errorf("%s over %s: %v", c.pattern, c.path, got)
		}
	}
	if covers(nil, "a") {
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

func TestAC3CommitsThatAResetLeavesAreKeptUntilTheItemEnds(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	w.edit("workflows/delivery.toml", "gates = [\"cancel-review\"]", "")
	git(t, w.Root, "commit", "--quiet", "-am", "Cancel without a review")
	w.apply()
	var said []string
	w.tell = func(s string) { said = append(said, s) }
	p := w.story("sto_1", "child")
	base := w.revision("sto_1")
	record := func(commit string) {
		t.Helper()
		must(t, w.Book.Revise("sto_1", engine.Revision{ID: commit, Base: base.ID}, ann))
		if got := w.revision("sto_1").ID; got != commit {
			t.Fatalf("the worktree is at %s and not at %s", got, commit)
		}
	}
	loose := func(on, name string) string {
		return git(t, w.child, "commit-tree", on+"^{tree}", "-p", on, "-m", name)
	}
	left := func(want ...string) {
		t.Helper()
		got := strings.Fields(git(t, w.child, "for-each-ref", "--format=%(objectname) %(refname)", "refs/satelle/left/"))
		var refs []string
		for _, commit := range want {
			refs = append(refs, commit, "refs/satelle/left/sto_1/"+commit)
			if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "refs/satelle/left/sto_1/"+commit) }) {
				t.Errorf("%s is not named: %q", commit, said)
			}
		}
		if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(refs))) || len(said) != len(want) {
			t.Fatalf("these are kept: %q, and not %q; said: %q", got, refs, said)
		}
	}
	record(base.ID)
	w.commit(p, "one")
	two := w.commit(p, "two")
	other := loose(base.ID, "other")
	record(other)
	left(two)
	third := loose(base.ID, "third")
	record(third)
	left(two, other)
	record(loose(third, "ahead"))
	left(two, other)
	git(t, w.child, "branch", "held", w.commit(p, "held"))
	record(loose(third, "fourth"))
	left(two, other)

	must(t, w.Book.Move("sto_1", "cancelled", "", "drop it", ann))
	w.tidy(t.Context(), func(s string) { t.Error(s) })
	if got := git(t, w.child, "for-each-ref", "refs/satelle/left/"); got != "" || exists(p.dir) || exists(p.known()) {
		t.Errorf("this stays of an item that ended: %q", got)
	}
}
