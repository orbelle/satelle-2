package work_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheAgentsWorkOfAnItemRunsAloneAndItsGatesTogether(t *testing.T) {
	hosttest.Virtually(t, func(t *testing.T) {
		w := hosttest.NewTrial(t)
		most := func(kinds ...engine.Kind) int64 {
			var now, top atomic.Int64
			run := w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
				top.Store(max(top.Load(), now.Add(1)))
				time.Sleep(200 * time.Millisecond)
				now.Add(-1)
				return engine.Report{Verdict: engine.Passed}, nil
			})
			done := make(chan struct{})
			for _, kind := range kinds {
				a := engine.Action{Item: "sto_1", Kind: kind, Revision: engine.Revision{ID: "r"}}
				if kind != engine.KindAgent {
					a.Gate = "review"
				}
				go func() {
					run.Run(context.Background(), a)
					done <- struct{}{}
				}()
			}
			for range kinds {
				<-done
			}
			return top.Load()
		}
		if n := most(engine.KindAgent, engine.KindCommand, engine.KindAgent); n != 1 {
			t.Errorf("%d worked in one worktree at once, with an agent among them", n)
		}
		if n := most(engine.KindCommand, engine.KindCold); n != 2 {
			t.Errorf("%d gates ran at once and not 2", n)
		}
	})
}

func TestTheWorktreeDoesNotMoveUnderAGateThatRuns(t *testing.T) {
	testutil.Beside(t)
	for _, first := range []string{"the gate", "the work"} {
		t.Run(first+" is first", func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			p := w.Story("sto_1", "child")
			landed := hosttest.Lands(t, bare, "main", "landed")
			w.Recorded("sto_1")
			work := w.Begin("sto_1", w.Me())
			work.Kind = engine.KindCommand
			gate := work
			gate.Gate = "review"
			asked, answer := filepath.Join(t.TempDir(), "asked"), filepath.Join(t.TempDir(), "answer")
			pack := filepath.Join(t.TempDir(), "pack")
			hosttest.Must(t, os.WriteFile(pack, []byte("#!/bin/sh\n: > '"+asked+"'\nwhile [ ! -e '"+answer+"' ]; do sleep 0.02; done\nexec git-upload-pack \"$@\"\n"), 0o700))
			hosttest.Git(t, w.Child, "config", "remote.origin.uploadpack", pack)

			head := func() string { return p.Commit(t.Context(), "HEAD") }
			judging := make(chan struct{})
			judged, worked := make(chan engine.Report, 1), make(chan engine.Report, 1)
			judge := func() {
				judged <- w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
					close(judging)
					was := head()
					for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
						if now := head(); now != was {
							return engine.Report{Verdict: engine.Failed, Reason: "the worktree went from " + was + " to " + now}, nil
						}
					}
					return engine.Report{Verdict: engine.Passed}, nil
				}).Run(t.Context(), gate)
			}
			do := func() {
				worked <- w.Runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
					return engine.Report{Verdict: engine.Passed, Reason: a.Revision.ID}, nil
				}).Run(t.Context(), work)
			}
			if first == "the gate" {
				hosttest.Write(t, answer, "")
				go judge()
				<-judging
				go do()
			} else {
				go do()
				for end := time.Now().Add(time.Minute); !factory.Exists(asked); time.Sleep(10 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the remote was not asked")
					}
				}
				go judge()
				select {
				case <-judging:
				case <-time.After(500 * time.Millisecond):
				}
				hosttest.Write(t, answer, "")
			}
			if r := <-judged; first == "the gate" && r.Verdict != engine.Passed || first == "the work" && !r.Barred {
				t.Errorf("the gate ended %s: %s", r.Verdict, r.Reason)
			}
			if r := <-worked; r.Verdict != engine.Passed || r.Reason != landed || head() != landed {
				t.Errorf("the work ended %s at %s and not at %s: %s", r.Verdict, head(), landed, r.Reason)
			}
		})
	}
}

