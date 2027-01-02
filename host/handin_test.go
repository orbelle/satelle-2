package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	asking = "name = \"ask\"\nstart = \"sort\"\n[steps.sort]\ncommand = \"small\"\nraises = { workflows = [\"small\"], most = 3 }\npass = \"wait\"\n" +
		"[steps.wait]\nstories = { done = [\"last\"], cancelled = \"gone\" }\npass = \"closed\"\n[steps.closed]\nend = true\n[steps.gone]\nend = true\n"
	forging = "name = \"small\"\nstart = \"backlog\"\n[steps.backlog]\ngates = [\"check\"]\npass = \"forge\"\n" +
		"[steps.forge]\nagent = \"coder\"\nskill = \"do\"\nwrites = [\"**\"]\ngates = [\"check\"]\npass = \"last\"\nfail = \"forge\"\n[steps.last]\nend = true\n"
)

type handing struct {
	*trial
	name, bare, fork, desk string
}

func handingRules(forks string) string {
	return fmt.Sprintf("[[workflows.rule]]\nworkflow = \"small\"\n[gates.check]\ncommand = \"small\"\n[requests]\nworkflow = \"ask\"\n[requests.branches]\nchild = [%q]\nfactory = [%q]\n",
		forks+"/*/child.git", forks+"/*/factory.git")
}

func newHanding(t *testing.T, repository string, more ...string) *handing {
	t.Helper()
	forks, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	w := newSmall(t)
	files := map[string]string{"workflows/small.toml": forging, "workflows/ask.toml": asking, "workflows/rules.toml": handingRules(forks), "skills/do.md": "Do it.\n", agentsFile: coder}
	for i := 0; i < len(more); i += 2 {
		files[more[i]] = more[i+1]
	}
	w.put(files)
	h := &handing{trial: w, name: repository, fork: filepath.Join(forks, "ann", repository+".git"), desk: filepath.Join(forks, "desk")}
	from := w.child
	if repository == "factory" {
		from = w.Root
	}
	write(t, filepath.Join(from, "wire.go"), "one\ntwo\nthree\n")
	git(t, from, "add", "wire.go")
	git(t, from, "commit", "--quiet", "-m", "Wire")
	h.bare = filepath.Join(forks, "origin.git")
	git(t, forks, "clone", "--quiet", "--bare", from, h.bare)
	git(t, from, "remote", "add", "origin", h.bare)
	must(t, os.MkdirAll(filepath.Dir(h.fork), 0o755))
	git(t, forks, "clone", "--quiet", "--bare", h.bare, h.fork)
	git(t, forks, "clone", "--quiet", h.fork, h.desk)
	git(t, h.desk, "checkout", "--quiet", "-b", "lamp")
	return h
}

func (h *handing) pushes(who string, files map[string]string) (commit string) {
	h.t.Helper()
	for name, text := range files {
		write(h.t, filepath.Join(h.desk, name), text)
	}
	git(h.t, h.desk, "add", "--all", "--force")
	git(h.t, h.desk, "-c", "user.name="+who, "-c", "user.email="+strings.ToLower(who)+"@example.com", "commit", "--quiet", "--date=2026-01-02T03:04:05Z", "-m", "Work of "+who)
	git(h.t, h.desk, "push", "--quiet", "origin", "lamp")
	return git(h.t, h.desk, "rev-parse", "HEAD")
}

func (h *handing) code(commit string) engine.Code {
	return engine.Code{Repository: h.name, Branch: "lamp", Commit: commit, Fork: h.fork}
}

func (h *handing) asks(commit string) {
	h.t.Helper()
	code := h.code(commit)
	_, _, err := h.Book.Request("req_1", engine.Created{Title: "a lamp", Text: "a lamp", Code: &code}, ann)
	must(h.t, err)
	h.hears()
}

func (h *handing) hears() {
	h.t.Helper()
	h.readHanded(h.t.Context(), func(s string) { h.t.Error(s) })
}

