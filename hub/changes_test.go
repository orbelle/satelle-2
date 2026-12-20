package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func (h *foldHub) head(t *testing.T) uint64 {
	t.Helper()
	return h.full(t).Sequence
}

func (h *foldHub) changes(t *testing.T, after uint64) Reply {
	t.Helper()
	rep, err := h.c.EventsFold(context.Background(), after, 0, FoldChanges)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func TestAC1AFollowerOneEventBehindReadsThatEventAndOnlyTheItemItChanged(t *testing.T) {
	h := newFoldHub(t)
	n := h.head(t)
	if h.active(t).Head.Seq != n {
		t.Fatalf("AC1: the follower is not at %d", n)
	}
	if _, err := h.x.Factory.TagStory("bob", h.x.Active, []string{"changed"}, nil); err != nil {
		t.Fatal(err)
	}
	full := h.full(t)
	rep := h.changes(t, n)
	c := rep.Changes
	switch {
	case full.Sequence != n+1:
		t.Fatalf("AC1: the hub moved from %d to %d, want one event", n, full.Sequence)
	case c == nil || rep.Active != nil || rep.State != nil:
		t.Fatalf("AC1: the reply carries changes %v, an active fold %v and a full fold %v", c != nil, rep.Active != nil, rep.State != nil)
	case len(rep.Events) != 1 || rep.Events[0].Seq != n+1 || rep.Events[0].Item != h.x.Active:
		t.Fatalf("AC1: the reply carries %d events, want event %d of %s", len(rep.Events), n+1, h.x.Active)
	case !slices.Equal(c.Changed, []string{h.x.Active}):
		t.Fatalf("AC1: the reply names %v as changed, want %s", c.Changed, h.x.Active)
	case !slices.Equal(sortedKeys(c.State.Items), []string{h.x.Active}) || len(c.Stubs) != 0:
		t.Fatalf("AC1: the reply carries items %v and %d stubs, want item %s only", sortedKeys(c.State.Items), len(c.Stubs), h.x.Active)
	case !slices.Equal(sortedKeys(c.State.Manifest), []string{h.x.Active}) || c.State.Manifest[h.x.Active] != full.Manifest[h.x.Active]:
		t.Fatalf("AC1: the reply carries manifest entries %v, want the hub's entry of %s only", sortedKeys(c.State.Manifest), h.x.Active)
	case !slices.Contains(c.State.Items[h.x.Active].Tags, "changed"):
		t.Fatalf("AC1: the item is not as the event left it: %v", c.State.Items[h.x.Active].Tags)
	case c.State.Integrity != full.Integrity || rep.Integrity != full.Integrity || len(c.State.Events) != 0:
		t.Fatalf("AC1: the header is not sealed at the hub's head: %s, want %s", c.State.Integrity, full.Integrity)
	case !slices.Equal(c.Active, sortedKeys(factory.ActiveSet(full))) || !slices.Equal(c.Pinned, factory.Pinned(full)):
		t.Fatalf("AC1: the reply's active set %v and pins %v are not the hub's", c.Active, c.Pinned)
	}
	if err := c.Check(rep.Position); err != nil {
		t.Fatalf("AC1: the changes do not check against their own manifest entries: %v", err)
	}

	n = full.Sequence
	if err := h.x.Factory.CancelStory("bob", h.x.Active, "finished by the one event", ""); err != nil {
		t.Fatal(err)
	}
	full = h.full(t)
	rep = h.changes(t, n)
	c = rep.Changes
	switch {
	case full.Sequence != n+1 || c == nil || len(rep.Events) != 1:
		t.Fatalf("AC1: a finishing event moved the hub to %d, the reply carries changes %v and %d events", full.Sequence, c != nil, len(rep.Events))
	case len(c.State.Items) != 0 || len(c.Stubs) != 1 || c.Stubs[0] != factory.StubOf(full.Items[h.x.Active]):
		t.Fatalf("AC1: a finished item came as items %v and stubs %+v, want its stub only", sortedKeys(c.State.Items), c.Stubs)
	case !slices.Equal(sortedKeys(c.State.Manifest), []string{h.x.Active}) || c.State.Manifest[h.x.Active] != full.Manifest[h.x.Active]:
		t.Fatalf("AC1: a finished item came with manifest entries %v", sortedKeys(c.State.Manifest))
	}
}

func TestAC2ChangesAppliedToTheFollowersFoldVerifyWithTheHubsIntegrity(t *testing.T) {
	h := newFoldHub(t)
	before := h.active(t)
	if _, err := h.x.Factory.TagStory("bob", h.x.Active, []string{"changed"}, nil); err != nil {
		t.Fatal(err)
	}
	rep := h.changes(t, before.Head.Seq)
	old := factory.Held(before.Active.State, before.Active.Stubs, nil, nil, before.Active.Pinned)
	a, err := rep.Changes.Apply(old)
	if err != nil {
		t.Fatalf("AC2: %v", err)
	}
	if err := a.Verify(rep.Position); err != nil {
		t.Fatalf("AC2: the applied changes do not verify against the reply's head: %v", err)
	}
	want := h.active(t).Active
	if a.State.Integrity != rep.Integrity || a.State.Integrity != want.State.Integrity {
		t.Fatalf("AC2: the applied fold's integrity %s, the hub reports %s", a.State.Integrity, rep.Integrity)
	}
	got, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	whole, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, whole) {
		t.Fatal("AC2: the applied changes are not the hub's active fold")
	}
}

