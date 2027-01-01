package work_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func newChooser(t *testing.T) *hosttest.Trial {
	t.Helper()
	return newChooserAt(t, "first")
}

func newChooserAt(t *testing.T, start string) *hosttest.Trial {
	t.Helper()
	flow := strings.Replace(strings.Replace(hosttest.ManySteps, "start = \"first\"", "start = \""+start+"\"", 1), "[steps.plan]\ncommand = \"small\"", "[steps.plan]\nagent = \"coder\"\nskill = \"do\"\nbranches = [\"release/*\"]", 1)
	w := hosttest.NewStepped(t, flow, "skills/do.md", "Do it.\n", factory.AgentsFile, hosttest.Coder)
	hosttest.Git(t, w.Child, "checkout", "--quiet", "-b", hosttest.Fixes)
	w.CommitChild(map[string]string{"old": "1.2\n"})
	hosttest.Git(t, w.Child, "checkout", "--quiet", "main")
	w.CommitChild(map[string]string{"new": "2.0\n"})
	return w
}

func TestWithoutAChoiceEveryStoryUsesTheBranchOfTheRepository(t *testing.T) {
	testutil.Beside(t)
	for what, do := range map[string]func(w *hosttest.Trial) work.Runner{
		"no branch is named":   func(*hosttest.Trial) work.Runner { return verdictOf(engine.Passed) },
		"the default is named": func(w *hosttest.Trial) work.Runner { return w.Says("main", "") },
	} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := newChooser(t)
			w.Story("sto_1", "child")
			w.Does("sto_1", verdictOf(engine.Passed))
			w.Does("sto_1", do(w))
			main := hosttest.Git(t, w.Child, "rev-parse", "main")
			w.StartsAt(what, "sto_1", main, w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if name, commit := w.Env(ctx, a, "SATELLE_BASE"), w.Env(ctx, a, "SATELLE_BASE_COMMIT"); name != "main" || commit != main {
					t.Errorf("a gate is given %s at %s", name, commit)
				}
				return engine.Report{Verdict: engine.Passed}, nil
			}))
			if b := w.BranchOf("sto_1"); b != nil {
				t.Errorf("the story is on %+v", b)
			}
		})
	}
}

func TestTheAgentIsToldTheDefaultAndWhatItMayChoose(t *testing.T) {
	testutil.Beside(t)
	w := newChooser(t)
	p := w.Story("sto_1", "child")
	w.Does("sto_1", verdictOf(engine.Passed))
	told := func(ctx context.Context, a engine.Action) factory.AgentSession {
		t.Helper()
		a.Family = "one"
		_, _, made, err := w.Session(ctx, a)
		hosttest.Must(t, err)
		return made
	}
	w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		made := told(ctx, a)
		for _, want := range []string{"- default branch: main, which is preferred\n", "- branches that may be chosen instead: release/*\n", "- present branch: main\n", "another than main needs its reason"} {
			if !strings.Contains(made.Prompt, want) {
				t.Errorf("it is not told %q: %s", want, made.Prompt)
			}
		}
		if !made.Branches {
			t.Error("it is not asked for a branch")
		}
		without := a
		without.Branches = nil
		if made := told(ctx, without); made.Branches || strings.Contains(made.Prompt, "default branch") {
			t.Errorf("a step that chooses no branch is told of it: %s", made.Prompt)
		}
		return w.Says(hosttest.Fixes, hosttest.Fix)(ctx, a)
	})
	w.Does("sto_1", verdictOf(engine.Failed))
	hosttest.Must(t, w.Book.Move("sto_1", "plan", "", "again", hosttest.Ann))
	w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		made := told(ctx, a)
		for _, want := range []string{"- branch: release/1.2, and not the default main: " + hosttest.Fix + "\n", "- present branch: release/1.2\n"} {
			if !strings.Contains(made.Prompt, want) {
				t.Errorf("it is not told %q: %s", want, made.Prompt)
			}
		}
		w.Commit(p, "own")
		return engine.Report{Verdict: engine.Passed}, nil
	})
	hosttest.Must(t, w.Book.Move("sto_1", "plan", "", "again", hosttest.Ann))
	w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if made := told(ctx, a); made.Branches {
			t.Error("a story with changes of its own is asked for a branch")
		}
		r, err := w.Says("main", "")(ctx, a)
		if r.Branch != nil {
			t.Error("a story with changes of its own is given another branch")
		}
		return r, err
	})
	if b := w.BranchOf("sto_1"); b == nil || b.Name != hosttest.Fixes || b.Reason != hosttest.Fix {
		t.Errorf("the story is on %+v", b)
	}
}

