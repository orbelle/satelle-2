package replica

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func eventReads(requests []string) []string {
	var out []string
	for _, r := range requests {
		if strings.HasPrefix(r, "GET /v1/events?") {
			out = append(out, r)
		}
	}
	return out
}

func hubIntegrity(t *testing.T, s *Store) (hub.Reply, *factory.State) {
	t.Helper()
	v, err := s.remote.load()
	check(t, err)
	c, err := s.remote.client()
	check(t, err)
	at, err := c.EventsSince(t.Context(), v.Head.Seq, 0)
	check(t, err)
	return at, v.state
}

func TestAC2AReplicaThatAppliesTheChangesVerifiesWithTheIntegrityTheHubReports(t *testing.T) {
	f, _, _ := newHub(t)
	for i := range 4 {
		_, err := f.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("before %d", i), Body: "## Intent\nHeld before the change"})
		check(t, err)
	}
	m, srv := meteredHub(t, f)
	s := join(t, f, srv.URL, "bob")
	r, err := f.NewStory("bob", factory.StoryFile{Title: "the one change", Body: "## Intent\nOne event at the hub"})
	check(t, err)
	m.reset()
	check(t, s.Sync(t.Context(), false))
	requests, _ := m.took()
	reads := eventReads(requests)
	if len(reads) == 0 || !strings.Contains(reads[0], "fold=changes") || slices.ContainsFunc(reads, func(r string) bool { return strings.Contains(r, "fold=active") }) {
		t.Fatalf("AC2: the replica did not apply the hub's changes alone: %q", reads)
	}
	at, held := hubIntegrity(t, s)
	whole, err := f.Snapshot()
	check(t, err)
	switch {
	case held.Sequence != whole.Sequence || held.Items[r.ID] == nil || held.Items[r.ID].Fields["title"] != "the one change":
		t.Fatalf("AC2: the replica is at %d without the change, the hub at %d", held.Sequence, whole.Sequence)
	case at.Integrity == "" || held.Integrity != at.Integrity || at.Integrity != whole.Integrity:
		t.Fatalf("AC2: the replica's integrity %s, the hub reports %s and holds %s", held.Integrity, at.Integrity, whole.Integrity)
	}
	if err := factory.VerifyPartial(factory.Head{Seq: at.Head.Seq, Hash: at.Head.Hash}, held, nil); err != nil {
		t.Fatalf("AC2: the replica does not verify against the reply's head: %v", err)
	}
}

func TestAC4AReplicaThatCannotApplyTheChangesReadsTheWholeActiveFold(t *testing.T) {
	f, _, _ := newHub(t)
	for i := range 3 {
		_, err := f.NewStory("bob", factory.StoryFile{Title: fmt.Sprintf("before %d", i), Body: "## Intent\nHeld before the change"})
		check(t, err)
	}
	h := hub.NewHandler(f)
	m := newMeter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("fold") != hub.FoldChanges {
			h.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var rep hub.Reply
		check(t, json.Unmarshal(rec.Body.Bytes(), &rep))
		if c := rep.Changes; c != nil {
			for _, id := range c.Changed {
				delete(c.State.Manifest, id)
				delete(c.State.Items, id)
			}
			c.Changed, c.Stubs = []string{}, []factory.Stub{}
		}
		maps.Copy(w.Header(), rec.Header())
		w.WriteHeader(rec.Code)
		check(t, json.NewEncoder(w).Encode(rep))
	}))
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	r, err := f.NewStory("bob", factory.StoryFile{Title: "not named in the changes", Body: "## Intent\nA change the replica cannot apply"})
	check(t, err)
	m.reset()
	check(t, s.Sync(t.Context(), false))
	requests, _ := m.took()
	reads := eventReads(requests)
	if len(reads) != 2 || !strings.Contains(reads[0], "fold=changes") || !strings.Contains(reads[1], "fold=active") {
		t.Fatalf("AC4: a replica that cannot apply the changes read %q, want the changes then the whole active fold", reads)
	}
	at, held := hubIntegrity(t, s)
	if held.Items[r.ID] == nil || held.Integrity != at.Integrity {
		t.Fatalf("AC4: the replica took the whole active fold to %s, the hub reports %s", held.Integrity, at.Integrity)
	}
	if s.remote.quarantined() {
		t.Fatal("AC4: a replica that cannot apply the changes was quarantined")
	}
}

func TestAC4AReplicaReadsTheWholeActiveFoldFromAHubThatRefusesChanges(t *testing.T) {
	f, _, _ := newHub(t)
	h := hub.NewHandler(f)
	m := newMeter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("fold") == hub.FoldChanges {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			check(t, json.NewEncoder(w).Encode(hub.Reply{Protocol: hub.Protocol, Error: "fold must be 1 or active"}))
			return
		}
		h.ServeHTTP(w, r)
	}))
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	r, err := f.NewStory("bob", factory.StoryFile{Title: "at a hub of the present protocol"})
	check(t, err)
	m.reset()
	check(t, s.Sync(t.Context(), false))
	reads := eventReads(func() []string { r, _ := m.took(); return r }())
	if len(reads) != 2 || !strings.Contains(reads[0], "fold=changes") || !strings.Contains(reads[1], "fold=active") {
		t.Fatalf("AC4: against a hub that refuses changes the replica read %q", reads)
	}
	held, err := s.Snapshot()
	check(t, err)
	if held.Items[r.ID] == nil {
		t.Fatal("AC4: the replica did not take the whole active fold from a hub that refuses changes")
	}
}
