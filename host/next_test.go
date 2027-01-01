package host_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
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

func TestAScriptAndAReviewReadTheFacts(t *testing.T) {
	script := "#!/bin/sh\necho \"$SATELLE_READY/$SATELLE_DEPENDENT/$SATELLE_HOLDS_BACK\"\necho above > \"$SATELLE_ANSWER\"\n"
	idle := strings.Replace(yard, "agent = \"coder\"\nskill = \"do\"\n", "person = \"ann\"\n", 1)
	m := hosttest.Alone(t, hosttest.AgentWork("workflows/small.toml", idle+"command = \"space\"\n", "scripts/space", script))
	m.ServeNow()
	m.Brings("sto_1")
	m.Until("the first is let in", func() bool { it, err := m.Item("sto_1"); return err == nil && it.Step == "yard" })
	m.Brings("sto_2", "after:sto_1")
	m.Until("the second is let in", func() bool { it, err := m.Item("sto_2"); return err == nil && it.Step == "yard" })
	s, err := m.Status(t.Context())
	hosttest.Must(t, err)
	if above := s.Next.Above; len(above) != 2 || above[1].ID != "sto_2" || above[1].Reason != "sto_1//sto_1=1" {
		t.Errorf("%+v", above)
	}
	m.Stop()

	m = hosttest.Alone(t, hosttest.AgentWork("workflows/small.toml", idle+"review = \"do\"\nagents = [\"coder\"]\n"))
	m.Brings("sto_1")
	goOn := m.Paused("sto_1")
	m.ServeNow()
	m.AtWork("sto_1")
	open := m.Book.Begun(func(a engine.Action) bool { return a.Item == "sto_1" })
	if len(open) != 1 || open[0].Backlog == nil {
		t.Fatalf("%+v", open)
	}
	dir := m.SessionDir(open[0].Session)
	prompt := hosttest.Read(t, dir, "prompt.md")
	for _, want := range []string{"- answer room: with the verdict passed", "- answer above: with the verdict passed", "- answer full: with the verdict failed"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt has not %q:\n%s", want, prompt)
		}
	}
	if factory.Exists(filepath.Join(dir, "change")) || strings.Contains(prompt, "the change:") {
		t.Error("the review of the room is given a change")
	}
	goOn()
	state := engine.State{Items: map[string]*engine.Item{"sto_1": {Title: "One", Step: "yard"}, "sto_2": {Title: "Two", Step: "yard"}, "sto_3": {Title: "Three", Step: "last"}}}
	told := prompted(factory.Room(engine.Backlog{Ready: []string{"sto_1"}, Dependent: []string{"sto_2"}, Finished: []string{"sto_3"}, HoldsBack: map[string]int{"sto_1": 1}}, engine.Duration(7*24*time.Hour), state))
	for _, want := range []string{"- ready to start: sto_1, One; at step yard\n", "- waits for another story: sto_2, Two; at step yard\n",
		"- finished in the last 168h0m0s: sto_3, Three; at step last\n", "- holds 1 others back: sto_1, One; at step yard\n"} {
		if !strings.Contains(told, want) {
			t.Errorf("the facts have not %q:\n%s", want, told)
		}
	}
}

func prompted(facts []factory.Fact) string {
	return factory.Prompt("", nil, engine.Item{}, nil, "", facts)
}

func ordered(t *testing.T, flow string, bring func(m *hosttest.Member)) []string {
	t.Helper()
	m := hosttest.Alone(t, hosttest.AgentWork("workflows/small.toml", flow, "workflows/rules.toml", rushed, factory.AgentsFile, hosttest.Coder+"at_once = 1\n", "scripts/space", "#!/bin/sh\n"))
	bring(m)
	m.ServeNow()
	m.Until("all have ended", func() bool {
		ended := true
		m.Book.View(func(_ engine.Applied, state engine.State) {
			for _, it := range state.Items {
				ended = ended && it.Ended
			}
		})
		return ended
	})
	var ids []string
	for _, e := range m.Events0() {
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
			got := ordered(t, onlyWork(gate), func(m *hosttest.Member) {
				for _, story := range c.brings {
					m.Brings(story[0], story[1:]...)
				}
				if c.order != nil {
					hosttest.Must(t, m.Book.Order(c.order, hosttest.Writer))
				}
			})
			if len(got) != len(c.brings) || !slices.Equal(got[:len(c.first)], c.first) {
				t.Errorf("%s, %s: the sessions went to %v", c.name, name, got)
			}
		}
	}
}

