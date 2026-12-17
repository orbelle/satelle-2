package hub

import "github.com/orbelle/satelle/v2/factory"

// WatchInterval is how often the head watcher probes the store.
var WatchInterval = watchInterval

// Waiters is the number of long polls waiting on f's ledger.
func Waiters(f *factory.Factory) int {
	w := watchOf(f, nil)
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.waiters
}

// WatcherRunning reports whether the head watcher of f's ledger runs, and
// how often it has been started.
func WatcherRunning(f *factory.Factory) (bool, uint64) {
	w := watchOf(f, nil)
	return w.Running(), w.runs.Load()
}
