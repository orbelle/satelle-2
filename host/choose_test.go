package host

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	fixes = "release/1.2"
	fix   = "it is a fix for 1.2"
)

func newChooser(t *testing.T) *trial {
	t.Helper()
	return newChooserAt(t, "first")
}

func newChooserAt(t *testing.T, start string) *trial {
	t.Helper()
	flow := strings.Replace(strings.Replace(manySteps, "start = \"first\"", "start = \""+start+"\"", 1), "[steps.plan]\ncommand = \"small\"", "[steps.plan]\nagent = \"coder\"\nskill = \"do\"\nbranches = [\"release/*\"]", 1)
	w := newStepped(t, flow, "skills/do.md", "Do it.\n", agentsFile, coder)
	git(t, w.child, "checkout", "--quiet", "-b", fixes)
	w.commitChild(map[string]string{"old": "1.2\n"})
	git(t, w.child, "checkout", "--quiet", "main")
	w.commitChild(map[string]string{"new": "2.0\n"})
	return w
}

func (w *trial) says(name, reason string) runner {
	return func(ctx context.Context, a engine.Action) (engine.Report, error) {
		w.t.Helper()
		if a.Step != "plan" || a.Gate != "" {
			w.t.Fatalf("it is at %s", a.Step)
		}
		s, err := w.setting(ctx, a)
		must(w.t, err)
		r := engine.Report{Verdict: engine.Passed, Branch: &engine.Chosen{Name: name, Reason: reason}}
		err = w.choose(ctx, s, a, &r, time.Now())
		return r, err
	}
}

func (w *trial) branchOf(id string) *engine.Chosen {
	w.t.Helper()
	it, err := w.item(id)
	must(w.t, err)
	return it.Branch
}

func TestWithoutAChoiceEveryStoryUsesTheBranchOfTheRepository(t *testing.T) {
	t.Parallel()
	for what, do := range map[string]func(w *trial) runner{
		"no branch is named":   func(*trial) runner { return verdictOf(engine.Passed) },
		"the default is named": func(w *trial) runner { return w.says("main", "") },
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newChooser(t)
			w.story("sto_1", "child")
			w.does("sto_1", verdictOf(engine.Passed))
			w.does("sto_1", do(w))
			main := git(t, w.child, "rev-parse", "main")
			w.startsAt(what, "sto_1", main, w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if name, commit := w.env(ctx, a, "SATELLE_BASE"), w.env(ctx, a, "SATELLE_BASE_COMMIT"); name != "main" || commit != main {
					t.Errorf("a gate is given %s at %s", name, commit)
				}
				return engine.Report{Verdict: engine.Passed}, nil
			}))
			if b := w.branchOf("sto_1"); b != nil {
				t.Errorf("the story is on %+v", b)
			}
		})
	}
}

func TestTheAgentIsToldTheDefaultAndWhatItMayChoose(t *testing.T) {
	t.Parallel()
	w := newChooser(t)
	p := w.story("sto_1", "child")
	w.does("sto_1", verdictOf(engine.Passed))
	told := func(ctx context.Context, a engine.Action) session {
		t.Helper()
		a.Family = "one"
		_, _, made, err := w.session(ctx, a)
		must(t, err)
		return made
	}
	w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		made := told(ctx, a)
		for _, want := range []string{"- default branch: main, which is preferred\n", "- branches that may be chosen instead: release/*\n", "- present branch: main\n", "another than main needs its reason"} {
			if !strings.Contains(made.prompt, want) {
				t.Errorf("it is not told %q: %s", want, made.prompt)
			}
		}
		if !made.branches {
			t.Error("it is not asked for a branch")
		}
		without := a
		without.Branches = nil
		if made := told(ctx, without); made.branches || strings.Contains(made.prompt, "default branch") {
			t.Errorf("a step that chooses no branch is told of it: %s", made.prompt)
		}
		return w.says(fixes, fix)(ctx, a)
	})
	w.does("sto_1", verdictOf(engine.Failed))
	must(t, w.Book.Move("sto_1", "plan", "", "again", ann))
	w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		made := told(ctx, a)
		for _, want := range []string{"- branch: release/1.2, and not the default main: " + fix + "\n", "- present branch: release/1.2\n"} {
			if !strings.Contains(made.prompt, want) {
				t.Errorf("it is not told %q: %s", want, made.prompt)
			}
		}
		w.commit(p, "own")
		return engine.Report{Verdict: engine.Passed}, nil
	})
	must(t, w.Book.Move("sto_1", "plan", "", "again", ann))
	w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if made := told(ctx, a); made.branches {
			t.Error("a story with changes of its own is asked for a branch")
		}
		r, err := w.says("main", "")(ctx, a)
		if r.Branch != nil {
			t.Error("a story with changes of its own is given another branch")
		}
		return r, err
	})
	if b := w.branchOf("sto_1"); b == nil || b.Name != fixes || b.Reason != fix {
		t.Errorf("the story is on %+v", b)
	}
}