func (h *handing) raises(text string) {
	h.t.Helper()
	h.does("req_1", func(context.Context, engine.Action) (engine.Report, error) {
		return engine.Report{Verdict: engine.Passed, Stories: &engine.Given{New: []engine.NewStory{{ID: "sto_1", Created: engine.Created{Title: "The lamp", Text: text, Repository: h.name}}}}}, nil
	})
	if got := h.does("sto_1", h.command); got.Step != "backlog" {
		h.t.Fatalf("the story begins with %+v", got)
	}
}

func (h *handing) asCoder(ctx context.Context, a engine.Action) (engine.Report, error) {
	a.Family = "one"
	return h.perform(ctx, a)
}

func (h *handing) found(id string) engine.Item {
	h.t.Helper()
	it, err := h.item(id)
	must(h.t, err)
	return it
}

func (h *handing) prompted() string {
	h.t.Helper()
	files, err := filepath.Glob(h.runtime("sessions", "*", "prompt.md"))
	must(h.t, err)
	if len(files) != 1 {
		h.t.Fatalf("the sessions are %v", files)
	}
	return read(h.t, "/", files[0])
}

func (h *handing) take() engine.Take {
	h.t.Helper()
	take, ok := h.found("sto_1").Draft.Taken()
	if !ok {
		h.t.Fatalf("nothing of the draft was taken: %+v", h.found("sto_1").Draft)
	}
	return take
}

func TestACommitOfAForkIsReadWithItsAuthorAndItsFiles(t *testing.T) {
	t.Parallel()
	h := newHanding(t, "child")
	lands(t, h.bare, "main", "landed")
	commit := h.pushes("Ann", map[string]string{"lamp.go": "lamp\n", "wire.go": "one\ntwo\n3\n"})
	h.asks(commit)
	r := h.found("req_1").Code
	if !r.Read || r.Unread != "" || r.Author != "Ann" || r.By != "ann" || !slices.Equal(r.Files, []string{"lamp.go", "wire.go"}) || len(r.Substrate) != 0 {
		t.Errorf("the reading says %+v", r)
	}
	events, err := h.Log("")
	must(t, err)
	if text := fmt.Sprint(events); strings.Contains(text, "ann@example.com") {
		t.Error("the ledger holds the address of the author")
	}

	git(t, h.desk, "checkout", "--quiet", "--orphan", "alone")
	git(t, h.desk, "commit", "--quiet", "-m", "Alone")
	git(t, h.desk, "push", "--quiet", "origin", "alone")
	for i, c := range []struct {
		change func(*engine.Code)
		want   string
	}{
		{func(c *engine.Code) { c.Commit = strings.Repeat("1", 40) }, "is not on branch lamp"},
		{func(c *engine.Code) { c.Commit = git(t, h.desk, "rev-parse", "HEAD") }, "is not on branch lamp"},
		{func(c *engine.Code) { c.Branch, c.Commit = "alone", git(t, h.desk, "rev-parse", "HEAD") }, "shares no history"},
		{func(c *engine.Code) { c.Branch, c.Commit = "main", git(t, h.fork, "rev-parse", "main") }, "changes nothing"},
	} {
		id, code := fmt.Sprintf("req_no%d", i), h.code(commit)
		c.change(&code)
		_, _, err := h.Book.Request(id, engine.Created{Title: "a lamp", Text: "a lamp", Code: &code}, ann)
		must(t, err)
		h.hears()
		if r := h.found(id).Code; !strings.Contains(r.Unread, c.want) || len(r.Files) != 0 {
			t.Errorf("%+v is read as %+v, want %q", code, r.Reading, c.want)
		}
	}
}

func TestTheCodeStepStartsFromTheDraftOnTheNewestCommitWithItsAuthor(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child")
		h.pushes("Bo", map[string]string{"shade.go": "shade\n"})
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		h.raises("make more.go more")
		tip := lands(t, h.bare, "main", "landed")
		given := h.does("sto_1", h.asCoder)
		dir := h.workDir("sto_1")
		if given.Revision.ID != tip || git(t, dir, "rev-parse", "HEAD~2") != tip {
			t.Errorf("the step began at %s and not at the newest commit %s:\n%s", given.Revision.ID, tip, git(t, dir, "log", "--oneline"))
		}
		if got, want := git(t, dir, "log", "-1", "--date=iso-strict", "--format=%an %ae %ad %cn %(trailers:key=Co-authored-by,valueonly,separator=%x2C)", "HEAD~1"),
			"Ann ann@example.com 2026-01-02T03:04:05"; !strings.HasPrefix(got, want) || !strings.HasSuffix(got, " Satelle Bo <bo@example.com>") {
			t.Errorf("the draft is by %q", got)
		}
		for _, name := range []string{"lamp.go", "shade.go", "more.go", "landed"} {
			read(t, dir, name)
		}
	})
}