func TestAC2ChangesCarryAnItemACommitChangedWithoutAnEventNamingIt(t *testing.T) {
	g := growHub(t, 0)
	n := g.head(t)
	var followed Reply
	if err := json.Unmarshal(g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n-1, FoldActive)).Body.Bytes(), &followed); err != nil {
		t.Fatal(err)
	}
	if followed.Active == nil || followed.Head.Seq != n {
		t.Fatalf("AC2: the follower holds no active fold at %d", n)
	}
	head, s, err := g.store.LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	if s.Events, err = g.store.ReadEvents(0, 0); err != nil {
		t.Fatal(err)
	}
	changed := s.Items[g.x.Active]
	changed.Tags = append(changed.Tags, "changed without an event naming it")
	last := s.Events[len(s.Events)-1]
	e := factory.Event{Sequence: last.Sequence + 1, Prev: last.Hash, At: last.At, Actor: "bob", ActorKind: last.ActorKind,
		Operation: "story.note", Subject: g.x.Done, Evidence: "{}"}
	e.Hash = ledger.HashOf(e)
	s.Events = append(s.Events, e)
	s.Sequence = e.Sequence
	if err := g.store.Commit(head, []factory.Event{e}, factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	var rep Reply
	if err := json.Unmarshal(g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldChanges)).Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	c := rep.Changes
	switch {
	case c == nil || len(rep.Events) != 1:
		t.Fatalf("AC2: the follower read changes %v and %d events", c != nil, len(rep.Events))
	case !slices.Contains(c.Changed, g.x.Active) || c.State.Items[g.x.Active] == nil:
		t.Fatalf("AC2: the changes name %v and carry items %v, want %s, which the commit changed", c.Changed, sortedKeys(c.State.Items), g.x.Active)
	}
	if err := c.Check(rep.Position); err != nil {
		t.Fatalf("AC2: %v", err)
	}
	old := factory.Held(followed.Active.State, followed.Active.Stubs, nil, nil, followed.Active.Pinned)
	a, err := c.Apply(old)
	if err != nil {
		t.Fatalf("AC2: %v", err)
	}
	if err := a.Verify(rep.Position); err != nil {
		t.Fatalf("AC2: the applied changes do not verify against the reply's head: %v", err)
	}
	if a.State.Integrity != rep.Integrity {
		t.Fatalf("AC2: the applied fold's integrity %s, the hub reports %s", a.State.Integrity, rep.Integrity)
	}
}

func TestAC4AFollowerWithNoReplicaOrOneThatCannotApplyTheChangesGetsTheWholeActiveFold(t *testing.T) {
	h := newFoldHub(t)
	full := h.full(t)
	rep := h.changes(t, 0)
	if rep.Active == nil || rep.Changes != nil || uint64(len(rep.Events)) != full.Sequence {
		t.Fatalf("AC4: a follower with no replica got an active fold %v and changes %v", rep.Active != nil, rep.Changes != nil)
	}
	if err := rep.Active.Verify(rep.Position); err != nil {
		t.Fatalf("AC4: %v", err)
	}
	since, err := h.c.EventsSince(context.Background(), 0, 0)
	if err != nil || since.Active == nil || since.Changes != nil {
		t.Fatalf("AC4: a client with no replica asked for changes: %v", err)
	}

	before := h.active(t)
	if _, err := h.x.Factory.TagStory("bob", h.x.Active, []string{"changed"}, nil); err != nil {
		t.Fatal(err)
	}
	c := h.changes(t, before.Head.Seq).Changes
	if c == nil {
		t.Fatal("AC4: a follower one event behind got no changes")
	}
	other := *before.Active.State
	other.HubID = "another-hub"
	held := maps.Clone(before.Active.State.Items)
	delete(held, h.x.Leased)
	stubbed := *before.Active.State
	stubbed.Items = held
	for name, old := range map[string]*factory.State{
		"no replica":                    nil,
		"a replica of another hub":      factory.Held(&other, before.Active.Stubs, nil, nil, before.Active.Pinned),
		"an active item held as a stub": factory.Held(&stubbed, append(slices.Clone(before.Active.Stubs), factory.StubOf(before.Active.State.Items[h.x.Leased])), nil, nil, before.Active.Pinned),
	} {
		if _, err := c.Apply(old); !errors.Is(err, ErrCannotApply) {
			t.Fatalf("AC4: %s applied the changes: %v", name, err)
		}
	}
}