func TestTheChosenBranchIsTheBaseInEveryStep(t *testing.T) {
	testutil.Beside(t)
	for what, remote := range map[string]bool{"a remote": true, "no remote": false} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := newChooser(t)
			lands := func(name string) string {
				hosttest.Git(t, w.Child, "checkout", "--quiet", hosttest.Fixes)
				w.CommitChild(map[string]string{name: "x\n"})
				hosttest.Git(t, w.Child, "checkout", "--quiet", "main")
				return hosttest.Git(t, w.Child, "rev-parse", hosttest.Fixes)
			}
			if remote {
				bare := w.Upstream("origin", "main")
				hosttest.Git(t, w.Child, "branch", "--quiet", "-D", hosttest.Fixes)
				lands = func(name string) string { return landsOn(t, bare, name) }
			}
			tip := lands("first")
			p := w.Story("sto_1", "child")
			w.Does("sto_1", verdictOf(engine.Passed))
			w.Does("sto_1", w.Says(hosttest.Fixes, hosttest.Fix))
			given := func(ctx context.Context, a engine.Action, want string) {
				t.Helper()
				if name, commit := w.Env(ctx, a, "SATELLE_BASE"), w.Env(ctx, a, "SATELLE_BASE_COMMIT"); name != hosttest.Fixes || commit != want {
					t.Errorf("%s%s is given %s at %s and not at %s", a.Step, a.Gate, name, commit, want)
				}
			}
			w.StartsAt("the gate", "sto_1", tip, w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if a.Gate != "review" {
					t.Fatalf("%+v", a)
				}
				given(ctx, a, tip)
				return engine.Report{Verdict: engine.Passed}, nil
			}))
			if hosttest.Git(t, w.Child, "rev-parse", "--verify", "refs/heads/"+hosttest.Fixes) == "" {
				t.Error("a script that knows only the name of the branch finds none")
			}
			next := lands("second")
			w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				given(ctx, a, next)
				w.Commit(p, "own")
				hosttest.Git(t, p.Dir, "merge", "--quiet", "--no-edit", next)
				return engine.Report{Verdict: engine.Passed}, nil
			})
			r := w.Recorded("sto_1")
			if r.Base != next || !slices.Equal(r.Paths, []string{"own"}) {
				t.Errorf("the story is at %+v and not based on %s", r, next)
			}
			a := engine.Action{Item: "sto_1", Kind: engine.KindCold, Gate: "review", Revision: r, Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")}
			s, err := w.Setting(t.Context(), a)
			hosttest.Must(t, err)
			given(t.Context(), a, next)
			made := factory.AgentSession{ID: factory.NewUUID()}
			_, err = w.Clean(t.Context(), a, s, &made, nil)
			hosttest.Must(t, err)
			if diff := hosttest.Read(t, made.Facts, "change.diff"); !strings.Contains(diff, "b/own") || strings.Count(diff, "diff --git") != 1 {
				t.Errorf("a reviewer is shown %s", diff)
			}
			if left := hosttest.Git(t, w.Child, "for-each-ref", "refs/satelle/new", "refs/satelle/left"); left != "" {
				t.Errorf("this is left over: %s", left)
			}
		})
	}
}

