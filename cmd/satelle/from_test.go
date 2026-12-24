package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const vaultValue = "value-of-the-vault"

func newSource(t *testing.T) (w *world, source, bare string) {
	t.Helper()
	w = newWorld(t)
	w.edit("satelle.toml", "[repositories.child]", "[secrets.IMAGES]\ncommand = \"vault\"\n\n[repositories.child]\nsecrets = [\"IMAGES\"]")
	w.edit("satelle.toml", "items = 4", "items = 3\nchange_wait = \"7m\"")
	w.edit("workflows/factory.toml", `command = "story-shape"`, "command = \"story-shape\"\nsecrets = [\"IMAGES\"]")
	w.edit("workflows/factory.toml", "[depends]", "[[workflows.rule]]\nrepository = \"child\"\nworkflow = \"delivery\"\n\n[depends]")
	w.script(w.path("scripts/vault"), `cat "$STAGE/vault"`)
	w.script(w.path("scripts/story-shape"), `test "$IMAGES" = `+vaultValue)
	w.write(filepath.Join(w.stage, "vault"), vaultValue+"\n")
	w.commit(w.factory, "Use a secret")
	return w, w.factory, w.bare(w.factory)
}

func (w *world) bare(source string) string {
	w.t.Helper()
	bare := filepath.Join(filepath.Dir(source), "bare.git")
	w.git(w.stage, "clone", "--quiet", "--bare", source, bare)
	return bare
}

func (w *world) fresh(name string) {
	w.t.Helper()
	w.factory = filepath.Join(filepath.Dir(w.stage), name)
	w.must(os.Mkdir(w.factory, 0o755))
	w.git(w.factory, "init", "--quiet")
}

func (w *world) file(name string) string {
	w.t.Helper()
	data, err := os.ReadFile(w.path(name))
	w.must(err)
	return string(data)
}

func (w *world) holdsOnly(count int) {
	w.t.Helper()
	left, err := os.ReadDir(w.factory)
	w.must(err)
	if len(left) != count {
		w.t.Fatalf("something is left behind: %v", left)
	}
}

