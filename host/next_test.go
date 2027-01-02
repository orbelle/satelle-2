package host

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	yard = `name = "small"
start = "door"
waits = "yard"
[steps.door]
gates = ["space"]
pass = "yard"
[steps.yard]
agent = "coder"
skill = "do"
pass = "read"
[steps.read]
gates = ["reader"]
pass = "last"
[steps.last]
end = true
[gates.reader]
review = "do"
agents = ["coder"]
[depends]
tag = "after"
met_by = ["last"]
passes = 5
[gates.space]
room = "7d"
`
	rushed = "[workflows]\nurgent = 1\n[[workflows.rule]]\ntag = \"now\"\nworkflow = \"small\"\nurgent = true\n[[workflows.rule]]\nworkflow = \"small\"\n"
)

func (m *member) brings(id string, tags ...string) {
	m.t.Helper()
	must(m.t, m.Book.Create(id, engine.Created{Title: "title of " + id, Repository: "child", Tags: tags}, ann))
}

func TestAScriptAndAReviewReadTheFacts(t *testing.T) {
	virtually(t, func(t *testing.T) {
		script := "#!/bin/sh\necho \"$SATELLE_READY/$SATELLE_DEPENDENT/$SATELLE_HOLDS_BACK\"\necho above > \"$SATELLE_ANSWER\"\n"
		idle := strings.Replace(yard, "agent = \"coder\"\nskill = \"do\"\n", "person = \"ann\"\n", 1)
		m := alone(t, agentWork("workflows/small.toml", idle+"command = \"space\"\n", "scripts/space", script))
		m.serve()
		m.brings("sto_1")
		m.until("the first is let in", func() bool { it, err := m.item("sto_1"); return err == nil && it.Step == "yard" })
		m.brings("sto_2", "after:sto_1")
		m.until("the second is let in", func() bool { it, err := m.item("sto_2"); return err == nil && it.Step == "yard" })
		s, err := m.Status(t.Context())
		must(t, err)
		if above := s.Next.Above; len(above) != 2 || above[1].ID != "sto_2" || above[1].Reason != "sto_1//sto_1=1" {
			t.Errorf("%+v", above)
		}
		m.stop()

		m = alone(t, agentWork("workflows/small.toml", idle+"review = \"do\"\nagents = [\"coder\"]\n"))
		m.brings("sto_1")
		goOn := m.paused("sto_1")
		m.serve()
		m.atWork("sto_1")
		open := m.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_1" })
		if len(open) != 1 || open[0].Backlog == nil {
			t.Fatalf("%+v", open)
		}
		dir := m.sessionDir(open[0].Session)
		prompt := read(t, dir, "prompt.md")
		for _, want := range []string{"- answer room: with the verdict passed", "- answer above: with the verdict passed", "- answer full: with the verdict failed"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the prompt has not %q:\n%s", want, prompt)
			}
		}
		if exists(filepath.Join(dir, "change")) || strings.Contains(prompt, "the change:") {
			t.Error("the review of the room is given a change")
		}
		goOn()
		state := engine.State{Items: map[string]*engine.Item{"sto_1": {Title: "One", Step: "yard"}, "sto_2": {Title: "Two", Step: "yard"}, "sto_3": {Title: "Three", Step: "last"}}}
		told := prompted(room(engine.Backlog{Ready: []string{"sto_1"}, Dependent: []string{"sto_2"}, Finished: []string{"sto_3"}, HoldsBack: map[string]int{"sto_1": 1}}, engine.Duration(7*24*time.Hour), state))
		for _, want := range []string{"- ready to start: sto_1, One; at step yard\n", "- waits for another story: sto_2, Two; at step yard\n",
			"- finished in the last 168h0m0s: sto_3, Three; at step last\n", "- holds 1 others back: sto_1, One; at step yard\n"} {
			if !strings.Contains(told, want) {
				t.Errorf("the facts have not %q:\n%s", want, told)
			}
		}
	})
}

