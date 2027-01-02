package work_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestACommitThatAGateStopsStaysOnItsMachineAndItsItemGoesOnOnAnother(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
		"small.toml": strings.Replace(hosttest.Guarded, "command = \"small\"\n", "command = \"small\"\nprime = true\n", 1),
		"rules.toml": hosttest.Cleanly + "secrets = [\"ONE\"]\n",
	}, map[string]string{
		"one":   "cat ../one\n",
		"make":  "echo pw-4711 > hoard.txt\ngit add hoard.txt\ngit commit --quiet -m 'keep pw-4711'\ngit rev-parse HEAD > $stage/made\necho wrote pw-4711 to hoard.txt\n",
		"clean": "test -n \"$ONE\"\necho $SATELLE_REVISION $(git rev-parse HEAD) > $stage/judged\ngrep -q pw- hoard.txt\necho a secret was found\nexit 1\n",
	})
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	hosttest.Write(t, filepath.Join(filepath.Dir(b.Root), "one"), "key-of-the-scanner\n")
	b.Able.Forget(factory.SecretOf("ONE"))
	a.RaiseAt("sto_1")
	a.Until("the story ends", func() bool { return a.Ended("sto_1") })
	made := strings.TrimSpace(hosttest.Read(t, fl.Folder, "made"))
	if got := strings.TrimSpace(hosttest.Read(t, fl.Folder, "judged")); got != made+" "+made {
		t.Errorf("the gate judged %q and not %s", got, made)
	}
	steps := a.Did("sto_1", engine.OpStarted)
	if len(steps) != 2 || steps[0].Worker != "host 2" || steps[1].Step != "mend" || steps[1].Worker != "host 1" {
		t.Errorf("the steps were %+v", steps)
	}
	if hosttest.Has(t, fl.Bare, made) || hosttest.Has(t, a.Child, made) || !hosttest.Has(t, b.Child, made) {
		t.Error("the stopped commit left its machine, or is not kept there")
	}
	first := hosttest.ResultsIn(t, a.Events0(), "sto_1")[0]
	if first.Verdict != engine.Failed || first.Reason != "clean failed: a secret was found" || !slices.Equal(first.BeforePush, []engine.Prejudged{{Gate: "clean", Commit: made, Verdict: engine.Failed, Reason: "a secret was found"}}) {
		t.Errorf("the ledger holds %+v", first)
	}
	for _, e := range a.Events0() {
		if e.Subject == "sto_1" && (strings.Contains(e.Evidence, "pw-4711") || strings.Contains(e.Evidence, "hoard")) {
			t.Errorf("the ledger holds the content of the stopped commit: %s", e.Evidence)
		}
	}
}

