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

var toldToAnswer = session{lacks: true}.inWords()

func TestAReviewAndAScriptAreToldWhyAMoveIsAskedForAndHoldNoSecret(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		seen := filepath.Join(t.TempDir(), "seen")
		w.edit("workflows/delivery.toml", `gates = ["story-shape"]`, `gates = [["plan-review", "vet"]]`)
		w.edit("workflows/delivery.toml", `gates = ["cancel-review"]`, `gates = [["cancel-review", "vet"]]`)
		w.edit("scripts/vet", "set -eu", "set -eu\nenv | grep ^SATELLE_MOVE_ > '"+seen+"' || true")
		git(t, w.Root, "commit", "--quiet", "-am", "Judge with a review and a script")
		w.apply()
		w.story("sto_1", "child")
		at := w.revision("sto_1")
		must(t, w.Book.Revise("sto_1", at, satelle))
		judge := func(session string) string {
			t.Helper()
			due, err := w.Book.Due()
			must(t, err)
			var kinds []engine.Kind
			for _, a := range due {
				kinds = append(kinds, a.Kind)
				do := w.command
				if a.Kind == engine.KindCold {
					a.Session, do = session, w.cold
				}
				if r := w.runner(do).Run(t.Context(), a); r.Verdict != engine.Passed {
					t.Fatalf("%s: %+v", a.Gate, r)
				}
			}
			if !slices.Equal(kinds, []engine.Kind{engine.KindCold, engine.KindCommand}) {
				t.Fatalf("these are due: %v", kinds)
			}
			return read(t, w.sessionDir(session), "prompt.md")
		}
		told := func(skill, gate, more string) string {
			return skill + "\n\n# a story\n\na text\n\n# Facts\n\n- item: sto_1\n- workflow: delivery\n- step: backlog\n- gate: " + gate +
				"\n- attempt: 1\n- revision: " + at.ID + "\n" + more
		}
		change := func(session string) string {
			return "- the change: " + filepath.Join(w.sessionDir(session), "change", "change.diff") + "\n" + w.toldOthers(session)
		}

		got := judge("step")
		if want := told("Judge whether the plan answers the story.", "plan-review", change("step")) + w.toldToFind("step") + toldToAnswer; got != want {
			t.Errorf("the review of a step was told\n%s\nand not\n%s", got, want)
		}
		if env := read(t, filepath.Dir(seen), "seen"); env != "" {
			t.Errorf("the script of a step's gate has %q", env)
		}

		must(t, w.Move("sto_1", "cancelled", "", "sto_2 does it\nwith s3cret-value-1234", ann))
		t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
		got = judge("route")
		if want := told("Judge whether the story should be dropped.", "cancel-review",
			"- move asked for by: ann\n- move to: cancelled\n- reason for the move: sto_2 does it\n  with [hidden]\n"+change("route")) + w.toldToFind("route") + toldToAnswer; got != want {
			t.Errorf("the review of a route was told\n%s\nand not\n%s", got, want)
		}
		lines := strings.Split(strings.TrimSpace(read(t, filepath.Dir(seen), "seen")), "\n")
		slices.Sort(lines)
		if want := []string{"SATELLE_MOVE_BY=ann", "SATELLE_MOVE_REASON=sto_2 does it", "SATELLE_MOVE_TO=cancelled"}; !slices.Equal(lines, want) {
			t.Errorf("the script of a route's gate has %q and not %q", lines, want)
		}
	})
}

func TestTheReasonOfAMoveReachesAScriptWithItsSecretHidden(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		seen := filepath.Join(t.TempDir(), "seen")
		w.edit("scripts/vet", "set -eu", "set -eu\nprintf %s \"$SATELLE_MOVE_REASON\" > '"+seen+"'")
		git(t, w.Root, "commit", "--quiet", "-am", "Keep the reason")
		w.apply()
		w.story("sto_1", "child")
		t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
		r := w.runner(w.command).Run(t.Context(), engine.Action{Item: "sto_1", Command: "vet", Source: git(t, w.Root, "rev-parse", "HEAD"),
			Request: &engine.Action{Reason: "one\nuse s3cret-value-1234"}})
		if got := read(t, filepath.Dir(seen), "seen"); r.Verdict != engine.Passed || got != "one\nuse [hidden]" {
			t.Fatalf("%+v, and the script was given %q", r, got)
		}
	})
}

