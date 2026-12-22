package host

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAReviewAndAScriptAreToldWhyAMoveIsAskedForAndHoldNoSecret(t *testing.T) {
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
		return "- the change: " + filepath.Join(w.sessionDir(session), "change", "change.diff") + "\n"
	}

	got := judge("step")
	if want := told("Judge whether the plan answers the story.", "plan-review", change("step")) + verdictInWords; got != want {
		t.Errorf("the review of a step was told\n%s\nand not\n%s", got, want)
	}
	if env := read(t, filepath.Dir(seen), "seen"); env != "" {
		t.Errorf("the script of a step's gate has %q", env)
	}

	must(t, w.Move("sto_1", "cancelled", "", "sto_2 does it\nwith s3cret-value-1234", ann))
	t.Setenv("TRIAL_TOKEN", "s3cret-value-1234")
	got = judge("route")
	if want := told("Judge whether the story should be dropped.", "cancel-review",
		"- move asked for by: ann\n- move to: cancelled\n- reason for the move: sto_2 does it\n  with [hidden]\n"+change("route")) + verdictInWords; got != want {
		t.Errorf("the review of a route was told\n%s\nand not\n%s", got, want)
	}
	lines := strings.Split(strings.TrimSpace(read(t, filepath.Dir(seen), "seen")), "\n")
	slices.Sort(lines)
	if want := []string{"SATELLE_MOVE_BY=ann", "SATELLE_MOVE_REASON=sto_2 does it", "SATELLE_MOVE_TO=cancelled"}; !slices.Equal(lines, want) {
		t.Errorf("the script of a route's gate has %q and not %q", lines, want)
	}
}

func TestTheReasonOfAMoveReachesAScriptWithItsSecretHidden(t *testing.T) {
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
}

func TestAReviewIsToldOfTheItemsThatTheReasonNames(t *testing.T) {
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
	state := engine.State{Items: map[string]*engine.Item{
		"sto_1":  {Title: "one", Step: "a"},
		"sto_10": {Title: "ten", Step: "b", Last: engine.Action{Step: "a", To: "b", Reason: "with s3cret-value-1234"}},
		"sto_3":  {Title: "three", Step: "a"},
	}}
	got, err := named("see sto_10, sto_3.", state, []ledger.Event{carries("tsk_1", "sto_10", "sto_1"), carries("tsk_2", "sto_10")})
	must(t, err)
	want := []fact{
		{"named in the reason", "sto_10, ten; at step b; carried by tsk_2; last moved from a to b: with [hidden]"},
		{"named in the reason", "sto_3, three; at step a; carried by no task; not moved yet"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q and not %q", got, want)
	}
}