func TestACommitIsPushedOnlyWhenItsGatesHavePassed(t *testing.T) {
	testutil.Beside(t)
	const both = "[[workflows.rule]]\nworkflow = \"small\"\n[gates.quick]\ncommand = \"small\"\n[gates.slow]\ncommand = \"slow\"\n"
	flow := strings.Replace(hosttest.Guarded, "\"clean\"", "\"quick\", \"slow\"", 1)
	const slow = "git rev-parse HEAD > $stage/part\nmv $stage/part $stage/judged\nwhile [ ! -e $stage/open ]; do sleep 0.1; done\necho it is clean\n"
	const make = "echo made > made\ngit add made\ngit commit --quiet -m made\n"
	for name, start := range map[string]func(t *testing.T) (m *hosttest.Member, bare, stage, repository, worker string){
		"the prime of two": func(t *testing.T) (*hosttest.Member, string, string, string, string) {
			fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Fleet(2, "", map[string]string{"small.toml": strings.Replace(flow, "command = \"make\"\n", "command = \"make\"\nprime = true\n", 1), "rules.toml": both}, map[string]string{"make": make, "slow": slow})
			return fl.Hosts[0], fl.Bare, fl.Folder, "child", "host 1"
		},
		"a machine that stands by": func(t *testing.T) (*hosttest.Member, string, string, string, string) {
			fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{"small.toml": flow, "rules.toml": both + "secrets = [\"ONE\"]\n"},
				map[string]string{"make": make, "slow": slow, "one": "cat ../one\n"})
			b := fl.Hosts[1]
			hosttest.Write(t, filepath.Join(filepath.Dir(b.Root), "one"), "key-of-the-scanner\n")
			b.Able.Forget(factory.SecretOf("ONE"))
			return fl.Hosts[0], fl.Bare, fl.Folder, "child", "host 2"
		},
		"a machine that is alone": func(t *testing.T) (*hosttest.Member, string, string, string, string) {
			stage := t.TempDir()
			script := "#!/bin/sh\nset -eu\nstage=" + stage + "\n"
			m := hosttest.NewSite(t, cloudtest.Migrated(t)).Lone(map[string]string{"workflows/small.toml": flow, "workflows/rules.toml": both, "scripts/make": script + make, "scripts/slow": script + slow}, factory.Begun{})
			m.Remote("")
			m.ServeNow()
			return m, hosttest.Git(t, m.Root, "remote", "get-url", "origin"), stage, "factory", "host 1"
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			m, bare, stage, repository, worker := start(t)
			hosttest.Must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: repository}, hosttest.Ann))
			m.Until("the second gate judges", func() bool { return factory.Exists(filepath.Join(stage, "judged")) })
			made := strings.TrimSpace(hosttest.Read(t, stage, "judged"))
			if hosttest.Has(t, bare, made) {
				t.Error("the commit was pushed before it was judged")
			}
			if repository == "factory" {
				_, err := m.Try(made)
				hosttest.Holds(t, err, "no gate has judged before the push")
			}
			hosttest.Write(t, filepath.Join(stage, "open"), "")
			m.Until("the story ends", func() bool { return m.Ended("sto_1") })
			if it := m.ItemNow("sto_1"); it.Revision.ID != made || !hosttest.Has(t, bare, made) {
				t.Errorf("the ledger names %s, and %s is not at the remote", it.Revision.ID, made)
			}
			if got := m.Prejudged("sto_1"); !slices.Equal(got, []string{"quick passed: it is so", "slow passed: it is clean"}) {
				t.Errorf("the ledger holds %q", got)
			}
			if first := m.Did("sto_1", engine.OpStarted)[0]; first.Worker != worker {
				t.Errorf("the work was done by %s", first.Worker)
			}
		})
	}
}

