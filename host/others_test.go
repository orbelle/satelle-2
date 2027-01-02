package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func (w *trial) toldOthers(session string, but ...string) (facts string) {
	w.t.Helper()
	if len(but) == 0 {
		facts = "- checkout: " + filepath.Join(w.sessionDir(session), "checkout") + "\n"
	}
	for _, r := range [][2]string{{"child", w.child}, {"factory", w.Root}} {
		if slices.Contains(but, r[0]) {
			continue
		}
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
	virtually(t, func(t *testing.T) {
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
	})
}

func TestAGateRunsWhenARepositoryCannotBeFetchedAndItsReaderIsToldWhatItFinds(t *testing.T) {
	virtually(t, func(t *testing.T) {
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
		listed := filepath.Join(t.TempDir(), "listed")
		w.edit("scripts/vet", "set -eu", "set -eu\ncp \"$SATELLE_REPOSITORIES\" '"+listed+"'")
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
		r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "vet", Gate: "vet", Revision: w.revision("sto_1"), Source: git(t, w.Root, "rev-parse", "HEAD")})
		if r.Verdict != engine.Passed {
			t.Fatalf("the gate did not run: %+v", r)
		}
		found := othersIn(t, listed)
		for name, want := range map[string]other{
			"far":  {Commit: held, Fault: "it could not be fetched: git fetch in " + far + ": "},
			"lone": {Commit: newest},
			"gone": {Fault: "this machine holds no commit of branch main: it could not be fetched: git rev-parse in " + gone + ": "},
		} {
			got := found[name]
			if got.Commit != want.Commit || (got.Folder == "") != (name == "gone") || !strings.HasPrefix(got.Fault, want.Fault) || (got.Fault == "") != (want.Fault == "") {
				t.Errorf("the script is told %+v of %s, and not %+v", got, name, want)
			}
		}
	})
}

func othersIn(t *testing.T, path string) map[string]other {
	t.Helper()
	var list []other
	must(t, json.Unmarshal([]byte(read(t, filepath.Dir(path), filepath.Base(path))), &list))
	found := map[string]other{}
	for _, o := range list {
		found[o.Name] = o
	}
	return found
}

func toldIn(prompt, name string) (o other) {
	_, said, found := strings.Cut(prompt, "\n- repository "+name+": ")
	if !found {
		return o
	}
	said, _, _ = strings.Cut(said, "\n")
	o.Name = name
	o.Folder, said, _ = strings.Cut(said, " at ")
	o.Commit, o.Fault, _ = strings.Cut(said, ", the last one that this machine holds: ")
	return o
}

func TestAStepAndTheScriptOfAGateFindWhatLandedInAnotherRepositoryWhileServeRuns(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		seen := t.TempDir()
		m := alone(t, map[string]string{
			"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"beside\"]\npass = \"finding\"\n" +
				"[steps.finding]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n[gates.beside]\ncommand = \"small\"\n",
			"skills/do.md": "Do it.\n", agentsFile: coder,
			"scripts/small": "#!/bin/sh\nat=" + seen + "/$SATELLE_ITEM.first$SATELLE_GATE\ncp \"$SATELLE_REPOSITORIES\" \"$at\"\n" +
				"cat \"$(sed -n 's/.*\"Folder\": \"\\(.*\\/moon\\)\".*/\\1/p' \"$at\")/news\" > \"$at.news\" || true\n"})
		moon, bare := m.cloned("moon")
		git(t, moon, "checkout", "--quiet", "-b", "desk")
		commits(t, moon, "draft")
		write(t, filepath.Join(moon, "draft"), "not committed\n")
		m.put(nil)
		write(t, filepath.Join(os.Getenv("STAGE"), "does-finding"), "printf '%s\\n' \"$prompt\" > "+seen+"/$item.finding\n"+
			"moon=$(fact 'repository moon')\ncat \"${moon%% at *}/news\" > "+seen+"/$item.finding.news 2> /dev/null || true\n")
		state := func() string {
			return untouched(t, moon, "draft") + untouched(t, m.child) + untouched(t, m.Root)
		}
		before, started, own := state(), git(t, moon, "rev-parse", "origin/main"), git(t, m.Root, "rev-parse", "HEAD")
		m.serveNext(takes)
		finds := func(id, commit, news, fault string) {
			t.Helper()
			m.raise(id)
			m.until(id+" ends", func() bool { return m.ended(id) })
			prompt := read(t, seen, id+".finding")
			for who, found := range map[string]map[string]other{
				"first":       othersIn(t, filepath.Join(seen, id+".first")),
				"firstbeside": othersIn(t, filepath.Join(seen, id+".firstbeside")),
				"finding":     {"moon": toldIn(prompt, "moon"), "factory": toldIn(prompt, "factory")},
			} {
				if got := found["moon"]; got.Commit != commit || !strings.HasPrefix(got.Fault, fault) || (got.Fault == "") != (fault == "") || !filepath.IsAbs(got.Folder) || exists(got.Folder) {
					t.Errorf("%s of %s is told %+v of moon, and not %s %s, or its files are still there", who, id, got, commit, fault)
				}
				if got := found["factory"]; got.Commit != own || got.Fault != "" {
					t.Errorf("%s of %s is told %+v of the factory, and not %s", who, id, got, own)
				}
				if len(found) != 2 || strings.Contains(prompt, "\n- repository child: ") {
					t.Errorf("%s of %s is told of its own repository: %+v\n%s", who, id, found, prompt)
				}
				if got := read(t, seen, id+"."+who+".news"); got != news {
					t.Errorf("%s of %s reads %q and not %q", who, id, got, news)
				}
			}
		}
		finds("sto_find1", started, "", "")
		finds("sto_find2", lands(t, bare, "main", "news"), "x\n", "")
		must(t, os.Rename(bare, bare+".away"))
		finds("sto_find3", started, "", "it could not be fetched: git fetch in "+moon+": ")
		if after := state(); after != before {
			t.Errorf("the checkouts were\n%q\nand are\n%q", before, after)
		}
	})
}

