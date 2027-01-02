package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	guarded  = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"make\"\nbefore_push = [\"clean\"]\npass = \"last\"\nfail = \"mend\"\n[steps.mend]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n"
	cleanly  = "[[workflows.rule]]\nworkflow = \"small\"\n[gates.clean]\ncommand = \"clean\"\n"
	sameMade = "#!/bin/sh\nset -e\necho made > made\ngit add made\nGIT_AUTHOR_DATE=2026-01-02T03:04:05Z GIT_COMMITTER_DATE=2026-01-02T03:04:05Z git commit --quiet -m made\n"
)

func resultsIn(t *testing.T, events []ledger.Event, id string) (found []engine.Result) {
	t.Helper()
	for _, e := range events {
		if e.Subject == id && e.Operation == engine.OpFinished {
			var r engine.Result
			must(t, json.Unmarshal([]byte(e.Evidence), &r))
			found = append(found, r)
		}
	}
	return found
}

func (w *trial) prejudged(id string) (verdicts []string) {
	w.t.Helper()
	events, err := w.store.Read(0)
	must(w.t, err)
	for _, r := range resultsIn(w.t, events, id) {
		for _, p := range r.BeforePush {
			verdicts = append(verdicts, p.String())
		}
	}
	return verdicts
}

func has(t *testing.T, repository, commit string) bool {
	t.Helper()
	return tree{dir: repository}.commit(t.Context(), commit) != ""
}

func (w *trial) refsOf(kind string) string {
	w.t.Helper()
	return git(w.t, w.child, "for-each-ref", "--format=%(refname)", "refs/satelle/"+kind+"/")
}

func (w *trial) works(ctx context.Context, id string, do runner) engine.Report {
	w.t.Helper()
	w.recorded(id)
	a := w.begin(id, w.me())
	for !a.Works() {
		a = w.begin(id, w.me())
	}
	r := w.runner(do).Run(ctx, a)
	if ctx.Err() != nil {
		must(w.t, w.Book.Lapse(id, w.me(), "stopped", satelle))
		return r
	}
	now, err := w.after(w.t.Context(), a, r)
	must(w.t, err)
	must(w.t, w.Book.Finish(engine.Result{Item: id, Visit: a.Visit, Gate: a.Gate, Part: a.Part, Attempt: a.Attempt, Revision: a.Revision.ID, After: &now, Report: r}, satelle))
	return r
}

func (w *trial) interrupted(id string, do runner) (made string) {
	w.t.Helper()
	ctx, stop := context.WithCancel(w.t.Context())
	w.works(ctx, id, func(ctx context.Context, a engine.Action) (engine.Report, error) {
		r, err := do(ctx, a)
		made = git(w.t, w.workDir(id), "rev-parse", "HEAD")
		stop()
		return r, err
	})
	return made
}

func (w *trial) itemNow(id string) engine.Item {
	w.t.Helper()
	it, err := w.item(id)
	must(w.t, err)
	return it
}

func TestACommitThatAGateStopsStaysOnItsMachineAndItsItemGoesOnOnAnother(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{
			"small.toml": strings.Replace(guarded, "command = \"small\"\n", "command = \"small\"\nprime = true\n", 1),
			"rules.toml": cleanly + "secrets = [\"ONE\"]\n",
		}, map[string]string{
			"one":   "cat ../one\n",
			"make":  "echo pw-4711 > hoard.txt\ngit add hoard.txt\ngit commit --quiet -m 'keep pw-4711'\ngit rev-parse HEAD > $stage/made\necho wrote pw-4711 to hoard.txt\n",
			"clean": "test -n \"$ONE\"\necho $SATELLE_REVISION $(git rev-parse HEAD) > $stage/judged\ngrep -q pw- hoard.txt\necho a secret was found\nexit 1\n",
		})
		a, b := fl.hosts[0], fl.hosts[1]
		fl.ready()
		write(t, filepath.Join(filepath.Dir(b.Root), "one"), "key-of-the-scanner\n")
		b.able.forget(secretOf("ONE"))
		a.raise("sto_1")
		a.until("the story ends", func() bool { return a.ended("sto_1") })
		made := strings.TrimSpace(read(t, fl.stage, "made"))
		if got := strings.TrimSpace(read(t, fl.stage, "judged")); got != made+" "+made {
			t.Errorf("the gate judged %q and not %s", got, made)
		}
		steps := a.did("sto_1", engine.OpStarted)
		if len(steps) != 2 || steps[0].Worker != "host 2" || steps[1].Step != "mend" || steps[1].Worker != "host 1" {
			t.Errorf("the steps were %+v", steps)
		}
		if has(t, fl.bare, made) || has(t, a.child, made) || !has(t, b.child, made) {
			t.Error("the stopped commit left its machine, or is not kept there")
		}
		first := resultsIn(t, a.events0(), "sto_1")[0]
		if first.Verdict != engine.Failed || first.Reason != "clean failed: a secret was found" || !slices.Equal(first.BeforePush, []engine.Prejudged{{Gate: "clean", Commit: made, Verdict: engine.Failed, Reason: "a secret was found"}}) {
			t.Errorf("the ledger holds %+v", first)
		}
		for _, e := range a.events0() {
			if e.Subject == "sto_1" && (strings.Contains(e.Evidence, "pw-4711") || strings.Contains(e.Evidence, "hoard")) {
				t.Errorf("the ledger holds the content of the stopped commit: %s", e.Evidence)
			}
		}
	})
}