func TestAnUrgentStoryStartsWhileManyWaitButNotAboveTheHardLimit(t *testing.T) {
	hosttest.Proc(t)
	w := hosttest.NewSmall(t)
	w.Put(map[string]string{"workflows/small.toml": strings.Replace(hosttest.TwoSteps, "command = \"hold\"", "command = \"small\"\ngates = [\"seen\"]", 1),
		"workflows/seen.toml": strings.Split(hosttest.Seen, "[[workflows.rule]]")[0], "workflows/rules.toml": rushed, "scripts/look": "#!/bin/sh\n"})
	w.Stories(3)
	w.Parallel("[machine]\n", "[machine]\n[parallel]\nlimit = 3\nwaiting = 1\n")
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4", "sto_new", "sto_hot", "sto_put"} {
		c := engine.Created{Title: id, Repository: "child"}
		if id == "sto_hot" {
			c.Tags = []string{"now"}
		}
		hosttest.Must(t, w.Book.Create(id, c, hosttest.Ann))
		hosttest.Must(t, w.Book.Revise(id, engine.Revision{ID: "made"}, factory.Satelle))
	}
	c, err := w.Config(t.Context())
	hosttest.Must(t, err)
	for _, id := range []string{"sto_1", "sto_2", "sto_3", "sto_4"} {
		for w.ItemStep(id) == "first" {
			r := w.Begin(id, factory.Worker).Answer(engine.Passed, "")
			r.After = &engine.Revision{ID: "made"}
			if r.Gate != "" {
				r.After = nil
			}
			hosttest.Must(t, w.Book.Finish(r, factory.Satelle))
			w.MoveOn(id)
		}
		hosttest.Must(t, w.Book.Note(engine.OpLeft, id, engine.Action{Reason: "no place"}, factory.Satelle))
	}
	hosttest.Must(t, w.Book.Order([]string{"sto_put"}, hosttest.Writer))
	w.Begin("sto_1", factory.Worker)
	told := func(id string) string { return w.Paced(c, engine.Action{Item: id}) }
	if why := told("sto_new"); !strings.Contains(why, "starts a new one below") {
		t.Errorf("AC10: another new one is told %q", why)
	}
	if why := told("sto_hot"); why != "" {
		t.Errorf("AC10: the urgent one is told %q", why)
	}
	if why := told("sto_put"); why != "" {
		t.Errorf("a new one in the order is told %q", why)
	}
	w.Begin("sto_2", factory.Worker)
	w.Begin("sto_3", factory.Worker)
	if why := told("sto_hot"); why != "the factory works on 3 of 3 items" {
		t.Errorf("AC10: above the hard limit it is told %q", why)
	}
	if why := told("sto_put"); why != "the factory works on 3 of 3 items" {
		t.Errorf("above the hard limit the one in the order is told %q", why)
	}
}

func TestAnAnswerFromAnOutageCountsOnlyOnTheSameFacts(t *testing.T) {
	testutil.Beside(t)
	for name, differs := range map[string]bool{"the same": false, "others": true} {
		w := hosttest.NewSmall(t)
		hosttest.Write(t, w.Root+"/"+factory.Folder+"/workflows/small.toml", "name = \"small\"\nstart = \"first\"\nwaits = \"yard\"\n[steps.first]\ngates = [\"room\"]\npass = \"yard\"\n[steps.yard]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n")
		hosttest.Write(t, w.Root+"/"+factory.Folder+"/workflows/rules.toml", "[gates.room]\ncommand = \"small\"\nroom = \"7d\"\n[[workflows.rule]]\nworkflow = \"small\"\n")
		hosttest.Git(t, w.Root, "add", "--all")
		hosttest.Git(t, w.Root, "commit", "--quiet", "-m", "Room")
		w.ApplyNow()
		for _, id := range []string{"sto_1", "sto_2"} {
			hosttest.Must(t, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, hosttest.Ann))
			hosttest.Must(t, w.Book.Revise(id, engine.Revision{ID: "r1"}, factory.Satelle))
		}
		common, err := w.Store.Read(0)
		hosttest.Must(t, err)
		next := w.Clone()
		hosttest.Must(t, next.Store.Append(common))
		hosttest.Must(t, next.Book.Follow())
		w.Finish("sto_1", engine.KindCommand, "")
		hosttest.Must(t, next.Book.Note(factory.OpAside, "", share.SetAside{Host: "nut", File: "one", Events: 2, Results: w.LostAfter(len(common))}, factory.Satelle))
		due, err := next.Book.Due()
		hosttest.Must(t, err)
		if differs {
			hosttest.Must(t, next.Book.Note(engine.OpMoved, "sto_2", engine.Action{Step: "first", To: "yard", Onto: due[0].Version, Cause: engine.CausePass}, factory.Satelle))
		}
		due, err = next.Book.Due()
		hosttest.Must(t, err)
		i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" && a.Backlog != nil })
		if i < 0 {
			t.Fatalf("AC7: %s: the gate is not due: %+v", name, due)
		}
		if r, _, waits := next.Had(t.Context(), due[i]); waits || (r == nil) != differs {
			t.Errorf("AC7: on %s facts the answer is %+v", name, r)
		}
	}
}
