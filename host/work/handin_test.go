package work_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	asking = "name = \"ask\"\nstart = \"sort\"\n[steps.sort]\ncommand = \"small\"\nraises = { workflows = [\"small\"], most = 3 }\npass = \"wait\"\n" +
		"[steps.wait]\nstories = { done = [\"last\"], cancelled = \"gone\" }\npass = \"closed\"\n[steps.closed]\nend = true\n[steps.gone]\nend = true\n"
	forging = "name = \"small\"\nstart = \"backlog\"\n[steps.backlog]\ngates = [\"check\"]\npass = \"forge\"\n" +
		"[steps.forge]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"check\"]\npass = \"last\"\nfail = \"forge\"\n[steps.last]\nend = true\n"
)

type handing struct {
	*hosttest.Trial
	name, bare, fork, desk string
}

func handingRules(forks string) string {
	return fmt.Sprintf("[[workflows.rule]]\nworkflow = \"small\"\n[gates.check]\ncommand = \"small\"\n[requests]\nworkflow = \"ask\"\n[requests.branches]\nchild = [%q]\nfactory = [%q]\n",
		forks+"/*/child.git", forks+"/*/factory.git")
}

func newHanding(t *testing.T, repository string, more ...string) *handing {
	t.Helper()
	forks, err := filepath.EvalSymlinks(t.TempDir())
	hosttest.Must(t, err)
	w := hosttest.NewSmall(t)
	files := map[string]string{"workflows/small.toml": forging, "workflows/ask.toml": asking, "workflows/rules.toml": handingRules(forks), "skills/do.md": "Do it.\n", factory.AgentsFile: hosttest.Coder}
	for i := 0; i < len(more); i += 2 {
		files[more[i]] = more[i+1]
	}
	w.Put(files)
	h := &handing{Trial: w, name: repository, fork: filepath.Join(forks, "ann", repository+".git"), desk: filepath.Join(forks, "desk")}
	from := w.Child
	if repository == "factory" {
		from = w.Root
	}
	hosttest.Write(t, filepath.Join(from, "wire.go"), "one\ntwo\nthree\n")
	hosttest.Git(t, from, "add", "wire.go")
	hosttest.Git(t, from, "commit", "--quiet", "-m", "Wire")
	h.bare = filepath.Join(forks, "origin.git")
	hosttest.Git(t, forks, "clone", "--quiet", "--bare", from, h.bare)
	hosttest.Git(t, from, "remote", "add", "origin", h.bare)
	hosttest.Must(t, os.MkdirAll(filepath.Dir(h.fork), 0o755))
	hosttest.Git(t, forks, "clone", "--quiet", "--bare", h.bare, h.fork)
	hosttest.Git(t, forks, "clone", "--quiet", h.fork, h.desk)
	hosttest.Git(t, h.desk, "checkout", "--quiet", "-b", "lamp")
	return h
}

func (h *handing) pushes(who string, files map[string]string) (commit string) {
	h.T.Helper()
	for name, text := range files {
		hosttest.Write(h.T, filepath.Join(h.desk, name), text)
	}
	hosttest.Git(h.T, h.desk, "add", "--all", "--force")
	hosttest.Git(h.T, h.desk, "-c", "user.name="+who, "-c", "user.email="+strings.ToLower(who)+"@example.com", "commit", "--quiet", "--date=2026-01-02T03:04:05Z", "-m", "Work of "+who)
	hosttest.Git(h.T, h.desk, "push", "--quiet", "origin", "lamp")
	return hosttest.Git(h.T, h.desk, "rev-parse", "HEAD")
}

func (h *handing) code(commit string) engine.Code {
	return engine.Code{Repository: h.name, Branch: "lamp", Commit: commit, Fork: h.fork}
}

func (h *handing) asks(commit string) {
	h.T.Helper()
	code := h.code(commit)
	_, _, err := h.Book.Request("req_1", engine.Created{Title: "a lamp", Text: "a lamp", Code: &code}, hosttest.Ann)
	hosttest.Must(h.T, err)
	h.hears()
}

func (h *handing) hears() {
	h.T.Helper()
	h.ReadHanded(h.T.Context(), func(s string) { h.T.Error(s) })
}

func (h *handing) raises(text string) {
	h.T.Helper()
	h.Does("req_1", func(context.Context, engine.Action) (engine.Report, error) {
		return engine.Report{Verdict: engine.Passed, Stories: &engine.Given{New: []engine.NewStory{{ID: "sto_1", Created: engine.Created{Title: "The lamp", Text: text, Repository: h.name}}}}}, nil
	})
	if got := h.Does("sto_1", h.RunCommand); got.Step != "backlog" {
		h.T.Fatalf("the story begins with %+v", got)
	}
}