func TestACommitIsPushedOnlyWhenItsGatesHavePassed(t *testing.T) {
	t.Parallel()
	const both = "[[workflows.rule]]\nworkflow = \"small\"\n[gates.quick]\ncommand = \"small\"\n[gates.slow]\ncommand = \"slow\"\n"
	flow := strings.Replace(guarded, "\"clean\"", "\"quick\", \"slow\"", 1)
	slow := "git rev-parse HEAD > $stage/part\nmv $stage/part $stage/judged\n" + awaits("$stage/open") + "echo it is clean\n"
	const make = "echo made > made\ngit add made\ngit commit --quiet -m made\n"
	for name, start := range map[string]func(t *testing.T) (m *member, bare, stage, repository, worker string){
		"the prime of two": func(t *testing.T) (*member, string, string, string, string) {
			fl := memorySite(t).fleet(2, "", map[string]string{"small.toml": strings.Replace(flow, "command = \"make\"\n", "command = \"make\"\nprime = true\n", 1), "rules.toml": both}, map[string]string{"make": make, "slow": slow})
			return fl.hosts[0], fl.bare, fl.stage, "child", "host 1"
		},
		"a machine that stands by": func(t *testing.T) (*member, string, string, string, string) {
			fl := memorySite(t).fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n", map[string]string{"small.toml": flow, "rules.toml": both + "secrets = [\"ONE\"]\n"},
				map[string]string{"make": make, "slow": slow, "one": "cat ../one\n"})
			b := fl.hosts[1]
			write(t, filepath.Join(filepath.Dir(b.Root), "one"), "key-of-the-scanner\n")
			b.able.forget(secretOf("ONE"))
			return fl.hosts[0], fl.bare, fl.stage, "child", "host 2"
		},
		"a machine that is alone": func(t *testing.T) (*member, string, string, string, string) {
			stage := t.TempDir()
			script := "#!/bin/sh\nset -eu\nstage=" + stage + "\n"
			m := memorySite(t).lone(map[string]string{"workflows/small.toml": flow, "workflows/rules.toml": both, "scripts/make": script + make, "scripts/slow": script + slow}, begun{})
			m.remote("")
			m.serve()
			return m, git(t, m.Root, "remote", "get-url", "origin"), stage, "factory", "host 1"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				m, bare, stage, repository, worker := start(t)
				must(t, m.Book.Create("sto_1", engine.Created{Title: "one", Repository: repository}, ann))
				m.until("the second gate judges", func() bool { return exists(filepath.Join(stage, "judged")) })
				made := strings.TrimSpace(read(t, stage, "judged"))
				if has(t, bare, made) {
					t.Error("the commit was pushed before it was judged")
				}
				if repository == "factory" {
					_, err := m.try(made)
					holds(t, err, "no gate has judged before the push")
				}
				write(t, filepath.Join(stage, "open"), "")
				m.until("the story ends", func() bool { return m.ended("sto_1") })
				if it := m.itemNow("sto_1"); it.Revision.ID != made || !has(t, bare, made) {
					t.Errorf("the ledger names %s, and %s is not at the remote", it.Revision.ID, made)
				}
				if got := m.prejudged("sto_1"); !slices.Equal(got, []string{"quick passed: it is so", "slow passed: it is clean"}) {
					t.Errorf("the ledger holds %q", got)
				}
				if first := m.did("sto_1", engine.OpStarted)[0]; first.Worker != worker {
					t.Errorf("the work was done by %s", first.Worker)
				}
			})
		})
	}
}