func TestACommitOfInterruptedWorkIsNotPushedBeforeItIsJudged(t *testing.T) {
	testutil.Beside(t)
	agents := strings.Replace(hosttest.Coder, "\"coder\"", "\"interrupted-work\"", 1)
	flow := strings.Replace(hosttest.Works, "writes", "before_push = [\"clean\"]\nprime = true\nwrites", 1)
	halves := func(t *testing.T, stage string) string {
		t.Helper()
		model := "interrupted-" + filepath.Base(filepath.Dir(stage))
		hosttest.RunsAs(t, model, "cat > "+stage+"/asked-$$\nif ! grep -q sto_1 "+stage+"/asked-$$; then\n\t:\nelif mv "+stage+"/asked-$$ "+stage+"/prompt && [ ! -e "+stage+"/again ]; then\n\techo half > half\n\ttouch "+stage+"/again\n\texec sleep 300\nelse\n\techo more > more\nfi\n"+
			"echo '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
		return strings.Replace(agents, "interrupted-work", model, 1)
	}
	check := func(t *testing.T, m *hosttest.Member, bare, half string) {
		t.Helper()
		it := m.ItemNow("sto_1")
		if !hosttest.Has(t, bare, it.Revision.ID) || hosttest.Git(t, bare, "ls-tree", "--name-only", it.Revision.ID, "half", "more") != "more" {
			t.Errorf("the remote does not hold the work that was done anew: %+v", it.Revision)
		}
		if hosttest.Has(t, bare, half) {
			t.Error("the remote holds what the stopped agent wrote")
		}
		for _, e := range m.Events0() {
			if strings.Contains(e.Evidence, half) {
				t.Errorf("the ledger names the commit of the stopped agent: %s", e.Evidence)
			}
		}
		if got := m.Prejudged("sto_1"); !slices.Equal(got, []string{"clean passed: it is so"}) {
			t.Errorf("the ledger holds %q", got)
		}
	}
	reopen := func(m *hosttest.Member) {
		hosttest.Must(m.T, m.Close())
		f, err := host.Open(m.Root)
		hosttest.Must(m.T, err)
		m.Factory = f
	}
	stops := func(m *hosttest.Member) (half string) {
		m.Until("the agent has changed the files", func() bool { return factory.Exists(filepath.Join(m.WorkDir("sto_1"), "half")) })
		m.Stop()
		half = hosttest.Git(m.T, m.Child, "rev-parse", "refs/heads/satelle/sto_1")
		if hosttest.Git(m.T, m.Child, "show", half+":half") != "half" {
			m.T.Fatal("the stopped agent left no commit")
		}
		return half
	}
	rules := strings.Replace(hosttest.Cleanly, "command = \"clean\"", "command = \"small\"", 1)
	t.Run("serve is started again", func(t *testing.T) {
		testutil.Beside(t)
		stage := t.TempDir()
		m := hosttest.NewSite(t, cloudtest.Migrated(t)).Lone(map[string]string{"workflows/small.toml": flow, "workflows/rules.toml": rules, "skills/do.md": "Do it.\n", factory.AgentsFile: halves(t, stage)}, factory.Begun{})
		bare := m.Remote("")
		m.ServeNow()
		m.RaiseAt("sto_1")
		half := stops(m)
		reopen(m)
		m.Trial.Starts(factory.Begun{})
		m.ServeNow()
		m.Until("the story ends", func() bool { return m.Ended("sto_1") })
		check(t, m, bare, half)
		if got := hosttest.Read(t, stage, "prompt"); !strings.Contains(got, "/"+half) {
			t.Errorf("the agent is not told of %s:\n%s", half, got)
		}
	})
	t.Run("another machine takes the lead", func(t *testing.T) {
		testutil.Beside(t)
		stage := t.TempDir()
		fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Fleet(2, "", map[string]string{"small.toml": flow, "rules.toml": rules, "../skills/do.md": "Do it.\n", "../agents.toml": halves(t, stage)}, nil)
		a, b := fl.Hosts[0], fl.Hosts[1]
		fl.Able("coder")
		a.RaiseAt("sto_1")
		half := stops(a)
		b.Until("the story ends", func() bool { return b.Ended("sto_1") })
		reopen(a)
		a.ServeNow()
		a.Until("the first machine has followed", func() bool { return a.Ended("sto_1") })
		check(t, b, fl.Bare, half)
	})
	t.Run("a repository gets its git remote later", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewStepped(t, hosttest.Guarded, "workflows/rules.toml", hosttest.Cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\necho it is so\n")
		bare := w.Upstream("origin", "main")
		hosttest.Git(t, w.Child, "remote", "remove", "origin")
		p := w.Story("sto_1", "child")
		commits := func(name string, from *string) work.Runner {
			return func(context.Context, engine.Action) (engine.Report, error) {
				*from = hosttest.Git(t, p.Dir, "rev-parse", "HEAD")
				w.Commit(p, name)
				return engine.Report{Verdict: engine.Passed}, nil
			}
		}
		var began, again string
		half := w.Interrupted("sto_1", commits("half", &began))
		if got := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); got != half {
			t.Fatalf("the branch is at %s", got)
		}
		a := w.Begin("sto_1", w.Me())
		r := w.Runner(commits("more", &again)).Run(t.Context(), a)
		if again != began || r.Verdict != engine.Passed || r.Now == nil {
			t.Fatalf("the next attempt went on from %s and not from %s: %+v", again, began, r)
		}
		hosttest.Must(t, w.Book.Finish(engine.Result{Item: "sto_1", Visit: a.Visit, Attempt: a.Attempt, Revision: a.Revision.ID, After: r.Now, Report: r}, factory.Satelle))
		hosttest.Git(t, w.Child, "remote", "add", "origin", bare)
		w.Publish(t.Context(), "sto_1")
		if !hosttest.Has(t, bare, r.Now.ID) || hosttest.Has(t, bare, half) {
			t.Error("the remote lacks the work that was judged, or holds that which was not")
		}
	})
}