func (h *handing) asCoder(ctx context.Context, a engine.Action) (engine.Report, error) {
	a.Family = "one"
	return h.Perform(ctx, a)
}

func (h *handing) found(id string) engine.Item {
	h.T.Helper()
	it, err := h.Item(id)
	hosttest.Must(h.T, err)
	return it
}

func (h *handing) prompted() string {
	h.T.Helper()
	files, err := filepath.Glob(h.Runtime("sessions", "*", "prompt.md"))
	hosttest.Must(h.T, err)
	if len(files) != 1 {
		h.T.Fatalf("the sessions are %v", files)
	}
	return hosttest.Read(h.T, "/", files[0])
}

func (h *handing) take() engine.Take {
	h.T.Helper()
	take, ok := h.found("sto_1").Draft.Taken()
	if !ok {
		h.T.Fatalf("nothing of the draft was taken: %+v", h.found("sto_1").Draft)
	}
	return take
}

func TestACommitOfAForkIsReadWithItsAuthorAndItsFiles(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child")
	hosttest.Lands(t, h.bare, "main", "landed")
	commit := h.pushes("Ann", map[string]string{"lamp.go": "lamp\n", "wire.go": "one\ntwo\n3\n"})
	h.asks(commit)
	r := h.found("req_1").Code
	if !r.Read || r.Unread != "" || r.Author != "Ann" || r.By != "ann" || !slices.Equal(r.Files, []string{"lamp.go", "wire.go"}) || len(r.Substrate) != 0 {
		t.Errorf("the reading says %+v", r)
	}
	events, err := h.Log("")
	hosttest.Must(t, err)
	if text := fmt.Sprint(events); strings.Contains(text, "ann@example.com") {
		t.Error("the ledger holds the address of the author")
	}

	hosttest.Git(t, h.desk, "checkout", "--quiet", "--orphan", "alone")
	hosttest.Git(t, h.desk, "commit", "--quiet", "-m", "Alone")
	hosttest.Git(t, h.desk, "push", "--quiet", "origin", "alone")
	for i, c := range []struct {
		change func(*engine.Code)
		want   string
	}{
		{func(c *engine.Code) { c.Commit = strings.Repeat("1", 40) }, "is not on branch lamp"},
		{func(c *engine.Code) { c.Commit = hosttest.Git(t, h.desk, "rev-parse", "HEAD") }, "is not on branch lamp"},
		{func(c *engine.Code) { c.Branch, c.Commit = "alone", hosttest.Git(t, h.desk, "rev-parse", "HEAD") }, "shares no history"},
		{func(c *engine.Code) { c.Branch, c.Commit = "main", hosttest.Git(t, h.fork, "rev-parse", "main") }, "changes nothing"},
	} {
		id, code := fmt.Sprintf("req_no%d", i), h.code(commit)
		c.change(&code)
		_, _, err := h.Book.Request(id, engine.Created{Title: "a lamp", Text: "a lamp", Code: &code}, hosttest.Ann)
		hosttest.Must(t, err)
		h.hears()
		if r := h.found(id).Code; !strings.Contains(r.Unread, c.want) || len(r.Files) != 0 {
			t.Errorf("%+v is read as %+v, want %q", code, r.Reading, c.want)
		}
	}
}

func TestTheCodeStepStartsFromTheDraftOnTheNewestCommitWithItsAuthor(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child")
	h.pushes("Bo", map[string]string{"shade.go": "shade\n"})
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
	h.raises("make more.go more")
	tip := hosttest.Lands(t, h.bare, "main", "landed")
	given := h.Does("sto_1", h.asCoder)
	dir := h.WorkDir("sto_1")
	if given.Revision.ID != tip || hosttest.Git(t, dir, "rev-parse", "HEAD~2") != tip {
		t.Errorf("the step began at %s and not at the newest commit %s:\n%s", given.Revision.ID, tip, hosttest.Git(t, dir, "log", "--oneline"))
	}
	if got, want := hosttest.Git(t, dir, "log", "-1", "--date=iso-strict", "--format=%an %ae %ad %cn %(trailers:key=Co-authored-by,valueonly,separator=%x2C)", "HEAD~1"),
		"Ann ann@example.com 2026-01-02T03:04:05"; !strings.HasPrefix(got, want) || !strings.HasSuffix(got, " Satelle Bo <bo@example.com>") {
		t.Errorf("the draft is by %q", got)
	}
	for _, name := range []string{"lamp.go", "shade.go", "more.go", "landed"} {
		hosttest.Read(t, dir, name)
	}
}

