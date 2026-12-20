package replica

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/storetest"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
)

type hostedStore struct {
	*storetest.MemStore
	loads atomic.Int64
	head  atomic.Pointer[factory.Head]
	obsMu sync.Mutex
	lines []factory.ObsLine
	ids   map[string]bool
}

func (h *hostedStore) LoadHead() (factory.Head, *factory.State, error) {
	h.loads.Add(1)
	return h.MemStore.LoadHead()
}

func (h *hostedStore) HeadMovesWithState() bool { return true }

func (h *hostedStore) ProbeHead() (factory.Head, error) { return *h.head.Load(), nil }

func (h *hostedStore) Commit(expected factory.Head, events []factory.Event, state *factory.State) error {
	if err := h.MemStore.Commit(expected, events, state); err != nil {
		return err
	}
	if len(events) != 0 {
		head := factory.HeadOf(events)
		h.head.Store(&head)
	}
	return nil
}

func (h *hostedStore) AppendObservation(line factory.ObsLine, m factory.ObsMatch, dup func(factory.ObsLine) bool) (bool, error) {
	h.obsMu.Lock()
	defer h.obsMu.Unlock()
	if h.ids[line.ID] {
		return false, nil
	}
	if dup != nil && m.ID == "" {
		for _, o := range h.lines {
			if m.Matches(o) && dup(o) {
				return false, nil
			}
		}
	}
	var n uint64
	var hash string
	if k := len(h.lines); k > 0 {
		n, hash = h.lines[k-1].N, h.lines[k-1].Hash
	}
	next, _, err := factory.NextObsLine(line, n, hash)
	if err != nil {
		return false, err
	}
	if h.ids == nil {
		h.ids = map[string]bool{}
	}
	h.lines, h.ids[next.ID] = append(h.lines, next), true
	return true, nil
}

func (h *hostedStore) ScanObservations(m factory.ObsMatch, fn func(factory.ObsLine) bool) error {
	h.obsMu.Lock()
	lines := slices.Clone(h.lines)
	h.obsMu.Unlock()
	for _, o := range lines {
		if m.Matches(o) && !fn(o) {
			return nil
		}
	}
	return nil
}

func (h *hostedStore) ObservationTail() (uint64, string, error) {
	h.obsMu.Lock()
	defer h.obsMu.Unlock()
	if len(h.lines) == 0 {
		return 0, "", nil
	}
	last := h.lines[len(h.lines)-1]
	return last.N, last.Hash, nil
}

func (h *hostedStore) logged() []factory.ObsLine {
	h.obsMu.Lock()
	defer h.obsMu.Unlock()
	return slices.Clone(h.lines)
}

type hostedHub struct {
	f        *factory.Factory
	store    *hostedStore
	url      string
	commands atomic.Int64
}

