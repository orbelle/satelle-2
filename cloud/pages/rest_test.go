package pages_test

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestALongReadingLeavesHalfTheTimeToOthers(t *testing.T) {
	for what, c := range map[string]struct {
		events, factories int
		least, most       time.Duration
	}{
		"a short ledger":            {400, 1, 400 * time.Millisecond, 400 * time.Millisecond},
		"a long one":                {3000, 1, 5500 * time.Millisecond, 6 * time.Second},
		"two long ones at one time": {3000, 2, 10500 * time.Millisecond, 11 * time.Second},
	} {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.long(c.events)
			paths := w.factories(c.factories)
			w.source.takes = time.Millisecond
			began := time.Now()
			var pages sync.WaitGroup
			for _, path := range paths {
				pages.Go(func() { w.page(path) })
			}
			pages.Wait()
			if ended := time.Now(); ended.Before(began.Add(c.least)) || ended.After(began.Add(c.most)) {
				t.Errorf("%s of %d events, each read in 1ms, began at %s and was shown at %s", what, c.events, began, ended)
			}
			time.Sleep(time.Hour)
		})
	}
}