func TestADraftThatClashesIsGivenToTheCoderWithItsFiles(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child")
		h.asks(h.pushes("Ann", map[string]string{"wire.go": "one\nhers\nthree\n", "lamp.go": "lamp\n"}))
		h.raises("make wire.go both")
		at := filepath.Join(t.TempDir(), "other")
		git(t, filepath.Dir(at), "clone", "--quiet", "--branch", "main", h.bare, at)
		write(t, filepath.Join(at, "wire.go"), "one\ntheirs\nthree\n")
		git(t, at, "commit", "--quiet", "-am", "Theirs")
		git(t, at, "push", "--quiet", "origin", "main")
		h.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
			if text := read(t, h.workDir("sto_1"), "wire.go"); !strings.Contains(text, "<<<<<<<") || !strings.Contains(text, "hers") || !strings.Contains(text, "theirs") {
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
	})
}

func TestAKilledCodeStepGoesOnFromItsWorkOnTheDraft(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child")
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		h.raises("make more.go more")
		h.recorded("sto_1")
		a := h.begin("sto_1", h.me())
		for a.Kind != engine.KindAgent {
			a = h.begin("sto_1", h.me())
		}
		h.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			p, err := h.place(ctx, "sto_1")
			must(t, err)
			must(t, p.begin(ctx, p.start(a.Visit), a.Revision.ID))
			write(t, filepath.Join(p.dir, "left"), "half\n")
			return engine.Report{Verdict: engine.Cannot}, nil
		}).Run(t.Context(), a)
		made := git(t, h.workDir("sto_1"), "rev-parse", "HEAD")
		must(t, h.Book.Lapse("sto_1", h.me(), "killed", satelle))
		h.does("sto_1", h.asCoder)
		if take := h.take(); take.Commit != made || read(t, h.workDir("sto_1"), "left") != "half\n" {
			t.Errorf("the next attempt went on from %s and not from %s", take.Commit, made)
		}
	})
}

func TestAnotherMachineTakesTheDraftFromTheRemote(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		forks, err := filepath.EvalSymlinks(t.TempDir())
		must(t, err)
		fl := memorySite(t).fleet(2, "", map[string]string{"small.toml": strings.ReplaceAll(forging, "forge", "far-forge"), "ask.toml": asking,
			"rules.toml": strings.Split(handingRules(forks), "factory = ")[0], "../skills/do.md": "Do it.\n", "../agents.toml": coder},
			map[string]string{"small": "test -z \"${SATELLE_RAISE:-}\" || printf 'title = \"A lamp\"\\nrepository = \"%s\"\\n' \"$SATELLE_DRAFT_REPOSITORY\" > \"$SATELLE_RAISE/one.toml\"\n"})
		a, b := fl.hosts[0], fl.hosts[1]
		h := &handing{trial: a.trial, name: "child", fork: filepath.Join(forks, "ann", "child.git"), desk: filepath.Join(forks, "desk")}
		must(t, os.MkdirAll(filepath.Dir(h.fork), 0o755))
		git(t, forks, "clone", "--quiet", "--bare", fl.bare, h.fork)
		git(t, forks, "clone", "--quiet", h.fork, h.desk)
		git(t, h.desk, "checkout", "--quiet", "-b", "lamp")
		code := h.code(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		fl.able("coder")
		pause := filepath.Join(os.Getenv("STAGE"), "pause-far-forge")
		write(t, pause, "")
		t.Cleanup(func() { os.Remove(pause) })
		requests := []string{"req_far1", "req_far2"}
		for _, id := range requests {
			_, _, err := a.Book.Request(id, engine.Created{Title: "a lamp", Text: "a lamp", Code: &code}, ann)
			must(t, err)
		}
		works := map[string]bool{}
		a.until("each machine works on a draft", func() bool {
			for _, step := range a.Book.Begun(engine.Action.Codes) {
				works[step.Worker] = true
			}
			return len(works) == 2
		})
		must(t, os.Remove(pause))
		for _, id := range requests {
			a.until(id+" is answered", func() bool { return a.ended(id) })
			it := h.found(h.found(id).Stories[0])
			take, taken := it.Draft.Taken()
			if !taken || !slices.Equal(take.Kept, []string{"lamp.go"}) || !slices.Contains(it.Revision.Paths, "lamp.go") {
				t.Errorf("%s of %s ended with %+v at %+v", it.ID, id, it.Draft, it.Revision)
			}
		}
		if b.child == a.child || git(t, b.child, "remote", "get-url", "origin") != fl.bare {
			t.Error("the other machine has no repository of its own")
		}
	})
}