func prompted(facts []fact) string { return prompt("", nil, engine.Item{}, nil, "", facts) }

func ordered(t *testing.T, flow string, bring func(m *member)) []string {
	t.Helper()
	m := alone(t, agentWork("workflows/small.toml", flow, "workflows/rules.toml", rushed, agentsFile, coder+"at_once = 1\n", "scripts/space", "#!/bin/sh\n"))
	bring(m)
	m.serve()
	m.until("all have ended", func() bool {
		ended := true
		m.Book.View(func(_ engine.Applied, state engine.State) {
			for _, it := range state.Items {
				ended = ended && it.Ended
			}
		})
		return ended
	})
	var ids []string
	for _, e := range m.events0() {
		if e.Operation == engine.OpStarted && strings.Contains(e.Evidence, `"Agent":"coder"`) {
			ids = append(ids, e.Subject)
		}
	}
	return ids
}

func onlyWork(gate bool) string {
	flow := strings.Replace(yard, "start = \"door\"\nwaits = \"yard\"\n[steps.door]\ngates = [\"space\"]\npass = \"yard\"\n", "start = \"yard\"\n", 1)
	flow = strings.Replace(flow, "[gates.space]\nroom = \"7d\"\n", "", 1)
	if gate {
		flow = strings.Replace(flow, "agent = \"coder\"\nskill = \"do\"\n", "gates = [\"reader\"]\n", 1)
	}
	return strings.Replace(strings.Replace(flow, "pass = \"read\"", "pass = \"last\"", 1), "[steps.read]\ngates = [\"reader\"]\npass = \"last\"\n", "", 1)
}

func TestASessionOfAnAgentGoesToTheUrgentStoryAndThenToWhatHoldsTheMostBack(t *testing.T) {
	virtually(t, func(t *testing.T) {
		for _, c := range []struct {
			name   string
			brings [][]string
			order  []string
			first  []string
		}{
			{"what holds the most back", [][]string{{"sto_free"}, {"sto_root"}, {"sto_mid", "after:sto_root"}}, nil, []string{"sto_root"}},
			{"an urgent story", [][]string{{"sto_root"}, {"sto_mid", "after:sto_root"}, {"sto_hot", "now"}}, nil, []string{"sto_hot", "sto_root", "sto_mid"}},
			{"a story in the order", [][]string{{"sto_root"}, {"sto_mid", "after:sto_root"}, {"sto_hot", "now"}, {"sto_free"}}, []string{"sto_free"}, []string{"sto_free", "sto_hot", "sto_root"}},
		} {
			for name, gate := range map[string]bool{"a step": false, "a gate": true} {
				got := ordered(t, onlyWork(gate), func(m *member) {
					for _, story := range c.brings {
						m.brings(story[0], story[1:]...)
					}
					if c.order != nil {
						must(t, m.Book.Order(c.order, writer))
					}
				})
				if len(got) != len(c.brings) || !slices.Equal(got[:len(c.first)], c.first) {
					t.Errorf("%s, %s: the sessions went to %v", c.name, name, got)
				}
			}
		}
	})
}

