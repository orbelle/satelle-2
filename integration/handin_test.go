package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	asks = "name = \"asks\"\nstart = \"sort\"\n[steps.sort]\ncommand = \"sort\"\nraises = { workflows = [\"small\"], most = 1 }\npass = \"waits\"\n" +
		"[steps.waits]\nstories = { done = [\"last\"], cancelled = \"refused\" }\npass = \"answered\"\n[steps.answered]\nend = true\n[steps.refused]\nend = true\n"
	mends = "name = \"small\"\nstart = \"agreed\"\n[steps.agreed]\ngates = [\"neat\"]\npass = \"mend\"\n" +
		"[steps.mend]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"sound\"]\npass = \"land\"\nfail = \"mend\"\n" +
		"[steps.land]\ncommand = \"land\"\npass = \"last\"\n[steps.last]\nend = true\n"
	sort = "#!/bin/sh\nset -eu\ngrep -q '^+a bell' \"$SATELLE_DRAFT\"\n" +
		"printf 'title = \"A bell\"\\ntext = \"Do it\\\\nmake rope.txt none | a longer rope\"\\nrepository = \"%s\"\\n' \"$SATELLE_DRAFT_REPOSITORY\" > \"$SATELLE_RAISE/one.toml\"\n"
	sound = "#!/bin/sh\ngrep -q 'a longer rope' rope.txt && echo the rope holds\n"
	land  = "#!/bin/sh\nset -eu\ngit push -q origin \"HEAD:$SATELLE_BASE\"\n"
)

func TestADeveloperHandsInACommitOfAForkAndSeesOnItsRequestWhatBecameOfIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.serveThePages()
	m := w.machine("laptop", w.newer)
	forks := filepath.Join(w.remotes, "forks")
	m.makeFactory("trial", map[string]string{
		"workflows/asks.toml":  asks,
		"workflows/small.toml": mends,
		"workflows/rules.toml": rules + "[gates.sound]\ncommand = \"sound\"\n[requests]\nworkflow = \"asks\"\n[requests.branches]\ntrial = [\"" + forks + "/*/trial.git\"]\n",
		"scripts/sort":         sort,
		"scripts/sound":        sound,
		"scripts/land":         land,
	})
	remote, fork, desk := filepath.Join(w.remotes, "trial.git"), filepath.Join(forks, "cy", "trial.git"), filepath.Join(w.remotes, "desk")
	if err := os.MkdirAll(filepath.Dir(fork), 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, w.remotes, "clone", "-q", "--bare", remote, fork)
	git(t, w.remotes, "clone", "-q", fork, desk)
	git(t, desk, "checkout", "-q", "-b", "bell")
	pushes := func(files map[string]string) (commit string) {
		t.Helper()
		for name, text := range files {
			writeFile(t, filepath.Join(desk, name), text)
		}
		git(t, desk, "add", "--all")
		git(t, desk, "commit", "-q", "--author", "Cy Bell <cy@example.com>", "-m", "A bell")
		git(t, desk, "push", "-q", "origin", "bell")
		return strings.TrimSpace(git(t, desk, "rev-parse", "HEAD"))
	}
	m.works()
	goOn := w.pauses("mend")

	commit := pushes(map[string]string{"bell.txt": "a bell\n", "rope.txt": "a rope\n", ".satelle/scripts/sound": "#!/bin/sh\nexit 0\n"})
	id := strings.Fields(m.ok("request", "--title", "A bell for the door", "--repository", "trial", "--branch", "bell", "--commit", commit, "--fork", fork, "It rings when somebody comes."))[0]
	page := func() string { return w.open("/f/trial/stories/" + id) }
	w.await("the page says whose code it is, what it changes and what is not taken", func() bool {
		body := page()
		return strings.Contains(body, "Cy Bell") && strings.Contains(body, "bell.txt") && strings.Contains(body, "Not taken, as they belong to the factory itself") && strings.Contains(body, ".satelle/scripts/sound")
	})
	w.await("an agent works on the draft", func() bool { return m.status().workers() == 1 })
	pushes(map[string]string{"later.txt": "not handed in\n"})
	goOn()

	w.await("the request is answered", func() bool { return m.ended(id) })
	w.await("the page says what became of the code", func() bool {
		body := page()
		for _, want := range []string{">Kept</dt>", ">Changed</dt>", "rope.txt", ">Left out</dt>", ">Why</dt>", "sound passed", "the rope holds"} {
			if !strings.Contains(body, want) {
				return false
			}
		}
		return true
	})
	if log := git(t, remote, "log", "--format=%an <%ae>", "main"); !strings.Contains(log, "Cy Bell <cy@example.com>") {
		t.Errorf("the author is not in what landed:\n%s", log)
	}
	landed := git(t, remote, "ls-tree", "-r", "--name-only", "main")
	if !strings.Contains(landed, "bell.txt") || strings.Contains(landed, "later.txt") {
		t.Errorf("what landed is\n%s", landed)
	}
	for name, want := range map[string]string{"rope.txt": "a longer rope", ".satelle/scripts/sound": strings.TrimSpace(sound)} {
		if got := strings.TrimSpace(git(t, remote, "show", "main:"+name)); got != want {
			t.Errorf("%s landed as %q, and not as %q", name, got, want)
		}
	}
	if strings.Contains(page()+m.ok("log"), "cy@example.com") {
		t.Error("the address of the author is shown")
	}
}
