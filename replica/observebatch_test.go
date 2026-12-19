package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestAC3AnOutboxOfFiveThousandObservationsReachesTheHubInBatchesWithinTheCommandTimeout(t *testing.T) {
	h := newHostedHub(t)
	nuc := h.host(t, "nuc")
	const queued = 5000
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
	ctx, cancel := context.WithTimeout(t.Context(), nuc.Timeout)
	defer cancel()
	start := time.Now()
	if err := nuc.Sync(ctx, false); err != nil {
		t.Fatalf("AC3: the sync of %d queued observations failed after %v, the client's command timeout being %v: %v", queued, time.Since(start), nuc.Timeout, err)
	}
	took := time.Since(start)
	t.Logf("AC3: %d observations in %d commands, %v", queued, h.commands.Load(), took)
	if nuc.remote.hasOutbox() {
		t.Error("AC3: the outbox still holds observations after the sync")
	}
	if batches := int64((queued + hub.MaxObservationBatch - 1) / hub.MaxObservationBatch); h.commands.Load() > batches {
		t.Errorf("AC3: %d observations took %d commands, not batches of up to %d", queued, h.commands.Load(), hub.MaxObservationBatch)
	}
	if took >= nuc.Timeout {
		t.Errorf("AC3: the sync took %v, beyond the client's command timeout of %v", took, nuc.Timeout)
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

const streamingNoiseFloor = 3 * time.Millisecond

func slowerBeyondNoise(quiet, busy time.Duration) bool {
	over := busy - quiet
	return over > quiet/5 && over > streamingNoiseFloor
}

func TestAC1TheStreamingMedianFailsOnlyBeyondTwentyPercentAndTheFloor(t *testing.T) {
	ms := func(f float64) time.Duration { return time.Duration(f * float64(time.Millisecond)) }
	for _, c := range []struct {
		quiet, busy time.Duration
		fails       bool
	}{
		{ms(4.932462), ms(5.974551), false},
		{ms(5), ms(7.9), false},
		{ms(5), ms(8.1), true},
		{ms(30), ms(35.9), false},
		{ms(30), ms(36.1), true},
		{ms(5), ms(4), false},
		{ms(5), ms(40), true},
	} {
		if got := slowerBeyondNoise(c.quiet, c.busy); got != c.fails {
			t.Errorf("AC1: a streaming median of %v against a quiet %v fails: %v, want %v", c.busy, c.quiet, got, c.fails)
		}
	}
}

func TestAC2ACommandAnswersAsFastWhileAnotherHostStreamsObservations(t *testing.T) {
	commandsWhileStreaming(t, "AC2", 0)
}

func TestAC3ACommandAnswersAsFastWhileStreamingBesideALoadOnEveryCore(t *testing.T) {
	for range runtime.NumCPU() {
		spin := exec.Command("sh", "-c", "while :; do :; done")
		check(t, spin.Start())
		t.Cleanup(func() {
			_ = spin.Process.Kill()
			_ = spin.Wait()
		})
	}
	commandsWhileStreaming(t, "AC3", runtime.NumCPU())
}

func commandsWhileStreaming(t *testing.T, ac string, spinning int) {
	t.Helper()
	h := newHostedHub(t)
	client := func(actor string) *hub.Client {
		t.Helper()
		token, err := hub.AddToken(h.f, "bob", actor)
		check(t, err)
		c, err := hub.NewClient(h.url, token)
		check(t, err)
		return c
	}
	primary, nuc := client("bob"), client("nuc")
	s, err := h.f.Snapshot()
	check(t, err)
	var story string
	for id, it := range s.Items {
		if it.Fields["title"] == "busy" {
			story = id
		}
	}
	if story == "" {
		t.Fatal("the sized ledger holds no story titled busy")
	}
	parked := false
	command := func() time.Duration {
		t.Helper()
		op := factory.OpPark
		if parked {
			op = factory.OpUnpark
		}
		start := time.Now()
		if _, err := primary.Command(t.Context(), hub.Command{Op: op, Item: story, Evidence: "waits on its gate"}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		parked = !parked
		return time.Since(start)
	}
	median := func(d []time.Duration) time.Duration {
		d = slices.Clone(d)
		slices.Sort(d)
		return d[len(d)/2]
	}
	var streaming atomic.Bool
	var sent, idle atomic.Int64
	done := make(chan struct{})
	stopped := make(chan error, 1)
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				stopped <- nil
				return
			case <-tick.C:
			}
			if !streaming.Load() {
				idle.Add(1)
				continue
			}
			n := sent.Add(1)
			o := factory.Observation{ID: fmt.Sprintf("obs_stream_%d", n), Op: factory.OpTripwire, Item: "sess-nuc", At: time.Now(),
				Evidence: json.RawMessage(`{"harness":"claude","path":"/home/nuc/outside"}`)}
			origin := factory.Origin{Host: "nuc", Session: "sess-nuc"}
			if _, err := nuc.Command(context.Background(), hub.Command{Op: "observe", Observation: &o, Origin: origin}); err != nil {
				stopped <- err
				return
			}
		}
	}()
	for range 10 {
		command()
	}
	const rounds, per = 6, 15
	var quiet, busy []time.Duration
	var quietLoads, streamLoads, streamed int64
	for range rounds {
		var q, b []time.Duration
		loads := h.store.loads.Load()
		for range per {
			q = append(q, command())
			time.Sleep(20 * time.Millisecond)
		}
		quietLoads += h.store.loads.Load() - loads
		loads, before := h.store.loads.Load(), sent.Load()
		streaming.Store(true)
		until(t, sent.Load()+1, &sent)
		for range per {
			b = append(b, command())
			time.Sleep(20 * time.Millisecond)
		}
		streaming.Store(false)
		until(t, idle.Load()+1, &idle)
		streamLoads += h.store.loads.Load() - loads
		streamed += sent.Load() - before
		quiet, busy = append(quiet, median(q)), append(busy, median(b))
	}
	close(done)
	if err := <-stopped; err != nil {
		t.Fatalf("%s: the streaming host failed: %v", ac, err)
	}
	q, b := slices.Min(quiet), slices.Min(busy)
	t.Logf("%s: over %d rounds of %d commands each way beside %d CPU-bound processes, the least median answer is %v with no observations streaming and %v while %d observations streamed at 10 a second (quiet %v, busy %v)",
		ac, rounds, per, spinning, q, b, sent.Load(), quiet, busy)
	if sent.Load() < rounds*3 {
		t.Fatalf("%s: the host streamed only %d observations", ac, sent.Load())
	}
	if got := len(h.store.logged()); int64(got) != sent.Load() {
		t.Errorf("%s: the hub's log holds %d observations, the host sent %d", ac, got, sent.Load())
	}
	if streamLoads-quietLoads > streamed/2 {
		t.Errorf("%s: the hub loaded its state %d times while %d observations streamed, against %d times with none: an observation loads the whole state", ac, streamLoads, streamed, quietLoads)
	}
	if slowerBeyondNoise(q, b) {
		t.Errorf("%s: a command answers in %v while observations stream, more than 20 percent and %v over the %v with none", ac, b, streamingNoiseFloor, q)
	}
}

func until(t *testing.T, want int64, n *atomic.Int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for n.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("the streaming host did not reach %d in 10s", want)
		}
		time.Sleep(5 * time.Millisecond)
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
