package frame

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestBlankFrameListsRaisedStories(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"First", "Second"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 12, 41, 7, 0, time.UTC)
	fr := Build(s, Settings{Factory: "my-repo", Now: now})
	if fr.Factory != "my-repo" || fr.Mode != "observe" || fr.Policy != "" || fr.View != "all" || fr.At != "2026-12-15T12:41:07Z" ||
		!fr.Hub.OK || fr.Ledger.Schema != 3 || fr.Ledger.Seq != 7 || fr.Ledger.HubID != s.HubID || !strings.HasPrefix(fr.Ledger.Head, "sha256:") {
		t.Fatalf("frame header: %+v", fr)
	}
	if len(fr.Stories) != 2 || fr.Stories[0].ID != ids[0] || fr.Stories[1].Title != "Second" {
		t.Fatalf("stories: %+v", fr.Stories)
	}
	got := fr.Stories[0]
	if got.State != "unplaced" || got.Member != "self" || got.Station != "" || got.Who != nil || got.Progress != 0 {
		t.Fatalf("unplaced story: %+v", got)
	}
	data, err := json.Marshal(fr)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"stories":[{"id":"sto_`, `"route":[]`, `"waiting":null`, `"approvals":[]`, `"would_refuse":0`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("frame JSON lacks %s: %s", key, data)
		}
	}
}