func TestAReviewIsToldOfTheItemsThatTheReasonNames(t *testing.T) {
	virtually(t, func(t *testing.T) {
		w := newTrial(t)
		w.apply()
		w.story("sto_2", "child")
		w.story("sto_3", "child")
		must(t, w.Book.Move("sto_2", "blocked", "", "it waits\nfor a part", ann))
		w.edit("workflows/delivery.toml", "from = [\"*\"]\nto = \"blocked\"", "from = [\"*\"]\nto = \"blocked\"\ngates = [\"cancel-review\"]")
		git(t, w.Root, "commit", "--quiet", "-am", "Judge what is set aside")
		w.apply()
		for id, to := range map[string]string{"sto_1": "cancelled", "sto_4": "blocked"} {
			w.story(id, "child")
			must(t, w.Book.Revise(id, w.revision(id), satelle))
			must(t, w.Book.Move(id, to, "", "sto_2 does it, as do sto_3, sto_99 and sto_2", ann))
		}
		due, err := w.Book.Due()
		must(t, err)
		judged := 0
		for _, a := range due {
			if a.Request == nil {
				continue
			}
			judged++
			a.Session = newUUID()
			if r := w.runner(w.cold).Run(t.Context(), a); r.Verdict != engine.Passed {
				t.Fatalf("%+v", r)
			}
			got := read(t, w.sessionDir(a.Session), "prompt.md")
			want := "- reason for the move: sto_2 does it, as do sto_3, sto_99 and sto_2\n" +
				"- named in the reason: sto_2, a story; at step blocked; carried by no task; last moved from backlog to blocked: it waits\n  for a part\n" +
				"- named in the reason: sto_3, a story; at step backlog; carried by no task; not moved yet\n- the change: "
			if !strings.Contains(got, want) {
				t.Errorf("the review of %s was told\n%s\nwithout\n%s", a.Item, got, want)
			}
		}
		if judged != 2 {
			t.Errorf("%d moves were judged: %+v", judged, due)
		}
	})
}