func TestInterruptedWorkThatMakesTheSameCommitAgainGoesOn(t *testing.T) {
	testutil.Beside(t)
	between := func(t *testing.T, w *hosttest.Trial, id, made, bare string) {
		t.Helper()
		w.Publish(t.Context(), id)
		if got := w.Recorded(id).ID; got == made || hosttest.Has(t, bare, made) {
			t.Errorf("%s is in the ledger or at the remote before it was judged", made)
		}
		if got := w.RefsOf("stopped"); got != "" {
			t.Errorf("no gate said failed, and these are stopped: %s", got)
		}
	}
	t.Run("a draft", func(t *testing.T) {
		testutil.Beside(t)
		h := newHanding(t, "child", "workflows/small.toml", strings.Replace(forging, "writes", "before_push = [\"check\"]\nwrites", 1))
		h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
		h.raises("make more.go more")
		for h.Recorded("sto_1"); h.ItemNow("sto_1").Step != "forge"; {
			h.Begin("sto_1", h.Me())
		}
		made := h.Interrupted("sto_1", func(context.Context, engine.Action) (engine.Report, error) {
			return engine.Report{Verdict: engine.Cannot}, nil
		})
		if hosttest.Git(t, h.WorkDir("sto_1"), "log", "-1", "--format=%an", made) != "Ann" {
			t.Fatal("the work did not begin on the draft")
		}
		between(t, h.Trial, "sto_1", made, h.bare)
		r := h.Works(t.Context(), "sto_1", h.asCoder)
		h.Publish(t.Context(), "sto_1")
		take, now := h.take(), h.ItemNow("sto_1").Revision.ID
		if r.Verdict != engine.Passed || !slices.Equal(take.Kept, []string{"lamp.go"}) || !hosttest.Has(t, h.bare, now) || hosttest.Git(t, h.bare, "log", "-1", "--format=%an", take.Commit) != "Ann" {
			t.Errorf("%+v, %+v is taken, and the revision is %s", r, take, now)
		}
	})
	for name, want := range map[string][]string{
		"\"clean\"":             {"clean passed: it is clean"},
		"\"tagged\"":            {"tagged skipped: when tag = strict"},
		"\"clean\", \"tagged\"": {"clean passed: it is clean", "tagged skipped: when tag = strict"},
	} {
		t.Run("a script before "+name, func(t *testing.T) {
			testutil.Beside(t)
			w := hosttest.NewStepped(t, strings.Replace(hosttest.Guarded, "\"clean\"", name, 1), "workflows/rules.toml", hosttest.Cleanly+"[gates.tagged]\ncommand = \"clean\"\nwhen = { tag = \"strict\" }\n",
				"scripts/make", hosttest.SameMade, "scripts/clean", "#!/bin/sh\necho it is clean\n")
			bare := w.Upstream("origin", "main")
			w.Story("sto_1", "child")
			made := w.Interrupted("sto_1", w.RunCommand)
			between(t, w, "sto_1", made, bare)
			if got := w.RefsOf("unjudged"); !strings.HasSuffix(got, "/"+made) {
				t.Errorf("%s is not kept: %q", made, got)
			}
			w.Works(t.Context(), "sto_1", w.RunCommand)
			w.Publish(t.Context(), "sto_1")
			if it := w.ItemNow("sto_1"); it.Revision.ID != made || !hosttest.Has(t, bare, made) || !slices.Equal(w.Prejudged("sto_1"), want) || w.RefsOf("unjudged") != "" {
				t.Errorf("the item is at %s, the ledger holds %q, and %q is kept", it.Revision.ID, w.Prejudged("sto_1"), w.RefsOf("unjudged"))
			}
		})
	}
}

