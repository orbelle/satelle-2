package pages_test

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestLongReadingsLeaveTimeToOthersAlsoTogether(t *testing.T) {
	const events = 3000
	for _, factories := range []int{1, 2} {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.long(events)
			paths := w.factories(factories)
			w.source.takes = time.Millisecond
			began := time.Now()
			for more := true; more; {
				var err error
				more, err = w.source.held.pages.Round(t.Context(), w.source, true)
				w.must(err)
			}
			for _, path := range paths {
				w.shows(path, "Stories 1")
			}
			reading := time.Duration(factories*events) * w.source.takes
			if ended := time.Now(); ended.Before(began.Add(reading * 3 / 2)) {
				t.Errorf("%d factories that are read for %s in all began at %s and were shown at %s", factories, reading, began, ended)
			}
			time.Sleep(time.Hour)
		})
	}
}
