package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func (w *world) shows(args []string) (shown any) {
	w.t.Helper()
	w.json(&shown, args...)
	if s, ok := shown.(map[string]any); ok {
		delete(s, "Machine")
	}
	return shown
}

func TestTheListsAndTheLogShowEachEventAtOnceWhileServeWritesAndAfterItStopped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.story("Part first", part("first", "2", "2"))
	w.serve()
	w.at("done", first)
	second := w.story("Part second", part("second", "2", "2"))
	if it, ok := w.items()[second]; !ok || it.Title != "Part second" {
		t.Errorf("the list does not hold the story that was just raised: %+v", it)
	}
	was := w.entries(second, "")
	if len(was) == 0 || was[0].Did != "created" {
		t.Errorf("the log of the story that was just raised holds %+v", was)
	}
	w.until("the second story is done", func() bool {
		now := w.entries(second, "")
		if len(now) < len(was) || !reflect.DeepEqual(now[:len(was)], was) {
			t.Fatalf("the log held\n%+v\nand holds\n%+v", was, now)
		}
		was = now
		return w.items()[second].Step == "done"
	})
	if steps := w.moves(second); len(steps) == 0 || steps[len(steps)-1] != "done" {
		t.Errorf("the list has the story at its end, and the log says that it went to %v", steps)
	}
	w.stop()
	for _, args := range [][]string{{"story", "ls"}, {"story", "show", first}, {"story", "show", second}, {"status"}, {"log", first}, {"log", second}} {
		kept := w.shows(args)
		if _, err := os.Stat(w.path("runtime/state.db")); err != nil {
			t.Fatal(err)
		}
		w.must(os.Remove(w.path("runtime/state.db")))
		anew := w.shows(args)
		if !reflect.DeepEqual(kept, anew) {
			a, _ := json.Marshal(kept)
			b, _ := json.Marshal(anew)
			t.Errorf("%v shows\n%s\nand of the whole ledger\n%s", args, a, b)
		}
	}
}

func TestACommandPrintsAndEndsTheSameWhenItMakesTheStateAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.story("A story", "a text")
	remade := w.path("runtime/remade")
	type result struct {
		out, fault string
		code       int
	}
	for _, args := range [][]string{{"story", "ls", "--json"}, {"query", question(`"stories":{}`)}, {"story", "show", "sto_none"}} {
		runs := func() result {
			t.Helper()
			var out, fault bytes.Buffer
			cmd := w.command(args...)
			cmd.Stdout, cmd.Stderr = &out, &fault
			cmd.Run()
			said := out.String()
			if args[0] == "query" {
				var answer map[string]any
				w.must(json.Unmarshal(out.Bytes(), &answer))
				delete(answer, "last")
				text, err := json.Marshal(answer)
				w.must(err)
				said = string(text)
			}
			return result{said, fault.String(), cmd.ProcessState.ExitCode()}
		}
		left := func() int {
			t.Helper()
			files, err := filepath.Glob(filepath.Join(remade, "*"))
			w.must(err)
			return len(files)
		}
		want := runs()
		if n := left(); n != 0 {
			t.Fatalf("%v leaves %d lines with a good state, so this shows nothing", args, n)
		}
		w.must(os.Remove(w.path("runtime/state.db")))
		if got := runs(); got != want || left() != 1 {
			t.Errorf("%v gives\n%+v\nwith a kept state, and leaves %d lines and gives\n%+v\nwithout", args, want, left(), got)
		}
		w.must(os.RemoveAll(remade))
		w.write(remade, "in the way")
		w.must(os.Remove(w.path("runtime/state.db")))
		if got := runs(); got != want {
			t.Errorf("%v gives\n%+v\nwith a kept state, and when the line cannot be written\n%+v", args, want, got)
		}
		w.must(os.Remove(remade))
	}
}
