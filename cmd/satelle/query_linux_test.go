package main

import (
	"fmt"
	"os"
	"testing"
)

func (w *world) ioOf(pid int) string {
	w.t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", pid))
	w.must(err)
	return string(data)
}

func TestAStreamReadsNothingWhileNothingChanges(t *testing.T) {
	t.Parallel()
	w := newNoted(t)
	id := w.story("A note", "a text", `category = "note"`)
	w.serve()
	w.until("serve asks the person", func() bool { return len(w.entries(id, "started")) == 1 })
	s := w.follows("--follow", question(`"stories":{},"actions":{},"messages":{},"releases":{},"runs":{},"events":{"order":["-id"],"most":1}`))
	if a := s.next("the answer"); a.row("stories", "id", id) == nil {
		t.Fatalf("at first it says %+v", a)
	}
	serve, reader := w.serving.Process.Pid, s.cmd.Process.Pid
	w.until("the stream reads nothing in five turns of an idle serve", func() bool {
		before := w.ioOf(reader)
		for range 5 {
			turn := w.ioOf(serve)
			w.until("serve takes a turn", func() bool { return w.ioOf(serve) != turn })
		}
		return w.ioOf(reader) == before
	})
	number := w.ok("message", "tell", id, "Hold it")
	for {
		if a := s.next("the message"); a.row("messages", "text", "Hold it") != nil {
			if fmt.Sprint(a.event(t)) != number {
				t.Errorf("the message is told as of event %d, and it is %s", a.event(t), number)
			}
			break
		}
	}
	w.stop()
}