func TestTheChosenBranchIsTheBaseInEveryStep(t *testing.T) {
	t.Parallel()
	for what, remote := range map[string]bool{"a remote": true, "no remote": false} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newChooser(t)
			lands := func(name string) string {
				git(t, w.child, "checkout", "--quiet", fixes)
				w.commitChild(map[string]string{name: "x\n"})
				git(t, w.child, "checkout", "--quiet", "main")
				return git(t, w.child, "rev-parse", fixes)
			}
			if remote {
				bare := w.upstream("origin", "main")
				git(t, w.child, "branch", "--quiet", "-D", fixes)
				lands = func(name string) string { return landsOn(t, bare, name) }
			}
			tip := lands("first")
			p := w.story("sto_1", "child")
			w.does("sto_1", verdictOf(engine.Passed))
			w.does("sto_1", w.says(fixes, fix))
			given := func(ctx context.Context, a engine.Action, want string) {
				t.Helper()
				if name, commit := w.env(ctx, a, "SATELLE_BASE"), w.env(ctx, a, "SATELLE_BASE_COMMIT"); name != fixes || commit != want {
					t.Errorf("%s%s is given %s at %s and not at %s", a.Step, a.Gate, name, commit, want)
				}
			}
			w.startsAt("the gate", "sto_1", tip, w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if a.Gate != "review" {
					t.Fatalf("%+v", a)
				}
				given(ctx, a, tip)
				return engine.Report{Verdict: engine.Passed}, nil
			}))
			if git(t, w.child, "rev-parse", "--verify", "refs/heads/"+fixes) == "" {
				t.Error("a script that knows only the name of the branch finds none")
			}
			next := lands("second")
			w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				given(ctx, a, next)
				w.commit(p, "own")
				git(t, p.dir, "merge", "--quiet", "--no-edit", next)
				return engine.Report{Verdict: engine.Passed}, nil
			})
			r := w.recorded("sto_1")
			if r.Base != next || !slices.Equal(r.Paths, []string{"own"}) {
				t.Errorf("the story is at %+v and not based on %s", r, next)
			}
			a := engine.Action{Item: "sto_1", Kind: engine.KindCold, Gate: "review", Revision: r, Source: git(t, w.Root, "rev-parse", "HEAD")}
			s, err := w.setting(t.Context(), a)
			must(t, err)
			given(t.Context(), a, next)
			made := session{id: newUUID()}
			_, err = w.clean(t.Context(), a, s, &made, nil)
			must(t, err)
			if diff := read(t, made.facts, "change.diff"); !strings.Contains(diff, "b/own") || strings.Count(diff, "diff --git") != 1 {
				t.Errorf("a reviewer is shown %s", diff)
			}
			if left := git(t, w.child, "for-each-ref", "refs/satelle/new", "refs/satelle/left"); left != "" {
				t.Errorf("this is left over: %s", left)
			}
		})
	}
}

