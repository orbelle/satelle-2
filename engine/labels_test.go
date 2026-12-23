package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const labelledFlow = `name = "small"
start = "first"

[steps.first]
command = "work"
labels = ["heavy"]
label_wait = "1h"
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
labels = ["signer", "vault"]
label_wait = "2h"

[gates.asked]
ask = "send"
answer = "reply"

[gates.routed]
command = "look"

[workflows]
default = "small"
`

func TestAGateThatNamesNoLabelIsDueWithThoseOfItsStep(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "small.toml"), []byte(labelledFlow), 0o644); err != nil {
		t.Fatal(err)
	}
	set := loaded(t, dir)
	set.Remotes = map[string]Remote{"box": {Labels: []string{"heavy", "signer", "vault"}}}
	w := newWorld(t, set)
	const heavy, none = "[heavy] 1h0m0s", "[] 0s"
	finds := func(id, what string, want map[string]string) (due []Action) {
		t.Helper()
		all, err := w.book.Due()
		w.must(err)
		got := map[string]string{}
		for _, a := range all {
			if a.Item == id {
				due = append(due, a)
				got[fmt.Sprintf("%s %s", a.Kind, a.Gate)] = fmt.Sprint(a.Labels, " ", a.LabelWait)
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s: %v is due, and not %v", what, got, want)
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
	for _, id := range []string{"sto_1", "sto_2"} {
		w.create(id, Created{})
		w.must(w.book.Revise(id, Revision{ID: "one"}, satelle))
	}
	passes(finds("sto_1", "a need", map[string]string{"command need": heavy}))
	passes(finds("sto_1", "the work", map[string]string{"command ": heavy}))
	passes(finds("sto_1", "two gates", map[string]string{"command plain": heavy, "command own": "[signer vault] 2h0m0s"}))
	passes(finds("sto_1", "a question", map[string]string{"ask asked": heavy}))
	due := finds("sto_1", "its answer", map[string]string{"check asked": heavy})
	w.must(w.book.Finish(due[0].Answer(Passed, "so"), satelle))
	passes(finds("sto_1", "the move", map[string]string{"move ": none}))
	finds("sto_1", "a step without labels", map[string]string{"command ": none})

	w.must(w.book.Move("sto_2", "second", "", "go on", owner))
	finds("sto_2", "the gate of a route", map[string]string{"command routed": heavy})
}

func TestWhatWaitsForALabelSaysWhichAndForHowLong(t *testing.T) {
	t.Parallel()
	for want, a := range map[string]Action{
		"": {},
		"a machine with the label heavy or vault":                                    {Labels: []string{"heavy", "vault"}},
		"a machine with the label heavy, or one without a label once 10m0s are over": {Labels: []string{"heavy"}, LabelWait: Duration(10 * time.Minute)},
	} {
		if got := a.Awaits(); got != want {
			t.Errorf("%q, and not %q", got, want)
		}
	}
}
