package engine

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func judged(t *testing.T) *world {
	t.Helper()
	set := &Set{
		Workflows: map[string]Workflow{"song": {Name: "song", Start: "verse", Steps: map[string]Step{
			"verse":  {Gates: [][]string{{"pair", "metre", "wet"}}, Pass: "chorus", Fail: "verse"},
			"chorus": {Gates: [][]string{{"tune"}}, Pass: "sung", Fail: "verse"},
			"sung":   {End: true},
			"binned": {End: true},
		}, Routes: []Route{{From: []string{Any}, To: "binned", Gates: [][]string{{"metre", "leave"}}}}}},
		Gates: map[string]Gate{
			"pair":  {Review: "listen", Agents: []string{"alto", "bass"}, Combine: "all"},
			"metre": {Command: "count", Carry: true},
			"wet":   {Command: "soak", When: When{Tag: "rain"}},
			"tune":  {Command: "hum"},
			"leave": {Command: "ask"},
		},
		Rules: Rules{Default: "song"},
	}
	w := newWorld(t, set)
	w.must(w.book.Create("sto_1", Created{Revision: Revision{ID: "one", Change: "same"}}, owner))
	return w
}

func (w *world) begin(gate string, part int) Action {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	i := slices.IndexFunc(due, func(a Action) bool { return a.Gate == gate && a.Part == part && (a.begins() || a.Kind == KindSkip) })
	if i < 0 {
		w.t.Fatalf("gate %s is not due: %+v", gate, due)
	}
	w.must(w.book.Do(due[i], satelle, "host-1"))
	return due[i]
}

func (w *world) end(a Action, v Verdict) {
	w.t.Helper()
	r := a.Answer(v, "")
	r.Session, r.Family = fmt.Sprintf("cold-%s-%d-%d", a.Gate, a.Part, a.Attempt), "second"
	w.must(w.book.Finish(r, satelle))
}

func (w *world) stands(when, want string) {
	w.t.Helper()
	var got []string
	for _, s := range w.book.Standing("sto_1") {
		word := string(s.Verdict)
		if s.Running {
			word += "running"
		}
		got = append(got, s.Gate+":"+word)
	}
	if text := strings.Join(got, " "); text != want {
		w.t.Errorf("AC2: %s it stands as %q, and not %q", when, text, want)
	}
}

func (w *world) took(op string) {
	w.t.Helper()
	due, err := w.book.Due()
	w.must(err)
	if len(due) != 1 || string(due[0].Kind) != op {
		w.t.Fatalf("not one %s is due: %+v", op, due)
	}
	w.must(w.book.Do(due[0], satelle, "host-1"))
}

func TestStandingTellsEachGateApartAC2(t *testing.T) {
	t.Parallel()
	w := judged(t)
	w.stands("before any gate", "pair: metre: wet:")
	alto := w.begin("pair", 0)
	bass := w.begin("pair", 1)
	w.begin("wet", 0)
	w.end(alto, Passed)
	w.end(w.begin("metre", 0), Failed)
	w.stands("with one reviewer under way", "pair:running metre:failed wet:skipped")
	w.end(bass, Passed)
	w.stands("before the move", "pair:passed metre:failed wet:skipped")
	w.took("move")
	w.stands("back at the step", "pair:passed metre: wet:skipped")
	w.end(w.begin("metre", 0), Passed)
	w.must(w.book.Move("sto_1", "binned", "", "no", owner))
	w.stands("with a move requested", "pair:passed metre: wet:skipped leave:")
	leave := w.begin("leave", 0)
	w.end(w.begin("metre", 0), Passed)
	w.stands("with the gate of the move under way", "pair:passed metre:passed wet:skipped leave:running")
	w.end(leave, Passed)
	w.took("move")
	w.stands("at its end", "")
	if got := w.book.Standing("sto_9"); got != nil {
		t.Errorf("AC2: an item that does not exist stands as %+v", got)
	}
}

func TestStandingFollowsWhatClearsAResultAC2(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		clear func(*world)
		want  string
	}{
		"reworded":  {func(w *world) { w.must(w.book.Reword("sto_1", Created{Title: "two"}, owner)) }, "pair: metre: wet:"},
		"described": {func(w *world) { w.must(w.book.Describe("sto_1", "", []string{"rain"}, owner)) }, "pair: metre:passed wet:"},
		"revised":   {func(w *world) { w.must(w.book.Revise("sto_1", Revision{ID: "two"}, owner)) }, "pair: metre: wet:"},
		"carried":   {func(w *world) { w.must(w.book.Revise("sto_1", Revision{ID: "two", Change: "same"}, owner)) }, "pair: metre:passed wet:"},
	} {
		t.Run(name, func(t *testing.T) {
			w := judged(t)
			w.end(w.begin("metre", 0), Passed)
			w.begin("wet", 0)
			w.end(w.begin("pair", 0), Passed)
			c.clear(w)
			w.stands("once "+name, c.want)
		})
	}
	t.Run("limited", func(t *testing.T) {
		w := judged(t)
		w.end(w.begin("metre", 0), Passed)
		alto := w.begin("pair", 0)
		r := alto.Answer(Cannot, "no more today")
		r.Limit, r.After = &Limit{Account: Account{Agent: "alto"}, Until: w.now()}, &Revision{ID: "two"}
		w.must(w.book.limited(r, satelle))
		w.stands("once an agent left another revision", "pair: metre: wet:")
	})
	t.Run("entered again", func(t *testing.T) {
		w := judged(t)
		w.end(w.begin("metre", 0), Passed)
		w.begin("wet", 0)
		alto, bass := w.begin("pair", 0), w.begin("pair", 1)
		w.end(alto, Passed)
		w.end(bass, Passed)
		w.took("move")
		w.end(w.begin("tune", 0), Failed)
		w.took("move")
		w.stands("for the same revision", "pair:passed metre:passed wet:skipped")
	})
}
