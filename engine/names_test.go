package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const fileName = "poems/ode-of-the-release-before.txt"

func delivers(t *testing.T, changes ...string) *world {
	t.Helper()
	w := newWorld(t, loaded(t, edited(t, changes...)))
	w.create("sto_1", Created{})
	w.reports["coder"] = []Report{atLimit(w, time.Minute)}
	w.settleTo("sto_1", KindAgent)
	w.write("sto_1", "notes.txt", "a file that comes between two steps\n")
	w.until("sto_1", "approved")
	return w
}

func withNames(t *testing.T, events []ledger.Event, also map[string]any) (named []ledger.Event) {
	t.Helper()
	names := func(of any, patches bool) {
		if r, is := of.(map[string]any); is && r["ID"] != nil {
			if r["Paths"] = []string{fileName}; patches {
				r["Files"] = []FileChange{{To: "a1", Patch: "+rain"}}
			}
			for k, v := range also {
				if k != "Repository" {
					r[k] = v
				}
			}
		}
	}
	for _, e := range events {
		if e.Subject == "sto_1" && e.Evidence != "" {
			var fields map[string]any
			from := json.NewDecoder(strings.NewReader(e.Evidence))
			from.UseNumber()
			if err := from.Decode(&fields); err != nil {
				t.Fatal(err)
			}
			if e.Operation == OpCreated && also["Repository"] != nil {
				fields["Repository"] = also["Repository"]
			}
			if e.Operation == OpRevised {
				names(fields, true)
			}
			names(fields["Revision"], e.Operation == OpCreated)
			names(fields["After"], true)
			text, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			e.Evidence = string(text)
		}
		named = ledger.Append(named, e)
	}
	return named
}

func operations(events []ledger.Event, holds string) (all []string) {
	for _, e := range events {
		if strings.Contains(e.Evidence, holds) && !slices.Contains(all, e.Operation) {
			all = append(all, e.Operation)
		}
	}
	slices.Sort(all)
	return all
}

func TestAnItemWithoutARepositoryKeepsOnlyTheIDOfItsRevision(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		changes []string
		also    map[string]any
		names   bool
	}{
		"no repository":                     {nil, nil, false},
		"a gate of its workflow with paths": {[]string{"factory.toml", `command = "scope"`, "command = \"scope\"\nwhen = { paths = [\"**\"] }"}, nil, true},
		"a gate that asks about its files":  {[]string{"factory.toml", `person = "owner"`, "person = \"owner\"\nquestion = \"May it change {files}?\"\nyes = \"It goes on.\"\nno = \"It goes back.\""}, nil, true},
		"a repository":                      {nil, map[string]any{"Repository": "attic"}, true},
		"work on a commit":                  {nil, map[string]any{"Base": "b1"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := delivers(t, c.changes...)
			events := withNames(t, w.store.events, c.also)
			if ops := operations(events, fileName); !slices.Contains(ops, OpFinished) || !slices.Contains(ops, OpRevised) || !slices.Contains(ops, OpLimited) {
				t.Fatalf("only %v name files", ops)
			}
			held := false
			for n := 1; n <= len(events); n++ {
				_, state, err := Fold(events[:n])
				if err != nil {
					t.Fatal(err)
				}
				it := state.Items["sto_1"]
				if it == nil {
					continue
				}
				text, err := WriteItem(*it)
				if err != nil {
					t.Fatal(err)
				}
				has := bytes.Contains(text, []byte(fileName)) || bytes.Contains(text, []byte("+rain"))
				if held = held || has; has && !c.names {
					t.Fatalf("after event %d, %s, it holds the names of files: %s", n, events[n-1].Operation, text)
				}
			}
			_, state, _ := Fold(events)
			if got, want := state.Items["sto_1"].Revision.ID, w.item("sto_1").Revision.ID; got != want || got == "" {
				t.Errorf("it is at revision %q and not at %q", got, want)
			}
			rows, err := livesFrom(events, 0, 1)
			if err != nil {
				t.Fatal(err)
			}
			if inRows := strings.Contains(fmt.Sprint(rows.revisions["sto_1"], rows.items["sto_1"].State), fileName); held != c.names || inRows != c.names {
				t.Errorf("it holds the names of files: %t, and its live rows: %t", held, inRows)
			}
			goesOnFrom(t, events, w.now(), len(events)/4, len(events)/2)
		})
	}
}

func TestAnEventOfAnItemWithoutARepositoryNamesNoFile(t *testing.T) {
	t.Parallel()
	w := delivers(t)
	if ops := operations(w.store.events, `"Paths":[`); len(ops) != 0 {
		t.Errorf("%v name files\n%s", ops, w.history("sto_1"))
	}
	for _, op := range []string{OpRevised, OpLimited, OpFinished} {
		if !slices.ContainsFunc(w.store.events, func(e ledger.Event) bool { return e.Subject == "sto_1" && e.Operation == op }) {
			t.Errorf("there is no %s\n%s", op, w.history("sto_1"))
		}
	}
	before := len(w.store.events)
	w.settle()
	if more := w.store.events[before:]; len(more) != 0 {
		t.Errorf("a second look at the same files records %+v", more)
	}
	w.must(w.book.Create("sto_2", Created{Revision: Revision{ID: "one", Paths: []string{fileName}}}, owner))
	if ops := operations(w.store.events, fileName); len(ops) != 0 {
		t.Errorf("%v name the files that a new item came with", ops)
	}

	w = delivers(t, "factory.toml", `command = "scope"`, "command = \"scope\"\nwhen = { paths = [\"notes.txt\"] }")
	if ops := operations(w.store.events, `"notes.txt"`); !slices.Contains(ops, OpRevised) || !slices.Contains(ops, OpFinished) || !slices.Contains(ops, OpLimited) {
		t.Errorf("under a workflow that reads paths only %v name files\n%s", ops, w.history("sto_1"))
	}
}

func TestALedgerWithNamesOfFilesAndOneWithoutLeadToTheSameNextStep(t *testing.T) {
	t.Parallel()
	w := delivers(t)
	bare, named := w.store.events, withNames(t, w.store.events, nil)
	for _, events := range [][]ledger.Event{bare, named} {
		if err := ledger.Verify(events); err != nil {
			t.Fatal(err)
		}
	}
	next := func(events []ledger.Event) []Action {
		applied, state, err := Fold(events)
		if err != nil {
			t.Fatal(err)
		}
		due := slices.Clone(Decide(applied, state, w.now()))
		for i := range due {
			due[i].Revision.Paths, due[i].Revision.Files = nil, nil
		}
		return due
	}
	for n := range bare {
		if got, want := next(bare[:n+1]), next(named[:n+1]); !reflect.DeepEqual(got, want) {
			t.Fatalf("after event %d, %s, a ledger without names leads to\n%+v\nand one with them to\n%+v", n+1, bare[n].Operation, got, want)
		}
	}

	w = delivers(t, "factory.toml", `command = "scope"`, "command = \"scope\"\nwhen = { paths = [\"notes.txt\"] }")
	if w.ran("scope") == 0 {
		t.Errorf("a gate for a file that was changed did not run\n%s", w.history("sto_1"))
	}
}
