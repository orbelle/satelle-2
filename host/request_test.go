package host

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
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
