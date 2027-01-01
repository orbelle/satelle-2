package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (w *trial) toldOthers(session string) (facts string) {
	w.t.Helper()
	facts = "- checkout: " + filepath.Join(w.sessionDir(session), "checkout") + "\n"
	for _, r := range [][2]string{{"child", w.child}, {"factory", w.Root}} {
		facts += "- repository " + r[0] + ": " + filepath.Join(w.sessionDir(session), "repositories", r[0]) + " at " + git(w.t, r[1], "rev-parse", "refs/heads/main") + "\n"
	}
	return facts
}

func (w *trial) toldToFind(id string) string {
	w.t.Helper()
	program, err := os.Executable()
	must(w.t, err)
	dir := w.sessionDir(id)
	told := grok.told(session{reader: true, file: filepath.Join(dir, "prompt.md")})
	for _, how := range []string{"list FOLDER\n", "search 'EXPRESSION' FOLDER (", "read FILE,", "read FILE FIRST LAST ("} {
		if !strings.Contains(told, ": "+program+" find "+dir+" do "+how) {
			w.t.Errorf("a reader on grok is not told %q:\n%s", how, told)
		}
	}
	return told
}

func (w *trial) neighbour(name string) (dir string) {
	w.t.Helper()
	w.edit(configFile, "[repositories.child]\n", "[repositories."+name+"]\npath = \"../"+name+"\"\nbranch = \"main\"\n[repositories.child]\n")
	return filepath.Join(filepath.Dir(w.Root), name)
}

func (w *trial) cloned(name string) (dir, bare string) {
	w.t.Helper()
	dir, bare = w.neighbour(name), filepath.Join(w.t.TempDir(), name+".git")
	git(w.t, w.child, "clone", "--quiet", "--bare", w.child, bare)
	git(w.t, w.child, "clone", "--quiet", bare, dir)
	return dir, bare
}

func commits(t *testing.T, dir, name string) string {
	t.Helper()
	write(t, filepath.Join(dir, name), "x\n")
	git(t, dir, "add", "--all")
	git(t, dir, "commit", "--quiet", "-m", name)
	return git(t, dir, "rev-parse", "HEAD")
}

func untouched(t *testing.T, dir string, files ...string) string {
	t.Helper()
	state := []string{read(t, dir, ".git/index"), read(t, dir, ".git/HEAD"), git(t, dir, "--no-optional-locks", "status", "--porcelain")}
	for ref := range strings.Lines(git(t, dir, "for-each-ref", "refs/heads", "refs/remotes")) {
		if !strings.Contains(ref, "refs/heads/satelle/") {
			state = append(state, strings.TrimSpace(ref))
		}
	}
	for _, name := range files {
		state = append(state, read(t, dir, name))
	}
	return strings.Join(state, "\n")
}

func TestAReaderFindsWhatLandedInAnotherRepositoryWhileServeRuns(t *testing.T) {
	t.Parallel()
	m := alone(t, map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"neighbours\"]\npass = \"last\"\n[steps.last]\nend = true\n" +
			"[gates.neighbours]\nreview = \"do\"\nagents = [\"reader\"]\n",
		"skills/do.md": "Is it right?\n", agentsFile: reader})
	moon, bare := m.cloned("moon")
	git(t, moon, "checkout", "--quiet", "-b", "desk")
	commits(t, moon, "draft")
	write(t, filepath.Join(moon, "staged"), "staged\n")
	git(t, moon, "add", "staged")
	write(t, filepath.Join(moon, "draft"), "not staged\n")
	m.put(nil)
	stage := os.Getenv("STAGE")
	write(t, filepath.Join(stage, "does-firstneighbours"), `printf '%s\n' "$prompt" > "$STAGE/$item.told"
moon=$(fact 'repository moon')
cat "${moon%% at *}/news" > "$STAGE/$item.news" 2> /dev/null || true
`)
	state := func() string {
		return untouched(t, moon, "draft", "staged") + untouched(t, m.child) + untouched(t, m.Root)
	}
	before, started := state(), git(t, moon, "rev-parse", "origin/main")
	m.serveNext(takes)
	reads := func(id, commit, news, stale string) {
		t.Helper()
		m.raise(id)
		m.until(id+" ends", func() bool { return m.ended(id) })
		_, fact, _ := strings.Cut(read(t, stage, id+".told"), "\n- repository moon: ")
		fact, _, _ = strings.Cut(fact, "\n")
		folder, at, _ := strings.Cut(fact, " at ")
		if !filepath.IsAbs(folder) || at != commit && (stale == "" || !strings.HasPrefix(at, commit+stale)) {
			t.Errorf("the reader of %s is told %q of moon, and not %s%s", id, fact, commit, stale)
		}
		if got := read(t, stage, id+".news"); got != news {
			t.Errorf("the reader of %s finds %q and not %q", id, got, news)
		}
		if exists(filepath.Dir(folder)) {
			t.Errorf("the files for the reader of %s are still there", id)
		}
	}
	reads("sto_moon1", started, "", "")
	landed := lands(t, bare, "main", "news")
	reads("sto_moon2", landed, "x\n", "")
	must(t, os.Rename(bare, bare+".away"))
	reads("sto_moon3", started, "", ", the last one that this machine holds: it could not be fetched: ")
	if after := state(); after != before {
		t.Errorf("the checkouts were\n%q\nand are\n%q", before, after)
	}
	if left := git(t, moon, "for-each-ref", "refs/satelle/read"); left != "" {
		t.Errorf("these refs are left: %s", left)
	}
}

func TestAGateRunsWhenARepositoryCannotBeFetchedAndItsReaderIsToldWhatItFinds(t *testing.T) {
	w := newTrial(t)
	w.edit("workflows/delivery.toml", `gates = ["story-shape"]`, `gates = ["plan-review"]`)
	far, bare := w.cloned("far")
	held := git(t, far, "rev-parse", "origin/main")
	commits(t, far, "local")
	must(t, os.RemoveAll(bare))
	lone := w.neighbour("lone")
	git(t, filepath.Dir(lone), "clone", "--quiet", w.child, lone)
	git(t, lone, "remote", "remove", "origin")
	newest := commits(t, lone, "local")
	gone := w.neighbour("gone")
	git(t, w.Root, "commit", "--quiet", "-am", "Know the others")
	w.apply()
	w.story("sto_1", "child")
	must(t, w.Book.Revise("sto_1", w.revision("sto_1"), satelle))
	a := w.nextOf("sto_1")
	a.Session = newUUID()
	prompt := w.given(a)
	at := func(name string) string {
		return "\n- repository " + name + ": " + filepath.Join(w.sessionDir(a.Session), "repositories", name) + " at "
	}
	for _, want := range []string{
		at("far") + held + ", the last one that this machine holds: it could not be fetched: git fetch in " + far + ": ",
		at("lone") + newest + "\n",
		"\n- repository gone: no files, because this machine holds no commit of branch main: it could not be fetched: git rev-parse in " + gone + ": ",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt has not %q:\n%s", want, prompt)
		}
	}
	a.Session = newUUID()
	_, _, made, err := w.session(t.Context(), a)
	must(t, err)
	for name, want := range map[string]bool{"far/local": false, "lone/local": true, "gone": false} {
		if exists(filepath.Join(made.repositories, name)) != want {
			t.Errorf("the reader finds %s: %v", name, !want)
		}
	}
}