func TestADraftThatClashesIsGivenToTheCoderWithItsFiles(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child")
	h.asks(h.pushes("Ann", map[string]string{"wire.go": "one\nhers\nthree\n", "lamp.go": "lamp\n"}))
	h.raises("make wire.go both")
	at := filepath.Join(t.TempDir(), "other")
	hosttest.Git(t, filepath.Dir(at), "clone", "--quiet", "--branch", "main", h.bare, at)
	hosttest.Write(t, filepath.Join(at, "wire.go"), "one\ntheirs\nthree\n")
	hosttest.Git(t, at, "commit", "--quiet", "-am", "Theirs")
	hosttest.Git(t, at, "push", "--quiet", "origin", "main")
	h.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if text := hosttest.Read(t, h.WorkDir("sto_1"), "wire.go"); !strings.Contains(text, "<<<<<<<") || !strings.Contains(text, "hers") || !strings.Contains(text, "theirs") {
			t.Errorf("the file that conflicts holds %q", text)
		}
		return h.asCoder(ctx, a)
	})
	take := h.take()
	if !slices.Equal(take.Clashed, []string{"wire.go"}) || !slices.Equal(take.Changed, []string{"wire.go"}) || !slices.Equal(take.Kept, []string{"lamp.go"}) {
		t.Errorf("it is recorded as %+v", take)
	}
	prompt := h.prompted()
	for _, line := range []string{
		"- files where what was handed in conflicts with the branch it lands on: wire.go\n",
		"- what was handed in: a first version, and it is in the files here\n",
	} {
		if !strings.Contains(prompt, line) {
			t.Errorf("the agent is not told %q:\n%s", line, prompt)
		}
	}
}

func TestAKilledCodeStepGoesOnFromItsWorkOnTheDraft(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child")
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
	h.raises("make more.go more")
	h.Recorded("sto_1")
	a := h.Begin("sto_1", h.Me())
	for a.Kind != engine.KindAgent {
		a = h.Begin("sto_1", h.Me())
	}
	h.Runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
		p, err := h.Place(ctx, "sto_1")
		hosttest.Must(t, err)
		hosttest.Must(t, p.Begin(ctx, p.Start(a.Visit), a.Revision.ID))
		hosttest.Write(t, filepath.Join(p.Dir, "left"), "half\n")
		return engine.Report{Verdict: engine.Cannot}, nil
	}).Run(t.Context(), a)
	made := hosttest.Git(t, h.WorkDir("sto_1"), "rev-parse", "HEAD")
	hosttest.Must(t, h.Book.Lapse("sto_1", h.Me(), "killed", factory.Satelle))
	h.Does("sto_1", h.asCoder)
	if take := h.take(); take.Commit != made || hosttest.Read(t, h.WorkDir("sto_1"), "left") != "half\n" {
		t.Errorf("the next attempt went on from %s and not from %s", take.Commit, made)
	}
}

