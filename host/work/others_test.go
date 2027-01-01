package work_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func commits(t *testing.T, dir, name string) string {
	t.Helper()
	hosttest.Write(t, filepath.Join(dir, name), "x\n")
	hosttest.Git(t, dir, "add", "--all")
	hosttest.Git(t, dir, "commit", "--quiet", "-m", name)
	return hosttest.Git(t, dir, "rev-parse", "HEAD")
}

func untouched(t *testing.T, dir string, files ...string) string {
	t.Helper()
	state := []string{hosttest.Read(t, dir, ".git/index"), hosttest.Read(t, dir, ".git/HEAD"), hosttest.Git(t, dir, "--no-optional-locks", "status", "--porcelain")}
	for ref := range strings.Lines(hosttest.Git(t, dir, "for-each-ref", "refs/heads", "refs/remotes")) {
		if !strings.Contains(ref, "refs/heads/satelle/") {
			state = append(state, strings.TrimSpace(ref))
		}
	}
	for _, name := range files {
		state = append(state, hosttest.Read(t, dir, name))
	}
	return strings.Join(state, "\n")
}

func TestAReaderFindsWhatLandedInAnotherRepositoryWhileServeRuns(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"neighbours\"]\npass = \"last\"\n[steps.last]\nend = true\n" +
			"[gates.neighbours]\nreview = \"do\"\nagents = [\"reader\"]\n",
		"skills/do.md": "Is it right?\n", factory.AgentsFile: hosttest.Reader})
	moon, bare := m.Cloned("moon")
	hosttest.Git(t, moon, "checkout", "--quiet", "-b", "desk")
	commits(t, moon, "draft")
	hosttest.Write(t, filepath.Join(moon, "staged"), "staged\n")
	hosttest.Git(t, moon, "add", "staged")
	hosttest.Write(t, filepath.Join(moon, "draft"), "not staged\n")
	m.Put(nil)
	stage := os.Getenv("STAGE")
	hosttest.Write(t, filepath.Join(stage, "does-firstneighbours"), `printf '%s\n' "$prompt" > "$STAGE/$item.told"
moon=$(fact 'repository moon')
cat "${moon%% at *}/news" > "$STAGE/$item.news" 2> /dev/null || true
`)
	state := func() string {
		return untouched(t, moon, "draft", "staged") + untouched(t, m.Child) + untouched(t, m.Root)
	}
	before, started := state(), hosttest.Git(t, moon, "rev-parse", "origin/main")
	m.ServeNext(hosttest.Takes)
	reads := func(id, commit, news, stale string) {
		t.Helper()
		m.RaiseAt(id)
		m.Until(id+" ends", func() bool { return m.Ended(id) })
		_, fact, _ := strings.Cut(hosttest.Read(t, stage, id+".told"), "\n- repository moon: ")
		fact, _, _ = strings.Cut(fact, "\n")
		folder, at, _ := strings.Cut(fact, " at ")
		if !filepath.IsAbs(folder) || at != commit && (stale == "" || !strings.HasPrefix(at, commit+stale)) {
			t.Errorf("the reader of %s is told %q of moon, and not %s%s", id, fact, commit, stale)
		}
		if got := hosttest.Read(t, stage, id+".news"); got != news {
			t.Errorf("the reader of %s finds %q and not %q", id, got, news)
		}
		if factory.Exists(filepath.Dir(folder)) {
			t.Errorf("the files for the reader of %s are still there", id)
		}
	}
	reads("sto_moon1", started, "", "")
	landed := hosttest.Lands(t, bare, "main", "news")
	reads("sto_moon2", landed, "x\n", "")
	hosttest.Must(t, os.Rename(bare, bare+".away"))
	reads("sto_moon3", started, "", ", the last one that this machine holds: it could not be fetched: ")
	if after := state(); after != before {
		t.Errorf("the checkouts were\n%q\nand are\n%q", before, after)
	}
	if left := hosttest.Git(t, moon, "for-each-ref", "refs/satelle/read"); left != "" {
		t.Errorf("these refs are left: %s", left)
	}
}

func TestAGateRunsWhenARepositoryCannotBeFetchedAndItsReaderIsToldWhatItFinds(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.Edit("workflows/delivery.toml", `gates = ["story-shape"]`, `gates = ["plan-review"]`)
	far, bare := w.Cloned("far")
	held := hosttest.Git(t, far, "rev-parse", "origin/main")
	commits(t, far, "local")
	hosttest.Must(t, os.RemoveAll(bare))
	lone := w.Neighbour("lone")
	hosttest.Git(t, filepath.Dir(lone), "clone", "--quiet", w.Child, lone)
	hosttest.Git(t, lone, "remote", "remove", "origin")
	newest := commits(t, lone, "local")
	gone := w.Neighbour("gone")
	hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Know the others")
	w.ApplyNow()
	w.Story("sto_1", "child")
	hosttest.Must(t, w.Book.Revise("sto_1", w.RevisionOf("sto_1"), factory.Satelle))
	a := w.NextOf("sto_1")
	a.Session = factory.NewUUID()
	prompt := w.Given(a)
	at := func(name string) string {
		return "\n- repository " + name + ": " + filepath.Join(w.SessionDir(a.Session), "repositories", name) + " at "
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
	a.Session = factory.NewUUID()
	_, _, made, err := w.Session(t.Context(), a)
	hosttest.Must(t, err)
	for name, want := range map[string]bool{"far/local": false, "lone/local": true, "gone": false} {
		if factory.Exists(filepath.Join(made.Repositories, name)) != want {
			t.Errorf("the reader finds %s: %v", name, !want)
		}
	}
}
