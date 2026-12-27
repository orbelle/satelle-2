package pages_test

import (
	"sync"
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
			var pages sync.WaitGroup
			for _, path := range paths {
				pages.Go(func() { w.page(path) })
			}
			pages.Wait()
			reading := time.Duration(factories*events) * w.source.takes
			if ended := time.Now(); ended.Before(began.Add(reading * 3 / 2)) {
				t.Errorf("%d pages that read for %s in all began at %s and were shown at %s", factories, reading, began, ended)
			}
			time.Sleep(time.Hour)
		})
	}
}
