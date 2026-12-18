package replica

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newHub(t *testing.T) (*factory.Factory, *httptest.Server, *atomic.Int64) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	check(t, err)
	check(t, f.AddPrincipal("bob", "agent", kernel.Principal{Roles: []string{"developer"}}))
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "agent", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name = "test"
	proc.Members = map[string]kernel.Member{"self": {}}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	})
	check(t, err)
	var now atomic.Int64
	now.Store(time.Now().UnixMilli())
	f.Clock = func() time.Time { return time.UnixMilli(now.Load()) }
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	return f, srv, &now
}

func join(t *testing.T, f *factory.Factory, url, actor string) *Store {
	t.Helper()
	token, err := hub.AddToken(f, "bob", actor)
	check(t, err)
	dir := filepath.Join(t.TempDir(), "runtime")
	check(t, Join(t.Context(), dir, url, token))
	s, err := Open(dir)
	check(t, err)
	s.Timeout = time.Minute
	return s
}

func TestTwoMachines(t *testing.T) {
	f, srv, now := newHub(t)
	a := join(t, f, srv.URL, "bob")
	b := join(t, f, srv.URL, "agent")
	st := factory.StoryFile{Title: "machine A", Body: "## Intent\nKeep the body"}
	if _, err := b.NewStory("agent", st); err == nil {
		t.Fatal("agent has no intake role")
	}
	if _, err := b.NewStory("bob", st); err == nil {
		t.Fatal("wrong actor accepted")
	}
	r, err := a.NewStory("bob", st)
	check(t, err)
	_, err = a.ConfirmStory("bob", r.ID)
	check(t, err)
	check(t, b.Sync(t.Context(), false))
	state, err := b.Snapshot()
	check(t, err)
	if state.Items[r.ID].Fields["intent"] != "Keep the body" {
		t.Fatal(state.Items[r.ID])
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, s := range []*Store{a, b} {
		go func() {
			<-start
			_, err := s.Claim(s.Principal, factory.Claim{Item: r.ID, Interactive: s == a})
			results <- err
		}()
	}
	close(start)
	x, y := <-results, <-results
	if (x == nil) == (y == nil) {
		t.Fatalf("race: %v / %v", x, y)
	}
	check(t, b.Sync(t.Context(), false))
	state, err = b.Snapshot()
	check(t, err)
	if state.Items[r.ID].Lease.Owner != "agent" {
		now.Add(301000)
		_, err = b.Claim("agent", factory.Claim{Item: r.ID})
		check(t, err)
	}
	state, err = b.Snapshot()
	check(t, err)
	epoch := state.Items[r.ID].Epoch
	b.Epoch = epoch
	b.Origin.Session = "offline"
	if _, err := b.Observe("claim", r.ID, map[string]any{}, false); err == nil {
		t.Fatal("queued a claim")
	}
	_, err = b.Observe(factory.OpTripwire, r.ID, map[string]any{"path": "x"}, false)
	check(t, err)
	pending, err := b.remote.outbox()
	check(t, err)
	now.Add(301000)
	_, err = a.Claim("bob", factory.Claim{Item: r.ID, Interactive: true})
	check(t, err)
	if err := b.Push("agent", r.ID, epoch, "", strings.Repeat("b", 40)); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatal("stale push", err)
	}
	if _, err := b.Present("agent", r.ID, epoch, strings.Repeat("b", 40)); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatal("stale presentation", err)
	}
	check(t, writeAtomic(b.remote.path("outbox.jsonl"), pending))
	check(t, b.Sync(t.Context(), false))
	// The hub records the late tripwire in its observation log, which
	// replicas do not pull: read it at the hub.
	state, err = f.Snapshot()
	check(t, err)
	obs, err := state.Observations()
	check(t, err)
	n := 0
	for _, e := range obs {
		if e.Operation == factory.OpTripwire {
			n++
			if e.Epoch != epoch || !strings.Contains(e.Evidence, `"stale":true`) || !strings.Contains(e.Evidence, `"late":true`) {
				t.Fatal(e)
			}
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
	srv.Close()
	if _, err := a.NewStory("bob", st); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatal(err)
	}
	if _, err := a.Snapshot(); err != nil || a.remote.hasOutbox() {
		t.Fatal("offline read or queued write", err)
	}
}