func TestAnItemWithNoRevisionYetIsGivenTheOneItIsAt(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Story("sto_1", "child")
	got := ""
	run := w.Runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
		got = a.Revision.ID
		return engine.Report{Verdict: engine.Passed}, nil
	})
	run.Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent})
	if want := w.RevisionOf("sto_1").ID; got != want {
		t.Fatalf("it is told revision %q and not %q", got, want)
	}
}

func TestAnAgentFindsTheWorkThatAKilledAttemptLeft(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	at := w.RevisionOf("sto_1")
	hosttest.Must(t, p.Begin(t.Context(), p.Start(1), at.ID))
	hosttest.Write(t, filepath.Join(p.Dir, "parts/left"), "3\n")
	w.Runner(w.RunCommand).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Visit: 1, Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")})
	r := w.Runner(w.Perform).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
		Attempt: 2, Revision: at, Writes: []string{"parts"}, Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")})
	if r.Verdict != engine.Passed {
		t.Fatalf("%+v", r)
	}
	if got := w.RevisionOf("sto_1").Paths; !slices.Equal(got, []string{"parts/left"}) {
		t.Fatalf("the work that was left is gone: %v", got)
	}
}

func TestAnAgentWhoseFamilyChangedSinceTheAttemptStartedIsNotStarted(t *testing.T) {
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	p := w.Story("sto_1", "child")
	a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Skill: "coder", Step: "code", Visit: 1,
		Attempt: 1, Revision: w.RevisionOf("sto_1"), Writes: []string{"parts"}, Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")}
	attempt := func(from, to string) engine.Report {
		t.Helper()
		who, err := w.Author(t.Context(), a)
		hosttest.Must(t, err)
		a.Session, a.Family = who.Session, who.Family
		if from != to {
			w.Edit(factory.AgentsFile, from, to)
			hosttest.Git(t, w.Root, "commit", "--quiet", "-am", "Another agent")
			w.ApplyNow()
		}
		return w.Runner(w.Perform).Run(t.Context(), a)
	}
	if r := attempt("", ""); r.Verdict != engine.Passed || r.Family != "claude" || r.Session != a.Session {
		t.Fatalf("with nothing changed: %+v", r)
	}
	if r := attempt("coder-model", "newer-model"); r.Verdict != engine.Passed || r.Family != "claude" {
		t.Fatalf("with another model of the same family: %+v", r)
	}
	before := hosttest.Git(t, p.Dir, "rev-parse", "HEAD")
	r := attempt("model = \"newer-model\"\nfamily = \"claude\"", "model = \"newer-model\"\nfamily = \"grok\"")
	if r.Verdict != engine.Cannot || r.Reason != "agent coder was of the model family claude when the attempt started, and is now of grok" {
		t.Fatalf("%+v", r)
	}
	if factory.Exists(w.SessionDir(a.Session)) || hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != before {
		t.Fatal("the session was started")
	}
	if r := attempt("", ""); r.Verdict != engine.Passed || r.Family != "grok" {
		t.Fatalf("the next attempt: %+v", r)
	}
}

func TestAnAuthorWhoseFamilyCannotBeReadIsAnError(t *testing.T) {
	w := hosttest.NewTrial(t)
	a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder"}
	_, err := w.Author(t.Context(), a)
	hosttest.Holds(t, err, factory.ErrNothingApplied.Error())
	w.ApplyNow()
	_, err = w.Author(t.Context(), engine.Action{Agent: "nobody"})
	hosttest.Holds(t, err, "holds no agent nobody")
	hosttest.Write(t, w.Runtime("commits", hosttest.Git(t, w.Root, "rev-parse", "HEAD"), factory.AgentsFile), "broken")
	_, err = w.Author(t.Context(), a)
	hosttest.Holds(t, err, factory.AgentsFile)
}