func TestAnUrgentStoryStartsWhileManyWaitButNotAboveTheHardLimit(t *testing.T) {
	proc(t)
	w := newSmall(t)
	w.put(map[string]string{"workflows/small.toml": strings.Replace(twoSteps, "command = \"hold\"", "command = \"small\"\ngates = [\"seen\"]", 1),
		"workflows/seen.toml": strings.Split(seen, "[[workflows.rule]]")[0], "workflows/rules.toml": rushed, "scripts/look": "#!/bin/sh\n"})
	w.stories(3)
	w.parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 3\nwaiting = 1\n")
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_new", "sto_hot", "sto_put"} {
		c := engine.Created{Title: id, Repository: "child"}
		if id == "sto_hot" {
			c.Tags = []string{"now"}
		}
		must(t, w.Book.Create(id, c, ann))
		must(t, w.Book.Revise(id, engine.Revision{ID: "made"}, satelle))
	}
	c, err := w.Config(t.Context())
	must(t, err)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		for w.itemStep(id) == "first" {
			r := w.begin(id, worker).Answer(engine.Passed, "")
			r.After = &engine.Revision{ID: "made"}
			if r.Gate != "" {
				r.After = nil
			}
			must(t, w.Book.Finish(r, satelle))
			w.moveOn(id)
		}
		must(t, w.Book.Note(engine.OpLeft, id, engine.Action{Reason: "no place"}, satelle))
	}
	must(t, w.Book.Order([]string{"sto_put"}, writer))
	w.begin("sto_1", worker)
	told := func(id string) string { return w.paced(c, engine.Action{Item: id}) }
	if why := told("sto_new"); !strings.Contains(why, "starts a new one below") {
		t.Errorf("AC10: another new one is told %q", why)
	}
	if why := told("sto_hot"); why != "" {
		t.Errorf("AC10: the urgent one is told %q", why)
	}
	if why := told("sto_put"); why != "" {
		t.Errorf("a new one in the order is told %q", why)
	}
	w.begin("sto_2", worker)
	w.begin("sto_3", worker)
	if why := told("sto_hot"); why != "the factory works on 3 of 3 items" {
		t.Errorf("AC10: above the hard limit it is told %q", why)
	}
	if why := told("sto_put"); why != "the factory works on 3 of 3 items" {
		t.Errorf("above the hard limit the one in the order is told %q", why)
	}
}

func (w *trial) itemStep(id string) string {
	w.t.Helper()
	it, err := w.item(id)
	must(w.t, err)
	return it.Step
}

func (w *trial) moveOn(id string) {
	w.t.Helper()
	due, err := w.Book.Due()
	must(w.t, err)
	for _, a := range due {
		if a.Item == id && a.Kind == engine.KindMove {
			must(w.t, w.Book.Do(a, satelle, ""))
		}
	}
}

func TestAnAnswerFromAnOutageCountsOnlyOnTheSameFacts(t *testing.T) {
	t.Parallel()
	for name, differs := range map[string]bool{"the same": false, "others": true} {
		w := newSmall(t)
		write(t, w.Root+"/"+folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\nwaits = \"yard\"\n[steps.first]\ngates = [\"room\"]\npass = \"yard\"\n[steps.yard]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n")
		write(t, w.Root+"/"+folder+"/workflows/rules.toml", "[gates.room]\ncommand = \"small\"\nroom = \"7d\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
		git(t, w.Root, "add", "--all")
		git(t, w.Root, "commit", "--quiet", "-m", "Room")
		w.apply()
		for _, id := range []string{"sto_1", "sto_2"} {
			must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, ann))
			must(t, w.Book.Revise(id, engine.Revision{ID: "r1"}, satelle))
		}
		common, err := w.store.Read(0)
		must(t, err)
		next := w.clone()
		must(t, next.store.Append(common))
		must(t, next.Book.Follow())
		w.finish("sto_1", engine.KindCommand, "")
		must(t, next.Book.Note(OpAside, "", setAside{Host: "nut", File: "one", Events: 2, Results: w.lostAfter(len(common))}, satelle))
		due, err := next.Book.Due()
		must(t, err)
		if differs {
			must(t, next.Book.Note(engine.OpMoved, "sto_2", engine.Action{Step: "first", To: "yard", Onto: due[0].Version, Cause: engine.CausePass}, satelle))
		}
		due, err = next.Book.Due()
		must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" && a.Backlog != nil })
		if i < 0 {
			t.Fatalf("AC7: %s: the gate is not due: %+v", name, due)
		}
		if r, _, waits := next.had(t.Context(), due[i]); waits || (r == nil) != differs {
			t.Errorf("AC7: on %s facts the answer is %+v", name, r)
		}
	}
}
