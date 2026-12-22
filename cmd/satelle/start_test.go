package main

import (
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/host"
)

func TestAC1AC4AC5AC6AnAutoQueueIsStartedOnDemandFromTheCommandLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "min = 1", "min = 3", "workflows/factory.toml", "at_once = 1", "")
	w.refused("queue release holds nothing that waits", "start", "release")
	one := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("approved", one)
	var queues []host.Line
	w.until("the queue waits for more", func() bool {
		queues = w.status().Queues
		return len(queues) == 1
	})
	if l := queues[0]; l.Queue != "release" || l.Do != "start release" || l.What != "queue release holds 1 and starts with 3" {
		t.Fatalf("status says %+v", l)
	}
	if out := w.ok("status"); !strings.Contains(out, "start release") {
		t.Fatalf("status does not name the command:\n%s", out)
	}
	var all sync.WaitGroup
	made := make(chan string, 6)
	for range cap(made) {
		all.Go(func() {
			if out, err := w.run("start", "release"); err == nil {
				made <- out
			}
		})
	}
	all.Wait()
	if len(made) != 1 {
		t.Fatalf("%d starts made a task", len(made))
	}
	task := <-made
	w.at("done", one, task)
	if n := len(w.items()); n != 2 {
		t.Fatalf("there are %d items and not a story and its task", n)
	}
	if out := w.ok("log", task); !strings.Contains(out, "started it on demand") {
		t.Fatalf("the ledger does not say that it was on demand:\n%s", out)
	}
	w.stop()
}

func TestAC2AC3AStartOnDemandIsRefusedWithTheReason(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "min = 1", "min = 3\nby = [\"lawyer\"]", "workflows/release.toml", `command = "merge-candidate"`, `person = "owner"`)
	one := w.story("Part one", part("one", "2", "2"))
	w.serve()
	w.at("approved", one)
	w.refused("queue release is started on demand by lawyer, and ", "start", "release")
	w.edit("workflows/factory.toml", `by = ["lawyer"]`, `by = ["owner"]`)
	w.commit(w.factory, "The owner may")
	w.ok("apply")
	w.ok("start", "release")
	two := w.story("Part two", part("two", "3", "3"))
	w.at("approved", two)
	w.refused("queue release holds 1 and has 1 of 1 tasks open", "start", "release")
	w.stop()
}
