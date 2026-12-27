package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"
)

const plainFlow = `name = "small"
start = "first"

[steps.first]
command = "work"
needs = ["need"]
gates = [["plain", "own"], ["asked"]]
pass = "second"

[steps.second]
command = "work"
gates = ["plain"]
pass = "last"

[steps.last]
end = true

[[route]]
from = ["first"]
to = "second"
gates = ["routed"]

[gates.need]
command = "look"

[gates.plain]
command = "look"

[gates.own]
command = "look"

[gates.asked]
ask = "send"
answer = "reply"

[gates.routed]
command = "look"

[workflows]
default = "small"
`

func TestALedgerFromBeforeTheTableOfRolesIsReadAsBefore(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		step   func(*Step)
		gate   func(*Gate)
		beside map[string]any
	}{
		"labels": {
			func(s *Step) { s.Labels, s.LabelWait = []string{"heavy"}, Duration(time.Hour) },
			func(g *Gate) { g.Labels, g.LabelWait = []string{"signer", "vault"}, Duration(2*time.Hour) },
			map[string]any{"Machines": map[string][]string{"box": {"heavy", "signer", "vault"}}},
		},
		"a list of names": {
			func(s *Step) { s.Role = "builder" },
			func(g *Gate) { g.Role = "tester" },
			map[string]any{"CanRun": map[string]any{"Roles": []string{"orchestrator", "worker", "builder", "tester"}, "Default": "worker"}, "MachinesRun": map[string][]string{"box": {"tester"}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			readsAsBefore(t, c.step, c.gate, c.beside)
		})
	}
}

func readsAsBefore(t *testing.T, stepHad func(*Step), gateHad func(*Gate), beside map[string]any) {
	t.Helper()
	old := withRoles(t, "old", plainFlow)
	first, own := old.Workflows["small"].Steps["first"], old.Gates["own"]
	stepHad(&first)
	gateHad(&own)
	old.Workflows["small"].Steps["first"], old.Gates["own"] = first, own
	text, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]any
	if err := json.Unmarshal(text, &recorded); err != nil {
		t.Fatal(err)
	}
	maps.Copy(recorded, beside)
	w := newWorld(t, nil)
	w.must(w.book.Note(OpApplied, "old", map[string]any{"Version": "old", "Set": recorded}, satelle))
	w.open("host-1")
	finds := func(id, what string, want ...string) (due []Action) {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		var got []string
		for _, a := range all {
			if a.Item == id {
				due = append(due, a)
				got = append(got, fmt.Sprintf("%s %s", a.Kind, a.Gate))
			}
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Fatalf("%s: %q is due, and not %q", what, got, want)
		}
		return due
	}
	passes := func(due []Action) {
		t.Helper()
		for _, a := range due {
			w.must(w.book.Do(a, satelle, "host-1"))
			if a.Kind != KindMove {
				w.must(w.book.Finish(a.Answer(Passed, "so"), satelle))
			}
		}
	}
	for _, id := range []string{"sto_1", "sto_2", "sto_3"} {
		w.create(id, Created{})
		w.must(w.book.Revise(id, Revision{ID: "one"}, satelle))
	}
	for _, id := range []string{"sto_1", "sto_3"} {
		passes(finds(id, "a need", "command need"))
		passes(finds(id, "the work", "command "))
		passes(finds(id, "two gates", "command own", "command plain"))
	}
	passes(finds("sto_1", "a question", "ask asked"))
	due := finds("sto_1", "its answer", "check asked")
	w.must(w.book.Finish(due[0].Answer(Passed, "so"), satelle))
	passes(finds("sto_1", "the move", "move "))
	finds("sto_1", "the next step", "command ")
	w.must(w.book.Move("sto_2", "second", "", "go on", owner))
	finds("sto_2", "the gate of a route", "command routed")

	w.applies(withRoles(t, "new", plainFlow))
	finds("sto_3", "a story that stays on its old files", "ask asked")
	w.must(w.book.Adopt("sto_3", "", "the files have the table", owner))
	passes(finds("sto_3", "the work again", "command "))
	finds("sto_3", "a story on the new files, where only the gate that the earlier form marked is another", "command own")
}