func TestAnotherMachineTakesTheDraftFromTheRemote(t *testing.T) {
	testutil.Beside(t)
	forks, err := filepath.EvalSymlinks(t.TempDir())
	hosttest.Must(t, err)
	fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Fleet(2, "", map[string]string{"small.toml": strings.ReplaceAll(forging, "forge", "far-forge"), "ask.toml": asking,
		"rules.toml": strings.Split(handingRules(forks), "factory = ")[0], "../skills/do.md": "Do it.\n", "../agents.toml": hosttest.Coder},
		map[string]string{"small": "test -z \"${SATELLE_RAISE:-}\" || printf 'title = \"A lamp\"\\nrepository = \"%s\"\\n' \"$SATELLE_DRAFT_REPOSITORY\" > \"$SATELLE_RAISE/one.toml\"\n"})
	a, b := fl.Hosts[0], fl.Hosts[1]
	h := &handing{Trial: a.Trial, name: "child", fork: filepath.Join(forks, "ann", "child.git"), desk: filepath.Join(forks, "desk")}
	hosttest.Must(t, os.MkdirAll(filepath.Dir(h.fork), 0o755))
	hosttest.Git(t, forks, "clone", "--quiet", "--bare", fl.Bare, h.fork)
	hosttest.Git(t, forks, "clone", "--quiet", h.fork, h.desk)
	hosttest.Git(t, h.desk, "checkout", "--quiet", "-b", "lamp")
	code := h.code(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
	fl.Able("coder")
	pause := filepath.Join(os.Getenv("STAGE"), "pause-far-forge")
	hosttest.Write(t, pause, "")
	t.Cleanup(func() { os.Remove(pause) })
	requests := []string{"req_far1", "req_far2"}
	for _, id := range requests {
		_, _, err := a.Book.Request(id, engine.Created{Title: "a lamp", Text: "a lamp", Code: &code}, hosttest.Ann)
		hosttest.Must(t, err)
	}
	works := map[string]bool{}
	a.Until("each machine works on a draft", func() bool {
		for _, step := range a.Book.Begun(engine.Action.Codes) {
			works[step.Worker] = true
		}
		return len(works) == 2
	})
	hosttest.Must(t, os.Remove(pause))
	for _, id := range requests {
		a.Until(id+" is answered", func() bool { return a.Ended(id) })
		it := h.found(h.found(id).Stories[0])
		take, taken := it.Draft.Taken()
		if !taken || !slices.Equal(take.Kept, []string{"lamp.go"}) || !slices.Contains(it.Revision.Paths, "lamp.go") {
			t.Errorf("%s of %s ended with %+v at %+v", it.ID, id, it.Draft, it.Revision)
		}
	}
	if b.Child == a.Child || hosttest.Git(t, b.Child, "remote", "get-url", "origin") != fl.Bare {
		t.Error("the other machine has no repository of its own")
	}
}

func TestADraftIsOnlyTextUntilTheCodeStep(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child", "workflows/small.toml", strings.Replace(forging, "pass = \"forge\"", "pass = \"plan\"\n[steps.plan]\nagent = \"coder\"\nskill = \"do\"\npass = \"forge\"", 1))
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
	tip := hosttest.Git(t, h.bare, "rev-parse", "main")
	h.Does("req_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if text := hosttest.Read(t, "/", h.Env(ctx, a, "SATELLE_DRAFT")); !strings.Contains(text, "+lamp") || h.Env(ctx, a, "SATELLE_DRAFT_REPOSITORY") != "child" {
			t.Errorf("the script that sorts the request is given %q", text)
		}
		return engine.Report{Verdict: engine.Passed, Stories: &engine.Given{New: []engine.NewStory{{ID: "sto_1", Created: engine.Created{Title: "The lamp", Repository: "child"}}}}}, nil
	})
	untouched := func(do work.Runner) work.Runner {
		return func(ctx context.Context, a engine.Action) (engine.Report, error) {
			dir := h.WorkDir("sto_1")
			if at := hosttest.Git(t, dir, "rev-parse", "HEAD"); at != tip || factory.Exists(filepath.Join(dir, "lamp.go")) || hosttest.Git(t, dir, "status", "--porcelain") != "" {
				t.Errorf("before %s the files of the story are at %s and not at %s", a.Step, at, tip)
			}
			return do(ctx, a)
		}
	}
	h.Does("sto_1", untouched(h.RunCommand))
	plan := h.Does("sto_1", untouched(h.asCoder))
	if plan.Step != "plan" {
		t.Fatalf("%+v", plan)
	}
	prompts, err := filepath.Glob(h.Runtime("sessions", "*", "change", "handed.diff"))
	hosttest.Must(t, err)
	if len(prompts) != 1 || !strings.Contains(hosttest.Read(t, "/", prompts[0]), "+lamp") {
		t.Fatalf("the agent before the approval is given %v", prompts)
	}
	h.Does("sto_1", h.asCoder)
	hosttest.Read(t, h.WorkDir("sto_1"), "lamp.go")
	h.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if file := h.Env(ctx, a, "SATELLE_DRAFT"); a.Gate == "" || file != "" {
			t.Errorf("gate %q after the step is given the draft %q beside the change", a.Gate, file)
		}
		return h.RunCommand(ctx, a)
	})
}

func TestADraftLeavesTheSubstrateAndWhatTheStepMayNotWriteAsTheyWere(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "factory", "workflows/small.toml", strings.Replace(forging, `["**"]`, `["lamp*", ".satelle/scripts"]`, 1))
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n", "wire.go": "hers\n", ".satelle/scripts/small": "#!/bin/sh\nexit 0\n", ".Satelle/new": "x\n"}))
	if r := h.found("req_1").Code; !slices.Equal(r.Substrate, []string{".Satelle/new", ".satelle/scripts/small"}) {
		t.Errorf("the request says that %v is not taken", r.Substrate)
	}
	h.raises("")
	h.Does("sto_1", h.asCoder)
	dir := h.WorkDir("sto_1")
	if changed := hosttest.Git(t, dir, "diff", "--name-only", "refs/satelle/tip/sto_1", "HEAD"); changed != "lamp.go" {
		t.Errorf("the story changes %q", changed)
	}
	if take := h.take(); !slices.Equal(take.Left, []string{".Satelle/new", ".satelle/scripts/small", "wire.go"}) || !slices.Equal(take.Kept, []string{"lamp.go"}) || len(take.Changed) != 0 {
		t.Errorf("it is recorded as %+v", take)
	}
}

