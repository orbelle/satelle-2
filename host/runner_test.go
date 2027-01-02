package host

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
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheAgentsWorkOfAnItemRunsAloneAndItsGatesTogether(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		most := func(kinds ...engine.Kind) int64 {
			var now, top atomic.Int64
			run := w.runner(func(context.Context, engine.Action) (engine.Report, error) {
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
	t.Parallel()
	for _, first := range []string{"the gate", "the work"} {
		t.Run(first+" is first", func(t *testing.T) {
			testutil.OnTheRealClock(t, "a git process is held or stopped while it runs")
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			p := w.story("sto_1", "child")
			landed := lands(t, bare, "main", "landed")
			w.recorded("sto_1")
			work := w.begin("sto_1", w.me())
			work.Kind = engine.KindCommand
			gate := work
			gate.Gate = "review"
			asked, answer := filepath.Join(t.TempDir(), "asked"), filepath.Join(t.TempDir(), "answer")
			pack := filepath.Join(t.TempDir(), "pack")
			must(t, os.WriteFile(pack, []byte("#!/bin/sh\n: > '"+asked+"'\nwhile [ ! -e '"+answer+"' ]; do sleep 0.02; done\nexec git-upload-pack \"$@\"\n"), 0o700))
			git(t, w.child, "config", "remote.origin.uploadpack", pack)

			head := func() string { return p.commit(t.Context(), "HEAD") }
			judging := make(chan struct{})
			judged, worked := make(chan engine.Report, 1), make(chan engine.Report, 1)
			judge := func() {
				judged <- w.runner(func(context.Context, engine.Action) (engine.Report, error) {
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
				worked <- w.runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
					return engine.Report{Verdict: engine.Passed, Reason: a.Revision.ID}, nil
				}).Run(t.Context(), work)
			}
			if first == "the gate" {
				write(t, answer, "")
				go judge()
				<-judging
				go do()
			} else {
				go do()
				for end := time.Now().Add(time.Minute); !exists(asked); time.Sleep(10 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the remote was not asked")
					}
				}
				go judge()
				select {
				case <-judging:
				case <-time.After(500 * time.Millisecond):
				}
				write(t, answer, "")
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
	w := newTrial(t)
	w.apply()
	w.story("sto_1", "child")
	got := ""
	run := w.runner(func(_ context.Context, a engine.Action) (engine.Report, error) {
		got = a.Revision.ID
		return engine.Report{Verdict: engine.Passed}, nil
	})
	run.Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent})
	if want := w.revision("sto_1").ID; got != want {
		t.Fatalf("it is told revision %q and not %q", got, want)
	}
}

func TestAnAgentFindsTheWorkThatAKilledAttemptLeft(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		w.apply()
		p := w.story("sto_1", "child")
		at := w.revision("sto_1")
		must(t, p.begin(t.Context(), p.start(1), at.ID))
		write(t, filepath.Join(p.dir, "parts/left"), "3\n")
		w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Visit: 1, Source: git(t, w.Root, "rev-parse", "HEAD")})
		r := w.runner(w.perform).Run(t.Context(), engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Family: "claude", Skill: "coder", Step: "code", Visit: 1,
			Attempt: 2, Revision: at, Writes: []string{"parts"}, Source: git(t, w.Root, "rev-parse", "HEAD")})
		if r.Verdict != engine.Passed {
			t.Fatalf("%+v", r)
		}
		if got := w.revision("sto_1").Paths; !slices.Equal(got, []string{"parts/left"}) {
			t.Fatalf("the work that was left is gone: %v", got)
		}
	})
}