func missingOf(out string) (lines []string) {
	for line := range strings.Lines(out) {
		if line, ok := strings.CutPrefix(line, "  "); ok {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

func TestInitTakesTheCommittedFolderOfAnotherFactory(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	first := w.git(source, "rev-parse", "HEAD")
	w.git(source, "tag", "v1")
	w.git(source, "branch", "older")
	w.edit("skills/plan.md", "", "Second. ")
	w.commit(source, "Second")
	w.must(os.RemoveAll(filepath.Join(filepath.Dir(source), "bare.git")))
	bare := w.bare(source)
	w.edit("skills/plan.md", "", "Not committed. ")
	w.write(w.path("skills/new.md"), "not committed")

	listed := func(dir, commit string) string {
		var lines []string
		for line := range strings.Lines(w.git(dir, "ls-tree", "-r", commit+":.satelle")) {
			if line = strings.TrimSpace(line); !strings.HasSuffix(line, "\tsatelle.toml") {
				lines = append(lines, line)
			}
		}
		return strings.Join(lines, "\n")
	}
	for name, x := range map[string]struct {
		from, revision, commit string
	}{
		"folder":   {source, "", "HEAD"},
		"relative": {"../factory", "", "HEAD"},
		"bare":     {bare, "", "HEAD"},
		"address":  {"file://" + bare, "", "HEAD"},
		"commit":   {source, first, first},
		"branch":   {"file://" + bare, "older", first},
		"tag":      {bare, "v1", first},
	} {
		w.fresh("from-" + name)
		args := []string{"init", "--from", x.from}
		if x.revision != "" {
			args = append(args, "--revision", x.revision)
		}
		w.ok(args...)
		w.commit(w.factory, "Start")
		if got, want := listed(w.factory, "HEAD"), listed(source, x.commit); got != want {
			t.Errorf("%s: it holds\n%s\nand not\n%s", name, got, want)
		}
		for _, line := range []string{"items = 3", "change_wait = '7m'"} {
			if !strings.Contains(w.file("satelle.toml"), line) {
				t.Errorf("%s: the machine is not taken:\n%s", name, w.file("satelle.toml"))
			}
		}
	}
	w.fresh("refused")
	w.refused(`has no revision "nowhere"`, "init", "--from", source, "--revision", "nowhere")
	w.refused(`has no revision "--all"`, "init", "--from", source, "--revision", "--all")
	w.refused("holds no .satelle/satelle.toml", "init", "--from", w.child)
	w.refused("git clone", "init", "--from", "../gone")
	w.refused("satelle COMMAND", "init", "--revision", "v1")
	w.refused("satelle COMMAND", "init", "--from", source, "more")
	w.holdsOnly(1)
}

func TestWhatBelongsToTheSourceStaysThereAndTheRestIsNamed(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	w.write(w.path(".gitignore"), "/runtime/\n/local\n")
	w.write(w.path("local"), "of this machine")
	w.write(w.path("machines.toml"), "[machines.desk]\nalias = \"home\"\n")
	w.write(w.path("remotes.toml"), "[remotes.far]\nsecrets = [\"IMAGES\"]\n")
	w.write(w.path("runtime/left"), "committed by mistake")
	w.git(source, "add", "--force", ".satelle/runtime/left")
	w.commit(source, "Ignore more")
	w.fresh("new")
	out := w.ok("init", "--from", source)
	config := w.file("satelle.toml")
	_, config, _ = strings.Cut(config, "\n")
	for _, gone := range []string{"trial", "child", "IMAGES", "vault", "owner", "editor", "[secrets"} {
		if strings.Contains(config, gone) {
			t.Errorf("satelle.toml holds %q of the source:\n%s", gone, config)
		}
	}
	if !strings.Contains(config, `name = "new"`) || !strings.Contains(config, `[repositories."new"]`) {
		t.Errorf("satelle.toml is not of this repository:\n%s", config)
	}
	for _, name := range []string{"local", "runtime", "machines.toml", "remotes.toml"} {
		if _, err := os.Lstat(w.path(name)); err == nil {
			t.Errorf("%s of the source is taken", name)
		}
	}
	lines := missingOf(out)
	all := strings.Join(lines, "\n")
	for _, want := range []string{`names secret "IMAGES"`, "uses secret IMAGES", `names repository "child"`, "gate owner is for owner", "gate editor is for editor"} {
		if !strings.Contains(all, want) {
			t.Errorf("init does not say %q:\n%s", want, out)
		}
	}
	check, err := w.run("check")
	if err == nil {
		t.Error("check finds nothing missing")
	}
	for _, line := range lines {
		if !strings.Contains(check, line) {
			t.Errorf("check does not say %q:\n%s", line, check)
		}
	}
}

func TestALinkOfTheSourceIsReplacedAndNotFollowed(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	w.write(w.path("scripts/ignore"), "#!/bin/sh\n")
	w.write(w.path("a=1"), "kept")
	for name, target := range map[string]string{".gitignore": "scripts/ignore", "satelle.toml": "a=1"} {
		w.must(os.RemoveAll(w.path(name)))
		w.must(os.Symlink(target, w.path(name)))
	}
	w.git(source, "add", "--force", ".satelle/.gitignore", ".satelle/satelle.toml", ".satelle/a=1", ".satelle/scripts/ignore")
	w.git(source, "commit", "--quiet", "--message", "Link")
	w.fresh("new")
	w.ok("init", "--from", source)
	for name, want := range map[string]string{"scripts/ignore": "#!/bin/sh\n", "a=1": "kept", ".gitignore": "/runtime/\n"} {
		if got := w.file(name); got != want {
			t.Errorf("%s holds %q and not %q", name, got, want)
		}
	}
	for _, name := range []string{".gitignore", "satelle.toml"} {
		if info, err := os.Lstat(w.path(name)); err != nil || !info.Mode().IsRegular() {
			t.Errorf("%s is not a file of its own: %v", name, err)
		}
	}
}

func TestTheNewFactoryNamesItsSourceAndRevision(t *testing.T) {
	t.Parallel()
	w, source, bare := newSource(t)
	commit := w.git(source, "rev-parse", "HEAD")
	for name, from := range map[string]string{"folder": source, "bare": "file://" + bare} {
		w.fresh("from-" + name)
		if out := w.ok("init", "--from", from); !strings.Contains(out, "from "+from+" at "+commit) {
			t.Errorf("init says\n%s", out)
		}
		w.commit(w.factory, "Start")
		first, _, _ := strings.Cut(w.git(w.factory, "show", "HEAD:.satelle/satelle.toml"), "\n")
		if want := `# started from "` + from + `" at ` + commit; first != want {
			t.Errorf("the first line is %s and not %s", first, want)
		}
	}
	w.fresh("refused")
	for _, address := range []string{"https://hush@git.example.com/a.git", "https://ann:hush@git.example.com/a.git", "ssh://ann:hush@git.example.com/a.git",
		"https::https://ann:hush@git.example.com/a.git", "https://ann:hush@git.example.com:port/a.git",
		"https://git.example.com/a.git?private_token=hush", "https://git.example.com/a.git#hush"} {
		out, err := w.run("init", "--from", address)
		if err == nil || strings.Contains(out, "hush") || !strings.Contains(out, "the address of the source") {
			t.Errorf("%s: %v\n%s", address, err, out)
		}
	}
	w.holdsOnly(1)
}

func TestInitRunsNothingOfTheSource(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	mark := filepath.Join(w.stage, "ran")
	scripts, err := os.ReadDir(w.path("scripts"))
	w.must(err)
	for _, s := range scripts {
		w.script(w.path("scripts/"+s.Name()), "echo "+s.Name()+" >> "+mark)
	}
	w.write(w.path(".gitattributes"), "* filter=mark\n")
	w.commit(source, "Mark")
	w.git(source, "config", "filter.mark.smudge", "echo smudge >> "+mark+"; cat")
	for _, hook := range []string{"post-checkout", "post-index-change", "reference-transaction", "pre-auto-gc"} {
		w.script(filepath.Join(source, ".git/hooks", hook), "echo "+hook+" >> "+mark)
	}
	w.must(os.Remove(w.path("skills/plan.md")))
	w.git(source, "checkout", "--", ".satelle/skills/plan.md")
	if got := w.read("ran"); !strings.Contains(got, "smudge") || !strings.Contains(got, "post-checkout") {
		t.Fatalf("the source has nothing that would run: %q", got)
	}
	w.must(os.Remove(mark))
	w.fresh("new")
	out := w.ok("init", "--from", source)
	if got := w.read("ran"); got != "" {
		t.Errorf("init ran\n%s", got)
	}
	for _, want := range []string{"nothing of it was run", "will run on this machine once they are applied", "read .satelle/scripts and .satelle/skills first"} {
		if !strings.Contains(out, want) {
			t.Errorf("init does not say %q:\n%s", want, out)
		}
	}
}

func TestAnExistingFolderIsNeverOverwritten(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	for name, files := range map[string][]string{"empty": nil, "foreign": {"notes"}, "whole": {"satelle.toml", ".gitignore", "workflows/own.toml"}} {
		w.fresh(name)
		w.must(os.Mkdir(w.path(""), 0o755))
		for _, file := range files {
			w.write(w.path(file), "own")
		}
		w.refused(".satelle is already here", "init", "--from", source)
		w.holdsOnly(2)
		found := 0
		w.must(filepath.WalkDir(w.path(""), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			found++
			if data, _ := os.ReadFile(path); string(data) != "own" {
				t.Errorf("%s: %s is changed", name, path)
			}
			return nil
		}))
		if found != len(files) {
			t.Errorf("%s: it holds %d files", name, found)
		}
	}
}

func TestTheProgramNamesNoFactoryToStartFrom(t *testing.T) {
	t.Parallel()
	page, err := os.ReadFile("../../docs/RUN.md")
	if err != nil {
		t.Fatal(err)
	}
	example := regexp.MustCompile(`(?m)^satelle init --from (\S+:\S+) --revision \S+$`).FindSubmatch(page)
	if example == nil {
		t.Fatal("docs/RUN.md has no example")
	}
	binary, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(binary, example[1]) {
		t.Errorf("the program holds %s", example[1])
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "--quiet", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cmd := exec.Command(program, "init", "--from")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "init [--from SOURCE [--revision REVISION]]") {
		t.Errorf("init --from without a source: %v\n%s", err, out)
	}
}

func TestAStoryEndsInAFactoryStartedFromAnother(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"folder", "bare"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			w, from, bare := newSource(t)
			if kind == "bare" {
				from = "file://" + bare
			}
			w.fresh("new")
			named := missingOf(w.ok("init", "--from", from))
			if len(named) == 0 {
				t.Fatal("init names nothing to fill in")
			}
			w.edit("satelle.toml", " = []", ` = ["owner", "editor"]`)
			for _, gate := range []string{"owner", "editor"} {
				w.edit("workflows/factory.toml", "[gates."+gate+"]\n", "[gates."+gate+"]\nquestion = \"May {item} go on?\"\nyes = \"It goes on.\"\nno = \"It goes back.\"\n")
			}
			w.write(w.path("satelle.toml"), w.file("satelle.toml")+`
[repositories.child]
path = "../child"
branch = "main"
secrets = ["IMAGES"]

[secrets.IMAGES]
command = "vault"
`)
			for _, flow := range []string{"delivery", "release", "substrate"} {
				w.edit("workflows/"+flow+".toml", "park = true", "park = true\nfor = \"person\"")
			}
			check := w.ok("check")
			for _, line := range named {
				if strings.Contains(check, line) {
					t.Errorf("check still says %q", line)
				}
			}
			w.commit(w.factory, "Start")
			w.ok("apply")
			id := w.story("Part one", part("one", "2", "2"), `repository = "child"`, `tags = ["risk:high"]`)
			w.serve()
			w.action(id)
			w.ok("answer", id, "owner", "yes", "I looked at it")
			w.at("done", id)
			w.stop()
			if got := w.onMain("parts/one"); got != "2" {
				t.Errorf("main holds %s", got)
			}
		})
	}
}

func TestAFactoryStartedFromAnotherKeepsItsHardLimit(t *testing.T) {
	t.Parallel()
	w, source, _ := newSource(t)
	w.edit("satelle.toml", "items = 3\n", "")
	w.edit("satelle.toml", "[repositories.child]", "[parallel]\nlimit = 6\nhistory = \"3d\"\n\n[repositories.child]")
	w.commit(source, "Set the hard limit")
	w.fresh("limited")
	w.ok("init", "--from", source)
	text := w.file("satelle.toml")
	for _, want := range []string{"[parallel]\n", "limit = 6\n", "history = '3d'\n", "change_wait = '7m'\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("AC7: %q is not taken:\n%s", want, text)
		}
	}
	if strings.Contains(text, "items") {
		t.Errorf("AC7: a number of items is made up:\n%s", text)
	}
}