func TestAGateThatCannotJudgeHoldsTheCommitBackAndTheItemSaysWhy(t *testing.T) {
	testutil.Beside(t)
	for name, c := range map[string]struct{ script, limit, stuck, why string }{
		"it says so":         {"[ -e %s/can ] || { echo there is no scanner; exit 75; }\n", "", "stuck = \"blocked\"\n", "clean cannot: there is no scanner"},
		"its script is gone": {"exit 0\n", "", "", "clean cannot: stat "},
		"it takes too long":  {"exec sleep 300\n", "limit = \"1s\"\n", "", "clean cannot: the limit of 1s ran out"},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			stage := t.TempDir()
			w := hosttest.NewStepped(t, strings.Replace(hosttest.Guarded, "before_push", c.stuck+"before_push", 1)+stoppable, "workflows/rules.toml", hosttest.Cleanly+c.limit,
				"scripts/make", hosttest.SameMade, "scripts/clean", "#!/bin/sh\n"+strings.ReplaceAll(c.script, "%s", stage))
			bare := w.Upstream("origin", "main")
			w.Story("sto_1", "child")
			if name == "its script is gone" {
				source, err := w.Source()
				hosttest.Must(t, err)
				at, err := w.Substrate(t.Context(), source)
				hosttest.Must(t, err)
				hosttest.Must(t, os.Remove(factory.ScriptIn(at, "clean")))
			}
			var made string
			said := []engine.Tagging{{Tag: "big", Reason: "it grew"}}
			r := w.Works(t.Context(), "sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
				r, err := w.RunCommand(ctx, a)
				r.Tags = slices.Clone(said)
				made = hosttest.Git(t, w.WorkDir("sto_1"), "rev-parse", "HEAD")
				return r, err
			})
			if !slices.Equal(r.Tags, said) {
				t.Errorf("the report has the tags %v", r.Tags)
			}
			w.Recorded("sto_1")
			w.Begin("sto_1", w.Me())
			w.Publish(t.Context(), "sto_1")
			it := w.ItemNow("sto_1")
			if want := map[bool]string{true: "blocked", false: "first"}[c.stuck != ""]; it.Step != want || it.Revision.ID == made || hosttest.Has(t, bare, made) {
				t.Errorf("the item is at %s with %s, or its commit %s was pushed", it.Step, it.Revision.ID, made)
			}
			now, err := w.Status(t.Context())
			hosttest.Must(t, err)
			if said := fmt.Sprintf("%+v", now); !strings.Contains(said, c.why) {
				t.Errorf("status does not say %q: %s", c.why, said)
			}
			if c.stuck == "" {
				return
			}
			hosttest.Write(t, filepath.Join(stage, "can"), "")
			hosttest.Must(t, w.Book.Move("sto_1", "@prior", "", "the scanner is there", hosttest.Ann))
			w.Works(t.Context(), "sto_1", w.RunCommand)
			w.Publish(t.Context(), "sto_1")
			if it := w.ItemNow("sto_1"); it.Revision.ID != made || !hosttest.Has(t, bare, made) {
				t.Errorf("the same commit does not go on: %+v", it.Revision)
			}
		})
	}
}

func TestASecondTryThatRanOutTellsOfBothAlsoWhenItsCommitIsHeldBack(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, strings.Replace(hosttest.Guarded, "command = \"make\"\n", "command = \"make\"\nno_place = true\n", 1), "workflows/rules.toml", hosttest.Cleanly,
		"scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\necho a secret was found\nexit 1\n")
	p := w.Story("sto_1", "child")
	old := w.Recorded("sto_1").ID
	var made string
	runsOut := func(context.Context, engine.Action) (engine.Report, error) {
		made = w.Commit(p, "made")
		return engine.Report{Verdict: engine.Cannot, Reason: "slow", Overran: true}, nil
	}
	first, half := w.Works(t.Context(), "sto_1", runsOut), made
	if len(first.BeforePush) != 0 || hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != old {
		t.Errorf("the commit of the first try is judged, or the branch is not back: %+v", first)
	}
	w.Works(t.Context(), "sto_1", runsOut)
	due, err := w.Book.Due()
	hosttest.Must(t, err)
	if len(due) != 1 || due[0].To != "mend" || due[0].Reason != "it was tried twice: first slow; then slow; clean failed: a secret was found" {
		t.Errorf("after both this is due: %+v", due)
	}
	if got := w.Prejudged("sto_1"); !slices.Equal(got, []string{"clean failed: a secret was found"}) {
		t.Errorf("the ledger holds %q", got)
	}
	if got := w.RefsOf("stopped"); !strings.HasSuffix(got, "/"+made) || strings.Contains(got, half) && half != made {
		t.Errorf("these commits are stopped: %q", got)
	}
}