type memLedger struct {
	mu     sync.Mutex
	events []factory.Event
	state  []byte
}

func (m *memLedger) LoadHead() (factory.Head, *factory.State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s factory.State
	if err := json.Unmarshal(m.state, &s); err != nil {
		return factory.Head{}, nil, err
	}
	return factory.HeadOf(m.events), &s, nil
}

func (m *memLedger) ProbeHead() (factory.Head, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return factory.HeadOf(m.events), nil
}

func (m *memLedger) HeadMovesWithState() bool { return true }

func (m *memLedger) ReadEvents(after uint64, limit int) ([]factory.Event, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if after > uint64(len(m.events)) {
		return nil, fmt.Errorf("no events after %d: the head is at %d", after, len(m.events))
	}
	out := m.events[after:]
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return slices.Clone(out), nil
}

func (m *memLedger) Commit(expected factory.Head, events []factory.Event, state *factory.State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if expected != factory.HeadOf(m.events) {
		return factory.ErrStaleHead
	}
	body, err := factory.EncodeCommit(expected, events, state)
	if err != nil {
		return err
	}
	m.events, m.state = append(m.events, events...), body
	return nil
}

type grownHub struct {
	x     historytest.Fixture
	store *memLedger
	f     *factory.Factory
	h     http.Handler
	token string
	items int
}

func growHub(t *testing.T, items int) *grownHub {
	t.Helper()
	x := historytest.Build(t, testutil.TempDir(t))
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	done, err := json.Marshal(s.Items[x.Done])
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; len(s.Items) < items; i++ {
		id := fmt.Sprintf("sto_%08x", 0x40000000+i)
		var it factory.Item
		if err := json.Unmarshal(done, &it); err != nil {
			t.Fatal(err)
		}
		it.ID, it.Fields = id, map[string]string{"title": "finished " + id}
		it.Source, it.SourceDigest = "stories/"+id+".md", fmt.Sprintf("sha256:%064x", 0x40000000+i)
		s.Items[id] = &it
		last := s.Events[len(s.Events)-1]
		e := factory.Event{Sequence: last.Sequence + 1, Prev: last.Hash, At: last.At, Actor: "bob", ActorKind: last.ActorKind,
			Operation: "story.note", Subject: id, Evidence: "{}"}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
	}
	for i := range 3 {
		last := s.Events[len(s.Events)-1]
		e := factory.Event{Sequence: last.Sequence + 1, Prev: last.Hash, At: last.At, Actor: "bob", ActorKind: last.ActorKind,
			Operation: factory.OpFlowDeferred, Subject: "-",
			Evidence: fmt.Sprintf(`{"source":"stories/deferred-%d.md","sha256":"%064x","title":"deferred %d"}`, i, i+1, i)}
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
	f := &factory.Factory{Dir: dir, Store: factory.NewCachedLedger(store)}
	g := &grownHub{x: x, store: store, f: f, h: NewHandler(f), items: items}
	if g.token, err = AddToken(f, "bob", "bob"); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *grownHub) serve(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET %s answered %d: %s", path, rec.Code, rec.Body)
	}
	return rec
}

func (g *grownHub) head(t *testing.T) uint64 {
	t.Helper()
	h, err := g.f.Head()
	if err != nil {
		t.Fatal(err)
	}
	return h.Seq
}

func (g *grownHub) commitOne(t *testing.T, round int) (changesPath string) {
	t.Helper()
	n := g.head(t)
	g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0", n))
	if _, err := g.f.TagStory("bob", g.x.Active, []string{fmt.Sprintf("round-%d", round)}, nil); err != nil {
		t.Fatal(err)
	}
	if g.head(t) != n+1 {
		t.Fatalf("the commit moved the hub from %d to %d", n, g.head(t))
	}
	g.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0", n+1))
	return fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldChanges)
}

func carriesOneEventOfChanges(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	var rep Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Changes == nil || len(rep.Events) != 1 {
		t.Fatalf("the follower's read carries changes %v and %d events", rep.Changes != nil, len(rep.Events))
	}
	return rec.Body.Len()
}

func (g *grownHub) oneEventRead(t *testing.T, round int) int {
	t.Helper()
	return carriesOneEventOfChanges(t, g.serve(t, g.commitOne(t, round)))
}

func within(a, b float64, ratio float64) bool { return max(a, b) < min(a, b)*(1+ratio) }