func TestTheTaskThatCarriedAnItemIsNamedAfterItLetTheItemGo(t *testing.T) {
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	carries := func(task string, items ...string) ledger.Event {
		var c engine.Created
		for _, id := range items {
			c.Carries = append(c.Carries, engine.Carried{Item: id})
		}
		text, err := json.Marshal(c)
		must(t, err)
		return ledger.Event{Subject: task, Operation: engine.OpCreated, Evidence: string(text)}
	}
	along, err := json.Marshal(engine.Report{Verdict: engine.Passed, Along: []engine.Along{{Item: "sto_4", Reason: "it conflicts"}, {Item: "sto_3", Refused: "it waits in no queue"}}})
	must(t, err)
	took := ledger.Event{Subject: "tsk_2", Operation: engine.OpFinished, Evidence: string(along)}
	state := engine.State{Items: map[string]*engine.Item{
		"sto_1":  {Title: "one", Step: "a"},
		"sto_10": {Title: "ten", Step: "b", Last: engine.Action{Step: "a", To: "b", Reason: "with s3cret-value-1234"}},
		"sto_3":  {Title: "three", Step: "a"},
		"sto_4":  {Title: "four", Step: "a"},
	}}
	got, err := named("see sto_10, sto_3, sto_4.", "", state, []ledger.Event{carries("tsk_1", "sto_10", "sto_1"), carries("tsk_2", "sto_10"), took})
	must(t, err)
	want := []fact{
		{"named in the reason", "sto_10, ten; at step b; carried by tsk_2; last moved from a to b: with [hidden]"},
		{"named in the reason", "sto_3, three; at step a; carried by no task; not moved yet"},
		{"named in the reason", "sto_4, four; at step a; carried by tsk_2; not moved yet"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q and not %q", got, want)
	}
}

func TestAReviewIsGivenOnlyTheResultsThatItsGateNames(t *testing.T) {
	const (
		move   = "- the last move: plan-review failed: too thin\n"
		shape  = "- step backlog, gate story-shape passed on revision REVISION: well formed\n"
		plan   = "- step plan passed on revision REVISION: second plan\n"
		review = "- step plan, gate plan-review failed on revision REVISION: too thin\n"
		again  = "- step plan, gate plan-review passed on revision REVISION: plan-review finds nothing wrong\n"
		itself = "- named in the reason: sto_1, a story; at step plan; carried by no task"
		last   = "; last moved from plan to plan: plan-review failed: too thin"
	)
	for _, c := range []struct{ name, key, cancel, evidence, asked, named string }{
		{"a step", "evidence = [\"steps.plan\"]\n", "evidence = []\n", plan, "", itself},
		{"a step and a gate", "evidence = [\"steps.plan\", \"gates.story-shape\"]\n", "evidence = []\n", shape + plan, "", itself},
		{"nothing", "evidence = []\n", "evidence = []\n", "", "", itself},
		{"no key", "", "", move + shape + plan + review, move + shape + plan + again, itself + last},
	} {
		t.Run(c.name, func(t *testing.T) {
			virtually(t, func(t *testing.T) {
				w := newTrial(t)
				w.edit("workflows/factory.toml", "[gates.plan-review]\n", "[gates.plan-review]\n"+c.key)
				w.edit("workflows/factory.toml", "[gates.cancel-review]\n", "[gates.cancel-review]\n"+c.cancel)
				git(t, w.Root, "commit", "--quiet", "--allow-empty", "-am", "Name what a review is given")
				w.apply()
				w.commit(w.story("sto_1", "child"), "change.txt")
				for _, r := range []struct {
					at, reason string
					verdict    engine.Verdict
				}{
					{"backlog/story-shape", "well formed", engine.Passed},
					{"plan/", "first plan", engine.Passed},
					{"plan/plan-review", "too thin", engine.Failed},
					{"plan/", "second plan", engine.Passed},
				} {
					a := w.does("sto_1", func(context.Context, engine.Action) (engine.Report, error) {
						return engine.Report{Verdict: r.verdict, Reason: r.reason, Session: newUUID()}, nil
					})
					if got := a.Step + "/" + a.Gate; got != r.at {
						t.Fatalf("%s is due and not %s", got, r.at)
					}
				}
				judged := func(skill, gate, evidence, more string) {
					t.Helper()
					session := newUUID()
					a := w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
						a.Session = session
						return w.cold(ctx, a)
					})
					if a.Gate != gate {
						t.Fatalf("%s is due and not %s", a.Gate, gate)
					}
					if evidence != "" {
						evidence = "# Evidence\n\n" + strings.ReplaceAll(evidence, "REVISION", a.Revision.ID) + "\n"
					}
					change := filepath.Join(w.sessionDir(session), "change")
					want := skill + "\n\n# a story\n\na text\n\n" + evidence + "# Facts\n\n- item: sto_1\n- workflow: delivery\n- step: plan\n- gate: " + gate +
						fmt.Sprintf("\n- attempt: %d\n- revision: %s\n- changed files: change.txt\n", a.Attempt, a.Revision.ID) + more +
						"- the change: " + filepath.Join(change, "change.diff") + "\n" + w.toldOthers(session) + w.toldToFind(session) + toldToAnswer
					if got := read(t, w.sessionDir(session), "prompt.md"); got != want {
						t.Errorf("%s was told\n%s\nand not\n%s", gate, got, want)
					}
					if diff := read(t, change, "change.diff"); !strings.Contains(diff, "+++ b/change.txt") {
						t.Errorf("%s was given the change %q", gate, diff)
					}
					if ran := session + " " + filepath.Join(w.sessionDir(session), "start") + "\n"; !strings.Contains(read(t, os.Getenv("STAGE"), "notes"), ran) {
						t.Errorf("%s did not run in the empty folder of its run", gate)
					}
				}
				judged("Judge whether the plan answers the story.", "plan-review", c.evidence, "")
				must(t, w.Move("sto_1", "cancelled", "", "sto_1 is not wanted", ann))
				judged("Judge whether the story should be dropped.", "cancel-review", c.asked,
					"- move asked for by: ann\n- move to: cancelled\n- reason for the move: sto_1 is not wanted\n"+c.named+"\n")
			})
		})
	}
}

