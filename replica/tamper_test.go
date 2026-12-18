package replica

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

func approvalHub(t *testing.T) (*factory.Factory, *httptest.Server) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	check(t, err)
	check(t, f.AddPrincipal("bob", "agent", kernel.Principal{Roles: []string{"developer"}}))
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"test": {Name: "test", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code":     {Role: "developer", Agent: "agent", Worktree: true, Next: "approved"},
		"approved": {Role: "developer", Agent: "agent", Next: "done"},
		"done":     {Terminal: true},
	}}}}
	proc.Name = "test"
	proc.Members = map[string]kernel.Member{"self": {}}
	_, err = f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	})
	check(t, err)
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	return f, srv
}

func reseal(s *factory.State) {
	_, head := ledger.Head(s.Events)
	if s.Seal != factory.SealVersion {
		c := *s
		c.Events, c.Integrity = nil, ""
		b, err := json.Marshal(&c)
		if err != nil {
			panic(err)
		}
		h := sha256.New()
		h.Write([]byte(head))
		h.Write(b)
		s.Integrity = "sha256:" + hex.EncodeToString(h.Sum(nil))
		return
	}
	s.Manifest = factory.ManifestOf(s.Items)
	header := sealedHeader(s)
	h := sha256.New()
	h.Write([]byte("seal 2\n" + head + "\n"))
	h.Write(header)
	h.Write([]byte("\n"))
	ids := slices.Sorted(maps.Keys(s.Manifest))
	for _, id := range ids {
		fmt.Fprintf(h, "%s %s %s\n", id, s.Manifest[id].Item, s.Manifest[id].Stub)
	}
	s.Integrity = "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func sealedHeader(s *factory.State) []byte {
	c := *s
	c.Items, c.Events, c.Manifest, c.Integrity = nil, nil, nil, ""
	b, err := json.Marshal(c)
	if err != nil {
		panic(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if _, err := dec.Token(); err != nil {
		panic(err)
	}
	var out bytes.Buffer
	out.WriteByte('{')
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			panic(err)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			panic(err)
		}
		if slices.Contains([]string{"Items", "Events", "Integrity", "Manifest"}, key.(string)) {
			continue
		}
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			panic(err)
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes()
}

func forgeApproval(t *testing.T, f *factory.Factory, r *remote, id string, appendEvent bool) {
	t.Helper()
	var v view
	check(t, r.read(&v))
	at, err := f.Snapshot()
	check(t, err)
	b, err := json.Marshal(at)
	check(t, err)
	var s factory.State
	check(t, json.Unmarshal(b, &s))
	s.Items[id].Station = "approved"
	if appendEvent {
		last := s.Events[len(s.Events)-1]
		s.Events = ledger.Append(s.Events, factory.Event{Actor: "satelle", ActorKind: ledger.KindSatelle, At: last.At, Host: last.Host,
			Operation: "gate.result", Subject: id, Station: "approved", Evidence: `{"result":"pass"}`})
		s.Sequence = uint64(len(s.Events))
	}
	reseal(&s)
	check(t, factory.VerifyReplica(&s))
	v.Position, v.state = hub.At(&s), factory.Reduce(&s)
	check(t, r.publish(v))
	forged, err := Snapshot(r.dir)
	check(t, err)
	if forged.Items[id].Station != "approved" {
		t.Fatal("AC1: the fixture did not forge the approval")
	}
}

func TestAC1TamperedReplicaChangesNothingAtTheHubAndIsQuarantined(t *testing.T) {
	for _, appendEvent := range []bool{false, true} {
		f, srv := approvalHub(t)
		s := join(t, f, srv.URL, "bob")
		res, err := s.NewStory("bob", factory.StoryFile{Title: "forged approval", Body: "## Intent\nMove nowhere"})
		check(t, err)
		_, err = s.ConfirmStory("bob", res.ID)
		check(t, err)
		before, err := f.Snapshot()
		check(t, err)
		head, station := hub.At(before), before.Items[res.ID].Station
		if station != "code" {
			t.Fatalf("story placed at %q", station)
		}

		forgeApproval(t, f, s.remote, res.ID, appendEvent)

		after, err := f.Snapshot()
		check(t, err)
		if hub.At(after) != head || after.Items[res.ID].Station != station {
			t.Fatalf("AC1: the hub moved: %+v %s", hub.At(after), after.Items[res.ID].Station)
		}
		if err := s.Sync(t.Context(), false); !errors.Is(err, ErrQuarantined) {
			t.Fatalf("AC1 (event appended %v): the next pull did not quarantine: %v", appendEvent, err)
		}
		if _, err := os.Stat(s.remote.path("replica/QUARANTINED")); err != nil {
			t.Fatalf("AC1: no quarantine marker: %v", err)
		}
		if _, err := s.NewStory("bob", factory.StoryFile{Title: "refused"}); !errors.Is(err, ErrQuarantined) {
			t.Fatalf("AC1: a command on a quarantined replica: %v", err)
		}
		if _, err := s.Claim("bob", factory.Claim{Item: res.ID, Interactive: true}); !errors.Is(err, ErrQuarantined) {
			t.Fatalf("AC1: a claim on a quarantined replica: %v", err)
		}
		after, err = f.Snapshot()
		check(t, err)
		if hub.At(after) != head || after.Items[res.ID].Station != station {
			t.Fatal("AC1: a refused command reached the hub")
		}

		check(t, Reset(t.Context(), s.remote.dir))
		reset, err := Open(s.remote.dir)
		check(t, err)
		reset.Timeout = time.Minute
		state, err := reset.Snapshot()
		check(t, err)
		if state.Items[res.ID].Station != station {
			t.Fatalf("AC1: after pull --reset the replica still shows %s", state.Items[res.ID].Station)
		}
		if _, err := reset.NewStory("bob", factory.StoryFile{Title: "after reset"}); err != nil {
			t.Fatalf("AC1: commands after satelle pull --reset: %v", err)
		}
	}
}

func TestAC2JoinedCheckoutWritesGoToTheHub(t *testing.T) {
	f, srv := approvalHub(t)
	s := join(t, f, srv.URL, "bob")
	if s.Local != nil {
		t.Fatal("AC2: a joined checkout opened a local writer")
	}
	start, err := f.Snapshot()
	check(t, err)
	res, err := s.NewStory("bob", factory.StoryFile{Title: "through /v1"})
	check(t, err)
	at, err := f.Snapshot()
	check(t, err)
	if at.Sequence <= start.Sequence || at.Items[res.ID] == nil {
		t.Fatal("AC2: the command did not reach the hub")
	}
	if _, err := os.Stat(filepath.Join(s.remote.dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("AC2: a joined checkout holds a local ledger: %v", err)
	}
	if _, err := factory.InitOwned(s.remote.dir, "shadow", factory.Owner{Name: "bob"}); !errors.Is(err, factory.ErrJoinedReplica) {
		t.Fatalf("AC2: a shadow ledger beside the replica: %v", err)
	}
}