func TestRestoreAndForkQuarantineBeforeReplay(t *testing.T) {
	for _, fork := range []bool{true, false} {
		f, srv, _ := newHub(t)
		s := join(t, f, srv.URL, "bob")
		path := filepath.Join(f.Dir, "state.json")
		backup, err := os.ReadFile(path)
		check(t, err)
		_, err = s.NewStory("bob", factory.StoryFile{Title: "original"})
		check(t, err)
		_, err = s.Observe(factory.OpWouldRefuse, "item", map[string]string{"why": "offline"}, false)
		check(t, err)
		check(t, writeAtomic(path, backup))
		if fork {
			_, err = f.NewStory("bob", factory.StoryFile{Title: "fork"})
			check(t, err)
		}
		if err := s.Sync(t.Context(), false); !errors.Is(err, ErrQuarantined) {
			t.Fatal(err)
		}
		if _, err := s.NewStory("bob", factory.StoryFile{Title: "blocked"}); !errors.Is(err, ErrQuarantined) {
			t.Fatal(err)
		}
		if err := s.Refresh(time.Second, true); !errors.Is(err, ErrQuarantined) {
			t.Fatal(err)
		}
		if _, err := s.Snapshot(); err != nil || !s.remote.hasOutbox() {
			t.Fatal(err)
		}
		check(t, s.Sync(t.Context(), true))
		arch, err := filepath.Glob(s.remote.path("replica-*/outbox.jsonl"))
		check(t, err)
		if len(arch) != 1 {
			t.Fatal(arch)
		}
		data, err := os.ReadFile(arch[0])
		check(t, err)
		if !bytes.Contains(data, []byte("offline")) {
			t.Fatal("missing evidence")
		}
		state, err := f.Snapshot()
		check(t, err)
		for _, e := range state.Events {
			if e.Operation == factory.OpWouldRefuse {
				t.Fatal("merged stale observations")
			}
		}
		if e := state.Events[len(state.Events)-1]; e.Operation != "replica.diverged" || !strings.Contains(e.Evidence, factory.BlobDigest(data)) {
			t.Fatal(e)
		}
	}
}

func TestTamperAndReset(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	for name, tamper := range map[string]func(){
		"garbage": func() { check(t, writeAtomic(s.remote.dbPath(), []byte("{}"))) },
		"header":  func() { execDB(t, s, `UPDATE head SET header = replace(header, '"bob"', '"eve"')`) },
		"seal":    func() { execDB(t, s, `UPDATE head SET seal = 'sha256:00'`) },
	} {
		tamper()
		if _, err := Snapshot(s.remote.dir); !errors.Is(err, ErrQuarantined) {
			t.Fatal(name, err)
		}
		check(t, Reset(t.Context(), s.remote.dir))
	}
}

func TestNoNetworkOnFreshRead(t *testing.T) {
	f, _, _ := newHub(t)
	var count atomic.Int64
	h := hub.NewHandler(f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1); h.ServeHTTP(w, r) }))
	defer srv.Close()
	s := join(t, f, srv.URL, "bob")
	for deadline := time.Now().Add(30 * time.Second); ; {
		check(t, s.Sync(context.Background(), false))
		count.Store(0)
		if age, ok := s.Age(); ok && age < time.Second {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the replica was never fresh within a second of a sync")
		}
	}
	check(t, s.Refresh(time.Second, false))
	_, err := s.Snapshot()
	check(t, err)
	if count.Load() != 0 {
		t.Fatal(count.Load())
	}
}

func TestReadBudgetIncludesBusyWriter(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	check(t, lock(s.remote.path("sync.lock"), func() error {
		if err := s.Refresh(30*time.Millisecond, true); err == nil {
			t.Fatal("busy refresh succeeded")
		}
		_, err := s.Snapshot()
		return err
	}))
}

// A command can be the first contact with a restored hub. A check on
// subsequent pull alone would be too late to prevent the write.
func TestGuardChecksHistoryBeforeFirstWrite(t *testing.T) {
	f, srv, _ := newHub(t)
	s := join(t, f, srv.URL, "bob")
	path := filepath.Join(f.Dir, "state.json")
	backup, err := os.ReadFile(path)
	check(t, err)
	_, err = s.NewStory("bob", factory.StoryFile{Title: "before rollback"})
	check(t, err)
	check(t, writeAtomic(path, backup))
	if _, err := s.NewStory("bob", factory.StoryFile{Title: "must not be appended"}); !errors.Is(err, ErrQuarantined) {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	check(t, err)
	if !bytes.Equal(after, backup) {
		t.Fatal("restored ledger changed before quarantine")
	}
}

func TestLongPollDoesNotBlockLocalWrite(t *testing.T) {
	f, _, _ := newHub(t)
	h := hub.NewHandler(f)
	waiting := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("wait") == "25" {
			waiting <- struct{}{}
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	s := join(t, f, srv.URL, "bob")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Wait(ctx) }()
	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("monitor did not poll")
	}
	_, err := s.NewStory("bob", factory.StoryFile{Title: "while watching"})
	check(t, err)
	check(t, <-done)
}