func TestALaterCommitWithAStoppedOneInItsHistoryIsHeldBack(t *testing.T) {
	testutil.Beside(t)
	const held = "in its history was held back before a push"
	flow := strings.Replace(hosttest.Guarded, "pass = \"last\"\nfail = \"mend\"", "pass = \"last\"\nfail = \"first\"", 1) + stoppable
	type story struct {
		*hosttest.Trial
		factory.Place
		bare, stage, stopped string
	}
	mends := func(s *story) {
		hosttest.Git(s.T, s.Place.Dir, "reset", "--quiet", "--hard", s.stopped)
		hosttest.Git(s.T, s.Place.Dir, "rm", "--quiet", "secret")
		hosttest.Git(s.T, s.Place.Dir, "commit", "--quiet", "-m", "Take it out")
	}
	for name, c := range map[string]struct {
		flow, when string
		first      func(s *story)
		do         func(s *story)
		why        string
	}{
		"the gate passes on the last commit": {do: mends, why: held},
		"the gate is skipped":                {when: "when = { paths = [\"secret\"] }\n", do: mends, why: held},
		"a step without such a gate":         {flow: strings.Replace(flow, "fail = \"first\"", "fail = \"mend\"", 1), do: mends, why: held},
		"the same files without the history": {do: func(s *story) { s.Commit(s.Place, "other") }},
		"the target branch has it": {first: func(s *story) { hosttest.Git(s.T, s.Child, "push", "--quiet", "origin", s.stopped+":refs/heads/main") }, do: func(s *story) {
			hosttest.Git(s.T, s.Place.Dir, "rm", "--quiet", "secret")
			hosttest.Git(s.T, s.Place.Dir, "commit", "--quiet", "-m", "Take it out")
		}},
		"the gate passes on the stopped commit": {first: func(s *story) { hosttest.Write(s.T, filepath.Join(s.stage, "allowed"), "") }, do: func(s *story) {
			hosttest.Git(s.T, s.Place.Dir, "reset", "--quiet", "--hard", s.stopped)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Beside(t)
			stage := t.TempDir()
			w := hosttest.NewStepped(t, map[bool]string{true: flow, false: c.flow}[c.flow == ""], "workflows/rules.toml", hosttest.Cleanly+c.when, "scripts/make", "#!/bin/sh\n",
				"scripts/clean", "#!/bin/sh\n[ ! -e secret ] || [ -e "+stage+"/allowed ] || { echo a secret; exit 1; }\n")
			s := &story{Trial: w, bare: w.Upstream("origin", "main"), stage: stage}
			s.Place = w.Story("sto_1", "child")
			passes := func(do func()) engine.Report {
				return w.Works(t.Context(), "sto_1", func(context.Context, engine.Action) (engine.Report, error) {
					do()
					return engine.Report{Verdict: engine.Passed}, nil
				})
			}
			if r := passes(func() { s.stopped = w.Commit(s.Place, "secret") }); r.Verdict != engine.Failed || r.Reason != "clean failed: a secret" {
				t.Fatalf("%+v", r)
			}
			if got := hosttest.Git(t, s.Place.Dir, "rev-parse", "HEAD"); got == s.stopped {
				t.Error("the stopped commit is still on the branch")
			}
			if c.first != nil {
				c.first(s)
			}
			var last string
			r := passes(func() { c.do(s); last = hosttest.Git(t, s.Place.Dir, "rev-parse", "HEAD") })
			w.Publish(t.Context(), "sto_1")
			if c.why != "" {
				if r.Verdict != engine.Failed || !strings.Contains(r.Reason, s.stopped+" "+c.why) || hosttest.Has(t, s.bare, last) || hosttest.Has(t, s.bare, s.stopped) {
					t.Errorf("it is not held back: %+v", r)
				}
				return
			}
			if r.Verdict != engine.Passed || w.ItemNow("sto_1").Revision.ID != last || !hosttest.Has(t, s.bare, last) {
				t.Errorf("it is held back: %+v", r)
			}
			if name == "the gate passes on the stopped commit" && w.RefsOf("stopped") != "" {
				t.Errorf("it is still marked as stopped: %s", w.RefsOf("stopped"))
			}
		})
	}
	t.Run("what a person does with it", func(t *testing.T) {
		testutil.Beside(t)
		w := hosttest.NewStepped(t, strings.Replace(flow, "fail = \"first\"", "fail = \"blocked\"", 1), "workflows/rules.toml", hosttest.Cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\nexit 1\n")
		p := w.Story("sto_1", "factory")
		var stopped string
		w.Works(t.Context(), "sto_1", func(context.Context, engine.Action) (engine.Report, error) {
			stopped = w.Commit(p, "secret")
			return engine.Report{Verdict: engine.Passed}, nil
		})
		w.Begin("sto_1", w.Me())
		before := w.ItemNow("sto_1")
		hosttest.Git(t, p.Dir, "reset", "--quiet", "--hard", stopped)
		byHand := w.Commit(p, "more")
		if got := w.Recorded("sto_1").ID; before.Step != "blocked" || got != before.Revision.ID {
			t.Errorf("a commit made by hand at %s counts: %s", before.Step, got)
		}
		for _, commit := range []string{stopped, byHand} {
			_, err := w.Try(commit)
			hosttest.Holds(t, err, held)
		}
	})
}

func TestAWorktreeIsNotResetUnderAnotherScriptOfItsItem(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.Guarded, "workflows/rules.toml", hosttest.Cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\nexit 1\n")
	p := w.Story("sto_1", "child")
	old := w.Recorded("sto_1").ID
	made, stands := make(chan string, 1), make(chan struct{})
	step := w.Begin("sto_1", w.Me())
	other := step
	other.Gate, other.Command = "other", "small"
	over := make(chan engine.Report, 1)
	go func() {
		over <- w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
			made <- w.Commit(p, "made")
			<-stands
			return engine.Report{Verdict: engine.Passed}, nil
		}).Run(t.Context(), step)
	}()
	commit := <-made
	other.Revision = engine.Revision{ID: commit}
	w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
		found, _ := w.Turns.Load("sto_1")
		files := &found.(*work.Turn).Files
		close(stands)
		(&hosttest.Member{Trial: w}).Until("the reset waits for the script", func() bool {
			if hosttest.TryRLock(files) {
				files.RUnlock()
				return false
			}
			return true
		})
		if got := hosttest.Git(t, p.Dir, "rev-parse", "HEAD"); got != commit || !factory.Exists(filepath.Join(p.Dir, "made")) {
			t.Errorf("the files of a script that runs were taken away: the worktree is at %s", got)
		}
		return engine.Report{Verdict: engine.Passed}, nil
	}).Run(t.Context(), other)
	if r := <-over; r.Verdict != engine.Failed || hosttest.Git(t, p.Dir, "rev-parse", "HEAD") != old {
		t.Errorf("the worktree is not back at %s: %+v", old, r)
	}
}

