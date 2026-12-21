package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/pool"
)

type foldHub struct {
	x      historytest.Fixture
	srv    *httptest.Server
	c      *Client
	token  string
	cited  []string
	absent string
	held   string
}

func newFoldHub(t *testing.T) *foldHub {
	t.Helper()
	x := historytest.Build(t, testutil.TempDir(t))
	f := x.Factory
	h := &foldHub{x: x}
	for _, body := range []string{"cited by a field", "cited by an event"} {
		sum, err := f.PutBlob([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		h.cited = append(h.cited, sum)
	}
	h.absent = factory.BlobDigest([]byte("never uploaded"))
	r, err := f.NewStory("bob", factory.StoryFile{Title: "held at the hub", Category: "feature",
		Body: "## Intent\nSee " + h.cited[0] + " and " + h.absent + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	h.held = r.ID
	if err := f.CancelStory("bob", h.held, "dropped; evidence "+h.cited[1]+" and again "+h.cited[0], ""); err != nil {
		t.Fatal(err)
	}
	if h.token, err = AddToken(f, "bob", "bob"); err != nil {
		t.Fatal(err)
	}
	h.srv = httptest.NewServer(NewHandler(f))
	t.Cleanup(h.srv.Close)
	if h.c, err = NewClient(h.srv.URL, h.token); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *foldHub) full(t *testing.T) *factory.State {
	t.Helper()
	s, err := h.x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (h *foldHub) raw(t *testing.T, method, path, protocol, token string, body string) (int, http.Header, Reply) {
	t.Helper()
	req, err := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if protocol != "" {
		req.Header.Set("Satelle-Protocol", protocol)
	}
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rep Reply
	if resp.Header.Get("Content-Type") == "application/json" {
		if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, resp.Header, rep
}

func (h *foldHub) active(t *testing.T) Reply {
	t.Helper()
	rep, err := h.c.EventsFold(context.Background(), 0, 0, FoldActive)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestAC1TheLastPageOfAnActivePullCarriesTheActiveSetStubsManifestPinnedAndSeal2(t *testing.T) {
	h := newFoldHub(t)
	full := h.full(t)
	rep := h.active(t)
	a := rep.Active
	switch {
	case a == nil || rep.State != nil:
		t.Fatalf("AC1: the last page carries active %v and state %v", a != nil, rep.State != nil)
	case rep.Position != At(full) || uint64(len(rep.Events)) != full.Sequence:
		t.Fatalf("AC1: the page is at %+v with %d events, the hub at %+v", rep.Position, len(rep.Events), At(full))
	}
	if err := a.Verify(rep.Position); err != nil {
		t.Fatalf("AC1: the active fold does not verify: %v", err)
	}
	if err := factory.VerifyPartial(factory.Head{Seq: rep.Head.Seq, Hash: rep.Head.Hash}, a.State, a.Stubs); err != nil {
		t.Fatalf("AC1: VerifyPartial refuses the active fold: %v", err)
	}
	keep := factory.ActiveSet(full)
	var heldIDs, wantHeld, stubIDs, wantStubs []string
	for id := range a.State.Items {
		heldIDs = append(heldIDs, id)
	}
	for id := range full.Items {
		if keep[id] {
			wantHeld = append(wantHeld, id)
		} else {
			wantStubs = append(wantStubs, id)
		}
	}
	for _, st := range a.Stubs {
		stubIDs = append(stubIDs, st.ID)
		if st != factory.StubOf(full.Items[st.ID]) {
			t.Fatalf("AC1: stub %+v, want %+v", st, factory.StubOf(full.Items[st.ID]))
		}
	}
	slices.Sort(heldIDs)
	slices.Sort(wantHeld)
	slices.Sort(wantStubs)
	switch {
	case !slices.Equal(heldIDs, wantHeld):
		t.Fatalf("AC1: held %v, want the active set %v", heldIDs, wantHeld)
	case !slices.Equal(stubIDs, wantStubs):
		t.Fatalf("AC1: stubs %v, want every other item %v", stubIDs, wantStubs)
	case !slices.Contains(stubIDs, h.x.Done) || !slices.Contains(stubIDs, h.x.Cancelled) || !slices.Contains(stubIDs, h.held):
		t.Fatalf("AC1: the finished items are not stubs: %v", stubIDs)
	case !slices.Contains(heldIDs, h.x.Active) || !slices.Contains(heldIDs, h.x.Leased) || !slices.Contains(heldIDs, h.x.Landed):
		t.Fatalf("AC1: the active set is not held: %v", heldIDs)
	case !slices.Equal(a.Pinned, factory.Pinned(full)) || len(a.Pinned) == 0:
		t.Fatalf("AC1: pinned %v, want %v", a.Pinned, factory.Pinned(full))
	case len(a.State.Manifest) != len(full.Items) || a.State.Integrity != full.Integrity || a.State.Seal != factory.SealVersion:
		t.Fatalf("AC1: manifest %d of %d items, seal %d %s, want the hub's %s", len(a.State.Manifest), len(full.Items), a.State.Seal, a.State.Integrity, full.Integrity)
	case len(a.State.Events) != 0 || a.State.Policy == nil || len(a.State.Authority) == 0:
		t.Fatalf("AC1: the header is not carried: %+v", a.State)
	}
	for _, st := range a.Stubs {
		switch st.ID {
		case h.x.Done:
			route := full.Items[st.ID].Route
			if st.Finished != "done" || len(route) == 0 || st.Station != route[len(route)-1] || st.Title != "bootstrap done" {
				t.Fatalf("AC1: a done stub %+v", st)
			}
		case h.x.Cancelled:
			if st.Finished != "cancelled" || st.Station != full.Items[st.ID].Station || st.Station == "" {
				t.Fatalf("AC1: a cancelled stub %+v", st)
			}
		}
	}

	before := len(rep.Events) - 1
	mid, err := h.c.EventsFold(context.Background(), uint64(before), 0, FoldActive)
	if err != nil || mid.Active == nil || len(mid.Events) != 1 {
		t.Fatalf("AC1: a pull from just before the head: %v %v", mid.Active != nil, err)
	}
	if at, err := h.c.EventsFold(context.Background(), full.Sequence, 0, FoldActive); err != nil || at.Active != nil || len(at.Events) != 0 {
		t.Fatalf("AC1: a pull already at the head carries a fold: %v %v", at.Active != nil, err)
	}
	if whole, err := h.c.Events(context.Background(), 0, 0); err != nil || whole.Active != nil || whole.State == nil || len(whole.State.Items) != len(full.Items) {
		t.Fatalf("AC1: fold=1 still carries the full fold: %v", err)
	}
	if code, _, _ := h.raw(t, "GET", "/v1/events?after=0&fold=most", "", h.token, ""); code != 400 {
		t.Fatalf("AC1: an unknown fold answered %d", code)
	}
}

func TestAC1AnActiveFoldThatDiffersFromItsSealIsRefused(t *testing.T) {
	h := newFoldHub(t)
	for _, c := range []struct {
		name   string
		change func(*Reply)
	}{
		{"a stub's title", func(r *Reply) { r.Active.Stubs[0].Title += "!" }},
		{"a stub's station", func(r *Reply) { r.Active.Stubs[0].Station = "elsewhere" }},
		{"a stub's finish", func(r *Reply) { r.Active.Stubs[0].Finished = "" }},
		{"a stub left out", func(r *Reply) { r.Active.Stubs = r.Active.Stubs[1:] }},
		{"a held item left out", func(r *Reply) { delete(r.Active.State.Items, h.x.Active) }},
		{"an item held and stubbed", func(r *Reply) {
			r.Active.Stubs = append(r.Active.Stubs, factory.StubOf(r.Active.State.Items[h.x.Active]))
		}},
		{"a held item's field", func(r *Reply) { r.Active.State.Items[h.x.Active].Fields["title"] = "changed" }},
		{"the header", func(r *Reply) { r.Active.State.Policy.Revision = "changed" }},
		{"the manifest", func(r *Reply) {
			e := r.Active.State.Manifest[h.x.Done]
			e.Stub = factory.BlobDigest([]byte("x"))
			r.Active.State.Manifest[h.x.Done] = e
		}},
		{"the pinned order", func(r *Reply) { slices.Reverse(r.Active.Pinned) }},
		{"a pin past the head", func(r *Reply) { r.Active.Pinned = append(r.Active.Pinned, r.Head.Seq+1) }},
		{"the head", func(r *Reply) { r.Head.Hash = r.Prev }},
		{"the hub", func(r *Reply) { r.Hub = "hub_other" }},
	} {
		rep := h.active(t)
		if err := rep.Active.Verify(rep.Position); err != nil {
			t.Fatalf("AC1: the fold before %s: %v", c.name, err)
		}
		c.change(&rep)
		if err := rep.Active.Verify(rep.Position); err == nil {
			t.Fatalf("AC1: an active fold with %s changed verifies", c.name)
		}
	}
}

func sealWithSealOne(t *testing.T, dir string) {
	t.Helper()
	s, err := factory.ReadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range s.Events {
		if e.Operation != factory.OpSeal {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		delete(ev, "seal")
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		s.Events[i].Evidence = string(b)
	}
	ledger.Seal(s.Events)
	one := factory.Resealed(s, 1)
	b, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAC1ASeal1HubServesTheActiveFoldAndItsIdlePollsUnderSeal2(t *testing.T) {
	h := newFoldHub(t)
	sealWithSealOne(t, h.x.Factory.Dir)
	full := h.full(t)
	if full.Seal != 0 || full.Manifest != nil {
		t.Fatalf("AC1: the hub's ledger is sealed with seal %d", full.Seal)
	}
	rep := h.active(t)
	a := rep.Active
	if a == nil {
		t.Fatal("AC1: the last page carries no active fold")
	}
	if err := a.Verify(rep.Position); err != nil {
		t.Fatalf("AC1: the active fold of a seal 1 hub does not verify: %v", err)
	}
	if rep.Integrity != a.State.Integrity || rep.Integrity == full.Integrity {
		t.Fatalf("AC1: the reply's integrity %s, the active fold's %s, the hub's seal 1 %s", rep.Integrity, a.State.Integrity, full.Integrity)
	}
	for _, wait := range []int{0, 1} {
		idle, err := h.c.EventsFold(context.Background(), rep.Head.Seq, wait, FoldActive)
		switch {
		case err != nil:
			t.Fatalf("AC1: idle poll with wait %d: %v", wait, err)
		case idle.Active != nil || len(idle.Events) != 0 || idle.Position != rep.Position:
			t.Fatalf("AC1: idle poll with wait %d moved: %+v", wait, idle.Position)
		case idle.Integrity != a.State.Integrity:
			t.Fatalf("AC1: idle poll with wait %d carries integrity %s, the active fold %s", wait, idle.Integrity, a.State.Integrity)
		}
	}
	whole, err := h.c.EventsFold(context.Background(), 0, 0, FoldFull)
	if err != nil {
		t.Fatal(err)
	}
	if whole.Integrity != full.Integrity || whole.State == nil || whole.State.Integrity != full.Integrity {
		t.Fatalf("AC1: a full pull of a seal 1 hub carries integrity %s, the hub %s", whole.Integrity, full.Integrity)
	}
}

func TestAC2AFetchedItemCarriesItsFieldsDigestEventsAndCitedBlobs(t *testing.T) {
	h := newFoldHub(t)
	full := h.full(t)
	rep, err := h.c.Item(context.Background(), h.held, full.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	it := full.Items[h.held]
	switch {
	case rep.Position != At(full) || rep.Protocol != Protocol:
		t.Fatalf("AC2: the reply is at %+v protocol %d, the hub at %+v", rep.Position, rep.Protocol, At(full))
	case rep.Item == nil || factory.ItemDigest(rep.Item) != factory.ItemDigest(it):
		t.Fatalf("AC2: the item %+v, want %+v", rep.Item, it)
	case rep.Digest != full.Manifest[h.held].Item:
		t.Fatalf("AC2: digest %s, want the manifest's %s", rep.Digest, full.Manifest[h.held].Item)
	}
	events := full.ItemEvents(h.held)
	if len(rep.Events) != len(events) || len(events) < 2 {
		t.Fatalf("AC2: %d events, want %d", len(rep.Events), len(events))
	}
	for i, e := range events {
		if rep.Events[i].Envelope != e.Envelope() || rep.Events[i].Hash != e.Hash {
			t.Fatalf("AC2: event %d is %+v, want %+v", i, rep.Events[i], e)
		}
	}
	want := []BlobRef{{h.cited[0], int64(len("cited by a field"))}, {h.cited[1], int64(len("cited by an event"))}}
	if !slices.Equal(rep.Blobs, want) {
		t.Fatalf("AC2: blobs %+v, want %+v (the digest the hub does not hold, %s, is not a blob)", rep.Blobs, want, h.absent)
	}
	if err := rep.CheckItem(h.held, full.HubID, full.Manifest, full); err != nil {
		t.Fatalf("AC2: the fetched item does not check: %v", err)
	}
	active, err := h.c.Item(context.Background(), h.x.Active, 1)
	if err != nil || active.Item == nil || active.Item.ID != h.x.Active || active.Position != At(full) {
		t.Fatalf("AC2: an active item, asked at an older head, is answered at the hub's head: %v", err)
	}

	var remote pool.RemoteError
	if _, err := h.c.Item(context.Background(), "sto_unknown", full.Sequence); !errors.As(err, &remote) || remote.StatusCode != 404 {
		t.Fatalf("AC2: an unknown item: %v", err)
	}
	if _, err := h.c.Item(context.Background(), h.held, full.Sequence+1); !errors.Is(err, ErrDiverged) {
		t.Fatalf("AC2: a fetch past the hub's head: %v", err)
	}
	if code, _, _ := h.raw(t, "GET", ItemsPath+h.held, "", h.token, ""); code != 400 {
		t.Fatalf("AC2: a fetch without at answered %d", code)
	}

	ghost := strings.Repeat("ab", 32)
	if err := os.WriteFile(tokenPath(h.x.Factory.Dir, ghost), []byte("ghost"), 0600); err != nil {
		t.Fatal(err)
	}
	item := ItemsPath + h.held + "?at=" + strconv.FormatUint(full.Sequence, 10)
	for _, token := range []string{"", "not-a-token", ghost} {
		pull, _, _ := h.raw(t, "GET", "/v1/events?after=0&fold=active", "", token, "")
		fetch, _, rep := h.raw(t, "GET", item, "", token, "")
		if pull < 400 || fetch != pull || rep.Item != nil {
			t.Fatalf("AC2: a principal refused a pull with %d is answered %d on a fetch", pull, fetch)
		}
	}
}

func TestAC3ACheckedItemIsRefusedWhenAnyPartDiffersFromTheManifestOrTheIndex(t *testing.T) {
	h := newFoldHub(t)
	full := h.full(t)
	reduced := factory.Reduce(full)
	if !reduced.Items[h.held].Stubbed() {
		t.Fatalf("AC3: the finished item is held in full by the reduced replica")
	}
	other := full.ItemEvents(h.x.Done)[0]
	fetch := func() Reply {
		t.Helper()
		rep, err := h.c.Item(context.Background(), h.held, full.Sequence)
		if err != nil {
			t.Fatal(err)
		}
		if err := rep.CheckItem(h.held, full.HubID, reduced.Manifest, reduced); err != nil {
			t.Fatalf("AC3: an unchanged item is refused: %v", err)
		}
		return rep
	}
	fetch()
	for _, c := range []struct {
		name   string
		change func(*Reply)
	}{
		{"a field", func(r *Reply) { r.Item.Fields["title"] = "changed" }},
		{"the item's ID", func(r *Reply) { r.Item.ID = h.x.Done }},
		{"the digest", func(r *Reply) { r.Digest = full.Manifest[h.x.Done].Item }},
		{"an event's body", func(r *Reply) { r.Events[0].Evidence += " " }},
		{"an event's hash", func(r *Reply) { r.Events[0].Hash = other.Hash }},
		{"an event's subject", func(r *Reply) {
			r.Events[1].Item = h.x.Done
			r.Events[1].Hash = ledger.HashOf(r.Events[1].Event(""))
		}},
		{"an event left out", func(r *Reply) { r.Events = r.Events[:len(r.Events)-1] }},
		{"an extra event", func(r *Reply) { r.Events = append(r.Events, Event{other.Envelope(), other.Hash}) }},
		{"an event repeated", func(r *Reply) { r.Events = append(r.Events, r.Events[len(r.Events)-1]) }},
		{"the order of events", func(r *Reply) { slices.Reverse(r.Events) }},
		{"an event's sequence", func(r *Reply) {
			r.Events[0].Seq++
			r.Events[0].Hash = ledger.HashOf(r.Events[0].Event(""))
		}},
		{"the hub", func(r *Reply) { r.Hub = "hub_other" }},
		{"the head", func(r *Reply) { r.Head.Seq-- }},
		{"a blob digest", func(r *Reply) { r.Blobs[0].Digest = "sha256:x" }},
	} {
		rep := fetch()
		c.change(&rep)
		if err := rep.CheckItem(h.held, full.HubID, reduced.Manifest, reduced); err == nil {
			t.Fatalf("AC3: a fetched item with %s changed is accepted", c.name)
		}
	}
	rep := fetch()
	if err := rep.CheckItem(h.x.Done, full.HubID, reduced.Manifest, reduced); err == nil {
		t.Fatal("AC3: an item is accepted as another")
	}
}

func verifyAsProtocol1(t *testing.T, s *factory.State) {
	t.Helper()
	if s == nil || s.HubID == "" || s.Integrity == "" {
		t.Fatal("AC4: missing sealed hub snapshot")
	}
	if s.Seal != 0 || s.Manifest != nil {
		t.Fatalf("AC4: a protocol 1 fold under seal %d with a manifest of %d", s.Seal, len(s.Manifest))
	}
	_, head := ledger.Head(s.Events)
	c := *s
	c.Events, c.Integrity = nil, ""
	b, err := json.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append([]byte(head), b...))
	if want := "sha256:" + hex.EncodeToString(sum[:]); s.Integrity != want {
		t.Fatalf("AC4: integrity %s, the seal 1 a protocol 1 client computes %s", s.Integrity, want)
	}
	if uint64(len(s.Events)) != s.Sequence {
		t.Fatalf("AC4: %d events at sequence %d", len(s.Events), s.Sequence)
	}
	if err := ledger.Verify(s.Events); err != nil {
		t.Fatalf("AC4: %v", err)
	}
}

func TestAC4AProtocol1ClientPullsAndSnapshotsTheFullFoldSealedWithSeal1(t *testing.T) {
	h := newFoldHub(t)
	full := h.full(t)
	if full.Seal != factory.SealVersion {
		t.Fatalf("AC4: the hub's ledger is sealed with seal %d", full.Seal)
	}
	code, header, snap := h.raw(t, "GET", "/v1/snapshot", "1", h.token, "")
	if code != 200 || header.Get("Satelle-Protocol") != "1" || snap.Protocol != 1 {
		t.Fatalf("AC4: a protocol 1 snapshot: %d, header %q, protocol %d: %s", code, header.Get("Satelle-Protocol"), snap.Protocol, snap.Error)
	}
	verifyAsProtocol1(t, snap.State)
	if len(snap.State.Items) != len(full.Items) || snap.Integrity != snap.State.Integrity || snap.Position != At(full) {
		t.Fatalf("AC4: the snapshot holds %d of %d items, integrity %s and %s", len(snap.State.Items), len(full.Items), snap.Integrity, snap.State.Integrity)
	}

	code, header, page := h.raw(t, "GET", "/v1/events?after=0&wait=0&fold=1", "1", h.token, "")
	if code != 200 || header.Get("Satelle-Protocol") != "1" || page.Protocol != 1 || page.State == nil || page.Active != nil {
		t.Fatalf("AC4: a protocol 1 pull: %d %s", code, page.Error)
	}
	pulled := page.State
	for _, e := range page.Events {
		pulled.Events = append(pulled.Events, e.Event(e.Hash))
	}
	verifyAsProtocol1(t, pulled)
	if pulled.Integrity != snap.State.Integrity || page.Integrity != pulled.Integrity {
		t.Fatalf("AC4: the pull is sealed %s, the snapshot %s", pulled.Integrity, snap.State.Integrity)
	}

	body, _ := json.Marshal(Command{Op: "story.new", Expected: "bob", Base: &page.Position, Story: &factory.StoryFile{Title: "from an old client"}})
	code, _, wrote := h.raw(t, "POST", "/v1/command", "1", h.token, string(body))
	if code != 200 || wrote.Protocol != 1 || wrote.Result == nil {
		t.Fatalf("AC4: a protocol 1 command: %d %s", code, wrote.Error)
	}
	code, _, next := h.raw(t, "GET", "/v1/events?after="+strconv.FormatUint(page.Head.Seq, 10)+"&wait=0&fold=1", "1", h.token, "")
	if code != 200 || next.Prev != page.Head.Hash || next.Position != wrote.Position || next.State == nil {
		t.Fatalf("AC4: a protocol 1 pull after its command: %d %s", code, next.Error)
	}
	for _, e := range next.Events {
		pulled.Events = append(pulled.Events, e.Event(e.Hash))
	}
	next.State.Events = pulled.Events
	verifyAsProtocol1(t, next.State)
	if wrote.Integrity != next.State.Integrity || next.Integrity != next.State.Integrity {
		t.Fatalf("AC4: the command's reply is sealed %s, the pulled fold %s", wrote.Integrity, next.State.Integrity)
	}
	if now := h.full(t); now.Integrity == next.State.Integrity || now.Seal != factory.SealVersion {
		t.Fatal("AC4: the hub's own ledger was resealed with seal 1")
	}

	for _, path := range []string{"/v1/events?after=0&fold=active", ItemsPath + h.held + "?at=1"} {
		if code, _, rep := h.raw(t, "GET", path, "1", h.token, ""); code != 400 || rep.Protocol != 1 || !strings.Contains(rep.Error, "protocol 2") {
			t.Fatalf("AC4: %s for a protocol 1 client: %d %s", path, code, rep.Error)
		}
	}
	if code, header, _ := h.raw(t, "GET", "/v1/blobs/"+h.cited[0], "1", h.token, ""); code != 200 || header.Get("Satelle-Protocol") != "1" {
		t.Fatalf("AC4: a protocol 1 blob read: %d %q", code, header.Get("Satelle-Protocol"))
	}
	if code, header, rep := h.raw(t, "GET", "/v1/snapshot", "4", h.token, ""); code != 400 || rep.Protocol != Protocol || header.Get("Satelle-Protocol") != strconv.Itoa(Protocol) {
		t.Fatalf("AC4: a client of an unknown protocol: %d %d", code, rep.Protocol)
	}
}

func TestAC4AfterTheMarkedReleaseProtocol1IsRefusedNamingTheUpgrade(t *testing.T) {
	if OldestProtocol != 1 || Protocol != 3 {
		t.Fatalf("AC4: this release serves protocols %d to %d", OldestProtocol, Protocol)
	}
	for _, c := range []struct {
		header       string
		oldest, want int
		refused      string
	}{
		{"", 1, Protocol, ""},
		{"1", 1, 1, ""},
		{"2", 1, 2, ""},
		{"2", 2, 2, ""},
		{"1", 2, 1, "upgrade satelle"},
		{"3", 1, 3, ""},
		{"4", 1, Protocol, "protocol mismatch"},
		{"0", 1, Protocol, "protocol mismatch"},
		{"one", 1, Protocol, "protocol mismatch"},
	} {
		got, err := servedProtocol(c.header, c.oldest)
		if got != c.want || (err == nil) != (c.refused == "") || err != nil && !strings.Contains(err.Error(), c.refused) {
			t.Fatalf("AC4: client %q with oldest %d: %d %v", c.header, c.oldest, got, err)
		}
	}
	_, err := servedProtocol("1", 2)
	if !strings.Contains(err.Error(), "protocol 1 is no longer served") || !strings.Contains(err.Error(), "satelle update") {
		t.Fatalf("AC4: the refusal does not name the upgrade: %v", err)
	}
}

func TestAC4AProtocol2ClientAtAProtocol1HubIsToldTheHubMustBeUpgraded(t *testing.T) {
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_ = json.NewEncoder(w).Encode(map[string]any{"protocol": 1, "error": "protocol mismatch: client 2, hub 1"})
	}))
	t.Cleanup(old.Close)
	c, err := NewClient(old.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Events(context.Background(), 0, 0); !errors.Is(err, ErrHubUpgrade) || !strings.Contains(err.Error(), "hub 1") {
		t.Fatalf("AC4: %v", err)
	}
}

func TestAC4TheProtocol1FoldIsComputedOncePerHead(t *testing.T) {
	h := newFoldHub(t)
	w := watchOf(h.x.Factory, nil, 0)
	s, err := w.current()
	if err != nil {
		t.Fatal(err)
	}
	if w.sealOne(s) != w.sealOne(s) || w.active(s) != w.active(s) {
		t.Fatal("AC4: the folds of one head are computed again")
	}
	if _, err := h.x.Factory.NewStory("bob", factory.StoryFile{Title: "moves the head"}); err != nil {
		t.Fatal(err)
	}
	next, err := w.current()
	if err != nil {
		t.Fatal(err)
	}
	if next == s || w.sealOne(next).Integrity == w.sealOne(s).Integrity || len(w.active(next).State.Items) == len(w.active(s).State.Items) {
		t.Fatal("AC4: a new head is served the old head's folds")
	}
}