func TestAC3AFollowersReadOfOneEventIsTheSameSizeAt200And20000Items(t *testing.T) {
	small, large := growHub(t, 200), growHub(t, 20_000)
	var sizes [2][]float64
	for round := range 3 {
		for i, g := range []*grownHub{small, large} {
			sizes[i] = append(sizes[i], float64(g.oneEventRead(t, round)))
		}
	}
	size := [2]float64{slices.Min(sizes[0]), slices.Min(sizes[1])}
	t.Logf("AC3: a one-event read is %.0f bytes at 200 items and %.0f at 20000 items", size[0], size[1])
	if !within(size[0], size[1], 0.10) {
		t.Fatalf("AC3: the reply is %.0f bytes at 200 items and %.0f at 20000", size[0], size[1])
	}
	whole := large.serve(t, fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", large.head(t)-1, FoldActive))
	if whole.Body.Len() < 10*int(size[1]) {
		t.Fatalf("AC3: the whole active fold at 20000 items is %d bytes, the changes %.0f: the fixture does not grow the fold", whole.Body.Len(), size[1])
	}
}

func TestAC5AFollowerOfThePresentProtocolIsServedTheWholeActiveFold(t *testing.T) {
	h := newFoldHub(t)
	n := h.head(t)
	if _, err := h.x.Factory.TagStory("bob", h.x.Active, []string{"changed"}, nil); err != nil {
		t.Fatal(err)
	}
	full := h.full(t)
	code, _, rep := h.raw(t, "GET", fmt.Sprintf("/v1/events?after=%d&wait=0&fold=%s", n, FoldActive), strconv.Itoa(Protocol), h.token, "")
	switch {
	case code != 200 || rep.Changes != nil || rep.Active == nil || len(rep.Events) != 1:
		t.Fatalf("AC5: fold=active answered %d with changes %v and an active fold %v", code, rep.Changes != nil, rep.Active != nil)
	case len(rep.Active.State.Manifest) != len(full.Items) || rep.Integrity != full.Integrity:
		t.Fatalf("AC5: the active fold carries %d manifest entries of %d items", len(rep.Active.State.Manifest), len(full.Items))
	}
	if err := rep.Active.Verify(rep.Position); err != nil {
		t.Fatalf("AC5: %v", err)
	}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/v1/events?after=%d&wait=0&fold=%s", h.srv.URL, n, FoldActive), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var members map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&members); err != nil {
		t.Fatal(err)
	}
	if _, ok := members["changes"]; ok {
		t.Fatal("AC5: a reply to the present protocol carries a member it does not know")
	}
	if code, _, _ := h.raw(t, "GET", fmt.Sprintf("/v1/events?after=%d&fold=%s", n, FoldChanges), "1", h.token, ""); code != 400 {
		t.Fatalf("AC5: fold=changes at protocol 1 answered %d", code)
	}
}

func TestAC6TenFollowersWaitingOnOneHeadShareOneEncodingOfTheChanges(t *testing.T) {
	h := newFoldHub(t)
	n := h.head(t)
	w := watchOf(h.x.Factory, nil, 0)
	const followers = 10
	replies := make(chan Reply, followers)
	failed := make(chan error, followers)
	for range followers {
		go func() {
			rep, err := h.c.EventsFold(context.Background(), n, 10, FoldChanges)
			if err != nil {
				failed <- err
				return
			}
			replies <- rep
		}()
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		w.mu.Lock()
		waiting := w.waiters
		w.mu.Unlock()
		if waiting == followers {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("AC6: %d of %d followers wait on the head", waiting, followers)
		}
		time.Sleep(5 * time.Millisecond)
	}
	encodes := w.encodes.Load()
	if _, err := h.x.Factory.TagStory("bob", h.x.Active, []string{"changed"}, nil); err != nil {
		t.Fatal(err)
	}
	var first []byte
	for range followers {
		select {
		case err := <-failed:
			t.Fatalf("AC6: %v", err)
		case rep := <-replies:
			if rep.Changes == nil || len(rep.Events) != 1 {
				t.Fatalf("AC6: a follower woke with changes %v and %d events", rep.Changes != nil, len(rep.Events))
			}
			b, err := json.Marshal(rep.Changes)
			if err != nil {
				t.Fatal(err)
			}
			if first == nil {
				first = b
			} else if !bytes.Equal(first, b) {
				t.Fatal("AC6: two followers of one head got different changes")
			}
		case <-time.After(20 * time.Second):
			t.Fatal("AC6: the followers did not wake on the commit")
		}
	}
	if got := w.encodes.Load() - encodes; got != 1 {
		t.Fatalf("AC6: ten followers of one head took %d encodings of the changes, want 1", got)
	}
}