func TestEveryScriptAndAgentGetsTheNameAndTheCommit(t *testing.T) {
	testutil.Beside(t)
	out := t.TempDir()
	w := hosttest.NewStepped(t, strings.Replace(hosttest.ManySteps, "command = \"small\"", "command = \"tell\"\ngates = [\"review\"]", 1),
		"scripts/tell", "#!/bin/sh\necho $SATELLE_BASE $SATELLE_BASE_COMMIT > "+out+"/step\necho x > own\ngit add own\ngit commit --quiet -m own\n",
		"scripts/small", "#!/bin/sh\n{ echo $SATELLE_BASE $SATELLE_BASE_COMMIT; git diff --name-only $SATELLE_BASE_COMMIT...HEAD; } > "+out+"/gate\n")
	given := func(when, file, want string) {
		t.Helper()
		if got := hosttest.Read(t, out, file); got != want {
			t.Errorf("%s: %q is given and not %q", when, got, want)
		}
	}
	local := hosttest.Git(t, w.Child, "rev-parse", "main")
	w.Story("sto_1", "child")
	w.Does("sto_1", w.RunCommand)
	given("a step without a remote", "step", "main "+local+"\n")
	w.Does("sto_1", w.RunCommand)
	given("a gate without a remote", "gate", "main "+local+"\nown\n")

	bare := w.Upstream("origin", "main")
	one := hosttest.Lands(t, bare, "main", "one")
	w.Story("sto_2", "child")
	w.Does("sto_2", w.RunCommand)
	given("a step", "step", "main "+one+"\n")
	two := hosttest.Lands(t, bare, "main", "two")
	w.Does("sto_2", w.RunCommand)
	given("a gate", "gate", "main "+one+"\nown\n")
	w.Runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
		if name, commit := w.Env(ctx, a, "SATELLE_BASE"), w.Env(ctx, a, "SATELLE_BASE_COMMIT"); name != "main" || commit != two {
			t.Errorf("an agent is given %s at %s and not %s", name, commit, two)
		}
		return engine.Report{Verdict: engine.Passed}, nil
	}).Run(t.Context(), engine.Action{Item: "sto_2", Kind: engine.KindAgent, Visit: 2, Source: hosttest.Git(t, w.Root, "rev-parse", "HEAD")})
}

