package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func (w *world) newer(args ...string) (out, fault string, err error) {
	w.t.Helper()
	cmd := w.command(append([]string{"newer"}, args...)...)
	var said, wrong bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &wrong
	err = cmd.Run()
	return said.String(), wrong.String(), err
}

func (w *world) lists(source, commit, since string, args []string, rows ...string) {
	w.t.Helper()
	out, fault, err := w.newer(args...)
	if err != nil {
		w.t.Fatalf("newer %v: %v\n%s", args, err, fault)
	}
	var got []string
	for line := range strings.Lines(out) {
		got = append(got, strings.Join(strings.Fields(line), " "))
	}
	if len(rows) == 0 {
		rows = []string{"nothing is newer there that is not here already"}
	}
	want := append([]string{fmt.Sprintf("%s at %s, compared with %s:", source, commit, since)}, rows...)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		w.t.Errorf("newer %v lists\n%s\nand not\n%s", args, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (w *world) from(source, folder, commit string) {
	w.t.Helper()
	text, _, _ := strings.Cut(w.file("satelle.toml"), "\n[from]\n")
	w.write(w.path("satelle.toml"), text+fmt.Sprintf("\n[from]\nsource = %q\nfolder = %q\ncommit = %q\n", source, folder, commit))
}

func TestNewerListsWhatTheSourceChangedAndWhetherThisFactoryChangedItToo(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	const folder = "factories/small"
	w.moveTo(source, folder)
	at := func(name string) string { return filepath.Join(source, folder, ".satelle", name) }
	for _, name := range []string{"both", "gone", "mode", "own", "removed", "removed-both", "same", "source"} {
		w.write(at("skills/"+name+".md"), "First.\n")
	}
	w.write(at("remotes.toml"), "")
	w.write(at("runtime/left"), "committed by mistake")
	w.git(source, "add", "--force", folder+"/.satelle/runtime/left")
	w.commit(source, "First")
	since := w.git(source, "rev-parse", "HEAD")
	w.fresh("new")
	w.ok("init", "--from", source, "--folder", folder)
	w.lists(source, since, since, nil)

	for _, name := range []string{"both", "gone", "same", "source"} {
		w.write(at("skills/"+name+".md"), "Second.\n")
	}
	w.must(os.Chmod(at("skills/mode.md"), 0o755))
	w.must(os.Remove(at("skills/removed.md")))
	w.must(os.Remove(at("skills/removed-both.md")))
	w.write(at("skills/added.md"), "New.\n")
	for _, name := range []string{"satelle.toml", "machines.toml", "remotes.toml", "runtime/left"} {
		w.write(at(name), "# of the source\n")
	}
	w.commit(source, "Second")
	w.git(source, "tag", "v2")
	second := w.git(source, "rev-parse", "HEAD")
	w.write(at("skills/later.md"), "Later.\n")
	w.commit(source, "Third")
	w.write(at("skills/open.md"), "not committed")

	w.write(w.path("skills/both.md"), "Own.\n")
	w.write(w.path("skills/own.md"), "Own.\n")
	w.write(w.path("skills/removed-both.md"), "Own.\n")
	w.write(w.path("skills/same.md"), "Second.\n")
	w.must(os.Remove(w.path("skills/gone.md")))
	rows := []string{
		"added .satelle/skills/added.md not changed here",
		"changed .satelle/skills/both.md changed here too",
		"changed .satelle/skills/gone.md changed here too",
		"added .satelle/skills/later.md not changed here",
		"changed .satelle/skills/mode.md not changed here",
		"removed .satelle/skills/removed-both.md changed here too",
		"removed .satelle/skills/removed.md not changed here",
		"changed .satelle/skills/source.md not changed here",
	}
	w.lists(source, w.git(source, "rev-parse", "HEAD"), since, nil, rows...)
	w.lists(source, second, since, []string{"--revision", "v2"}, append(rows[:3:3], rows[4:]...)...)
	w.refused("satelle COMMAND", "newer", "one", "two")
}

func TestTheChangeOfAFileIsTakenOverWithGitApply(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	const folder = "factories/small"
	w.moveTo(source, folder)
	at := func(name string) string { return filepath.Join(source, folder, ".satelle", name) }
	const named = "skills/a [new] näme.md"
	w.write(at("skills/text.md"), "One.\nTwo.\nThree.\n")
	w.write(at("skills/image"), "\x00\xff\x01first")
	w.write(at("skills/removed.md"), "Old.\n")
	w.write(at("skills/mode.md"), "Run.\n")
	w.write(at(named), "One.\n")
	w.commit(source, "First")
	w.fresh("new")
	w.ok("init", "--from", source, "--folder", folder)
	w.commit(w.factory, "Start")
	w.write(at("skills/text.md"), "One.\nNew two.\nThree.")
	w.write(at("skills/image"), "\x00\xff\x02second\n\x00")
	w.must(os.Remove(at("skills/removed.md")))
	w.must(os.Chmod(at("skills/mode.md"), 0o755))
	w.write(at("skills/more/added.md"), "Added.\n")
	w.write(at(named), "Two.\n")
	w.commit(source, "Second")
	w.git(w.stage, "config", "--global", "diff.noprefix", "true")
	w.git(w.stage, "config", "--global", "color.ui", "always")

	state := func(path string) string {
		info, err := os.Lstat(path)
		if err != nil {
			return "not there"
		}
		data, err := os.ReadFile(path)
		w.must(err)
		return fmt.Sprintf("%v %q", info.Mode(), data)
	}
	for _, name := range []string{"skills/text.md", "skills/image", "skills/removed.md", "skills/mode.md", "skills/more/added.md", named} {
		file := ".satelle/" + name
		patch, fault, err := w.newer(file)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, fault)
		}
		apply := exec.Command("git", "apply")
		apply.Dir, apply.Env, apply.Stdin = w.factory, w.env, strings.NewReader(patch)
		if out, err := apply.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s\nof\n%s", name, err, out, patch)
		}
		if got, want := state(w.path(name)), state(at(name)); got != want {
			t.Errorf("%s is %s and not %s", name, got, want)
		}
		if got := w.git(w.factory, "-c", "color.ui=false", "status", "--porcelain", "-z", "--untracked-files=all"); strings.Count(got, "\x00") != 1 || !strings.HasSuffix(got, " "+file+"\x00") {
			t.Errorf("%s: also changed: %q", name, got)
		}
		if out := w.ok("newer"); strings.Contains(out, file) {
			t.Errorf("%s is still listed:\n%s", name, out)
		}
		w.commit(w.factory, "Take over")
	}
	for _, name := range []string{".satelle/skills/plan.md", ".satelle/satelle.toml", "skills/text.md"} {
		w.refused("changed nothing in", "newer", name)
	}
}