func TestPlacedAndDoneStories(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := f.NewStory("bob", factory.StoryFile{Title: "Landed", Origin: "bootstrap", State: "done", Revision: "abc1234"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	rev := strings.Repeat("c0", 20)
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Name, p.Mode = "app", kernel.Observe
		p.Members = map[string]kernel.Member{"self": {}}
		return p, rev, nil
	}); err != nil {
		t.Fatal(err)
	}
	placed, err := f.NewStory("bob", factory.StoryFile{Title: "Placed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", placed.ID); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := Build(s, Settings{Factory: "unapplied-name", Mode: "enforce"})
	if fr.Policy != rev || fr.Factory != "app" || fr.Mode != "observe" || len(fr.Stories) != 2 {
		t.Fatalf("frame: %+v", fr)
	}
	if got := fr.Stories[0]; got.ID != done.ID || got.State != "done" || got.Progress != 1 {
		t.Fatalf("done story: %+v", got)
	}
	if got := fr.Stories[1]; got.ID != placed.ID || got.State != "queued" || got.Station != "backlog" ||
		strings.Join(got.Route, ",") != "backlog,code,done" || got.Progress != 0 {
		t.Fatalf("placed story: %+v", got)
	}
}

// A finished story keeps the route and station it finished on after its
// workflow changes (SPEC 13), through a reopened ledger.
func TestDoneStoryKeepsItsHistoricalRoute(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	apply := func(flow kernel.Flow, rev string) {
		t.Helper()
		if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
			p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
			p.Members = map[string]kernel.Member{"self": {}}
			return p, rev, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	apply(kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "done"}, "done": {Terminal: true}}}, strings.Repeat("a1", 20))
	r, err := f.NewStory("bob", factory.StoryFile{Title: "landed", Origin: "bootstrap"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RecordDone("bob", r.ID, "abc1234"); err != nil {
		t.Fatal(err)
	}
	apply(kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 2, Start: "queue", Stations: map[string]kernel.Station{
		"queue": {Next: "done"}, "done": {Terminal: true}}}, strings.Repeat("b2", 20))
	reopened, err := factory.Open(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := reopened.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got := Build(s, Settings{}).Stories[0]
	if got.ID != r.ID || got.State != "done" || got.Station != "done" || strings.Join(got.Route, ",") != "backlog,done" || got.Progress != 1 {
		t.Fatalf("finished story read against v2: %+v", got)
	}
	// A finished item with no recorded route shows none, not today's.
	s.Items[r.ID].Route = nil
	if got := Build(s, Settings{}).Stories[0]; len(got.Route) != 0 || got.Station != "" {
		t.Fatalf("borrowed a later route or station: %+v", got)
	}
}

// The frame exposes a story's tags, category and number of criteria; the
// criteria are numbered at placement from the kind's shape.
func TestFrameShowsTagsCategoryAndCriteria(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	st, err := factory.ParseStory([]byte("+++\ntitle = \"Tagged\"\ncategory = \"feature\"\ntags = [\"cli\", \"tui\"]\n+++\n## Acceptance criteria\n1. Given a when b then c\n2. Given d when e then f\n"))
	if err != nil {
		t.Fatal(err)
	}
	early, err := f.NewStory("bob", st) // unplaced: no criteria numbered yet
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", early.ID); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "done"}, "done": {Terminal: true}}}
	s, _ := f.Snapshot()
	if got := Build(s, Settings{}).Stories[0]; got.Criteria != 0 || got.Category != "feature" || strings.Join(got.Tags, ",") != "cli,tui" {
		t.Fatalf("unplaced: %+v", got)
	}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow},
			Shapes: map[string]kernel.Shape{"story": {Sections: []kernel.Section{{Heading: "Acceptance criteria"}}, Criteria: "Acceptance criteria"}}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("d4", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	plain, err := f.NewStory("bob", factory.StoryFile{Title: "Plain"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", plain.ID); err != nil {
		t.Fatal(err)
	}
	s, _ = f.Snapshot()
	fr := Build(s, Settings{})
	if got := fr.Stories[0]; got.ID != early.ID || got.Criteria != 2 || s.Items[early.ID].Criteria[1].ID != "AC2" {
		t.Fatalf("placed at apply: %+v", got)
	}
	data, _ := json.Marshal(fr.Stories[1])
	if fr.Stories[1].ID != plain.ID || !strings.Contains(string(data), `"tags":[],"category":"","criteria":0`) {
		t.Fatalf("plain story: %s", data)
	}
	var placed factory.Event
	for _, e := range s.Events {
		if e.Operation == "item.place" && e.Subject == early.ID {
			placed = e
		}
	}
	if !strings.Contains(placed.Evidence, `"criteria":[{"id":"AC1","sha256":`) {
		t.Fatalf("placement does not name the criteria: %+v", placed)
	}
}

func TestV2ItemsAppearWithTheirRoute(t *testing.T) {
	f, err := factory.Create(testutil.TempDir(t), factory.DefaultConfig("press", testutil.TempDir(t)), factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	f.Origin = factory.Origin{Host: "nuc", Session: "7f3a"}
	for _, id := range []string{"b", "a"} {
		if _, err := f.Do("worker", factory.Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "add " + id}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Do("worker", factory.Command{Op: "claim", ID: "a"}); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := Build(s, Settings{})
	if fr.Factory != "press" || len(fr.Stories) != 2 || fr.Stories[0].ID != "a" {
		t.Fatalf("frame: %+v", fr)
	}
	a, b := fr.Stories[0], fr.Stories[1]
	if a.State != "running" || a.Who == nil || a.Who.Agent != "worker" || a.Who.Host != "nuc" || a.Who.Session != "7f3a" {
		t.Fatalf("claimed item: %+v %+v", a, a.Who)
	}
	if b.State != "queued" || b.Station != "plan" || b.Title != "add b" || len(b.Route) == 0 || b.Route[0] != "intake" || b.Progress <= 0 {
		t.Fatalf("queued item: %+v", b)
	}
}

// Stage 4: a leased story is running with its holder and bound session; a
// presented one waits for its gates.
func TestFrameShowsLeaseHolderAndPresentation(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 12, 41, 7, 0, time.UTC)
	f.Clock = func() time.Time { return now }
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
		Stations: map[string]kernel.Station{"code": {Role: "developer", Agent: "claude", Worktree: true, Next: "done"}, "done": {Terminal: true}}}}}
	proc.Name, proc.Members = "my-repo", map[string]kernel.Member{"self": {}}
	rev := strings.Repeat("a", 40)
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) { return proc, rev, nil }); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"Leased", "Presented"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	a, err := f.Claim("bob", factory.Claim{Item: ids[0], Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Bind(ids[0], a.Lease.Epoch, "sess-1"); err != nil {
		t.Fatal(err)
	}
	b, err := f.Claim("bob", factory.Claim{Item: ids[1], Interactive: true})
	if err != nil {
		t.Fatal(err)
	}
	tip := strings.Repeat("b", 40)
	if err := f.RecordWorktree("bob", ids[1], b.Lease.Epoch, "story/"+ids[1], rev); err != nil {
		t.Fatal(err)
	}
	if err := f.Push("bob", ids[1], b.Lease.Epoch, "", tip); err != nil {
		t.Fatal(err)
	}
	if err := f.PushConfirmed("bob", ids[1], b.Lease.Epoch, tip); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Present("bob", ids[1], b.Lease.Epoch, tip); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := Build(s, Settings{Now: now})
	running, gates := fr.Stories[0], fr.Stories[1]
	if running.State != "running" || running.Who == nil || running.Who.Person != "bob" || running.Who.Agent != "" || running.Who.Session != "sess-1" {
		t.Fatalf("running: %+v who %+v", running, running.Who)
	}
	if gates.State != "gates" || gates.Who != nil || gates.Station != "code" {
		t.Fatalf("presented: %+v", gates)
	}
	if late := Build(s, Settings{Now: now.Add(time.Hour)}); late.Stories[0].State != "queued" || late.Stories[0].Who != nil {
		t.Fatalf("an expired lease still shows running: %+v", late.Stories[0])
	}
}

func TestMonitorDetailsAndMine(t *testing.T) {
	s := &factory.State{Blank: true, Items: map[string]*factory.Item{
		"a": {ID: "a", Kind: "story", Station: "code", Lease: &factory.Lease{Owner: "worker", Until: 2000}},
		"b": {ID: "b", Kind: "story", Hold: &factory.Hold{Obligation: "scope"}},
	}, Events: []factory.Event{
		{Sequence: 1, Subject: "a", Operation: "story.new", Actor: "bob"},
		{Sequence: 2, Subject: "b", Operation: "story.new", Actor: "alice"},
		{Sequence: 3, Subject: "a", Operation: "claim", Host: "nuc", Session: "session1"},
		{Sequence: 4, Subject: "a", Operation: "renew"},
		{Sequence: 5, Subject: "a", Operation: "renew"},
		{Sequence: 6, Subject: "a", Operation: "renew"},
		{Sequence: 7, Subject: "a", Operation: factory.OpGateResult, Evidence: `{"gate":"unit","result":"reject","output":"sha256:abc","command":"private"}`},
		{Sequence: 8, Subject: "session2", Operation: factory.OpSessionSeen, Session: "session2"},
	}}
	f := Build(s, Settings{Mine: "bob", Now: time.Unix(1, 0)})
	if f.View != "mine" || len(f.Stories) != 1 || !f.NoWorkflows || strings.Join(f.Sessions, ",") != "session2" {
		t.Fatalf("mine: %+v", f)
	}
	a := f.Stories[0]
	if a.State != "running" || a.Who == nil || a.Who.Host != "nuc" || len(a.Events) != 5 || a.Events[4].Seq != 3 ||
		a.Events[0].Gate != "unit" || a.Events[0].Result != "reject" || a.Events[0].Evidence != "sha256:abc" {
		t.Fatalf("running: %+v", a)
	}
	all := Build(s, Settings{Now: time.Unix(2, 0)})
	if all.Stories[0].State != "queued" || all.Stories[1].State != "held" || all.Stories[1].Obligation != "scope" {
		t.Fatalf("after expiry: %+v", all)
	}
}

// AC3, AC4, AC5: a parked hold and a gate hold carry their reasons and are
// told apart; counts split held from parked; a story rejected at unit and
// returned to code keeps its rejection total while its round there is 0.
func TestHoldReasonsCountsAndRejections(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "unit"}, "unit": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("d0", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"Parked", "Gate held", "Returned", "Queued"} {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "Landed", Origin: "bootstrap", State: "done", Revision: "abc1234"}); err != nil {
		t.Fatal(err)
	}
	if err := f.Park("bob", ids[0], "waiting on the vendor API"); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// A Jidoka hold as checks records it: structured evidence whose failed[]
	// carries outputs that must stay out of the frame.
	held := s.Items[ids[1]]
	held.Station = "unit"
	held.Hold = &factory.Hold{Station: "unit", Obligation: "tests",
		Evidence: `{"cause":"rounds","round":3,"rounds":3,"failed":[{"gate":"tests","output":"SECRET-OUTPUT"}]}`,
		Recovery: "fix the cause"}
	returned := s.Items[ids[2]]
	returned.Station, returned.Rejections = "code", map[string]int{"unit": 1}
	fr := Build(s, Settings{})
	byID := map[string]Story{}
	for _, st := range fr.Stories {
		byID[st.ID] = st
	}
	if h := byID[ids[0]].Hold; byID[ids[0]].State != "parked" || h == nil || !h.Parked || h.Reason != "waiting on the vendor API" ||
		h.Station != "backlog" || h.Recovery != "satelle unpark "+ids[0] {
		t.Fatalf("parked hold: %+v", h)
	}
	if h := byID[ids[1]].Hold; h == nil || h.Parked || h.Reason != "rounds; failed tests; round 3/3" || h.Station != "unit" {
		t.Fatalf("gate hold: %+v", h)
	}
	if got := byID[ids[2]]; got.State != "queued" || got.Station != "code" || got.Round != 0 || got.Rejections != 1 || got.Hold != nil {
		t.Fatalf("returned story: %+v", got)
	}
	want := Counts{Held: 1, Parked: 1, Queued: 2, Done: 1}
	if fr.Counts != want {
		t.Fatalf("counts %+v, want %+v", fr.Counts, want)
	}
	data, err := json.Marshal(fr)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"counts":{"running":0,"gates":0,"waiting":0,"held":1,"approvals":0,"parked":1,"queued":2,"unplaced":0,"done":1,"cancelled":0}`,
		`"hold":{"station":"backlog","reason":"waiting on the vendor API","parked":true`, `"rejections":1`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("frame JSON lacks %s: %s", key, data)
		}
	}
	if strings.Contains(string(data), "SECRET-OUTPUT") {
		t.Fatalf("frame carries a hold's outputs: %s", data)
	}
}

// A person's reason is kept as written, capped; structured evidence is
// summarised.
func TestHoldReason(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"  parked by bob ", "parked by bob"},
		{`{"cause":"abandoned","lapses":3,"last":"exit 1","epoch":4}`, "abandoned; 3 lapses; last exit 1"},
		{`{"unknown":true}`, `{"unknown":true}`},
		{strings.Repeat("x", 300), strings.Repeat("x", reasonLimit-1) + "~"},
	} {
		if got := reason(tc.in); got != tc.want {
			t.Fatalf("reason(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// sto_a5511fb2 AC5: the frame lists unfinished release candidates, active
// and held, in the order they opened, with their stories, revision and a
// held one's cause and reason; a done or cancelled candidate is not
// listed, and a carried story names its candidate.
func TestFrameListsActiveAndHeldCandidates(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "approved", Stations: map[string]kernel.Station{
		"approved": {Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("e5", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "Carried"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", r.ID); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	rev := strings.Repeat("f6", 20)
	add := func(id string, seq uint64, it factory.Item) {
		it.ID, it.Kind, it.Member, it.Workflow = id, "candidate", "self", "release"
		s.Items[id] = &it
		s.Events = append(s.Events, factory.Event{Sequence: seq, Operation: factory.OpTrainOpen, Subject: id})
	}
	add("cnd_bbbbbbbb", 100, factory.Item{Station: "integration-tests",
		Train: &factory.Train{Stories: []string{r.ID}, Revisions: map[string]string{r.ID: rev}, Base: rev, Revision: rev},
		Hold:  &factory.Hold{Station: "integration-tests", Obligation: "gate-failed", Evidence: `{"cause":"gate-failed","why":"integration failed on f6f6f6"}`}})
	add("cnd_aaaaaaaa", 101, factory.Item{Station: "merge-candidate", Train: &factory.Train{Stories: []string{"sto_other"}},
		Lease: &factory.Lease{Owner: "satelle", Epoch: 1, Until: now.Add(time.Minute).UnixMilli(), Train: true}})
	add("cnd_cccccccc", 102, factory.Item{Station: "done", Done: true, Train: &factory.Train{Landed: rev}})
	add("cnd_dddddddd", 103, factory.Item{Station: "release", Cancelled: true, Train: &factory.Train{}})
	fr := Build(s, Settings{Now: now})
	if len(fr.Candidates) != 2 || fr.Candidates[0].ID != "cnd_bbbbbbbb" || fr.Candidates[1].ID != "cnd_aaaaaaaa" {
		t.Fatalf("candidates: %+v", fr.Candidates)
	}
	held, running := fr.Candidates[0], fr.Candidates[1]
	if held.State != "held" || held.Member != "self" || held.Workflow != "release" || held.Station != "integration-tests" ||
		strings.Join(held.Stories, ",") != r.ID || held.Revision != rev || held.Obligation != "gate-failed" || held.Reason != "integration failed on f6f6f6" {
		t.Fatalf("held candidate: %+v", held)
	}
	if running.State != "running" || running.Holder != "satelle" || running.Revision != "" || running.Obligation != "" {
		t.Fatalf("running candidate: %+v", running)
	}
	if fr.Stories[0].Candidate != "cnd_bbbbbbbb" {
		t.Fatalf("carried story does not name its candidate: %+v", fr.Stories[0])
	}
	data, _ := json.Marshal(fr)
	if !strings.Contains(string(data), `"candidates":[{"id":"cnd_bbbbbbbb","member":"self","workflow":"release"`) {
		t.Fatalf("frame JSON: %s", data)
	}
	// A frame with none still prints an empty list.
	delete(s.Items, "cnd_aaaaaaaa")
	delete(s.Items, "cnd_bbbbbbbb")
	if data, _ := json.Marshal(Build(s, Settings{Now: now})); !strings.Contains(string(data), `"candidates":[]`) {
		t.Fatalf("no candidates: %s", data)
	}
}

// AC6: the frame carries the driver's build and whether the member's main
// is ahead of it as "driver" in status --json; without a runtime record the
// key is absent.
func TestFrameCarriesTheDriverBuild(t *testing.T) {
	data, err := json.Marshal(Frame{})
	if err != nil || strings.Contains(string(data), `"driver"`) {
		t.Fatalf("a frame without a driver build: %s %v", data, err)
	}
	fr := Frame{Driver: &Driver{Version: "2.0.0", Commit: "abc", Running: true, Member: "app", Main: "def", Ahead: 3, State: DriverBehind}}
	data, err = json.Marshal(fr)
	want := `"driver":{"version":"2.0.0","commit":"abc","running":true,"member":"app","main":"def","ahead":3,"state":"behind"}`
	if err != nil || !strings.Contains(string(data), want) {
		t.Fatalf("frame JSON %s, want %s (%v)", data, want, err)
	}
}