func TestAListedGateGivesTheLatestResultOfEachOfItsAgents(t *testing.T) {
	var events []ledger.Event
	for _, r := range []struct {
		step, gate, reason string
		part               int
		again              bool
	}{
		{"code", "check", "old, first agent", 0, false},
		{"code", "check", "old, second agent", 1, false},
		{"check", "", "the work of the step", 0, false},
		{"check", "other", "another gate", 0, false},
		{"approval", "check", "new, first agent", 0, false},
		{"approval", "check", "new, second agent", 1, false},
		{"approval", "check", "no verdict, second agent", 1, true},
	} {
		text, err := json.Marshal(engine.Result{Gate: r.gate, Part: r.part, Revision: "r1", Again: r.again, Report: engine.Report{Verdict: engine.Passed, Reason: r.reason}})
		must(t, err)
		events = append(events, ledger.Event{Subject: "sto_1", Station: r.step, Operation: engine.OpFinished, Evidence: string(text)})
	}
	text, err := json.Marshal(engine.Result{Revision: "r1", Report: engine.Report{Verdict: engine.Failed, Reason: "scan failed: a secret", BeforePush: []engine.Prejudged{{Gate: "scan", Commit: "r2", Verdict: engine.Failed, Reason: "a secret"}}}})
	must(t, err)
	events = append(events, ledger.Event{Subject: "sto_1", Station: "code", Operation: engine.OpFinished, Evidence: string(text)})
	for name, want := range map[string][]string{
		"gates.check": {"step approval, gate check passed on revision r1: new, first agent", "step approval, gate check passed on revision r1: new, second agent"},
		"steps.check": {"step check passed on revision r1: the work of the step"},
		"gates.scan":  {"step code, gate scan failed on revision r2: a secret"},
	} {
		got, err := evidence(events, "sto_1", nil, []string{name})
		must(t, err)
		if !slices.Equal(got, want) {
			t.Errorf("%s gives %q and not %q", name, got, want)
		}
	}
}

func TestAnAgentIsGivenThePrinciplesOfItsStepOrGateAndNoOther(t *testing.T) {
	const defined = "[principles.honest]\ntext = \"Say what is so.\"\n[principles.simple]\ntext = \"\"\"\nKeep it simple.\n\nLeave out the rest.\n\"\"\"\n[principles.whole]\ntext = \"Finish it.\"\n"
	for _, c := range []struct{ name, defined, step, gate, planner, reviewer string }{
		{"both list some", defined, "principles = [\"simple\", \"honest\"]\n", "principles = [\"whole\"]\n",
			"# Principles\n\nKeep it simple.\n\nLeave out the rest.\n\nSay what is so.\n\n", "# Principles\n\nFinish it.\n\n"},
		{"only the gate lists one", defined, "", "principles = [\"honest\"]\n", "", "# Principles\n\nSay what is so.\n\n"},
		{"neither lists one", defined, "", "", "", ""},
		{"none is defined", "", "", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newTrial(t)
			w.edit("workflows/delivery.toml", "[steps.plan]\n", "[steps.plan]\n"+c.step)
			w.edit("workflows/factory.toml", "[gates.plan-review]\n", c.defined+"[gates.plan-review]\n"+c.gate)
			git(t, w.Root, "commit", "--quiet", "--allow-empty", "-am", "Name the principles")
			w.apply()
			w.story("sto_1", "child")
			passes := func(context.Context, engine.Action) (engine.Report, error) {
				return engine.Report{Verdict: engine.Passed, Reason: "fine", Session: newUUID()}, nil
			}
			w.does("sto_1", passes)
			told := func(at string) (got string, a engine.Action, session string) {
				t.Helper()
				a = w.does("sto_1", func(ctx context.Context, a engine.Action) (engine.Report, error) {
					a.Family = "gemini"
					_, _, made, err := w.session(ctx, a)
					must(t, err)
					got, session = made.prompt, made.id
					return passes(ctx, a)
				})
				if a.Step+"/"+a.Gate != at {
					t.Fatalf("%s/%s is due and not %s", a.Step, a.Gate, at)
				}
				return got, a, session
			}
			got, a, session := told("plan/")
			want := "Say how the story will be built.\n\n" + c.planner + "# a story\n\na text\n\n# Evidence\n\n- step backlog, gate story-shape passed on revision " + a.Revision.ID +
				": fine\n\n# Facts\n\n- item: sto_1\n- workflow: delivery\n- step: plan\n- attempt: 1\n- revision: " + a.Revision.ID + "\n" + w.toldOthers(session, "child")
			if got != want {
				t.Errorf("the agent of the step was told\n%s\nand not\n%s", got, want)
			}
			got, a, session = told("plan/plan-review")
			want = "Judge whether the plan answers the story.\n\n" + c.reviewer + "# a story\n\na text\n\n# Evidence\n\n- step backlog, gate story-shape passed on revision " + a.Revision.ID +
				": fine\n- step plan passed on revision " + a.Revision.ID + ": fine\n\n# Facts\n\n- item: sto_1\n- workflow: delivery\n- step: plan\n- gate: plan-review\n- attempt: 1\n- revision: " + a.Revision.ID +
				"\n- the change: " + filepath.Join(w.sessionDir(session), "change", "change.diff") + "\n" + w.toldOthers(session)
			if got != want {
				t.Errorf("the reviewer of the gate was told\n%s\nand not\n%s", got, want)
			}
		})
	}
}