func TestWhatTheCoderKeptAndChangedOfADraftIsRecordedWithTheReason(t *testing.T) {
	h := newHanding(t, "child")
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n", "wire.go": "hers\n"}))
	h.raises("")
	hosttest.RunsAs(t, "coder", "cat > /dev/null\nwhile test $# != 0; do test \"$1\" != --session-id || id=$2; shift; done\n"+
		"case $(cat $STAGE/turn-draft 2>/dev/null) in\n1) echo ours > wire.go; reason='wire.go: it was too long' ;;\n*) echo 1 > $STAGE/turn-draft; git reset --quiet --hard HEAD~1; reason=done ;;\nesac\n"+
		`printf '{"type":"result","subtype":"success","is_error":false,"session_id":"%s","structured_output":{"verdict":"passed","reason":"%s"}}\n' "$id" "$reason"`+"\n")
	t.Cleanup(func() { os.Remove(filepath.Join(os.Getenv("STAGE"), "turn-draft")) })
	h.Does("sto_1", h.asCoder)
	it := h.found("sto_1")
	if _, taken := it.Draft.Taken(); taken || it.Work.Verdict != engine.Failed || !strings.Contains(it.Work.Reason, "the branch no longer held commit") {
		t.Errorf("an agent that dropped the draft from the history is recorded as %+v", it.Work)
	}
	h.Does("sto_1", h.asCoder)
	take := h.take()
	if take.Step != "forge" || take.Verdict != engine.Passed || take.Reason != "wire.go: it was too long" || !slices.Equal(take.Kept, []string{"lamp.go"}) || !slices.Equal(take.Changed, []string{"wire.go"}) {
		t.Errorf("it is recorded as %+v", take)
	}
}

func TestACommitPushedLaterIsNotTakenUntilItIsHandedIn(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child")
	h.Put(map[string]string{factory.ConfigFile: hosttest.Read(t, h.Root, filepath.Join(factory.Folder, factory.ConfigFile)) + hosttest.People})
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
	h.raises("")
	later := h.pushes("Ann", map[string]string{"lamp.go": "a better lamp\n"})
	h.hears()
	h.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		r, err := h.asCoder(ctx, a)
		r.Verdict, r.Reason = engine.Failed, "not finished"
		return r, err
	})
	if text := hosttest.Read(t, h.WorkDir("sto_1"), "lamp.go"); text != "lamp\n" {
		t.Errorf("the story holds %q, which was pushed after the hand-in", text)
	}
	code := cloud.Code(h.code(later))
	hosttest.Must(t, h.Obey(t.Context(), []cloud.Act{{ID: "act_again", By: "ann", What: cloud.ActHandIn, About: "req_1", Code: &code}}))
	if e := h.Carried("act_again"); e.Operation != engine.OpHanded || e.Subject != "req_1" || e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web {
		t.Errorf("the act is in the ledger as %+v", e)
	}
	h.hears()
	h.Does("sto_1", h.asCoder)
	dir := h.WorkDir("sto_1")
	if text := hosttest.Read(t, dir, "lamp.go"); text != "a better lamp\n" || hosttest.Git(t, dir, "rev-list", "--count", "refs/satelle/tip/sto_1..HEAD") != "1" {
		t.Errorf("after it was handed in again the story holds %q:\n%s", text, hosttest.Git(t, dir, "log", "--oneline"))
	}
}

func TestWhatWasHandedInIsDroppedWhenTheRequestAndItsStoryHaveEnded(t *testing.T) {
	testutil.Beside(t)
	h := newHanding(t, "child")
	h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
	h.raises("")
	drops := func(want int) {
		t.Helper()
		h.DropHanded(t.Context(), func(s string) { t.Error(s) })
		for _, dir := range []string{h.Child, h.bare} {
			if left := strings.Fields(hosttest.Git(t, dir, "for-each-ref", "--format=%(refname)", factory.HandedRefs)); len(left) != want {
				t.Errorf("%s holds %v, want %d", dir, left, want)
			}
		}
	}
	drops(1)
	h.Does("sto_1", h.asCoder)
	h.Does("sto_1", h.RunCommand)
	for _, id := range []string{"sto_1", "req_1"} {
		for !h.found(id).Ended {
			h.Begin(id, h.Me())
		}
	}
	drops(0)
}
