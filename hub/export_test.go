package hub

import (
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

// WatchInterval is how often the head watcher probes the store.
var WatchInterval = watchInterval

// Waiters is the number of long polls waiting on f's ledger.
func Waiters(f *factory.Factory) int {
	w := watchOf(f, nil, 0)
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waiters
}

// WatcherRunning reports whether the head watcher of f's ledger runs, and
// how often it has been started.
func WatcherRunning(f *factory.Factory) (bool, uint64) {
	w := watchOf(f, nil, 0)
	return w.Running(), w.runs.Load()
}

func SetProbe(f *factory.Factory, d time.Duration) { watchOf(f, nil, d) }