func TestAnAgentWhoseFamilyChangedSinceTheAttemptStartedIsNotStarted(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		w.apply()
		p := w.story("sto_1", "child")
		a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder", Skill: "coder", Step: "code", Visit: 1,
			Attempt: 1, Revision: w.revision("sto_1"), Writes: []string{"parts"}, Source: git(t, w.Root, "rev-parse", "HEAD")}
		attempt := func(from, to string) engine.Report {
			t.Helper()
			who, err := w.author(t.Context(), a)
			must(t, err)
			a.Session, a.Family = who.Session, who.Family
			if from != to {
				w.edit(agentsFile, from, to)
				git(t, w.Root, "commit", "--quiet", "-am", "Another agent")
				w.apply()
			}
			return w.runner(w.perform).Run(t.Context(), a)
		}
		if r := attempt("", ""); r.Verdict != engine.Passed || r.Family != "claude" || r.Session != a.Session {
			t.Fatalf("with nothing changed: %+v", r)
		}
		if r := attempt("coder-model", "newer-model"); r.Verdict != engine.Passed || r.Family != "claude" {
			t.Fatalf("with another model of the same family: %+v", r)
		}
		before := git(t, p.dir, "rev-parse", "HEAD")
		r := attempt("model = \"newer-model\"\nfamily = \"claude\"", "model = \"newer-model\"\nfamily = \"grok\"")
		if r.Verdict != engine.Cannot || r.Reason != "agent coder was of the model family claude when the attempt started, and is now of grok" {
			t.Fatalf("%+v", r)
		}
		if exists(w.sessionDir(a.Session)) || git(t, p.dir, "rev-parse", "HEAD") != before {
			t.Fatal("the session was started")
		}
		if r := attempt("", ""); r.Verdict != engine.Passed || r.Family != "grok" {
			t.Fatalf("the next attempt: %+v", r)
		}
	})
}

func TestAnAuthorWhoseFamilyCannotBeReadIsAnError(t *testing.T) {
	w := newTrial(t)
	a := engine.Action{Item: "sto_1", Kind: engine.KindAgent, Agent: "coder"}
	_, err := w.author(t.Context(), a)
	holds(t, err, errNothingApplied.Error())
	w.apply()
	_, err = w.author(t.Context(), engine.Action{Agent: "nobody"})
	holds(t, err, "holds no agent nobody")
	write(t, w.runtime("commits", git(t, w.Root, "rev-parse", "HEAD"), agentsFile), "broken")
	_, err = w.author(t.Context(), a)
	holds(t, err, agentsFile)
}

func TestEveryScriptAndAgentGetsTheNameAndTheCommit(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		out := t.TempDir()
		w := newStepped(t, strings.Replace(manySteps, "command = \"small\"", "command = \"tell\"\ngates = [\"review\"]", 1),
			"scripts/tell", "#!/bin/sh\necho $SATELLE_BASE $SATELLE_BASE_COMMIT > "+out+"/step\necho x > own\ngit add own\ngit commit --quiet -m own\n",
			"scripts/small", "#!/bin/sh\n{ echo $SATELLE_BASE $SATELLE_BASE_COMMIT; git diff --name-only $SATELLE_BASE_COMMIT...HEAD; } > "+out+"/gate\n")
		given := func(when, file, want string) {
			t.Helper()
			if got := read(t, out, file); got != want {
				t.Errorf("%s: %q is given and not %q", when, got, want)
			}
		}
		local := git(t, w.child, "rev-parse", "main")
		w.story("sto_1", "child")
		w.does("sto_1", w.command)
		given("a step without a remote", "step", "main "+local+"\n")
		w.does("sto_1", w.command)
		given("a gate without a remote", "gate", "main "+local+"\nown\n")

		bare := w.upstream("origin", "main")
		one := lands(t, bare, "main", "one")
		w.story("sto_2", "child")
		w.does("sto_2", w.command)
		given("a step", "step", "main "+one+"\n")
		two := lands(t, bare, "main", "two")
		w.does("sto_2", w.command)
		given("a gate", "gate", "main "+one+"\nown\n")
		w.runner(func(ctx context.Context, a engine.Action) (engine.Report, error) {
			if name, commit := w.env(ctx, a, "SATELLE_BASE"), w.env(ctx, a, "SATELLE_BASE_COMMIT"); name != "main" || commit != two {
				t.Errorf("an agent is given %s at %s and not %s", name, commit, two)
			}
			return engine.Report{Verdict: engine.Passed}, nil
		}).Run(t.Context(), engine.Action{Item: "sto_2", Kind: engine.KindAgent, Visit: 2, Source: git(t, w.Root, "rev-parse", "HEAD")})
	})
}