type joint struct {
	*trial
	moon, bare, seen string
}

func startsTogether(t *testing.T, pack string) *joint {
	t.Helper()
	w := &joint{trial: newSmall(t), seen: t.TempDir()}
	w.moon, w.bare = w.cloned("moon")
	w.put(agentWork(agentsFile, coder+reader, "scripts/small", "#!/bin/sh\ncp \"$SATELLE_REPOSITORIES\" "+w.seen+"/$SATELLE_ITEM\n"))
	script := filepath.Join(w.seen, "pack")
	write(t, script, "#!/bin/sh\n"+strings.ReplaceAll(pack, "SEEN", w.seen)+"\nexec git-upload-pack \"$@\"\n")
	must(t, os.Chmod(script, 0o755))
	git(t, w.moon, "config", "remote.origin.uploadpack", script)
	return w
}

func (w *joint) starts(within time.Duration, turn string, all ...engine.Action) (told map[string]other) {
	w.t.Helper()
	for i := range all {
		a := &all[i]
		a.Item = fmt.Sprintf("sto_%s%d", turn, i)
		w.story(a.Item, "child")
		a.Revision, a.Source, a.Session = w.revision(a.Item), git(w.t, w.Root, "rev-parse", "HEAD"), newUUID()
		a.Step, a.Visit, a.Attempt = "first", 1, 1
		must(w.t, w.Book.Revise(a.Item, a.Revision, satelle))
	}
	told = map[string]other{}
	var mu sync.Mutex
	var work sync.WaitGroup
	ctx, cancel := context.WithTimeout(w.t.Context(), within)
	defer cancel()
	for _, a := range all {
		work.Go(func() {
			do := map[engine.Kind]runner{engine.KindCommand: w.command, engine.KindAgent: w.perform, engine.KindCold: w.cold}[a.Kind]
			r := w.runner(do).Run(ctx, a)
			mu.Lock()
			defer mu.Unlock()
			if r.Verdict != engine.Passed {
				w.t.Errorf("%s of %s did not pass within %s: %+v", a.Kind, a.Item, within, r)
				return
			}
			name := fmt.Sprintf("%s %s", a.Kind, a.Gate)
			if a.Kind == engine.KindCommand {
				told[name] = othersIn(w.t, filepath.Join(w.seen, a.Item))["moon"]
			} else {
				told[name] = toldIn(read(w.t, w.sessionDir(a.Session), "prompt.md"), "moon")
			}
		})
	}
	work.Wait()
	return told
}

var (
	stepScript = engine.Action{Kind: engine.KindCommand, Command: "small"}
	gateScript = engine.Action{Kind: engine.KindCommand, Command: "small", Gate: "seen"}
	stepAgent  = engine.Action{Kind: engine.KindAgent, Agent: "coder", Family: "one", Skill: "do", Writes: []string{"**"}}
	coldReader = engine.Action{Kind: engine.KindCold, Agent: "reader", Family: "one", Skill: "do", Gate: "seen"}
)

func TestWorkThatStartsTogetherFetchesAnotherRepositoryOnce(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := startsTogether(t, "echo x >> SEEN/asked")
		for turn, all := range [][]engine.Action{{stepScript, gateScript, stepAgent, coldReader}, {stepScript}} {
			want := lands(t, w.bare, "main", fmt.Sprintf("news%d", turn))
			told := w.starts(5*time.Minute, fmt.Sprintf("once%d", turn), all...)
			if len(told) != len(all) {
				t.Errorf("only these ran: %+v", told)
			}
			for who, got := range told {
				if got.Commit != want || got.Fault != "" {
					t.Errorf("%s is told %+v and not %s", who, got, want)
				}
			}
			if n := strings.Count(read(t, w.seen, "asked"), "x"); n != turn+1 {
				t.Errorf("the remote was asked %d times and not %d", n, turn+1)
			}
		}
	})
}

func TestARemoteThatDoesNotAnswerHoldsWorkUpForAtMostHalfAMinute(t *testing.T) {
	testutil.OnTheRealClock(t, "a git process is held or stopped while it runs")
	w := startsTogether(t, "while [ ! -e SEEN/open ]; do sleep 0.1; done")
	open := func() { write(t, filepath.Join(w.seen, "open"), "") }
	t.Cleanup(open)
	held, before := git(t, w.moon, "rev-parse", "origin/main"), untouched(t, w.moon)
	told := w.starts(30*time.Second, "silent", stepScript, gateScript, coldReader)
	if len(told) != 3 {
		t.Errorf("only these ran: %+v", told)
	}
	for who, got := range told {
		if got.Commit != held || got.Folder == "" || got.Fault != "it could not be fetched: there was no answer within 15s" {
			t.Errorf("%s is told %+v and not %s", who, got, held)
		}
	}
	open()
	w.gathering.end()
	if after := untouched(t, w.moon); after != before {
		t.Errorf("the checkout was\n%q\nand is\n%q", before, after)
	}
	if left := git(t, w.moon, "for-each-ref", "refs/satelle/read"); left != "" {
		t.Errorf("these refs are left: %s", left)
	}
}