func TestAChoiceThatIsNotRecordedMovesNothing(t *testing.T) {
	t.Parallel()
	for what, remote := range map[string]bool{"a remote": true, "no remote": false} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			w := newChooser(t)
			git(t, w.child, "branch", "--quiet", "--force", fixes, "main~1")
			if remote {
				w.upstream("origin", "main")
			}
			main, tip := git(t, w.child, "rev-parse", "main"), git(t, w.child, "rev-parse", fixes)
			p := w.story("sto_1", "child")
			w.does("sto_1", verdictOf(engine.Passed))
			w.does("sto_1", verdictOf(engine.Passed))
			must(t, w.Book.Move("sto_1", "plan", "", "again", ann))
			w.recorded("sto_1")
			a := w.begin("sto_1", w.me())
			for a.Kind == engine.KindMove {
				a = w.begin("sto_1", w.me())
			}
			r := w.runner(w.says(fixes, fix)).Run(t.Context(), a)
			if r.Now == nil || r.Now.ID != tip || r.Now.Base != tip {
				t.Fatalf("the choice gives %+v", r)
			}
			must(t, w.Book.Finish(a.Answer(engine.Cannot, "the machine stopped"), satelle))
			must(t, w.Book.Move("sto_1", "plan", "", "again", ann))
			w.at.Clear()
			w.seen.Clear()
			w.startsAt("without the result", "sto_1", main, w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if name, commit := w.env(ctx, a, "SATELLE_BASE"), w.env(ctx, a, "SATELLE_BASE_COMMIT"); name != "main" || commit != main {
					t.Errorf("the step is given %s at %s", name, commit)
				}
				return engine.Report{Verdict: engine.Failed}, nil
			}))
			must(t, w.Book.Move("sto_1", "plan", "", "again", ann))
			w.does("sto_1", w.says(fixes, fix))
			for range 2 {
				w.recorded("sto_1")
				if at, base := git(t, p.dir, "rev-parse", "HEAD"), git(t, w.child, "rev-parse", p.base()); at != tip || base != tip {
					t.Errorf("the worktree is at %s with base %s and not at %s", at, base, tip)
				}
				git(t, w.child, "update-ref", p.base(), main)
				git(t, w.child, "update-ref", "refs/heads/"+p.branch(), main)
				git(t, w.child, "symbolic-ref", "--delete", p.on())
			}
		})
	}
}

func TestAStoryThatLeftItsRepositoryComesBackToTheDefault(t *testing.T) {
	t.Parallel()
	w := newChooserAt(t, "plan")
	w.story("sto_1", "child")
	w.does("sto_1", w.says(fixes, fix))
	w.recorded("sto_1")
	it, err := w.item("sto_1")
	must(t, err)
	for _, name := range []string{"factory", "child"} {
		must(t, w.Book.Reword("sto_1", engine.Created{Title: it.Title, Text: it.Text, Repository: name}, ann))
	}
	main := git(t, w.child, "rev-parse", "main")
	if r := w.revision("sto_1"); r.ID != main || r.Base != main {
		t.Errorf("the story is at %+v and not at %s", r, main)
	}
}

func landsOn(t *testing.T, bare, name string) string {
	t.Helper()
	return lands(t, bare, fixes, name)
}

func TestABranchThatIsMissingNotAllowedOrWithoutAReasonIsRefused(t *testing.T) {
	t.Parallel()
	for _, remote := range []bool{true, false} {
		w := newChooser(t)
		missing := "repository child has no such branch"
		if remote {
			w.upstream("origin", "main")
			git(t, w.child, "branch", "release/here", "main")
			missing = "the remote origin of repository child has no such branch"
		}
		w.story("sto_1", "child")
		w.does("sto_1", verdictOf(engine.Passed))
		main := git(t, w.child, "rev-parse", "main")
		before := ""
		for _, c := range []struct{ name, reason, why string }{
			{"release/9", fix, missing},
			{"release/here", fix, missing},
			{"develop", fix, "the workflow does not allow it"},
			{"release/../x", fix, "the workflow does not allow it"},
			{fixes, "", "no reason is given for it"},
		} {
			if !remote && c.name == "release/here" {
				continue
			}
			given := w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if !strings.Contains(strings.Join(a.Evidence, "\n"), before) {
					t.Errorf("the agent is told %q and not %q", a.Evidence, before)
				}
				r, err := w.says(c.name, c.reason)(ctx, a)
				if r.Verdict != engine.Failed || !r.Branch.Refused {
					t.Errorf("%s is not refused: %+v", c.name, r)
				}
				return r, err
			})
			w.startsAt(c.name, "sto_1", main, given)
			before = "branch \"" + c.name + "\" is refused: " + c.why + "; the default is main, which is preferred, and with a reason these may be chosen: release/*"
			it, err := w.item("sto_1")
			must(t, err)
			if it.Work == nil || it.Work.Reason != before || it.Branch != nil {
				t.Errorf("%s: %+v on %+v", c.name, it.Work, it.Branch)
			}
		}
		w.does("sto_1", w.says(fixes, fix))
		if b := w.branchOf("sto_1"); b == nil || b.Name != fixes {
			t.Errorf("the story is on %+v", b)
		}
	}
}