func TestACommitOfInterruptedWorkIsNotPushedBeforeItIsJudged(t *testing.T) {
	t.Parallel()
	agents := strings.Replace(coder, "\"coder\"", "\"interrupted-work\"", 1)
	flow := strings.Replace(works, "writes", "before_push = [\"clean\"]\nprime = true\nwrites", 1)
	halves := func(t *testing.T, stage string) string {
		t.Helper()
		model := "interrupted-" + filepath.Base(filepath.Dir(stage))
		runsAs(t, model, "cat > "+stage+"/asked-$$\nif ! grep -q sto_1 "+stage+"/asked-$$; then\n\t:\nelif mv "+stage+"/asked-$$ "+stage+"/prompt && [ ! -e "+stage+"/again ]; then\n\techo half > half\n\ttouch "+stage+"/again\n"+hangs+"else\n\techo more > more\nfi\n"+
			"echo '{\"type\":\"result\",\"is_error\":false,\"structured_output\":{\"verdict\":\"passed\",\"reason\":\"ok\"}}'\n")
		return strings.Replace(agents, "interrupted-work", model, 1)
	}
	check := func(t *testing.T, m *member, bare, half string) {
		t.Helper()
		it := m.itemNow("sto_1")
		if !has(t, bare, it.Revision.ID) || git(t, bare, "ls-tree", "--name-only", it.Revision.ID, "half", "more") != "more" {
			t.Errorf("the remote does not hold the work that was done anew: %+v", it.Revision)
		}
		if has(t, bare, half) {
			t.Error("the remote holds what the stopped agent wrote")
		}
		for _, e := range m.events0() {
			if strings.Contains(e.Evidence, half) {
				t.Errorf("the ledger names the commit of the stopped agent: %s", e.Evidence)
			}
		}
		if got := m.prejudged("sto_1"); !slices.Equal(got, []string{"clean passed: it is so"}) {
			t.Errorf("the ledger holds %q", got)
		}
	}
	reopen := func(m *member) {
		must(m.t, m.Close())
		f, err := Open(m.Root)
		must(m.t, err)
		m.Factory = f
	}
	stops := func(m *member) (half string) {
		m.until("the agent has changed the files", func() bool { return exists(filepath.Join(m.workDir("sto_1"), "half")) })
		m.stop()
		half = git(m.t, m.child, "rev-parse", "refs/heads/satelle/sto_1")
		if git(m.t, m.child, "show", half+":half") != "half" {
			m.t.Fatal("the stopped agent left no commit")
		}
		return half
	}
	rules := strings.Replace(cleanly, "command = \"clean\"", "command = \"small\"", 1)
	t.Run("serve is started again", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			stage := t.TempDir()
			m := memorySite(t).lone(map[string]string{"workflows/small.toml": flow, "workflows/rules.toml": rules, "skills/do.md": "Do it.\n", agentsFile: halves(t, stage)}, begun{})
			bare := m.remote("")
			m.serve()
			m.raise("sto_1")
			half := stops(m)
			reopen(m)
			m.trial.starts(begun{})
			m.serve()
			m.until("the story ends", func() bool { return m.ended("sto_1") })
			check(t, m, bare, half)
			if got := read(t, stage, "prompt"); !strings.Contains(got, "/"+half) {
				t.Errorf("the agent is not told of %s:\n%s", half, got)
			}
		})
	})
	t.Run("another machine takes the lead", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			stage := t.TempDir()
			fl := memorySite(t).fleet(2, "", map[string]string{"small.toml": flow, "rules.toml": rules, "../skills/do.md": "Do it.\n", "../agents.toml": halves(t, stage)}, nil)
			a, b := fl.hosts[0], fl.hosts[1]
			fl.able("coder")
			a.raise("sto_1")
			half := stops(a)
			b.until("the story ends", func() bool { return b.ended("sto_1") })
			reopen(a)
			a.serve()
			a.until("the first machine has followed", func() bool { return a.ended("sto_1") })
			check(t, b, fl.bare, half)
		})
	})
	t.Run("a repository gets its git remote later", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			w := newStepped(t, guarded, "workflows/rules.toml", cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\necho it is so\n")
			bare := w.upstream("origin", "main")
			git(t, w.child, "remote", "remove", "origin")
			p := w.story("sto_1", "child")
			commits := func(name string, from *string) runner {
				return func(context.Context, engine.Action) (engine.Report, error) {
					*from = git(t, p.dir, "rev-parse", "HEAD")
					w.commit(p, name)
					return engine.Report{Verdict: engine.Passed}, nil
				}
			}
			var began, again string
			half := w.interrupted("sto_1", commits("half", &began))
			if got := git(t, p.dir, "rev-parse", "HEAD"); got != half {
				t.Fatalf("the branch is at %s", got)
			}
			a := w.begin("sto_1", w.me())
			r := w.runner(commits("more", &again)).Run(t.Context(), a)
			if again != began || r.Verdict != engine.Passed || r.Now == nil {
				t.Fatalf("the next attempt went on from %s and not from %s: %+v", again, began, r)
			}
			must(t, w.Book.Finish(engine.Result{Item: "sto_1", Visit: a.Visit, Attempt: a.Attempt, Revision: a.Revision.ID, After: r.Now, Report: r}, satelle))
			git(t, w.child, "remote", "add", "origin", bare)
			w.publish(t.Context(), "sto_1")
			if !has(t, bare, r.Now.ID) || has(t, bare, half) {
				t.Error("the remote lacks the work that was judged, or holds that which was not")
			}
		})
	})
}

