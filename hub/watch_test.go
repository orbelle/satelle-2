package hub_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/storetest"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

// counting counts what a store hands out: head reads, and event reads of
// the whole chain or after a sequence.
type counting struct {
	factory.LedgerStore
	heads, full, after atomic.Int64
}

func (c *counting) LoadHead() (factory.Head, *factory.State, error) {
	c.heads.Add(1)
	return c.LedgerStore.LoadHead()
}

func (c *counting) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	if after == 0 {
		c.full.Add(1)
	} else {
		c.after.Add(1)
	}
	return c.LedgerStore.ReadEvents(after, limit)
}

// testHub is a hub over one store: its factory, a client, and a writer
// standing for another process on the host, which opened the store itself
// (no in-process commit signal reaches the hub from it).
type testHub struct {
	f      *factory.Factory
	c      *hub.Client
	view   *factory.LedgerView
	mem    *storetest.MemStore // the mem store, for tampering
	reads  *counting           // the mem store as the hub reads it
	other  func(t *testing.T, title string)
	dir    string
	server *httptest.Server
}

var stores = []string{"file", "sqlite", "mem"}

func newTestHub(t *testing.T, store string) *testHub {
	t.Helper()
	h := &testHub{dir: t.TempDir()}
	var err error
	switch store {
	case "file":
		if h.f, err = factory.InitOwned(h.dir, "test", factory.Owner{Name: "owner"}); err != nil {
			t.Fatal(err)
		}
		h.other = func(t *testing.T, title string) { commitFromAnotherProcess(t, h.dir, title) }
	case "sqlite":
		created, err := factory.OpenSQLite(h.dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = factory.InitOwnedIn(created, "test", factory.Owner{Name: "owner"}); err != nil {
			t.Fatal(err)
		}
		if err := created.Close(); err != nil {
			t.Fatal(err)
		}
		h.f = &factory.Factory{Dir: h.dir}
		h.other = func(t *testing.T, title string) { commitFromAnotherProcess(t, h.dir, title) }
	case "mem":
		h.mem = storetest.NewMemStore()
		if _, err = factory.InitOwnedIn(h.mem, "test", factory.Owner{Name: "owner"}); err != nil {
			t.Fatal(err)
		}
		h.reads = &counting{LedgerStore: h.mem}
		h.f = &factory.Factory{Store: h.reads, Dir: h.dir}
		direct := &factory.Factory{Store: h.mem, Dir: h.dir}
		h.other = func(t *testing.T, title string) {
			if _, err := direct.NewStory("owner", factory.StoryFile{Title: title}); err != nil {
				t.Error(err)
			}
		}
	}
	token, err := hub.AddToken(h.f, "owner", "owner")
	if err != nil {
		t.Fatal(err)
	}
	h.server = httptest.NewServer(hub.NewHandler(h.f))
	t.Cleanup(h.server.Close)
	if h.c, err = hub.NewClient(h.server.URL, token); err != nil {
		t.Fatal(err)
	}
	h.view = factory.View(h.f)
	if h.reads != nil { // count only what the hub reads, not the setup's transactions
		h.reads.heads.Store(0)
		h.reads.full.Store(0)
		h.reads.after.Store(0)
	}
	return h
}

// commitFromAnotherProcess commits a story to the file store at dir from a
// child process, as the CLI on the hub host does (SPEC 7).
func commitFromAnotherProcess(t *testing.T, dir, title string) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "SATELLE_HUB_TEST_COMMIT="+dir, "SATELLE_HUB_TEST_TITLE="+title)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("commit from another process: %v\n%s", err, out)
	}
}