func TestAChoiceThatIsNotRecordedMovesNothing(t *testing.T) {
	testutil.Beside(t)
	for what, remote := range map[string]bool{"a remote": true, "no remote": false} {
		t.Run(what, func(t *testing.T) {
			testutil.Beside(t)
			w := newChooser(t)
			hosttest.Git(t, w.Child, "branch", "--quiet", "--force", hosttest.Fixes, "main~1")
			if remote {
				w.Upstream("origin", "main")
			}
			main, tip := hosttest.Git(t, w.Child, "rev-parse", "main"), hosttest.Git(t, w.Child, "rev-parse", hosttest.Fixes)
			p := w.Story("sto_1", "child")
			w.Does("sto_1", verdictOf(engine.Passed))
			w.Does("sto_1", verdictOf(engine.Passed))
			hosttest.Must(t, w.Book.Move("sto_1", "plan", "", "again", hosttest.Ann))
			w.Recorded("sto_1")
			a := w.Begin("sto_1", w.Me())
			for a.Kind == engine.KindMove {
				a = w.Begin("sto_1", w.Me())
			}
			r := w.Runner(w.Says(hosttest.Fixes, hosttest.Fix)).Run(t.Context(), a)
			if r.Now == nil || r.Now.ID != tip || r.Now.Base != tip {
				t.Fatalf("the choice gives %+v", r)
			}
			hosttest.Must(t, w.Book.Finish(a.Answer(engine.Cannot, "the machine stopped"), factory.Satelle))
			hosttest.Must(t, w.Book.Move("sto_1", "plan", "", "again", hosttest.Ann))
			w.At.Clear()
			w.Seen.Clear()
			w.StartsAt("without the result", "sto_1", main, w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if name, commit := w.Env(ctx, a, "SATELLE_BASE"), w.Env(ctx, a, "SATELLE_BASE_COMMIT"); name != "main" || commit != main {
					t.Errorf("the step is given %s at %s", name, commit)
				}
				return engine.Report{Verdict: engine.Failed}, nil
			}))
			hosttest.Must(t, w.Book.Move("sto_1", "plan", "", "again", hosttest.Ann))
			w.Does("sto_1", w.Says(hosttest.Fixes, hosttest.Fix))
			for range 2 {
				w.Recorded("sto_1")
				if at, base := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"), hosttest.Git(t, w.Child, "rev-parse", p.Base()); at != tip || base != tip {
					t.Errorf("the worktree is at %s with base %s and not at %s", at, base, tip)
				}
				hosttest.Git(t, w.Child, "update-ref", p.Base(), main)
				hosttest.Git(t, w.Child, "update-ref", "refs/heads/"+p.Branch(), main)
				hosttest.Git(t, w.Child, "symbolic-ref", "--delete", p.On())
			}
		})
	}
}

func TestAStoryThatLeftItsRepositoryComesBackToTheDefault(t *testing.T) {
	testutil.Beside(t)
	w := newChooserAt(t, "plan")
	w.Story("sto_1", "child")
	w.Does("sto_1", w.Says(hosttest.Fixes, hosttest.Fix))
	w.Recorded("sto_1")
	it, err := w.Item("sto_1")
	hosttest.Must(t, err)
	for _, name := range []string{"factory", "child"} {
		hosttest.Must(t, w.Book.Reword("sto_1", engine.Created{Title: it.Title, Text: it.Text, Repository: name}, hosttest.Ann))
	}
	main := hosttest.Git(t, w.Child, "rev-parse", "main")
	if r := w.RevisionOf("sto_1"); r.ID != main || r.Base != main {
		t.Errorf("the story is at %+v and not at %s", r, main)
	}
}

func landsOn(t *testing.T, bare, name string) string {
	t.Helper()
	return hosttest.Lands(t, bare, hosttest.Fixes, name)
}

