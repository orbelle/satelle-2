package factory

import (
	"testing"
	"time"
)

func TestAC4AQueueWaitRecordsItsResourceAndBusySlotsForStatus(t *testing.T) {
	f, id, skew := waitStory(t)
	busy := func(n int) []CheckResult {
		results := queueWait(t, f, "wait", "queue")
		results[0].Slots = &Slots{Resource: "go-test", Busy: n, Capacity: 4}
		return results
	}
	s, _ := f.Snapshot()
	if err := f.RecordChecks(s, id, busy(4)); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	w := s.Items[id].CheckWait
	if w == nil || w.Slots == nil || *w.Slots != (Slots{Resource: "go-test", Busy: 4, Capacity: 4}) {
		t.Fatalf("AC4: recorded wait %+v", w)
	}
	if got, want := w.Reason(), "unit: queue on go-test, 4 of 4 slots busy"; got != want {
		t.Fatalf("AC4: status reason %q, want %q", got, want)
	}
	events := itemEvents(s, id)
	*skew = time.Minute
	if err := f.RecordChecks(s, id, busy(3)); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	if itemEvents(s, id) != events {
		t.Fatal("AC4: the same queue wait with another busy count was recorded again")
	}
	if got := (&CheckWait{Gate: "review", Cause: "quota", Reset: "12:00"}).Reason(); got != "review: quota until 12:00" {
		t.Fatalf("a wait without slots reads %q", got)
	}
}