func TestAFactoryNamesItsSourceByAKeyAndRaisesTheCommit(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	const folder = "factories/small"
	w.moveTo(source, folder)
	first := w.git(source, "rev-parse", "HEAD")
	skill := func(name, text string) string {
		w.write(filepath.Join(source, folder, ".satelle/skills", name), text)
		w.commit(source, "Change "+name)
		return w.git(source, "rev-parse", "HEAD")
	}
	second := skill("one.md", "One.\n")
	w.fresh("own")
	w.ok("init")
	w.from("../factory", folder, first)
	w.commit(w.factory, "Name a source")
	const one, two = "added .satelle/skills/one.md not changed here", "added .satelle/skills/two.md not changed here"
	w.lists(source, second, first, nil, one)

	work := *w
	work.factory = w.path("runtime/work/story")
	w.git(w.factory, "worktree", "add", "--quiet", work.factory)
	work.write(work.path("skills/one.md"), "Own.\n")
	work.lists(source, second, first, nil, "added .satelle/skills/one.md changed here too")
	w.lists(source, second, first, nil, one)

	w.from("../factory", folder, second)
	w.lists(source, second, second, nil)
	third := skill("two.md", "Two.\n")
	w.lists(source, third, second, nil, two)

	line := fmt.Sprintf("# started from %q in %q at %s\n", source, folder, first)
	w.write(w.path("satelle.toml"), line+w.file("satelle.toml"))
	w.lists(source, third, second, nil, two)
	text, _, _ := strings.Cut(w.file("satelle.toml"), "\n[from]\n")
	w.write(w.path("satelle.toml"), text)
	w.lists(source, third, first, nil, one, two)
}