func pausedLook(t *testing.T, onto, reads string) (looks func(w *hosttest.Trial), goes func()) {
	t.Helper()
	real, err := exec.LookPath("git")
	hosttest.Must(t, err)
	bin, stage := t.TempDir(), t.TempDir()
	hosttest.Write(t, filepath.Join(bin, "git"), "#!/bin/sh\nreal='"+real+"'\nstage='"+stage+"'\npause() {\n\t: > $stage/read\n\twhile [ -e $stage/held ]; do sleep 0.02; done\n}\n"+
		"case \"$*\" in\n*\" rev-parse HEAD "+onto+" \"*) if mv $stage/hold $stage/held 2> /dev/null; then\n\t"+reads+"\n\texit\nfi ;;\nesac\nexec \"$real\" \"$@\"\n")
	hosttest.Must(t, os.Chmod(filepath.Join(bin, "git"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	looked := make(chan error, 1)
	return func(w *hosttest.Trial) {
			w.Seen.Delete("sto_1")
			hosttest.Write(t, filepath.Join(stage, "hold"), "")
			go func() {
				_, err := w.Revision(context.Background(), "sto_1")
				looked <- err
			}()
			for end := time.Now().Add(time.Minute); !factory.Exists(filepath.Join(stage, "read")); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("nobody looks")
				}
			}
		}, func() {
			hosttest.Must(t, os.Remove(filepath.Join(stage, "held")))
			hosttest.Must(t, <-looked)
		}
}

func TestALookThatIsUnderWayDoesNotUndoTheNewBase(t *testing.T) {
	for what, c := range map[string]struct {
		reads string
		steps int
	}{
		"the story moves":              {"\"$real\" \"$@\" | sed 1q\n\tpause\n\t\"$real\" \"$@\" | sed 1d", 1},
		"the step takes the newest in": {"\"$real\" \"$@\"\n\tpause", 3},
	} {
		t.Run(what, func(t *testing.T) {
			looks, goes := pausedLook(t, "refs/satelle/tip/sto_1", c.reads)
			w := hosttest.NewStepped(t, hosttest.ManySteps)
			bare := w.Upstream("origin", "main")
			p := w.Story("sto_1", "child")
			for range c.steps {
				w.Does("sto_1", verdictOf(engine.Passed))
			}
			w.Recorded("sto_1")
			tip := hosttest.Lands(t, bare, "main", "landed")
			a := w.Begin("sto_1", w.Me())
			if c.steps == 1 {
				looks(w)
			}
			worked := make(chan engine.Report, 1)
			started := make(chan struct{})
			go func() {
				worked <- w.Runner(func(ctx context.Context, given engine.Action) (engine.Report, error) {
					if c.steps != 1 {
						if _, err := p.Git(ctx, "reset", "--quiet", "--hard", p.RemoteTip()); err != nil {
							return engine.Report{}, err
						}
						looks(w)
					}
					close(started)
					return engine.Report{Verdict: engine.Passed}, nil
				}).Run(t.Context(), a)
			}()
			var r engine.Report
			if c.steps != 1 {
				<-started
			}
			select {
			case r = <-worked:
				goes()
			case <-time.After(2 * time.Second):
				goes()
				r = <-worked
			}
			if r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			if got := w.RevisionOf("sto_1"); got.ID != tip || got.Base != tip || len(got.Paths) != 0 {
				t.Errorf("the story is at %s with base %s and %v, and not at %s", got.ID, got.Base, got.Paths, tip)
			}
		})
	}
}

func TestALookThatIsUnderWayDoesNotUndoTheBaseThatIsBrought(t *testing.T) {
	for what, reset := range map[string]bool{"with a new revision": true, "with the revision that is here": false} {
		t.Run(what, func(t *testing.T) {
			looks, goes := pausedLook(t, "refs/heads/main", "\"$real\" \"$@\"\n\tpause")
			w := hosttest.NewSmall(t)
			w.ApplyNow()
			w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
			p := w.Story("sto_1", "child")
			old := hosttest.Git(t, w.Child, "rev-parse", "main")
			landed := w.Commit(p, "landed")
			own := w.Commit(p, "own")
			brings := func(id, base string) error {
				return w.Bring(context.Background(), p, engine.Action{Item: "sto_1", Revision: engine.Revision{ID: id, Base: base}})
			}
			if reset {
				hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", landed)
				hosttest.Must(t, brings(landed, landed))
				hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: landed, Base: landed}, hosttest.Ann))
				hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", old)
			} else {
				hosttest.Must(t, brings(own, old))
				hosttest.Must(t, w.Book.Revise("sto_1", engine.Revision{ID: own, Base: old}, hosttest.Ann))
			}
			looks(w)
			brought := make(chan error, 1)
			go func() { brought <- brings(own, landed) }()
			select {
			case err := <-brought:
				goes()
				hosttest.Must(t, err)
			case <-time.After(2 * time.Second):
				goes()
				hosttest.Must(t, <-brought)
			}
			if got := w.RevisionOf("sto_1"); got.ID != own || got.Base != landed || !slices.Equal(got.Paths, []string{"own"}) {
				t.Errorf("the story is at %s with base %s and %v, and not at %s with base %s", got.ID, got.Base, got.Paths, own, landed)
			}
		})
	}
}

func TestAHandoverWhileTheRemoteIsAskedIsNoSilenceOfIt(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.ManySteps)
	hosttest.Git(t, w.Child, "remote", "add", "origin", filepath.Join(t.TempDir(), "gone.git"))
	w.Story("sto_1", "child")
	w.Recorded("sto_1")
	a := w.Begin("sto_1", w.Me())
	w.Share.Handed = true
	r := w.Runner(verdictOf(engine.Passed)).Run(t.Context(), a)
	if r.Verdict != engine.Cannot || r.Reason != factory.ErrHanded.Error() || r.Lost != "" {
		t.Errorf("%+v", r)
	}
}