func TestInterruptedWorkThatMakesTheSameCommitAgainGoesOn(t *testing.T) {
	t.Parallel()
	between := func(t *testing.T, w *trial, id, made, bare string) {
		t.Helper()
		w.publish(t.Context(), id)
		if got := w.recorded(id).ID; got == made || has(t, bare, made) {
			t.Errorf("%s is in the ledger or at the remote before it was judged", made)
		}
		if got := w.refsOf("stopped"); got != "" {
			t.Errorf("no gate said failed, and these are stopped: %s", got)
		}
	}
	t.Run("a draft", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			h := newHanding(t, "child", "workflows/small.toml", strings.Replace(forging, "writes", "before_push = [\"check\"]\nwrites", 1))
			h.asks(h.pushes("Ann", map[string]string{"lamp.go": "lamp\n"}))
			h.raises("make more.go more")
			for h.recorded("sto_1"); h.itemNow("sto_1").Step != "forge"; {
				h.begin("sto_1", h.me())
			}
			made := h.interrupted("sto_1", func(context.Context, engine.Action) (engine.Report, error) {
				return engine.Report{Verdict: engine.Cannot}, nil
			})
			if git(t, h.workDir("sto_1"), "log", "-1", "--format=%an", made) != "Ann" {
				t.Fatal("the work did not begin on the draft")
			}
			between(t, h.trial, "sto_1", made, h.bare)
			r := h.works(t.Context(), "sto_1", h.asCoder)
			h.publish(t.Context(), "sto_1")
			take, now := h.take(), h.itemNow("sto_1").Revision.ID
			if r.Verdict != engine.Passed || !slices.Equal(take.Kept, []string{"lamp.go"}) || !has(t, h.bare, now) || git(t, h.bare, "log", "-1", "--format=%an", take.Commit) != "Ann" {
				t.Errorf("%+v, %+v is taken, and the revision is %s", r, take, now)
			}
		})
	})
	for name, want := range map[string][]string{
		"\"clean\"":             {"clean passed: it is clean"},
		"\"tagged\"":            {"tagged skipped: when tag = strict"},
		"\"clean\", \"tagged\"": {"clean passed: it is clean", "tagged skipped: when tag = strict"},
	} {
		t.Run("a script before "+name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				w := newStepped(t, strings.Replace(guarded, "\"clean\"", name, 1), "workflows/rules.toml", cleanly+"[gates.tagged]\ncommand = \"clean\"\nwhen = { tag = \"strict\" }\n",
					"scripts/make", sameMade, "scripts/clean", "#!/bin/sh\necho it is clean\n")
				bare := w.upstream("origin", "main")
				w.story("sto_1", "child")
				made := w.interrupted("sto_1", w.command)
				between(t, w, "sto_1", made, bare)
				if got := w.refsOf("unjudged"); !strings.HasSuffix(got, "/"+made) {
					t.Errorf("%s is not kept: %q", made, got)
				}
				w.works(t.Context(), "sto_1", w.command)
				w.publish(t.Context(), "sto_1")
				if it := w.itemNow("sto_1"); it.Revision.ID != made || !has(t, bare, made) || !slices.Equal(w.prejudged("sto_1"), want) || w.refsOf("unjudged") != "" {
					t.Errorf("the item is at %s, the ledger holds %q, and %q is kept", it.Revision.ID, w.prejudged("sto_1"), w.refsOf("unjudged"))
				}
			})
		})
	}
}