func newHostedHub(t *testing.T) *hostedHub {
	t.Helper()
	sized := factory.NewFileStore(sizedHub(t).Dir)
	_, state, err := sized.LoadHead()
	check(t, err)
	events, err := sized.ReadEvents(0, 0)
	check(t, err)
	mem := storetest.NewMemStore()
	check(t, mem.Commit(factory.Head{}, events, state))
	h := &hostedHub{store: &hostedStore{MemStore: mem}}
	head := factory.HeadOf(events)
	h.store.head.Store(&head)
	h.f = &factory.Factory{Dir: t.TempDir(), Store: factory.NewCachedLedger(h.store)}
	check(t, h.f.AddPrincipal("bob", "nuc", kernel.Principal{Roles: []string{"developer"}}))
	handler := hub.NewHandler(h.f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/command" {
			h.commands.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

func (h *hostedHub) host(t *testing.T, actor string) *Store {
	t.Helper()
	token, err := hub.AddToken(h.f, "bob", actor)
	check(t, err)
	dir := filepath.Join(t.TempDir(), "runtime")
	check(t, Join(t.Context(), dir, h.url, token))
	s, err := Open(dir)
	check(t, err)
	s.Origin = factory.Origin{Host: actor}
	return s
}

func queueOutbox(t *testing.T, h *hostedHub, nuc *Store, queued int) factory.Head {
	t.Helper()
	var outbox bytes.Buffer
	enc := json.NewEncoder(&outbox)
	for i := range queued {
		op := []string{factory.OpTripwire, factory.OpHookGap}[i%2]
		o := factory.Observation{ID: fmt.Sprintf("obs_nuc_%d", i), Op: op, Item: "sess-nuc", At: time.Now(),
			Evidence: json.RawMessage(`{"harness":"claude","path":"/home/nuc/outside"}`)}
		origin := factory.Origin{Host: "nuc", Session: fmt.Sprintf("sess-%d", i%3)}
		check(t, enc.Encode(hub.Command{Op: "observe", Observation: &o, Expected: nuc.Principal, Origin: origin}))
	}
	check(t, writeAtomic(nuc.remote.path("outbox.jsonl"), outbox.Bytes()))
	head, err := h.f.Head()
	check(t, err)
	h.commands.Store(0)
	return head
}

func TestAC3AnOutboxOfFiveThousandObservationsReachesTheHubInBatchesOfUpToTheBatchLimit(t *testing.T) {
	h := newHostedHub(t)
	nuc := h.host(t, "nuc")
	const queued = 5000
	head := queueOutbox(t, h, nuc, queued)
	if err := nuc.Sync(t.Context(), false); err != nil {
		t.Fatalf("AC3: the sync of %d queued observations: %v", queued, err)
	}
	t.Logf("AC3: %d observations in %d commands", queued, h.commands.Load())
	if nuc.remote.hasOutbox() {
		t.Error("AC3: the outbox still holds observations after the sync")
	}
	if batches := int64((queued + hub.MaxObservationBatch - 1) / hub.MaxObservationBatch); h.commands.Load() > batches {
		t.Errorf("AC3: %d observations took %d commands, not batches of up to %d", queued, h.commands.Load(), hub.MaxObservationBatch)
	}
	lines := h.store.logged()
	if len(lines) != queued {
		t.Fatalf("AC3: the hub's log holds %d observations, want %d", len(lines), queued)
	}
	for i, l := range lines {
		if l.ID != fmt.Sprintf("obs_nuc_%d", i) || l.Session != fmt.Sprintf("sess-%d", i%3) || l.Host != "nuc" || l.Actor != "nuc" {
			t.Fatalf("AC3: line %d is %s from %s on %s by %s, not the outbox's observation in order with its own origin", i, l.ID, l.Session, l.Host, l.Actor)
		}
	}
	if now, err := h.f.Head(); err != nil || now != head {
		t.Errorf("AC3: the observations moved the ledger's head to %v from %v: %v", now, head, err)
	}
}

func TestAC2ObservationsAnotherHostStreamsBesideCommandsLoadNoState(t *testing.T) {
	h := newHostedHub(t)
	primary, nuc := streamingClients(t, h)
	story := busyStory(t, h)
	command := parkToggle(t, primary, story)
	for range 10 {
		command()
	}
	const per = 30
	loads := h.store.loads.Load()
	for range per {
		command()
	}
	quiet := h.store.loads.Load() - loads
	loads = h.store.loads.Load()
	for i := range per {
		o := factory.Observation{ID: fmt.Sprintf("obs_stream_%d", i), Op: factory.OpTripwire, Item: "sess-nuc", At: time.Now(),
			Evidence: json.RawMessage(`{"harness":"claude","path":"/home/nuc/outside"}`)}
		if _, err := nuc.Command(t.Context(), hub.Command{Op: "observe", Observation: &o, Origin: factory.Origin{Host: "nuc", Session: "sess-nuc"}}); err != nil {
			t.Fatalf("AC2: observe: %v", err)
		}
		command()
	}
	streamed := h.store.loads.Load() - loads
	if got := len(h.store.logged()); got != per {
		t.Errorf("AC2: the hub's log holds %d observations, the host sent %d", got, per)
	}
	if streamed-quiet > per/2 {
		t.Errorf("AC2: the hub loaded its state %d times over %d commands each after an observation, against %d times with none: an observation loads the whole state", streamed, per, quiet)
	}
}

func streamingClients(t *testing.T, h *hostedHub) (primary, nuc *hub.Client) {
	t.Helper()
	client := func(actor string) *hub.Client {
		t.Helper()
		token, err := hub.AddToken(h.f, "bob", actor)
		check(t, err)
		c, err := hub.NewClient(h.url, token)
		check(t, err)
		return c
	}
	return client("bob"), client("nuc")
}

func busyStory(t *testing.T, h *hostedHub) string {
	t.Helper()
	s, err := h.f.Snapshot()
	check(t, err)
	for id, it := range s.Items {
		if it.Fields["title"] == "busy" {
			return id
		}
	}
	t.Fatal("the sized ledger holds no story titled busy")
	return ""
}

func parkToggle(t *testing.T, primary *hub.Client, story string) func() {
	t.Helper()
	parked := false
	return func() {
		t.Helper()
		op := factory.OpPark
		if parked {
			op = factory.OpUnpark
		}
		if _, err := primary.Command(t.Context(), hub.Command{Op: op, Item: story, Evidence: "waits on its gate"}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		parked = !parked
	}
}

func TestAC3AnOutboxReachesAHubOfCommandSetThreeOneObservationAtATime(t *testing.T) {
	h := newHostedHub(t)
	handler := hub.NewHandler(h.f)
	var batches, singles atomic.Int64
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/v1/command" {
			body, err := io.ReadAll(r.Body)
			check(t, err)
			var cmd struct {
				Op string `json:"op"`
			}
			check(t, json.Unmarshal(body, &cmd))
			if cmd.Op == hub.OpObserveBatch {
				batches.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"protocol":2,"commands":3,"error":"json: unknown field \"observations\""}`))
				return
			}
			singles.Add(1)
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(old.Close)
	h.url = old.URL
	nuc := h.host(t, "nuc")
	const queued = 20
	for i := range queued {
		nuc.Origin.Session = fmt.Sprintf("sess-%d", i)
		_, err := nuc.Observe(factory.OpHookGap, "sess-nuc", map[string]string{"harness": "claude", "gap": "x"}, false)
		check(t, err)
	}
	check(t, nuc.Sync(t.Context(), false))
	if batches.Load() != 1 || singles.Load() != queued || nuc.remote.hasOutbox() {
		t.Fatalf("AC3: to a hub of command set 3 the sync sent %d batches and %d single observations, outbox left: %v", batches.Load(), singles.Load(), nuc.remote.hasOutbox())
	}
	if got := len(h.store.logged()); got != queued {
		t.Fatalf("AC3: the hub's log holds %d observations, want %d", got, queued)
	}
}
