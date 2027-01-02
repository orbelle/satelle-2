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
	m := hosttest.Alone(t, hosttest.AgentWork("workflows/small.toml", flow, "workflows/rules.toml", hosttest.Rushed, factory.AgentsFile, hosttest.Coder+"at_once = 1\n", "scripts/space", "#!/bin/sh\n"))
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
