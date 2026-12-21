package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	productionEvents = 51_600
	productionItems  = 854
	productionActive = 90
	productionPins   = 7_000
	productionHeader = 20 << 10
)

func productionHub(t *testing.T) *grownHub {
	t.Helper()
	x := historytest.Build(t, testutil.TempDir(t))
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	clone := func(id string) factory.Item {
		b, err := json.Marshal(s.Items[id])
		if err != nil {
			t.Fatal(err)
		}
		var it factory.Item
		if err := json.Unmarshal(b, &it); err != nil {
			t.Fatal(err)
		}
		return it
	}
	body := strings.Repeat("the acceptance criteria of a story as its file states them. ", 70)
	var ids []string
	for i := 0; len(s.Items) < productionItems; i++ {
		id := fmt.Sprintf("sto_%08x", 0x50000000+i)
		from := x.Done
		if active := factory.ActiveSet(s); len(active) < productionActive {
			from = x.Active
		}
		it := clone(from)
		it.ID, it.Fields = id, map[string]string{"title": "story " + id, "body": body}
		it.Source, it.SourceDigest = "stories/"+id+".md", fmt.Sprintf("sha256:%064x", 0x50000000+i)
		s.Items[id] = &it
		ids = append(ids, id)
	}
	s.Accepted = map[string]factory.Acceptance{}
	for i := 0; len(mustJSON(t, s.Accepted)) < productionHeader; i++ {
		s.Accepted[fmt.Sprintf("advisory-%04d", i)] = factory.Acceptance{By: "bob", Why: strings.Repeat("accepted for the factory's own reasons ", 3)}
	}
	for i := 0; len(s.Events) < productionEvents; i++ {
		last := s.Events[len(s.Events)-1]
		subject, op := ids[i%len(ids)], "story.note"
		if i%7 == 0 && i/7 < productionPins {
			subject, op = "-", "hub.note"
		}
		e := factory.Event{Sequence: last.Sequence + 1, Prev: last.Hash, At: last.At, Actor: "bob", ActorKind: last.ActorKind,
			Operation: op, Subject: subject, Evidence: "{}"}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
	}
	s.Sequence = uint64(len(s.Events))
	store := &memLedger{}
	if err := store.Commit(factory.Head{}, s.Events, factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	dir := testutil.TempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	leases := factory.Expiries{}
	for i := range 60 {
		subject := fmt.Sprintf("sto_%08x", 0x50000000+i)
		leases[subject] = factory.Expiry{Subject: subject, Epoch: uint64(i + 1), Until: 1_800_000_000_000, Renewed: 1_799_999_000_000, Version: "2.2.220", Commit: strings.Repeat("c", 40)}
	}
	f := &factory.Factory{Dir: dir, Store: factory.NewCachedLedger(&leasedLedger{memLedger: store, rows: leases})}
	g := &grownHub{x: x, store: store, f: f, h: NewHandler(f), items: productionItems}
	if g.token, err = AddToken(f, "bob", "bob"); err != nil {
		t.Fatal(err)
	}
	return g
}

type leasedLedger struct {
	*memLedger
	rows factory.Expiries
}

func (l *leasedLedger) LoadExpiries() (factory.Expiries, error) { return l.rows, nil }

func (l *leasedLedger) PutExpiries(_ factory.Head, rows []factory.Expiry) error {
	l.rows = l.rows.Put(rows)
	return nil
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (g *grownHub) reply(t *testing.T, path string) (Reply, int) {
	t.Helper()
	rec := g.serve(t, path)
	var rep Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	return rep, rec.Body.Len()
}

func TestAC1AFoldChangesReplyAfterOneCommitIsUnder32KBOnTheProductionLedger(t *testing.T) {
	g := productionHub(t)
	n := g.head(t)
	held, _ := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n-1, FoldActive))
	whole, err := g.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case len(whole.Events) < productionEvents || len(whole.Items) != productionItems:
		t.Fatalf("AC1: the fixture holds %d events and %d items", len(whole.Events), len(whole.Items))
	case len(factory.Pinned(whole)) < productionPins || len(held.Active.State.Items) < productionActive:
		t.Fatalf("AC1: the fixture pins %d events and holds %d active items", len(factory.Pinned(whole)), len(held.Active.State.Items))
	}
	old := factory.Held(held.Active.State, held.Active.Stubs, nil, nil, held.Active.Pinned)
	g.commitOne(t, 1)
	path := fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s&%s=%s", n, FoldChanges, KeptParam, old.Integrity)
	rep, size := g.reply(t, path)
	_, plain := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldChanges))
	t.Logf("AC1: one commit's fold=changes reply is %d bytes with the replica's header kept, %d without", size, plain)
	c := rep.Changes
	switch {
	case c == nil || len(rep.Events) != 1:
		t.Fatalf("AC1: the reply carries changes %v and %d events", c != nil, len(rep.Events))
	case !slices.Equal(c.Changed, []string{g.x.Active}) || c.State.Items[g.x.Active] == nil || !slices.Contains(c.State.Items[g.x.Active].Tags, "round-1"):
		t.Fatalf("AC1: the reply names %v as changed and does not carry the commit's change", c.Changed)
	case size >= 32<<10:
		t.Fatalf("AC1: the reply is %d bytes, not under 32 KB", size)
	case !c.ActiveKept || !c.PinnedKept || !slices.Contains(c.Kept, "Accepted"):
		t.Fatalf("AC1: the reply sends what the replica holds: active %v, pinned %v, kept %v", !c.ActiveKept, !c.PinnedKept, c.Kept)
	}
	if err := c.Check(rep.Position); err != nil {
		t.Fatalf("AC1: %v", err)
	}
	a, err := c.Apply(old)
	if err != nil {
		t.Fatalf("AC1: %v", err)
	}
	if err := a.Verify(rep.Position); err != nil {
		t.Fatalf("AC1: the applied changes do not verify against the hub's head: %v", err)
	}
	want, _ := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldActive))
	if got, all := mustJSON(t, a), mustJSON(t, want.Active); string(got) != string(all) {
		t.Fatal("AC1: the applied changes are not the hub's active fold")
	}
}