func TestTheFilesOfAnItemWithNoRepositoryAreSentOnlyWhenItsGatesHavePassed(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewStepped(t, hosttest.Guarded, "workflows/rules.toml", hosttest.Cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\nif grep -q pw- paper; then echo a secret was found; exit 1; fi\necho it is so\n")
	w.Published()
	bare := hosttest.Git(t, w.Root, "remote", "get-url", "origin")
	runs := func(ctx context.Context, id, text string, then func()) engine.Report {
		t.Helper()
		w.Recorded(id)
		a := w.Begin(id, w.Me())
		for !a.Works() {
			a = w.Begin(id, w.Me())
		}
		a.Worker = factory.Worker
		r := share.Spread{F: w.Factory.Factory.Factory, Local: w.Runner(func(context.Context, engine.Action) (engine.Report, error) {
			hosttest.Write(t, filepath.Join(w.WorkDir(id), "paper"), text)
			then()
			return engine.Report{Verdict: engine.Passed}, nil
		})}.Run(ctx, a)
		if ctx.Err() != nil {
			hosttest.Must(t, w.Book.Lapse(id, w.Me(), "stopped", factory.Satelle))
			return r
		}
		now, err := w.After(t.Context(), a, r)
		hosttest.Must(t, err)
		hosttest.Must(t, w.Book.Finish(engine.Result{Item: id, Visit: a.Visit, Attempt: a.Attempt, Revision: a.Revision.ID, After: &now, Report: r}, factory.Satelle))
		return r
	}
	kept := func(p factory.Place, refs string) []string {
		return strings.Fields(hosttest.Git(t, p.GitDir, "for-each-ref", "--format=%(refname)", refs+p.ID+"/"))
	}
	sent := func(id string) string { return hosttest.Git(t, bare, "for-each-ref", "refs/heads/satelle/"+id+".*") }
	p := w.Story("sto_1", "")
	paper := filepath.Join(p.Dir, "paper")
	ctx, stop := context.WithCancel(t.Context())
	runs(ctx, "sto_1", "half\n", stop)
	if w.Recorded("sto_1"); factory.Exists(paper) || len(kept(p, factory.UnjudgedRefs)) != 1 {
		t.Errorf("what a stopped step wrote stays in the folder, or is not kept: %q", kept(p, factory.UnjudgedRefs))
	}
	for _, why := range []string{"clean failed: a secret was found", "were held back before a push"} {
		if r := runs(t.Context(), "sto_1", "pw-4711\n", func() {}); r.Verdict != engine.Failed || !strings.Contains(r.Reason, why) {
			t.Errorf("the files are not held back with %q: %+v", why, r)
		}
		if factory.Exists(paper) || len(kept(p, factory.StoppedRefs)) != 1 || sent("sto_1") != "" {
			t.Errorf("the stopped files stay in the folder, are not kept as %q, or are at the remote: %q", kept(p, factory.StoppedRefs), sent("sto_1"))
		}
	}
	other := w.Story("sto_2", "")
	r := runs(t.Context(), "sto_2", "fine\n", func() {})
	if r.Verdict != engine.Passed || r.Now == nil || !strings.Contains(sent("sto_2"), factory.Shared("sto_2", r.Now.ID)) || hosttest.Read(t, other.Dir, "paper") != "fine\n" {
		t.Errorf("files that passed are not at the remote: %+v, %q", r, sent("sto_2"))
	}
	if got := w.Prejudged("sto_2"); !slices.Equal(got, []string{"clean passed: it is so"}) {
		t.Errorf("the ledger holds %q", got)
	}
}

func TestACommitWhoseGateCannotReadItsSecretIsSetAsideAndTheStepWaits(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, map[string]string{
		factory.ConfigFile:     hosttest.HasOne,
		"workflows/small.toml": hosttest.Guarded,
		"workflows/rules.toml": hosttest.Cleanly + "secrets = [\"ONE\"]\n",
		"scripts/one":          "#!/bin/sh\n" + hosttest.ReadsOne,
		"scripts/make":         hosttest.SameMade + "cd \"$SATELLE_FACTORY/..\"\n[ -e gone ] || mv one gone\n",
		"scripts/clean":        "#!/bin/sh\ntest -n \"$ONE\"\necho it is clean\n",
	})
	bare := m.Upstream("origin", "main")
	hosttest.Write(t, m.VaultOne(), "a-value-of-one-4716\n")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Waits("sto_1", factory.Nobody+hosttest.NoOne)
	m.Publish(t.Context(), "sto_1")
	_, made, _ := strings.Cut(strings.TrimPrefix(m.RefsOf("unjudged"), factory.UnjudgedRefs+"sto_1/"), "/")
	if it := m.ItemNow("sto_1"); made == "" || it.Step != "first" || it.Revision.ID == made || hosttest.Has(t, bare, made) {
		t.Errorf("%q is set aside, the item is at %s with %s, or the commit was pushed", made, it.Step, it.Revision.ID)
	}
	if lapsed := m.Did("sto_1", engine.OpLapsed); len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, "clean cannot: secret ONE cannot be read") || len(m.Did("sto_1", engine.OpFinished)) != 0 {
		t.Errorf("the step ended as %+v", lapsed)
	}
	hosttest.Write(t, m.VaultOne(), "a-value-of-one-4716\n")
	hosttest.Ages(&m.Able, factory.SecretOf("ONE"))
	m.Until("the story ends", func() bool { return m.Ended("sto_1") })
	m.Publish(t.Context(), "sto_1")
	if it := m.ItemNow("sto_1"); it.Revision.ID != made || !hosttest.Has(t, bare, made) || m.RefsOf("unjudged") != "" || !slices.Equal(m.Prejudged("sto_1"), []string{"clean passed: it is clean"}) {
		t.Errorf("the item is at %s and not at %s, or was not judged: %q", it.Revision.ID, made, m.Prejudged("sto_1"))
	}
}
