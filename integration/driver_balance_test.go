package integration

import (
	"context"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const balanceInterval = 30 * time.Second

func balancedHub(t *testing.T) *joinedHub {
	t.Helper()
	return joinedHubOver(t, driverRepoTuned(t, false, func(project string) {
		for file, from := range map[string]string{"satelle.toml": "max_parallel = 2\n", "agents.toml": "max_parallel = 2\nlaunch"} {
			path := filepath.Join(project, file)
			b, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(b), from) {
				t.Fatalf("%s does not hold %q: %v", file, from, err)
			}
			to := "max_parallel = 4\n"
			if file == "agents.toml" {
				to = "launch"
			}
			writeFile(t, path, strings.Replace(string(b), from, to, 1))
		}
	}))
}

type follower struct {
	stop chan struct{}
	done chan struct{}
}

func (m *machine) follow(t *testing.T) *follower {
	t.Helper()
	f := &follower{stop: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	moved := make(chan struct{}, 1)
	go m.store.Follow(ctx, func(r replica.Followed) {
		if r.Moved {
			select {
			case moved <- struct{}{}:
			default:
			}
		}
	})
	go func() {
		defer close(f.done)
		defer cancel()
		for {
			if err := m.d.Sweep(t.Context()); err != nil && t.Context().Err() == nil {
				m.d.Log.Write([]byte("sweep: " + err.Error() + "\n"))
			}
			var due <-chan time.Time
			if next := m.d.Next(); !next.IsZero() {
				due = time.After(time.Until(next))
			}
			select {
			case <-f.stop:
				return
			case <-t.Context().Done():
				return
			case <-moved:
			case <-due:
			}
		}
	}()
	return f
}

func (f *follower) halt() {
	close(f.stop)
	<-f.done
}

func sessionsByHost(s *factory.State, now int64) map[string][]string {
	out := map[string][]string{}
	for id, it := range s.Items {
		if it.HoldsPerformerSlot(now) {
			out[it.SessionHost()] = append(out[it.SessionHost()], id)
		}
	}
	return out
}
