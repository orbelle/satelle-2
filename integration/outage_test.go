package integration

import (
	"slices"
	"strings"
	"testing"
)

func TestTheServerIsAwayAndComesBackAndNoWorkIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	prime, other := w.shared(w.newer, "items = 1")
	goOn := w.pauses("first")
	ids := prime.raises(2)
	w.await("an agent works on each machine, and the server knows of it", func() bool {
		s := prime.status()
		return s.workers() == 2 && s.Joined.Unsent == 0
	})

	for _, s := range slices.Backward(w.services) {
		s.kill()
	}
	w.await("the time of the prime has ended", func() bool { return strings.Contains(prime.ok("status"), "its time as orchestrator ended at ") })
	ids = append(ids, prime.raise("while the server is away", "Do it\nmake away made | changed"))
	goOn()
	for _, s := range w.services {
		s.start()
	}
	w.await("every story ends", func() bool { return prime.ended(ids...) })
	w.await("every event is sent", func() bool { return prime.status().Joined.Unsent == 0 && other.status().Joined.Unsent == 0 })
	w.endedOnce(prime.log(), ids...)
}