func TestADraftIsOnlyTextUntilTheCodeStep(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child", "workflows/small.toml", strings.Replace(forging, "pass = \"forge\"", "pass = \"plan\"\n[steps.plan]\nagent = \"coder\"\nskill = \"do\"\npass = \"forge\"", 1))
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		tip := git(t, h.bare, "rev-parse", "main")
		h.does("req_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
			if text := read(t, "/", h.env(ctx, a, "SATELLE_DRAFT")); !strings.Contains(text, "+lamp") || h.env(ctx, a, "SATELLE_DRAFT_REPOSITORY") != "child" {
				t.Errorf("the script that sorts the request is given %q", text)
			}
			return engine.Report{Verdict: engine.Passed, Stories: &engine.Given{New: []engine.NewStory{{ID: "sto_1", Created: engine.Created{Title: "The lamp", Repository: "child"}}}}}, nil
		})
		untouched := func(do runner) runner {
			return func(ctx context.Context, a engine.Action) (engine.Report, error) {
				dir := h.workDir("sto_1")
				if at := git(t, dir, "rev-parse", "HEAD"); at != tip || exists(filepath.Join(dir, "lamp.go")) || git(t, dir, "status", "--porcelain") != "" {
					t.Errorf("before %s the files of the story are at %s and not at %s", a.Step, at, tip)
				}
				return do(ctx, a)
			}
		}
		h.does("sto_1", untouched(h.command))
		plan := h.does("sto_1", untouched(h.asCoder))
		if plan.Step != "plan" {
			t.Fatalf("%+v", plan)
		}
		prompts, err := filepath.Glob(h.runtime("sessions", "*", "change", "handed.diff"))
		must(t, err)
		if len(prompts) != 1 || !strings.Contains(read(t, "/", prompts[0]), "+lamp") {
			t.Fatalf("the agent before the approval is given %v", prompts)
		}
		h.does("sto_1", h.asCoder)
		read(t, h.workDir("sto_1"), "lamp.go")
		h.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
			if file := h.env(ctx, a, "SATELLE_DRAFT"); a.Gate == "" || file != "" {
				t.Errorf("gate %q after the step is given the draft %q beside the change", a.Gate, file)
			}
			return h.command(ctx, a)
		})
	})
}

func TestADraftLeavesTheSubstrateAndWhatTheStepMayNotWriteAsTheyWere(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "factory", "workflows/small.toml", strings.Replace(forging, `["**"]`, `["lamp*", ".satelle/scripts"]`, 1))
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n", "wire.go": "hers\n", ".satelle/scripts/small": "#!/bin/sh\nexit 0\n", ".Satelle/new": "x\n"}))
		if r := h.found("req_1").Code; !slices.Equal(r.Substrate, []string{".Satelle/new", ".satelle/scripts/small"}) {
			t.Errorf("the request says that %v is not taken", r.Substrate)
		}
		h.raises("")
		h.does("sto_1", h.asCoder)
		dir := h.workDir("sto_1")
		if changed := git(t, dir, "diff", "--name-only", "refs/satelle/tip/sto_1", "HEAD"); changed != "lamp.go" {
			t.Errorf("the story changes %q", changed)
		}
		if take := h.take(); !slices.Equal(take.Left, []string{".Satelle/new", ".satelle/scripts/small", "wire.go"}) || !slices.Equal(take.Kept, []string{"lamp.go"}) || len(take.Changed) != 0 {
			t.Errorf("it is recorded as %+v", take)
		}
	})
}

