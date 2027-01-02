package work_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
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
	listed := filepath.Join(t.TempDir(), "listed")
	w.Edit("scripts/vet", "set -eu", "set -eu\ncp \"$SATELLE_REPOSITORIES\" '"+listed+"'")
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
	r := w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindCommand, Command: "vet", Gate: "vet", Revision: w.RevisionOf("sto_1"), Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")})
	if r.Verdict != engine.Passed {
		t.Fatalf("the gate did not run: %+v", r)
	}
	found := othersIn(t, listed)
	for name, want := range map[string]work.Other{
		"far":  {Commit: held, Fault: "it could not be fetched: git fetch in " + far + ": "},
		"lone": {Commit: newest},
		"gone": {Fault: "this machine holds no commit of branch main: it could not be fetched: git rev-parse in " + gone + ": "},
	} {
		got := found[name]
		if got.Commit != want.Commit || (got.Folder == "") != (name == "gone") || !strings.HasPrefix(got.Fault, want.Fault) || (got.Fault == "") != (want.Fault == "") {
			t.Errorf("the script is told %+v of %s, and not %+v", got, name, want)
		}
	}
}

func othersIn(t *testing.T, path string) map[string]work.Other {
	t.Helper()
	var list []work.Other
	hosttest.Must(t, json.Unmarshal([]byte(hosttest.Read(t, filepath.Dir(path), filepath.Base(path))), &list))
	found := map[string]work.Other{}
	for _, o := range list {
		found[o.Name] = o
	}
	return found
}

func toldIn(prompt, name string) (o work.Other) {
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
	testutil.Beside(t)
	seen := t.TempDir()
	m := hosttest.Alone(t, map[string]string{
		"workflows/small.toml": "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\ngates = [\"beside\"]\npass = \"finding\"\n" +
			"[steps.finding]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"last\"\n[steps.last]\nend = true\n[gates.beside]\ncommand = \"small\"\n",
		"skills/do.md": "Do it.\n", factory.AgentsFile: hosttest.Coder,
		"scripts/small": "#!/bin/sh\nat=" + seen + "/$SATELLE_ITEM.first$SATELLE_GATE\ncp \"$SATELLE_REPOSITORIES\" \"$at\"\n" +
			"cat \"$(sed -n 's/.*\"Folder\": \"\\(.*\\/moon\\)\".*/\\1/p' \"$at\")/news\" > \"$at.news\" || true\n"})
	moon, bare := m.Cloned("moon")
	hosttest.Git(t, moon, "checkout", "--quiet", "-b", "desk")
	commits(t, moon, "draft")
	hosttest.Write(t, filepath.Join(moon, "draft"), "not committed\n")
	m.Put(nil)
	hosttest.Write(t, filepath.Join(os.Getenv("STAGE"), "does-finding"), "printf '%s\\n' \"$prompt\" > "+seen+"/$item.finding\n"+
		"moon=$(fact 'repository moon')\ncat \"${moon%% at *}/news\" > "+seen+"/$item.finding.news 2> /dev/null || true\n")
	state := func() string {
		return untouched(t, moon, "draft") + untouched(t, m.Child) + untouched(t, m.Root)
	}
	before, started, own := state(), hosttest.Git(t, moon, "rev-parse", "origin/main"), hosttest.Git(t, m.Root, "rev-parse", "HEAD")
	m.ServeNext(hosttest.Takes)
	finds := func(id, commit, news, fault string) {
		t.Helper()
		m.RaiseAt(id)
		m.Until(id+" ends", func() bool { return m.Ended(id) })
		prompt := hosttest.Read(t, seen, id+".finding")
		for who, found := range map[string]map[string]work.Other{
			"first":       othersIn(t, filepath.Join(seen, id+".first")),
			"firstbeside": othersIn(t, filepath.Join(seen, id+".firstbeside")),
			"finding":     {"moon": toldIn(prompt, "moon"), "factory": toldIn(prompt, "factory")},
		} {
			if got := found["moon"]; got.Commit != commit || !strings.HasPrefix(got.Fault, fault) || (got.Fault == "") != (fault == "") || !filepath.IsAbs(got.Folder) || factory.Exists(got.Folder) {
				t.Errorf("%s of %s is told %+v of moon, and not %s %s, or its files are still there", who, id, got, commit, fault)
			}
			if got := found["factory"]; got.Commit != own || got.Fault != "" {
				t.Errorf("%s of %s is told %+v of the factory, and not %s", who, id, got, own)
			}
			if len(found) != 2 || strings.Contains(prompt, "\n- repository child: ") {
				t.Errorf("%s of %s is told of its own repository: %+v\n%s", who, id, found, prompt)
			}
			if got := hosttest.Read(t, seen, id+"."+who+".news"); got != news {
				t.Errorf("%s of %s reads %q and not %q", who, id, got, news)
			}
		}
	}
	finds("sto_find1", started, "", "")
	finds("sto_find2", hosttest.Lands(t, bare, "main", "news"), "x\n", "")
	hosttest.Must(t, os.Rename(bare, bare+".away"))
	finds("sto_find3", started, "", "it could not be fetched: git fetch in "+moon+": ")
	if after := state(); after != before {
		t.Errorf("the checkouts were\n%q\nand are\n%q", before, after)
	}
}