func TestARemoteThatDoesNotAnswerRefusesNoBranch(t *testing.T) {
	t.Parallel()
	w := newChooser(t)
	bare := w.upstream("origin", "main")
	w.story("sto_1", "child")
	w.does("sto_1", verdictOf(engine.Passed))
	w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		s, err := w.setting(ctx, a)
		must(t, err)
		must(t, os.Rename(bare, bare+".gone"))
		r := engine.Report{Verdict: engine.Passed, Branch: &engine.Chosen{Name: fixes, Reason: fix}}
		must(t, w.choose(ctx, s, a, &r, time.Now().Add(-stubborn)))
		if r.Lost == "" || r.Branch != nil || r.Verdict != engine.Cannot {
			t.Errorf("%+v", r)
		}
		must(t, os.Rename(bare+".gone", bare))
		return engine.Report{Verdict: engine.Passed}, nil
	})
}

func choosing() map[string]string {
	flow := strings.Replace(works, "writes = [\"**\"]\npass = \"last\"", "branches = [\"release/*\"]\npass = \"second\"\n[steps.second]\ncommand = \"small\"\npass = \"last\"", 1)
	return agentWork("workflows/small.toml", flow)
}

func TestAChosenBranchIsKeptWhenAnotherProgramTakesTheSessionOver(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, choosing())
		git(t, m.child, "branch", fixes)
		goOn := m.paused("sto_chosen")
		m.serveNext(takes)
		must(t, m.Book.Create("sto_chosen", engine.Created{Title: "a fix", Text: "branch " + fixes + " " + fix, Repository: "child"}, ann))
		m.atWork("sto_chosen")
		m.handsOver()
		m.serveNext(takes)
		goOn()
		m.once("sto_chosen")
		if b := m.branchOf("sto_chosen"); b == nil || *b != (engine.Chosen{Name: fixes, Reason: fix}) {
			t.Errorf("the story is on %+v", b)
		}

		wrong := "/wrong/test"
		c := &child{session: newUUID(), agent: Agent{Program: "claude"}, exited: true, answer: answer{branch: engine.Chosen{Name: fixes, Reason: fix},
			missed: &wrong, commands: []string{"/s/test"}, dir: "/work"}}
		must(t, os.MkdirAll(m.sessionDir(c.session), 0o755))
		p, err := c.recorded(m.Factory, &loans{})
		must(t, err)
		again, err := p.child(m.Factory)
		must(t, err)
		defer again.log.Close()
		if a := again.answer; a.branch != c.answer.branch || a.missed == nil || *a.missed != wrong || !slices.Equal(a.commands, c.answer.commands) || a.dir != c.answer.dir {
			t.Errorf("%+v", a)
		}
	})
}

func shareable() (flows, scripts map[string]string) {
	files := choosing()
	return map[string]string{"small.toml": files["workflows/small.toml"], "../skills/do.md": "Do it.\n", "../agents.toml": coder},
		map[string]string{"small": "echo $SATELLE_ITEM $SATELLE_BASE $SATELLE_BASE_COMMIT $(git rev-parse \"$SATELLE_BASE\") $SATELLE_REPOSITORY >> $stage/given\n"}
}

func (fl *fleet) given(id string) []string {
	data, _ := os.ReadFile(filepath.Join(fl.stage, "given"))
	for line := range strings.Lines(string(data)) {
		if words := strings.Fields(line); words[0] == id {
			return words[1:]
		}
	}
	return nil
}