// TestMain runs the commit helper instead of the tests when
// commitFromAnotherProcess starts this binary as one
// (SATELLE_HUB_TEST_COMMIT set). The helper is not a test of its own, so a
// normal run neither runs nor skips it.
func TestMain(m *testing.M) {
	if dir := os.Getenv("SATELLE_HUB_TEST_COMMIT"); dir != "" {
		f := &factory.Factory{Dir: dir}
		if _, err := f.NewStory("owner", factory.StoryFile{Title: os.Getenv("SATELLE_HUB_TEST_TITLE")}); err != nil {
			fmt.Fprintln(os.Stderr, "commit helper:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func head(t *testing.T, h *testHub) uint64 {
	t.Helper()
	rep, err := h.c.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return rep.Head.Seq
}

// polls starts n long polls after the head and returns once all of them
// wait in the hub; done is closed when every poll has returned.
func polls(t *testing.T, h *testHub, n int, after uint64, wait int) (replies []hub.Reply, finished []time.Time, done chan struct{}) {
	t.Helper()
	replies, finished, done = make([]hub.Reply, n), make([]time.Time, n), make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rep, err := h.c.Events(context.Background(), after, wait)
			if err != nil {
				t.Error(err)
			}
			replies[i], finished[i] = rep, time.Now()
		}()
	}
	go func() { wg.Wait(); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for hub.Waiters(h.f) != n {
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d polls waiting", hub.Waiters(h.f), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return replies, finished, done
}

// AC1: requests while the head has not moved are answered from one cached
// State, reading only the head: one full load per head, not one per request.
func TestHubLoadsOncePerHead(t *testing.T) {
	for _, store := range stores {
		t.Run(store, func(t *testing.T) {
			h := newTestHub(t, store)
			const requests = 30
			for range requests {
				if _, err := h.c.Snapshot(t.Context()); err != nil {
					t.Fatal(err)
				}
				if _, err := h.c.Events(t.Context(), 0, 0); err != nil {
					t.Fatal(err)
				}
			}
			if got := h.view.Loads(); got != 1 {
				t.Fatalf("%d store loads for %d requests at one head", got, 2*requests)
			}
			if got := h.view.Probes(); got != 2*requests {
				t.Fatalf("%d head reads for %d requests", got, 2*requests)
			}
			if h.reads != nil && (h.reads.full.Load() != 1 || h.reads.after.Load() != 0 || h.reads.heads.Load() != 2*requests) {
				t.Fatalf("store reads: chain %d, after %d, head %d", h.reads.full.Load(), h.reads.after.Load(), h.reads.heads.Load())
			}
			// A new head is loaded once, then served from the cache again.
			h.other(t, "moves the head")
			for range requests {
				if _, err := h.c.Snapshot(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if got := h.view.Loads(); got != 2 {
				t.Fatalf("%d store loads over two heads", got)
			}
		})
	}
}

// AC2: a moved head is caught up with only the events after the cached
// head, verified onto its chain; a head that does not extend the chain is
// never spliced onto it, and a replica ahead of it is refused as diverged.
func TestHubCatchesUpAfterCachedHead(t *testing.T) {
	t.Run("mem", func(t *testing.T) {
		h := newTestHub(t, "mem")
		before := head(t, h)
		h.other(t, "one")
		h.other(t, "two")
		rep, err := h.c.Events(t.Context(), before, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Events) != 2 || rep.Head.Seq != before+2 {
			t.Fatalf("caught up to %d with %d events", rep.Head.Seq, len(rep.Events))
		}
		if h.reads.full.Load() != 1 || h.reads.after.Load() != 1 {
			t.Fatalf("catch-up read the whole chain %d times, after the head %d times", h.reads.full.Load(), h.reads.after.Load())
		}
		// An event after the cached head that does not continue its chain.
		h.other(t, "three")
		h.mem.TamperEvent(before + 3)
		if _, err := h.c.Snapshot(t.Context()); err == nil {
			t.Fatal("served a chain that does not verify")
		}
	})
	t.Run("file", func(t *testing.T) {
		h := newTestHub(t, "file")
		path := filepath.Join(h.dir, "state.json")
		backup, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		restored := head(t, h)
		h.other(t, "after the backup")
		ahead := head(t, h)
		if ahead != restored+1 || h.view.Loads() != 2 {
			t.Fatalf("head %d after %d, %d loads", ahead, restored, h.view.Loads())
		}
		// The hub's ledger is restored from the backup: the cached chain is
		// not extended, the store is served as it is, and a replica at the
		// lost head is refused as diverged, as today.
		tmp := path + ".restore"
		if err := os.WriteFile(tmp, backup, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
		if _, err := h.c.Events(t.Context(), ahead, 0); !errors.Is(err, hub.ErrDiverged) {
			t.Fatalf("replica ahead of a restored hub: %v", err)
		}
		if got := head(t, h); got != restored {
			t.Fatalf("hub serves head %d, store holds %d", got, restored)
		}
	})
}

// AC3: 20 polls waiting on a hub return within 100 ms of a command
// committed through it, with the new events, from one store read.
func TestCommitThroughHubWakesEveryPoll(t *testing.T) {
	for _, store := range stores {
		t.Run(store, func(t *testing.T) {
			h := newTestHub(t, store)
			at := head(t, h)
			loads, own := h.view.Loads(), h.view.Own()
			replies, finished, done := polls(t, h, 20, at, 10)
			rep, err := h.c.Command(t.Context(), hub.Command{Op: "story.new", Story: &factory.StoryFile{Title: "wakes them"}})
			if err != nil {
				t.Fatal(err)
			}
			committed := time.Now()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("polls did not return")
			}
			for i, r := range replies {
				if late := finished[i].Sub(committed); testutil.Overran(late, 100*time.Millisecond) {
					t.Errorf("poll %d returned %v after the commit", i, late)
				}
				if r.Position != rep.Position || len(r.Events) != int(rep.Head.Seq-at) || r.Events[len(r.Events)-1].Op != "story.new" {
					t.Errorf("poll %d: %+v at %+v, want the commit's events to %+v", i, r.Events, r.Position, rep.Position)
				}
			}
			if got := h.view.Loads() - loads + h.view.Own() - own; got != 1 {
				t.Fatalf("%d store loads and own commits taken for 20 polls woken by one commit", got)
			}
		})
	}
}

// AC4: a commit by another process that opened the store itself is noticed
// by one head watcher within 500 ms, which wakes every poll; with no poll
// waiting, the watcher does not run.
func TestHeadWatcherWakesPollsOnAnotherProcessCommit(t *testing.T) {
	for _, store := range stores {
		t.Run(store, func(t *testing.T) {
			h := newTestHub(t, store)
			at := head(t, h)
			if running, runs := hub.WatcherRunning(h.f); running || runs != 0 {
				t.Fatal("the watcher runs with no poll waiting")
			}
			replies, finished, done := polls(t, h, 20, at, 10)
			h.other(t, "from the CLI")
			committed := time.Now()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("polls did not return")
			}
			for i, r := range replies {
				if late := finished[i].Sub(committed); testutil.Overran(late, 500*time.Millisecond) {
					t.Errorf("poll %d returned %v after the commit", i, late)
				}
				if r.Head.Seq != at+1 || len(r.Events) != 1 || r.Events[0].Op != "story.new" {
					t.Errorf("poll %d: %d events to head %d", i, len(r.Events), r.Head.Seq)
				}
			}
			if _, runs := hub.WatcherRunning(h.f); runs != 1 {
				t.Fatalf("%d watchers for 20 polls", runs)
			}
			// Idle: the watcher stops and reads nothing more.
			deadline := time.Now().Add(5 * time.Second)
			for running, _ := hub.WatcherRunning(h.f); running; running, _ = hub.WatcherRunning(h.f) {
				if time.Now().After(deadline) {
					t.Fatal("the watcher still runs with no poll waiting")
				}
				time.Sleep(10 * time.Millisecond)
			}
			probes := h.view.Probes()
			time.Sleep(3 * hub.WatchInterval)
			if got := h.view.Probes(); got != probes {
				t.Fatalf("an idle hub read the head %d times", got-probes)
			}
		})
	}
}

// AC5: a poll whose wait ends with no commit returns an empty page at the
// same head, and the hub read nothing from the store on its behalf: no load,
// and only the one watcher's head probes, however many polls wait.
func TestPollTimesOutWithoutReading(t *testing.T) {
	for _, store := range stores {
		t.Run(store, func(t *testing.T) {
			h := newTestHub(t, store)
			at := head(t, h)
			loads := h.view.Loads()
			var full, after int64
			if h.reads != nil {
				full, after = h.reads.full.Load(), h.reads.after.Load()
			}
			replies, _, done := polls(t, h, 20, at, 1)
			probes, start := h.view.Probes(), time.Now()
			<-done
			ticks := uint64(time.Since(start)/hub.WatchInterval) + 2
			for i, r := range replies {
				if len(r.Events) != 0 || r.Head.Seq != at || r.State != nil {
					t.Errorf("poll %d: %d events at %d", i, len(r.Events), r.Head.Seq)
				}
			}
			if got := h.view.Loads() - loads; got != 0 {
				t.Fatalf("%d store loads while polls waited", got)
			}
			if got := h.view.Probes() - probes; got > ticks {
				t.Fatalf("%d head reads by 20 waiting polls, one watcher makes at most %d", got, ticks)
			}
			if h.reads != nil && (h.reads.full.Load() != full || h.reads.after.Load() != after) {
				t.Fatal("events read while polls waited")
			}
		})
	}
}