func TestAGateThatCannotJudgeHoldsTheCommitBackAndTheItemSaysWhy(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ script, limit, stuck, why string }{
		"it says so":         {"[ -e %s/can ] || { echo there is no scanner; exit 75; }\n", "", "stuck = \"blocked\"\n", "clean cannot: there is no scanner"},
		"its script is gone": {"exit 0\n", "", "", "clean cannot: stat "},
		"it takes too long":  {hangs, "limit = \"1s\"\n", "", "clean cannot: the limit of 1s ran out"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				stage := t.TempDir()
				w := newStepped(t, strings.Replace(guarded, "before_push", c.stuck+"before_push", 1)+stoppable, "workflows/rules.toml", cleanly+c.limit,
					"scripts/make", sameMade, "scripts/clean", "#!/bin/sh\n"+strings.ReplaceAll(c.script, "%s", stage))
				bare := w.upstream("origin", "main")
				w.story("sto_1", "child")
				if name == "its script is gone" {
					source, err := w.source()
					must(t, err)
					at, err := w.substrate(t.Context(), source)
					must(t, err)
					must(t, os.Remove(scriptIn(at, "clean")))
				}
				var made string
				said := []engine.Tagging{{Tag: "big", Reason: "it grew"}}
				r := w.works(t.Context(), "sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
					r, err := w.command(ctx, a)
					r.Tags = slices.Clone(said)
					made = git(t, w.workDir("sto_1"), "rev-parse", "HEAD")
					return r, err
				})
				if !slices.Equal(r.Tags, said) {
					t.Errorf("the report has the tags %v", r.Tags)
				}
				w.recorded("sto_1")
				w.begin("sto_1", w.me())
				w.publish(t.Context(), "sto_1")
				it := w.itemNow("sto_1")
				if want := map[bool]string{true: "blocked", false: "first"}[c.stuck != ""]; it.Step != want || it.Revision.ID == made || has(t, bare, made) {
					t.Errorf("the item is at %s with %s, or its commit %s was pushed", it.Step, it.Revision.ID, made)
				}
				now, err := w.Status(t.Context())
				must(t, err)
				if said := fmt.Sprintf("%+v", now); !strings.Contains(said, c.why) {
					t.Errorf("status does not say %q: %s", c.why, said)
				}
				if c.stuck == "" {
					return
				}
				write(t, filepath.Join(stage, "can"), "")
				must(t, w.Book.Move("sto_1", "@prior", "", "the scanner is there", ann))
				w.works(t.Context(), "sto_1", w.command)
				w.publish(t.Context(), "sto_1")
				if it := w.itemNow("sto_1"); it.Revision.ID != made || !has(t, bare, made) {
					t.Errorf("the same commit does not go on: %+v", it.Revision)
				}
			})
		})
	}
}

