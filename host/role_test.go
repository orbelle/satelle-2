package host

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

func toldAs(kind, name, roles string) string {
	about, _ := staff.AboutRole(kind)
	told := "- machine: " + name + ", " + kind + "\n- roles of the machine: " + roles + "\n- " + kind + ": " + about.Line + "\n"
	for _, not := range about.Not {
		told += "- " + kind + " does not: " + not + "\n"
	}
	return told
}

func toldAlone() string { return toldAs(staff.Lead, hostname(), "none, it takes every workflow") }

func withRoles(t *testing.T, tables string) *trial {
	t.Helper()
	w := newTrial(t)
	w.edit("workflows/factory.toml", "[gates.story-shape]\n", tables+"[gates.story-shape]\n")
	git(t, w.Root, "commit", "--quiet", "-am", "Name the roles")
	w.apply()
	w.story("sto_1", "child")
	w.recorded("sto_1")
	return w
}

func (w *trial) toldOfMachine(kind engine.Kind) string {
	w.t.Helper()
	a := engine.Action{Item: "sto_1", Kind: kind, Agent: "coder", Family: "claude", Revision: w.revision("sto_1")}
	_, _, made, err := w.session(w.t.Context(), a)
	must(w.t, err)
	_, told, _ := strings.Cut(made.prompt, "- revision: "+a.Revision.ID+"\n")
	for _, next := range []string{"- the change: ", "- checkout: ", "- repository "} {
		told, _, _ = strings.Cut(told, next)
	}
	return told
}

func TestTheAgentOfAStepIsToldWhatItsMachineIsForAndWhatItLeavesToOthers(t *testing.T) {
	w := withRoles(t, `[can_run.roles]
lead = ["release"]
smith = ["delivery"]
tiler = ["article", { gate = "vet" }]
mason = ["substrate"]

[can_run.about]
lead = "Keeps the queue short."
smith = "Builds what a story asks for, and releases nothing."

`)
	for _, c := range []struct {
		name  string
		hosts []cloud.Host
		said  []string
		want  string
	}{
		{"a machine that leads and builds", []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true}, {ID: 2, Machine: "barn"}}, []string{"lead", "smith"},
			toldAs(staff.Lead, "nut", "lead, smith") + "- left to other machines by its roles: workflows article, substrate; gate vet\n" +
				"- role lead: Keeps the queue short.\n- role smith: Builds what a story asks for, and releases nothing.\n"},
		{"a worker with a role that has no line", []cloud.Host{{ID: 1, Machine: "nut", This: true}, {ID: 2, Machine: "barn", Prime: true}}, []string{"smith", "tiler"},
			toldAs(staff.Worker, "nut", "smith, tiler") + "- left to other machines by its roles: workflows release, substrate\n" +
				"- role smith: Builds what a story asks for, and releases nothing.\n- role tiler: takes workflow article; gate vet\n"},
		{"a machine with the role lead that does not lead", []cloud.Host{{ID: 1, Machine: "nut", This: true}, {ID: 2, Machine: "barn", Prime: true}}, []string{"lead"},
			toldAs(staff.Worker, "nut", "lead") + "- left to other machines by its roles: workflows article, delivery, substrate; gate vet\n- role lead: Keeps the queue short.\n"},
		{"a worker without a role", []cloud.Host{{ID: 1, Machine: "nut", This: true}, {ID: 2, Machine: "barn", Prime: true}}, nil,
			toldAs(staff.Worker, "nut", "none, it takes every workflow")},
		{"a machine alone", nil, nil, toldAlone()},
	} {
		w.role.know(c.hosts)
		w.begun.CanRun = c.said
		if got := w.toldOfMachine(engine.KindAgent); got != c.want {
			t.Errorf("%s: the agent is told\n%s\nand not\n%s", c.name, got, c.want)
		}
		if got := w.toldOfMachine(engine.KindCold); got != "" {
			t.Errorf("%s: the reader of a gate is told\n%s", c.name, got)
		}
	}
}

func TestWhatIsToldOfAMachineStaysShortAndNamesTheCommandForTheRest(t *testing.T) {
	const rest = "- more about the machine: left out here, and satelle role says it\n"
	long := strings.Repeat("ü", 3000)
	many, lines := "", ""
	var names []string
	for i := range 20 {
		name := fmt.Sprintf("mason%d", i)
		names = append(names, name)
		many += name + " = []\n"
		lines += name + " = \"" + strings.Repeat("ü", 150) + "\"\n"
	}
	w := withRoles(t, "[can_run.roles]\nlead = [\"article\", \"delivery\", \"release\", \"substrate\"]\nsmith = []\ntiler = []\n"+many+
		"\n[can_run.about]\nsmith = \""+long+"\"\ntiler = \"Lays the floor.\"\n"+lines+"\n")
	applied, err := w.Book.Applied()
	must(t, err)
	for _, c := range []struct {
		name  string
		said  []string
		short bool
	}{
		{"one long line before a short one", []string{"smith", "tiler"}, true},
		{"many lines that are long only together", names, true},
		{"what fits", []string{"tiler"}, false},
	} {
		w.begun.CanRun = c.said
		got := w.toldOfMachine(engine.KindAgent)
		if n := utf8.RuneCountInString(got); n > 2000 {
			t.Errorf("%s: %d characters are told", c.name, n)
		}
		if strings.HasSuffix(got, rest) != c.short {
			t.Errorf("%s: the command for the rest is named wrongly:\n%s", c.name, got)
		}
		whole := 0
		for _, role := range c.said {
			line := "- role " + role + ": "
			if strings.Contains(got, line+applied.About(role)+"\n") {
				whole++
			} else if strings.Contains(got, line) {
				t.Errorf("%s: the line of %s is cut:\n%s", c.name, role, got)
			}
		}
		if whole == 0 || (whole < len(c.said)) != c.short {
			t.Errorf("%s: %d of %d lines are told:\n%s", c.name, whole, len(c.said), got)
		}
	}
}