func TestAC1AReplicaWhoseHeaderDiffersFromTheHubsCannotApplyTheKeptChanges(t *testing.T) {
	g := productionHub(t)
	n := g.head(t)
	held, _ := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n-1, FoldActive))
	old := factory.Held(held.Active.State, held.Active.Stubs, nil, nil, held.Active.Pinned)
	g.commitOne(t, 1)
	rep, _ := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s&%s=%s", n, FoldChanges, KeptParam, old.Integrity))
	old.Accepted = map[string]factory.Acceptance{"forged": {By: "eve"}}
	a, err := rep.Changes.Apply(old)
	if err == nil {
		err = a.Verify(rep.Position)
	}
	if err == nil {
		t.Fatal("AC1: changes kept from a header the hub never sealed verified")
	}
	other, _ := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s&%s=%s", n, FoldChanges, KeptParam, "sha256:unknown"))
	if c := other.Changes; c == nil || len(c.Kept) != 0 || c.ActiveKept || c.PinnedKept {
		t.Fatal("AC1: the hub kept members for an integrity it never served")
	}
}

func TestAC3ADriverSweepsReachReplyIsUnder4KBWhenNothingChanged(t *testing.T) {
	g := productionHub(t)
	n := g.head(t)
	c, err := NewClient("http://127.0.0.1:1", g.token)
	if err != nil {
		t.Fatal(err)
	}
	for sweep := range 3 {
		var size int
		c.http = &http.Client{Transport: handlerTransport{g.h, &size}}
		id, err := c.Whoami(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if id.Principal != "bob" || g.head(t) != n {
			t.Fatalf("AC3: sweep %d reached the hub as %q and moved it from %d to %d", sweep, id.Principal, n, g.head(t))
		}
		if size >= 4<<10 {
			t.Fatalf("AC3: sweep %d's reach reply is %d bytes, not under 4 KB", sweep, size)
		}
	}
	_, size := g.reply(t, fmt.Sprintf("/v1/events?after=%d&wait=0", n))
	if size < 4<<10 {
		t.Fatalf("AC3: a reply that carries the leases is %d bytes: the fixture does not hold enough leases to show the reach without them", size)
	}
}

type handlerTransport struct {
	h    http.Handler
	size *int
}

func (h handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, r)
	if h.size != nil {
		*h.size = rec.Body.Len()
	}
	return rec.Result(), nil
}