type joint struct {
	*hosttest.Trial
	moon, bare, seen string
}

func startsTogether(t *testing.T, pack string) *joint {
	t.Helper()
	w := &joint{Trial: hosttest.NewSmall(t), seen: t.TempDir()}
	w.moon, w.bare = w.Cloned("moon")
	w.Put(hosttest.AgentWork(factory.AgentsFile, hosttest.Coder+hosttest.Reader, "scripts/small", "#!/bin/sh\ncp \"$SATELLE_REPOSITORIES\" "+w.seen+"/$SATELLE_ITEM\n"))
	script := filepath.Join(w.seen, "pack")
	hosttest.Write(t, script, "#!/bin/sh\n"+strings.ReplaceAll(pack, "SEEN", w.seen)+"\nexec git-upload-pack \"$@\"\n")
	hosttest.Must(t, os.Chmod(script, 0o755))
	hosttest.Git(t, w.moon, "config", "remote.origin.uploadpack", script)
	return w
}

func (w *joint) starts(within time.Duration, turn string, all ...engine.Action) (told map[string]work.Other) {
	w.T.Helper()
	for i := range all {
		a := &all[i]
		a.Item = fmt.Sprintf("sto_%s%d", turn, i)
		w.Story(a.Item, "child")
		a.Revision, a.Source, a.Session = w.RevisionOf(a.Item), hosttest.Git(w.T, w.Root, "rev-parse", "HEAD"), factory.NewUUID()
		a.Step, a.Visit, a.Attempt = "first", 1, 1
		hosttest.Must(w.T, w.Book.Revise(a.Item, a.Revision, factory.Satelle))
	}
	told = map[string]work.Other{}
	var mu sync.Mutex
	var running sync.WaitGroup
	ctx, cancel := context.WithTimeout(w.T.Context(), within)
	defer cancel()
	for _, a := range all {
		running.Go(func() {
			do := map[engine.Kind]work.Runner{engine.KindCommand: w.RunCommand, engine.KindAgent: w.Perform, engine.KindCold: w.Cold}[a.Kind]
			r := w.Runner(do).Run(ctx, a)
			mu.Lock()
			defer mu.Unlock()
			if r.Verdict != engine.Passed {
				w.T.Errorf("%s of %s did not pass within %s: %+v", a.Kind, a.Item, within, r)
				return
			}
			name := fmt.Sprintf("%s %s", a.Kind, a.Gate)
			if a.Kind == engine.KindCommand {
				told[name] = othersIn(w.T, filepath.Join(w.seen, a.Item))["moon"]
			} else {
				told[name] = toldIn(hosttest.Read(w.T, w.SessionDir(a.Session), "prompt.md"), "moon")
			}
		})
	}
	running.Wait()
	return told
}

var stepScript = engine.Action{Kind: engine.KindCommand, Command: "small"}

var gateScript = engine.Action{Kind: engine.KindCommand, Command: "small", Gate: "seen"}

var stepAgent = engine.Action{Kind: engine.KindAgent, Agent: "coder", Family: "one", Skill: "do", Writes: []string{"**"}}

var coldReader = engine.Action{Kind: engine.KindCold, Agent: "reader", Family: "one", Skill: "do", Gate: "seen"}

func TestWorkThatStartsTogetherFetchesAnotherRepositoryOnce(t *testing.T) {
	testutil.Beside(t)
	w := startsTogether(t, "echo x >> SEEN/asked")
	for turn, all := range [][]engine.Action{{stepScript, gateScript, stepAgent, coldReader}, {stepScript}} {
		want := hosttest.Lands(t, w.bare, "main", fmt.Sprintf("news%d", turn))
		told := w.starts(5*time.Minute, fmt.Sprintf("once%d", turn), all...)
		if len(told) != len(all) {
			t.Errorf("only these ran: %+v", told)
		}
		for who, got := range told {
			if got.Commit != want || got.Fault != "" {
				t.Errorf("%s is told %+v and not %s", who, got, want)
			}
		}
		if n := strings.Count(hosttest.Read(t, w.seen, "asked"), "x"); n != turn+1 {
			t.Errorf("the remote was asked %d times and not %d", n, turn+1)
		}
	}
}

func TestARemoteThatDoesNotAnswerHoldsWorkUpForAtMostHalfAMinute(t *testing.T) {
	testutil.Beside(t)
	w := startsTogether(t, "while [ ! -e SEEN/open ]; do sleep 0.1; done")
	open := func() { hosttest.Write(t, filepath.Join(w.seen, "open"), "") }
	t.Cleanup(open)
	held, before := hosttest.Git(t, w.moon, "rev-parse", "origin/main"), untouched(t, w.moon)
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
	w.Gathering.End()
	if after := untouched(t, w.moon); after != before {
		t.Errorf("the checkout was\n%q\nand is\n%q", before, after)
	}
	if left := hosttest.Git(t, w.moon, "for-each-ref", "refs/satelle/read"); left != "" {
		t.Errorf("these refs are left: %s", left)
	}
}