func TestASecondTryThatRanOutTellsOfBothAlsoWhenItsCommitIsHeldBack(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newStepped(t, strings.Replace(guarded, "command = \"make\"\n", "command = \"make\"\nno_place = true\n", 1), "workflows/rules.toml", cleanly,
			"scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\necho a secret was found\nexit 1\n")
		p := w.story("sto_1", "child")
		old := w.recorded("sto_1").ID
		var made string
		runsOut := func(context.Context, engine.Action) (engine.Report, error) {
			made = w.commit(p, "made")
			return engine.Report{Verdict: engine.Cannot, Reason: "slow", Overran: true}, nil
		}
		first, half := w.works(t.Context(), "sto_1", runsOut), made
		if len(first.BeforePush) != 0 || git(t, p.dir, "rev-parse", "HEAD") != old {
			t.Errorf("the commit of the first try is judged, or the branch is not back: %+v", first)
		}
		w.works(t.Context(), "sto_1", runsOut)
		due, err := w.Book.Due()
		must(t, err)
		if len(due) != 1 || due[0].To != "mend" || due[0].Reason != "it was tried twice: first slow; then slow; clean failed: a secret was found" {
			t.Errorf("after both this is due: %+v", due)
		}
		if got := w.prejudged("sto_1"); !slices.Equal(got, []string{"clean failed: a secret was found"}) {
			t.Errorf("the ledger holds %q", got)
		}
		if got := w.refsOf("stopped"); !strings.HasSuffix(got, "/"+made) || strings.Contains(got, half) && half != made {
			t.Errorf("these commits are stopped: %q", got)
		}
	})
}

func TestALaterCommitWithAStoppedOneInItsHistoryIsHeldBack(t *testing.T) {
	t.Parallel()
	const held = "in its history was held back before a push"
	flow := strings.Replace(guarded, "pass = \"last\"\nfail = \"mend\"", "pass = \"last\"\nfail = \"first\"", 1) + stoppable
	type story struct {
		*trial
		place
		bare, stage, stopped string
	}
	mends := func(s *story) {
		git(s.t, s.place.dir, "reset", "--quiet", "--hard", s.stopped)
		git(s.t, s.place.dir, "rm", "--quiet", "secret")
		git(s.t, s.place.dir, "commit", "--quiet", "-m", "Take it out")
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
		"the same files without the history": {do: func(s *story) { s.commit(s.place, "other") }},
		"the target branch has it": {first: func(s *story) { git(s.t, s.child, "push", "--quiet", "origin", s.stopped+":refs/heads/main") }, do: func(s *story) {
			git(s.t, s.place.dir, "rm", "--quiet", "secret")
			git(s.t, s.place.dir, "commit", "--quiet", "-m", "Take it out")
		}},
		"the gate passes on the stopped commit": {first: func(s *story) { write(s.t, filepath.Join(s.stage, "allowed"), "") }, do: func(s *story) {
			git(s.t, s.place.dir, "reset", "--quiet", "--hard", s.stopped)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				stage := t.TempDir()
				w := newStepped(t, map[bool]string{true: flow, false: c.flow}[c.flow == ""], "workflows/rules.toml", cleanly+c.when, "scripts/make", "#!/bin/sh\n",
					"scripts/clean", "#!/bin/sh\n[ ! -e secret ] || [ -e "+stage+"/allowed ] || { echo a secret; exit 1; }\n")
				s := &story{trial: w, bare: w.upstream("origin", "main"), stage: stage}
				s.place = w.story("sto_1", "child")
				passes := func(do func()) engine.Report {
					return w.works(t.Context(), "sto_1", func(context.Context, engine.Action) (engine.Report, error) {
						do()
						return engine.Report{Verdict: engine.Passed}, nil
					})
				}
				if r := passes(func() { s.stopped = w.commit(s.place, "secret") }); r.Verdict != engine.Failed || r.Reason != "clean failed: a secret" {
					t.Fatalf("%+v", r)
				}
				if got := git(t, s.place.dir, "rev-parse", "HEAD"); got == s.stopped {
					t.Error("the stopped commit is still on the branch")
				}
				if c.first != nil {
					c.first(s)
				}
				var last string
				r := passes(func() { c.do(s); last = git(t, s.place.dir, "rev-parse", "HEAD") })
				w.publish(t.Context(), "sto_1")
				if c.why != "" {
					if r.Verdict != engine.Failed || !strings.Contains(r.Reason, s.stopped+" "+c.why) || has(t, s.bare, last) || has(t, s.bare, s.stopped) {
						t.Errorf("it is not held back: %+v", r)
					}
					return
				}
				if r.Verdict != engine.Passed || w.itemNow("sto_1").Revision.ID != last || !has(t, s.bare, last) {
					t.Errorf("it is held back: %+v", r)
				}
				if name == "the gate passes on the stopped commit" && w.refsOf("stopped") != "" {
					t.Errorf("it is still marked as stopped: %s", w.refsOf("stopped"))
				}
			})
		})
	}
	t.Run("what a person does with it", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			w := newStepped(t, strings.Replace(flow, "fail = \"first\"", "fail = \"blocked\"", 1), "workflows/rules.toml", cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\nexit 1\n")
			p := w.story("sto_1", "factory")
			var stopped string
			w.works(t.Context(), "sto_1", func(context.Context, engine.Action) (engine.Report, error) {
				stopped = w.commit(p, "secret")
				return engine.Report{Verdict: engine.Passed}, nil
			})
			w.begin("sto_1", w.me())
			before := w.itemNow("sto_1")
			git(t, p.dir, "reset", "--quiet", "--hard", stopped)
			byHand := w.commit(p, "more")
			if got := w.recorded("sto_1").ID; before.Step != "blocked" || got != before.Revision.ID {
				t.Errorf("a commit made by hand at %s counts: %s", before.Step, got)
			}
			for _, commit := range []string{stopped, byHand} {
				_, err := w.try(commit)
				holds(t, err, held)
			}
		})
	})
}

