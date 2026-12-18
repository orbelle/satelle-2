package replica

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func TestAC6DuringAnOutageNoCommandIsQueuedAndObservationsAreFlushedByTheNextCommandAsLate(t *testing.T) {
	f, _, _ := newHub(t)
	var down atomic.Bool
	h := hub.NewHandler(f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = conn.Close()
			}
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	s := join(t, f, srv.URL, "bob")
	check(t, s.Reach())
	before := head(t, f)

	down.Store(true)
	if err := s.Reach(); !hub.Unreachable(err) {
		t.Fatalf("AC6: the replica's reach of a hub that stopped answering: %v", err)
	}
	if _, err := s.NewStory("bob", factory.StoryFile{Title: "offline"}); !hub.Unreachable(err) {
		t.Fatalf("AC6: a state-changing command during the outage was not refused as unreachable: %v", err)
	}
	if _, err := s.Observe(factory.OpWouldRefuse, "item", map[string]string{"why": "offline"}, false); err != nil {
		t.Fatalf("AC6: an observation during the outage: %v", err)
	}
	b, err := os.ReadFile(s.remote.path("outbox.jsonl"))
	check(t, err)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 {
		t.Fatalf("AC6: the outbox holds %d entries, want the one observation:\n%s", len(lines), b)
	}
	var queued hub.Command
	check(t, json.Unmarshal([]byte(lines[0]), &queued))
	if queued.Op != "observe" || queued.Observation == nil || queued.Observation.Op != factory.OpWouldRefuse {
		t.Fatalf("AC6: the outbox holds %+v, not the observation", queued)
	}
	if head(t, f) != before {
		t.Fatal("AC6: the hub took a write while it did not answer")
	}

	down.Store(false)
	r, err := s.NewStory("bob", factory.StoryFile{Title: "after the outage"})
	check(t, err)
	if s.remote.hasOutbox() {
		t.Fatal("AC6: the next command did not flush the outbox")
	}
	state, err := f.Snapshot()
	check(t, err)
	var observed, created []factory.Event
	for _, e := range state.Events[before:] {
		switch e.Operation {
		case factory.OpWouldRefuse:
			observed = append(observed, e)
		case "story.new":
			created = append(created, e)
		}
	}
	if len(created) != 1 || created[0].Subject != r.ID {
		t.Fatalf("AC6: stories created %+v, want only the one sent after the outage", created)
	}
	if len(observed) != 1 || observed[0].Sequence > created[0].Sequence {
		t.Fatalf("AC6: observations %+v, want the one flushed before the next command", observed)
	}
	var ev map[string]any
	check(t, json.Unmarshal([]byte(observed[0].Evidence), &ev))
	if ev["late"] != true || ev["observation_id"] != queued.Observation.ID {
		t.Fatalf("AC6: the flushed observation is not recorded as late: %v", ev)
	}
}
