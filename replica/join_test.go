package replica

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type pager struct {
	h        http.Handler
	alter    func(*hub.Reply)
	mu       sync.Mutex
	requests []string
}

func (p *pager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.requests = append(p.requests, r.Method+" "+r.URL.RequestURI())
	p.mu.Unlock()
	if r.URL.Path != "/v1/events" || r.URL.Query().Get("after") != "0" {
		p.h.ServeHTTP(w, r)
		return
	}
	rec := httptest.NewRecorder()
	p.h.ServeHTTP(rec, r)
	var rep hub.Reply
	if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	rep.Events, rep.State, rep.Active = rep.Events[:len(rep.Events)/2], nil, nil
	if p.alter != nil {
		p.alter(&rep)
	}
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_ = json.NewEncoder(w).Encode(rep)
}

func (p *pager) took() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.requests)
}

func TestAC5AJoinStreamsTheEventsFrom0InPagesAndNeverTakesTheSnapshot(t *testing.T) {
	f, _, _ := newHub(t)
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "before the join"}); err != nil {
		t.Fatal(err)
	}
	p := &pager{h: hub.NewHandler(f)}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	full, err := f.Snapshot()
	check(t, err)
	took := p.took()
	half := strconv.FormatUint(full.Sequence/2, 10)
	switch {
	case len(took) < 2 || !strings.HasPrefix(took[0], "GET /v1/events?after=0&"):
		t.Fatalf("AC5: the join began with %v", took)
	case !slices.ContainsFunc(took, func(r string) bool { return strings.HasPrefix(r, "GET /v1/events?after="+half+"&") }):
		t.Fatalf("AC5: the join did not continue from the end of its first page (%s): %v", half, took)
	case slices.ContainsFunc(took, func(r string) bool { return strings.Contains(r, "/v1/snapshot") }):
		t.Fatalf("AC5: the join took the snapshot: %v", took)
	}
	held, err := s.Snapshot()
	check(t, err)
	if seq, hash := held.Head(); held.Sequence != full.Sequence || held.Integrity != full.Integrity || seq != full.Sequence || hash != full.Events[seq-1].Hash || len(held.Items) != len(full.Items) {
		t.Fatalf("AC5: the joined replica is at %d sealed %s, the hub at %d sealed %s", held.Sequence, held.Integrity, full.Sequence, full.Integrity)
	}
	if _, err := s.HubSnapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if last := p.took()[len(p.took())-1]; last != "GET /v1/snapshot" {
		t.Fatalf("AC5: a --hub read asked %s, not the snapshot", last)
	}
}

func TestAC5AJoinOverABrokenPageJoinsNothing(t *testing.T) {
	f, _, _ := newHub(t)
	for name, alter := range map[string]func(*hub.Reply){
		"an event's body": func(r *hub.Reply) { r.Events[1].Evidence += " " },
		"the hub":         func(r *hub.Reply) { r.Hub = "hub_other"; r.Events = nil },
		"a gap":           func(r *hub.Reply) { r.Events = r.Events[1:] },
	} {
		p := &pager{h: hub.NewHandler(f), alter: alter}
		srv := httptest.NewServer(p)
		token, err := hub.AddToken(f, "bob", "bob")
		check(t, err)
		dir := filepath.Join(t.TempDir(), "runtime")
		if err := Join(t.Context(), dir, srv.URL, token); err == nil {
			t.Fatalf("AC5: a join over a page with %s changed succeeded", name)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "hub.local.toml")); err == nil {
			t.Fatalf("AC5: a refused join over %s pinned the hub", name)
		}
		srv.Close()
	}
}