func TestAWorktreeIsNotResetUnderAnotherScriptOfItsItem(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newStepped(t, guarded, "workflows/rules.toml", cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\nexit 1\n")
		p := w.story("sto_1", "child")
		old := w.recorded("sto_1").ID
		made, stands := make(chan string, 1), make(chan struct{})
		step := w.begin("sto_1", w.me())
		other := step
		other.Gate, other.Command = "other", "small"
		over := make(chan engine.Report, 1)
		go func() {
			over <- w.runner(func(context.Context, engine.Action) (engine.Report, error) {
				made <- w.commit(p, "made")
				<-stands
				return engine.Report{Verdict: engine.Passed}, nil
			}).Run(t.Context(), step)
		}()
		commit := <-made
		other.Revision = engine.Revision{ID: commit}
		w.runner(func(context.Context, engine.Action) (engine.Report, error) {
			found, _ := w.turns.Load("sto_1")
			files := &found.(*turn).files
			close(stands)
			(&member{trial: w}).until("the reset waits for the script", func() bool {
				if files.TryRLock() {
					files.RUnlock()
					return false
				}
				return true
			})
			if got := git(t, p.dir, "rev-parse", "HEAD"); got != commit || !exists(filepath.Join(p.dir, "made")) {
				t.Errorf("the files of a script that runs were taken away: the worktree is at %s", got)
			}
			return engine.Report{Verdict: engine.Passed}, nil
		}).Run(t.Context(), other)
		if r := <-over; r.Verdict != engine.Failed || git(t, p.dir, "rev-parse", "HEAD") != old {
			t.Errorf("the worktree is not back at %s: %+v", old, r)
		}
	})
}