func pausedLook(t *testing.T, onto, reads string) (looks func(w *trial), goes func()) {
	t.Helper()
	real, err := exec.LookPath("git")
	must(t, err)
	bin, stage := t.TempDir(), t.TempDir()
	write(t, filepath.Join(bin, "git"), "#!/bin/sh\nreal='"+real+"'\nstage='"+stage+"'\npause() {\n\t: > $stage/read\n\twhile [ -e $stage/held ]; do sleep 0.02; done\n}\n"+
		"case \"$*\" in\n*\" rev-parse HEAD "+onto+" \"*) if mv $stage/hold $stage/held 2> /dev/null; then\n\t"+reads+"\n\texit\nfi ;;\nesac\nexec \"$real\" \"$@\"\n")
	must(t, os.Chmod(filepath.Join(bin, "git"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	looked := make(chan error, 1)
	return func(w *trial) {
			w.seen.Delete("sto_1")
			write(t, filepath.Join(stage, "hold"), "")
			go func() {
				_, err := w.Revision(context.Background(), "sto_1")
				looked <- err
			}()
			for end := time.Now().Add(time.Minute); !exists(filepath.Join(stage, "read")); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("nobody looks")
				}
			}
		}, func() {
			must(t, os.Remove(filepath.Join(stage, "held")))
			must(t, <-looked)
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
			testutil.OnTheRealClock(t, "a git process is held or stopped while it runs", testutil.Alone)

			looks, goes := pausedLook(t, "refs/satelle/tip/sto_1", c.reads)
			w := newStepped(t, manySteps)
			bare := w.upstream("origin", "main")
			p := w.story("sto_1", "child")
			for range c.steps {
				w.does("sto_1", verdictOf(engine.Passed))
			}
			w.recorded("sto_1")
			tip := lands(t, bare, "main", "landed")
			a := w.begin("sto_1", w.me())
			if c.steps == 1 {
				looks(w)
			}
			worked := make(chan engine.Report, 1)
			started := make(chan struct{})
			go func() {
				worked <- w.runner(func(ctx context.Context, given engine.Action) (engine.Report, error) {
					if c.steps != 1 {
						if _, err := p.git(ctx, "reset", "--quiet", "--hard", p.remoteTip()); err != nil {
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
			if got := w.revision("sto_1"); got.ID != tip || got.Base != tip || len(got.Paths) != 0 {
				t.Errorf("the story is at %s with base %s and %v, and not at %s", got.ID, got.Base, got.Paths, tip)
			}
		})
	}
}

func TestALookThatIsUnderWayDoesNotUndoTheBaseThatIsBrought(t *testing.T) {
	for what, reset := range map[string]bool{"with a new revision": true, "with the revision that is here": false} {
		t.Run(what, func(t *testing.T) {
			testutil.OnTheRealClock(t, "a git process is held or stopped while it runs", testutil.Alone)

			looks, goes := pausedLook(t, "refs/heads/main", "\"$real\" \"$@\"\n\tpause")
			w := newSmall(t)
			w.apply()
			w.role.know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
			p := w.story("sto_1", "child")
			old := git(t, w.child, "rev-parse", "main")
			landed := w.commit(p, "landed")
			own := w.commit(p, "own")
			brings := func(id, base string) error {
				return w.bring(context.Background(), p, engine.Action{Item: "sto_1", Revision: engine.Revision{ID: id, Base: base}})
			}
			if reset {
				git(t, p.dir, "reset", "--quiet", "--hard", landed)
				must(t, brings(landed, landed))
				must(t, w.Book.Revise("sto_1", engine.Revision{ID: landed, Base: landed}, ann))
				git(t, p.dir, "reset", "--quiet", "--hard", old)
			} else {
				must(t, brings(own, old))
				must(t, w.Book.Revise("sto_1", engine.Revision{ID: own, Base: old}, ann))
			}
			looks(w)
			brought := make(chan error, 1)
			go func() { brought <- brings(own, landed) }()
			select {
			case err := <-brought:
				goes()
				must(t, err)
			case <-time.After(2 * time.Second):
				goes()
				must(t, <-brought)
			}
			if got := w.revision("sto_1"); got.ID != own || got.Base != landed || !slices.Equal(got.Paths, []string{"own"}) {
				t.Errorf("the story is at %s with base %s and %v, and not at %s with base %s", got.ID, got.Base, got.Paths, own, landed)
			}
		})
	}
}

func TestAHandoverWhileTheRemoteIsAskedIsNoSilenceOfIt(t *testing.T) {
	t.Parallel()
	w := newStepped(t, manySteps)
	git(t, w.child, "remote", "add", "origin", filepath.Join(t.TempDir(), "gone.git"))
	w.story("sto_1", "child")
	w.recorded("sto_1")
	a := w.begin("sto_1", w.me())
	w.share.handed = true
	r := w.runner(verdictOf(engine.Passed)).Run(t.Context(), a)
	if r.Verdict != engine.Cannot || r.Reason != errHanded.Error() || r.Lost != "" {
		t.Errorf("%+v", r)
	}
}
