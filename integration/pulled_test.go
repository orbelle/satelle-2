package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func (m *machine) withoutLedger() *machine {
	t := m.w.t
	t.Helper()
	lacks := *m
	lacks.factory = filepath.Join(m.home, "lacks", filepath.Base(m.factory))
	if err := os.CopyFS(lacks.factory, os.DirFS(m.factory)); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(lacks.factory, ".satelle", "*", "*.db*"))
	if err != nil || len(files) == 0 {
		t.Fatalf("there is no ledger to take away: %v", err)
	}
	for _, file := range files {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	}
	return &lacks
}

func TestAPersonReadsAndChangesTheFactoryFromAMachineWithoutTheWholeLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	lead, whole := w.shared(w.newer, "items = 1")
	ended := lead.raise("An ode", "Do it\nmake ode made | changed", `tags = ["mood:wet"]`)
	lead.ok("message", "tell", ended, "Look at the rhyme")
	w.await("the first story ends", func() bool { return lead.ended(ended) })
	open := lead.raise("A song", "Do it\nmake song made | changed", `tags = ["after:sto_none"]`)
	lead.ok("message", "tell", open, "Wait for the ink")
	w.await("the server knows both stories", func() bool { return lead.status().Joined.Unsent == 0 })
	w.stop(whole.serving)

	var parts struct {
		Parts []struct{ Name string }
	}
	if err := json.Unmarshal([]byte(whole.ok("query", "--parts")), &parts); err != nil || len(parts.Parts) == 0 {
		t.Fatalf("no parts of a question are named: %v", err)
	}
	asks := [][]string{{"story", "ls"}, {"story", "show", ended}, {"story", "show", open}, {"log", ended}, {"log", open}, {"log"}}
	for _, args := range slices.Clone(asks) {
		asks = append(asks, append(slices.Clone(args), "--json"))
	}
	for _, part := range parts.Parts {
		choice := "{}"
		if part.Name == "work" {
			choice = `{"where":{"id":["` + ended + `","` + open + `"]}}`
		}
		asks = append(asks, []string{"query", `{"version":1,"parts":{"` + part.Name + `":` + choice + `}}`})
	}
	asks = append(asks, []string{"status", "--json"})
	said := func(m *machine, args []string) any {
		t.Helper()
		out := m.ok(args...)
		var read map[string]any
		if args[0] != "query" && args[0] != "status" {
			return out
		}
		if err := json.Unmarshal([]byte(out), &read); err != nil {
			t.Fatalf("%v prints %v: %s", args, err, out)
		}
		delete(read, "Machine")
		if joined, is := read["Joined"].(map[string]any); is {
			delete(joined, "Whole")
		}
		if last, is := read["last"].(map[string]any); is {
			delete(last, "at")
		}
		return read
	}
	whole.ok("join", "--as", "lead", "--no-service")
	lacks := whole.withoutLedger()
	for _, args := range asks {
		var with, without any
		w.await(strings.Join(args, " ")+" says the same without the ledger", func() bool {
			whole.ok("join", "--as", "lead", "--no-service")
			with, without = said(whole, args), said(lacks, args)
			return reflect.DeepEqual(with, without)
		})
	}
	if shown := lacks.ok("story", "show", ended); !strings.Contains(shown, "An ode") || !strings.Contains(lacks.ok("log", ended), "finished") {
		t.Errorf("the story that has ended is shown as\n%s", shown)
	}

	lacks.ok("story", "tag", open, "--add", "big")
	if all := lacks.stories(); !slices.ContainsFunc(all, func(s story) bool { return s.ID == open && slices.Contains(s.Tags, "big") }) {
		t.Errorf("after it was tagged the stories are %+v", all)
	}
	if out, err := lacks.satelle("query", `{"version":1,"parts":{"stories":{}}}`, "--follow"); err == nil || !strings.Contains(out, "needs the whole ledger of the factory trial") {
		t.Errorf("a question that is followed ends with %v\n%s", err, out)
	}
	if files, err := filepath.Glob(filepath.Join(lacks.factory, ".satelle", "*", "*.db*")); err != nil || len(files) != 0 {
		t.Errorf("the machine has kept %q, %v", files, err)
	}
}