func TestTheFilesOfAnItemWithNoRepositoryAreSentOnlyWhenItsGatesHavePassed(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		w := newStepped(t, guarded, "workflows/rules.toml", cleanly, "scripts/make", "#!/bin/sh\n", "scripts/clean", "#!/bin/sh\nif grep -q pw- paper; then echo a secret was found; exit 1; fi\necho it is so\n")
		w.published()
		bare := git(t, w.Root, "remote", "get-url", "origin")
		runs := func(ctx context.Context, id, text string, then func()) engine.Report {
			t.Helper()
			w.recorded(id)
			a := w.begin(id, w.me())
			for !a.Works() {
				a = w.begin(id, w.me())
			}
			a.Worker = worker
			r := spread{w.Factory, w.runner(func(context.Context, engine.Action) (engine.Report, error) {
				write(t, filepath.Join(w.workDir(id), "paper"), text)
				then()
				return engine.Report{Verdict: engine.Passed}, nil
			})}.Run(ctx, a)
			if ctx.Err() != nil {
				must(t, w.Book.Lapse(id, w.me(), "stopped", satelle))
				return r
			}
			now, err := w.after(t.Context(), a, r)
			must(t, err)
			must(t, w.Book.Finish(engine.Result{Item: id, Visit: a.Visit, Attempt: a.Attempt, Revision: a.Revision.ID, After: &now, Report: r}, satelle))
			return r
		}
		kept := func(p place, refs string) []string {
			return strings.Fields(git(t, p.gitDir, "for-each-ref", "--format=%(refname)", refs+p.id+"/"))
		}
		sent := func(id string) string { return git(t, bare, "for-each-ref", "refs/heads/satelle/"+id+".*") }
		p := w.story("sto_1", "")
		paper := filepath.Join(p.dir, "paper")
		ctx, stop := context.WithCancel(t.Context())
		runs(ctx, "sto_1", "half\n", stop)
		if w.recorded("sto_1"); exists(paper) || len(kept(p, unjudgedRefs)) != 1 {
			t.Errorf("what a stopped step wrote stays in the folder, or is not kept: %q", kept(p, unjudgedRefs))
		}
		for _, why := range []string{"clean failed: a secret was found", "were held back before a push"} {
			if r := runs(t.Context(), "sto_1", "pw-4711\n", func() {}); r.Verdict != engine.Failed || !strings.Contains(r.Reason, why) {
				t.Errorf("the files are not held back with %q: %+v", why, r)
			}
			if exists(paper) || len(kept(p, stoppedRefs)) != 1 || sent("sto_1") != "" {
				t.Errorf("the stopped files stay in the folder, are not kept as %q, or are at the remote: %q", kept(p, stoppedRefs), sent("sto_1"))
			}
		}
		other := w.story("sto_2", "")
		r := runs(t.Context(), "sto_2", "fine\n", func() {})
		if r.Verdict != engine.Passed || r.Now == nil || !strings.Contains(sent("sto_2"), shared("sto_2", r.Now.ID)) || read(t, other.dir, "paper") != "fine\n" {
			t.Errorf("files that passed are not at the remote: %+v, %q", r, sent("sto_2"))
		}
		if got := w.prejudged("sto_2"); !slices.Equal(got, []string{"clean passed: it is so"}) {
			t.Errorf("the ledger holds %q", got)
		}
	})
}

func TestACommitWhoseGateCannotReadItsSecretIsSetAsideAndTheStepWaits(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, map[string]string{
			configFile:             hasOne,
			"workflows/small.toml": guarded,
			"workflows/rules.toml": cleanly + "secrets = [\"ONE\"]\n",
			"scripts/one":          "#!/bin/sh\n" + readsOne,
			"scripts/make":         sameMade + "cd \"$SATELLE_FACTORY/..\"\n[ -e gone ] || mv one gone\n",
			"scripts/clean":        "#!/bin/sh\ntest -n \"$ONE\"\necho it is clean\n",
		})
		bare := m.upstream("origin", "main")
		write(t, m.vaultOne(), "a-value-of-one-4716\n")
		m.serve()
		m.raise("sto_1")
		m.waits("sto_1", nobody+noOne)
		m.publish(t.Context(), "sto_1")
		_, made, _ := strings.Cut(strings.TrimPrefix(m.refsOf("unjudged"), unjudgedRefs+"sto_1/"), "/")
		if it := m.itemNow("sto_1"); made == "" || it.Step != "first" || it.Revision.ID == made || has(t, bare, made) {
			t.Errorf("%q is set aside, the item is at %s with %s, or the commit was pushed", made, it.Step, it.Revision.ID)
		}
		if lapsed := m.did("sto_1", engine.OpLapsed); len(lapsed) != 1 || !strings.Contains(lapsed[0].Reason, "clean cannot: secret ONE cannot be read") || len(m.did("sto_1", engine.OpFinished)) != 0 {
			t.Errorf("the step ended as %+v", lapsed)
		}
		write(t, m.vaultOne(), "a-value-of-one-4716\n")
		m.able.ages(secretOf("ONE"))
		m.until("the story ends", func() bool { return m.ended("sto_1") })
		m.publish(t.Context(), "sto_1")
		if it := m.itemNow("sto_1"); it.Revision.ID != made || !has(t, bare, made) || m.refsOf("unjudged") != "" || !slices.Equal(m.prejudged("sto_1"), []string{"clean passed: it is clean"}) {
			t.Errorf("the item is at %s and not at %s, or was not judged: %q", it.Revision.ID, made, m.prejudged("sto_1"))
		}
	})
}
