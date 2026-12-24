package main

import (
	"encoding/json"
	"os"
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
