package replica

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type foldRecorder struct {
	next http.Handler
	mu   sync.Mutex
	kept []*hub.ActiveChanges
	full int
}

func (p *foldRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.URL.Path != "/v1/events" || q.Get("fold") == "" {
		p.next.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	p.next.ServeHTTP(rec, r)
	var rep hub.Reply
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	p.mu.Lock()
	if q.Get(hub.KeptParam) != "" && rep.Changes != nil {
		p.kept = append(p.kept, rep.Changes)
	}
	if rep.Active != nil {
		p.full++
	}
	p.mu.Unlock()
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func TestAC1AReplicaPullsOneCommitWithItsHeaderPinsAndActiveSetKept(t *testing.T) {
	f, _, _ := newHub(t)
	proxy := &foldRecorder{next: hub.NewHandler(f)}
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	a := join(t, f, srv.URL, "bob")
	check(t, a.Sync(t.Context(), false))
	first, err := f.NewStory("bob", factory.StoryFile{Title: "first", Body: "## Intent\nfirst"})
	check(t, err)
	check(t, a.Sync(t.Context(), false))
	proxy.mu.Lock()
	proxy.kept, proxy.full = nil, 0
	proxy.mu.Unlock()
	_, err = f.TagStory("bob", first.ID, []string{"kept"}, nil)
	check(t, err)
	check(t, a.Sync(t.Context(), false))
	proxy.mu.Lock()
	kept, full := slices.Clone(proxy.kept), proxy.full
	proxy.mu.Unlock()
	if len(kept) != 1 || full != 0 {
		t.Fatalf("AC1: the replica's pull of one commit was %d kept changes and %d whole folds", len(kept), full)
	}
	if c := kept[0]; !slices.Contains(c.Kept, "Policy") || !c.ActiveKept || !c.PinnedKept || c.State.Policy != nil {
		t.Fatalf("AC1: the hub sent what the replica held: kept %v, active kept %v, pinned kept %v", c.Kept, c.ActiveKept, c.PinnedKept)
	}
	at, err := f.Snapshot()
	check(t, err)
	got, err := a.Snapshot()
	check(t, err)
	if got.Integrity != at.Integrity || got.Sequence != at.Sequence || !slices.Contains(got.Items[first.ID].Tags, "kept") || got.Policy == nil || got.Policy.Revision != at.Policy.Revision {
		t.Fatalf("AC1: the replica is at %d %s, the hub at %d %s", got.Sequence, got.Integrity, at.Sequence, at.Integrity)
	}
}