func TestWhatTheCoderKeptAndChangedOfADraftIsRecordedWithTheReason(t *testing.T) {
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child")
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n", "wire.go": "hers\n"}))
		h.raises("")
		runsAs(t, "coder", "cat > /dev/null\nwhile test $# != 0; do test \"$1\" != --session-id || id=$2; shift; done\n"+
			"case $(cat $STAGE/turn-draft 2>/dev/null) in\n1) echo ours > wire.go; reason='wire.go: it was too long' ;;\n*) echo 1 > $STAGE/turn-draft; git reset --quiet --hard HEAD~1; reason=done ;;\nesac\n"+
			`printf '{"type":"result","subtype":"success","is_error":false,"session_id":"%s","structured_output":{"verdict":"passed","reason":"%s"}}\n' "$id" "$reason"`+"\n")
		t.Cleanup(func() { os.Remove(filepath.Join(os.Getenv("STAGE"), "turn-draft")) })
		h.does("sto_1", h.asCoder)
		it := h.found("sto_1")
		if _, taken := it.Draft.Taken(); taken || it.Work.Verdict != engine.Failed || !strings.Contains(it.Work.Reason, "the branch no longer held commit") {
			t.Errorf("an agent that dropped the draft from the history is recorded as %+v", it.Work)
		}
		h.does("sto_1", h.asCoder)
		take := h.take()
		if take.Step != "forge" || take.Verdict != engine.Passed || take.Reason != "wire.go: it was too long" || !slices.Equal(take.Kept, []string{"lamp.go"}) || !slices.Equal(take.Changed, []string{"wire.go"}) {
			t.Errorf("it is recorded as %+v", take)
		}
	})
}

func TestACommitPushedLaterIsNotTakenUntilItIsHandedIn(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child")
		h.put(map[string]string{configFile: read(t, h.Root, filepath.Join(folder, configFile)) + people})
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		h.raises("")
		later := h.pushes("Ann", map[string]string{"lamp.go": "a better lamp\n"})
		h.hears()
		h.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
			r, err := h.asCoder(ctx, a)
			r.Verdict, r.Reason = engine.Failed, "not finished"
			return r, err
		})
		if text := read(t, h.workDir("sto_1"), "lamp.go"); text != "lamp\n" {
			t.Errorf("the story holds %q, which was pushed after the hand-in", text)
		}
		code := cloud.Code(h.code(later))
		must(t, h.obey(t.Context(), []cloud.Act{{ID: "act_again", By: "ann", What: cloud.ActHandIn, About: "req_1", Code: &code}}))
		if e := h.carried("act_again"); e.Operation != engine.OpHanded || e.Subject != "req_1" || e.Actor != "ann" || e.ActorKind != ledger.KindPerson || e.Host != cloud.Web {
			t.Errorf("the act is in the ledger as %+v", e)
		}
		h.hears()
		h.does("sto_1", h.asCoder)
		dir := h.workDir("sto_1")
		if text := read(t, dir, "lamp.go"); text != "a better lamp\n" || git(t, dir, "rev-list", "--count", "refs/satelle/tip/sto_1..HEAD") != "1" {
			t.Errorf("after it was handed in again the story holds %q:\n%s", text, git(t, dir, "log", "--oneline"))
		}
	})
}

func TestWhatWasHandedInIsDroppedWhenTheRequestAndItsStoryHaveEnded(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		h := newHanding(t, "child")
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		h.raises("")
		drops := func(want int) {
			t.Helper()
			h.dropHanded(t.Context(), func(s string) { t.Error(s) })
			for _, dir := range []string{h.child, h.bare} {
				if left := strings.Fields(git(t, dir, "for-each-ref", "--format=%(refname)", handedRefs)); len(left) != want {
					t.Errorf("%s holds %v, want %d", dir, left, want)
				}
			}
		}
		drops(1)
		h.does("sto_1", h.asCoder)
		h.does("sto_1", h.command)
		for _, id := range []string{"sto_1", "req_1"} {
			for !h.found(id).Ended {
				h.begin(id, h.me())
			}
		}
		drops(0)
	})
}