func TestABranchThatIsMissingNotAllowedOrWithoutAReasonIsRefused(t *testing.T) {
	testutil.Beside(t)
	for _, remote := range []bool{true, false} {
		w := newChooser(t)
		missing := "repository child has no such branch"
		if remote {
			w.Upstream("origin", "main")
			hosttest.Git(t, w.Child, "branch", "release/here", "main")
			missing = "the remote origin of repository child has no such branch"
		}
		w.Story("sto_1", "child")
		w.Does("sto_1", verdictOf(engine.Passed))
		main := hosttest.Git(t, w.Child, "rev-parse", "main")
		before := ""
		for _, c := range []struct{ name, reason, why string }{
			{"release/9", hosttest.Fix, missing},
			{"release/here", hosttest.Fix, missing},
			{"develop", hosttest.Fix, "the workflow does not allow it"},
			{"release/../x", hosttest.Fix, "the workflow does not allow it"},
			{hosttest.Fixes, "", "no reason is given for it"},
		} {
			if !remote && c.name == "release/here" {
				continue
			}
			given := w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				if !strings.Contains(strings.Join(a.Evidence, "\n"), before) {
					t.Errorf("the agent is told %q and not %q", a.Evidence, before)
				}
				r, err := w.Says(c.name, c.reason)(ctx, a)
				if r.Verdict != engine.Failed || !r.Branch.Refused {
					t.Errorf("%s is not refused: %+v", c.name, r)
				}
				return r, err
			})
			w.StartsAt(c.name, "sto_1", main, given)
			before = "branch \"" + c.name + "\" is refused: " + c.why + "; the default is main, which is preferred, and with a reason these may be chosen: release/*"
			it, err := w.Item("sto_1")
			hosttest.Must(t, err)
			if it.Work == nil || it.Work.Reason != before || it.Branch != nil {
				t.Errorf("%s: %+v on %+v", c.name, it.Work, it.Branch)
			}
		}
		w.Does("sto_1", w.Says(hosttest.Fixes, hosttest.Fix))
		if b := w.BranchOf("sto_1"); b == nil || b.Name != hosttest.Fixes {
			t.Errorf("the story is on %+v", b)
		}
	}
}

func TestARemoteThatDoesNotAnswerRefusesNoBranch(t *testing.T) {
	testutil.Beside(t)
	w := newChooser(t)
	bare := w.Upstream("origin", "main")
	w.Story("sto_1", "child")
	w.Does("sto_1", verdictOf(engine.Passed))
	w.Does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
		s, err := w.Setting(ctx, a)
		hosttest.Must(t, err)
		hosttest.Must(t, os.Rename(bare, bare+".gone"))
		r := engine.Report{Verdict: engine.Passed, Branch: &engine.Chosen{Name: hosttest.Fixes, Reason: hosttest.Fix}}
		hosttest.Must(t, w.Choose(ctx, s, a, &r, time.Now().Add(-factory.Stubborn)))
		if r.Lost == "" || r.Branch != nil || r.Verdict != engine.Cannot {
			t.Errorf("%+v", r)
		}
		hosttest.Must(t, os.Rename(bare+".gone", bare))
		return engine.Report{Verdict: engine.Passed}, nil
	})
}

func TestAChosenBranchIsKeptWhenAnotherProgramTakesTheSessionOver(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, hosttest.Choosing())
	hosttest.Git(t, m.Child, "branch", hosttest.Fixes)
	goOn := m.Paused("sto_chosen")
	m.ServeNext(hosttest.Takes)
	hosttest.Must(t, m.Book.Create("sto_chosen", engine.Created{Title: "a fix", Text: "branch " + hosttest.Fixes + " " + hosttest.Fix, Repository: "child"}, hosttest.Ann))
	m.AtWork("sto_chosen")
	m.HandsOver()
	m.ServeNext(hosttest.Takes)
	goOn()
	m.Once("sto_chosen")
	if b := m.BranchOf("sto_chosen"); b == nil || *b != (engine.Chosen{Name: hosttest.Fixes, Reason: hosttest.Fix}) {
		t.Errorf("the story is on %+v", b)
	}

	wrong := "/wrong/test"
	c := &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: "claude"}, Exited: true, Answer: factory.Answer{Branch: engine.Chosen{Name: hosttest.Fixes, Reason: hosttest.Fix},
		Missed: &wrong, Commands: []string{"/s/test"}, Dir: "/work"}}
	hosttest.Must(t, os.MkdirAll(m.SessionDir(c.Session), 0o755))
	p, err := c.Recorded(m.Base(), &factory.Loans{})
	hosttest.Must(t, err)
	again, err := p.Child(m.Base())
	hosttest.Must(t, err)
	defer again.Log.Close()
	if a := again.Answer; a.Branch != c.Answer.Branch || a.Missed == nil || *a.Missed != wrong || !slices.Equal(a.Commands, c.Answer.Commands) || a.Dir != c.Answer.Dir {
		t.Errorf("%+v", a)
	}
}