func TestNewerSaysInOneLineWhyThereIsNothingToCompare(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	commit := w.git(source, "rev-parse", "HEAD")
	w.fresh("own")
	w.ok("init")
	plain := w.file("satelle.toml")
	key := func(source, folder, commit string) string {
		return plain + fmt.Sprintf("\n[from]\nsource = %q\nfolder = %q\ncommit = %q\n", source, folder, commit)
	}
	lacked := strings.Repeat("ab", 20)
	type refusal struct {
		config, reason string
		args           []string
	}
	refusals := []refusal{
		{plain, "this factory names no source", nil},
		{key("../gone", "", commit), "git clone", nil},
		{key(source, "", lacked), source + " has no commit " + lacked, nil},
		{key(source, "", commit), `has no revision "nowhere"`, []string{"--revision", "nowhere"}},
		{key(source, "", commit), `has no revision "--all"`, []string{"--revision", "--all"}},
		{key(source, "small", commit), "holds no small/.satelle at " + commit, nil},
		{key(source, "", commit), "changed nothing in", []string{".satelle/skills/plan.md"}},
	}
	for _, address := range []string{"https://hush@git.example.com/a.git", "https://ann:hush@git.example.com/a.git", "ssh://ann:hush@git.example.com/a.git",
		"https::https://ann:hush@git.example.com/a.git", "https://ann:hush@git.example.com:port/a.git",
		"https://git.example.com/a.git?private_token=hush", "https://git.example.com/a.git#hush"} {
		refusals = append(refusals, refusal{key(address, "", commit), "the address of the source", nil},
			refusal{fmt.Sprintf("# started from %q at %s\n%s", address, commit, plain), "the address of the source", nil})
	}
	for _, x := range refusals {
		w.write(w.path("satelle.toml"), x.config)
		out, fault, err := w.newer(x.args...)
		if err == nil || err.Error() != "exit status 1" || out != "" || strings.Count(fault, "\n") != 1 || !strings.Contains(fault, x.reason) || strings.Contains(fault, "hush") {
			t.Errorf("%q: %v\nstandard output: %s\nstandard error: %s", x.reason, err, out, fault)
		}
	}
}

func (w *world) everything(dir string) string {
	w.t.Helper()
	var all strings.Builder
	w.must(filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode().IsRegular() {
			data, err = os.ReadFile(path)
		}
		fmt.Fprintf(&all, "%s %v %v %q\n", path, info.Mode(), info.ModTime(), data)
		return err
	}))
	return all.String()
}

func TestNewerChangesNoFileAndRunsNothingOfTheSource(t *testing.T) {
	t.Parallel()
	w, session := newAttended(t)
	from := *w
	from.factory = filepath.Join(filepath.Dir(w.stage), "source")
	w.git(w.stage, "clone", "--quiet", w.factory, from.factory)
	w.from("../source", "", w.git(from.factory, "rev-parse", "HEAD"))
	from.marks()
	temp := filepath.Join(w.stage, "temp")
	w.must(os.Mkdir(temp, 0o755))
	session.env = append(session.env, "TMPDIR="+temp)
	before, beside := w.everything(w.factory), w.everything(from.factory)
	for _, args := range [][]string{nil, {".satelle/scripts/story-shape"}} {
		if out, fault, err := session.newer(args...); err != nil || !strings.Contains(out, ".satelle/scripts/story-shape") {
			t.Fatalf("newer %v: %v\n%s%s", args, err, out, fault)
		}
	}
	if w.everything(w.factory) != before {
		t.Error("a file of the factory is changed")
	}
	if w.everything(from.factory) != beside {
		t.Error("a file of the source is changed")
	}
	if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
		t.Errorf("it leaves %v: %v", left, err)
	}
	if got := w.read("ran"); got != "" {
		t.Errorf("newer ran\n%s", got)
	}
}
