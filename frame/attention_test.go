package frame

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

var attentionNow = time.Date(2026, 12, 19, 10, 48, 0, 0, time.UTC)

func livePrimary() *Primary {
	return &Primary{Holder: "driver", Host: "machine-a", Epoch: 3, Until: attentionNow.Add(time.Minute).Format(time.RFC3339), Live: true}
}

func waitingFrame() Frame {
	return Frame{
		Hub:     Hub{OK: true},
		Primary: livePrimary(),
		Candidates: []Candidate{
			{ID: "rel_1", Member: "satelle-2", Station: "check", State: "held", Obligation: "check", Reason: "tests failed",
				HeldSince: "2026-12-19T07:04:00Z"},
			{ID: "rel_2", Member: "satelle-2", Station: "merge", State: "running"},
		},
		Stories: []Story{
			{ID: "sto_held", State: Held, Obligation: "rounds", Since: "2026-12-19T09:48:00Z",
				Hold: &Hold{Station: "code", Reason: "round 3/3", Recovery: "fix the cause, then satelle resume sto_held --why REASON (role orchestrator, or a person with role owner)",
					Release: "satelle resume sto_held --why REASON"}},
			{ID: "sto_parked", State: Parked, Obligation: "parked", Since: "2026-12-19T09:00:00Z",
				Hold: &Hold{Station: "code", Reason: "owner parked it", Parked: true}},
			{ID: "sto_run", State: Running},
		},
		Approvals: []Approval{{ID: "req_1", Kind: "decision", Question: "Pay for the API?", Options: []string{"pay", "stop"},
			Raised: "2026-12-19T10:18:00Z"}},
		Flow: &Flow{StaleAge: "14d", Stale: []factory.StaleItem{{
			Aged:  factory.Aged{ID: "sto_old", Station: "review", Since: "2026-12-01T10:48:00Z", Age: "18d"},
			Where: factory.WhereInProgress, Recovery: "resume it (satelle resume sto_old --why REASON) or recover its session (satelle open sto_old)"}}},
	}
}

func TestAC1AttentionListsEachWaitingItemWithIDAgeCauseAndCommand(t *testing.T) {
	got := AttentionOf(waitingFrame(), attentionNow)
	ids := []string{}
	for _, a := range got {
		ids = append(ids, a.ID)
	}
	if want := []string{"rel_1", "sto_held", "req_1", "sto_old"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("AC1: ids %v, want %v", ids, want)
	}
	want := []string{
		"rel_1 candidate 3h44m: release candidate of satelle-2 held at check for check: tests failed; release: satelle unpark rel_1 --why REASON",
		"sto_held story 1h0m: story held at code for rounds: round 3/3; release: satelle resume sto_held --why REASON",
		"req_1 request 30m: open decision request: Pay for the API?; release: satelle answer req_1 pay|stop",
		"sto_old stale 18d: waiting in progress past the factory's wait limit 14d (review); release: resume it (satelle resume sto_old --why REASON) or recover its session (satelle open sto_old)",
	}
	for i, a := range got {
		if a.Age == "" || a.Cause == "" || a.Command == "" {
			t.Fatalf("AC1: item lacks a field: %+v", a)
		}
		if !strings.HasPrefix(a.Line(), a.ID+" ") || !strings.Contains(a.Line(), a.Age) || !strings.Contains(a.Line(), a.Command) {
			t.Fatalf("AC1: line %q does not carry %+v", a.Line(), a)
		}
		if a.Line() != want[i] {
			t.Fatalf("AC1: line %d:\n got %q\nwant %q", i, a.Line(), want[i])
		}
	}
}

func TestAC1AttentionAgesFollowTheRecordedTimes(t *testing.T) {
	got := AttentionOf(waitingFrame(), attentionNow)
	ages := map[string]string{}
	for _, a := range got {
		ages[a.ID] = a.Age
	}
	if ages["rel_1"] != factory.FormatAge(3*time.Hour+44*time.Minute) || ages["sto_held"] != factory.FormatAge(time.Hour) ||
		ages["req_1"] != factory.FormatAge(30*time.Minute) || ages["sto_old"] != "18d" {
		t.Fatalf("AC1: ages %v", ages)
	}
}

func TestAC1AttentionListsAnUnconfirmedStoryOnce(t *testing.T) {
	f := Frame{Hub: Hub{OK: true}, Primary: livePrimary(), Stories: []Story{
		{ID: "sto_new", State: Queued, Unconfirmed: &factory.Unconfirmed{RaisedBy: "claude", At: "2026-12-19T10:00:00Z"}}}}
	got := AttentionOf(f, attentionNow)
	if len(got) != 1 || got[0].Kind != AttentionUnconfirmed || got[0].Command != "satelle story confirm sto_new" ||
		got[0].Age != factory.FormatAge(48*time.Minute) {
		t.Fatalf("AC1: unconfirmed %+v", got)
	}
}

func TestAC2AttentionIsEmptyWhenNothingWaits(t *testing.T) {
	f := Frame{Hub: Hub{OK: true}, Primary: livePrimary(),
		Candidates: []Candidate{{ID: "rel_2", State: "running"}},
		Stories: []Story{{ID: "sto_run", State: Running}, {ID: "sto_parked", State: Parked,
			Hold: &Hold{Station: "code", Parked: true}}},
		Flow: &Flow{StaleAge: "14d", Stale: []factory.StaleItem{}}}
	if got := AttentionOf(f, attentionNow); len(got) != 0 {
		t.Fatalf("AC2: %+v", got)
	}
}

func TestAC3NoLiveDriverLeaseIsTheFirstLine(t *testing.T) {
	f := waitingFrame()
	f.Primary.Live = false
	got := AttentionOf(f, attentionNow)
	if got[0].Kind != AttentionPrimary || len(got) != 5 || got[0].Command != "satelle service restart" {
		t.Fatalf("AC3: %+v", got)
	}
	f.Primary = nil
	if got := AttentionOf(f, attentionNow); got[0].Kind != AttentionPrimary {
		t.Fatalf("AC3: no lease at all: %+v", got)
	}
}

func TestAC3AHubSilentForTwoMinutesIsTheFirstLine(t *testing.T) {
	f := waitingFrame()
	f.Hub = Hub{OK: false, UnreachableSince: attentionNow.Add(-HubSilence).Format(time.RFC3339)}
	got := AttentionOf(f, attentionNow)
	if got[0].Kind != AttentionHub || got[0].Age != factory.FormatAge(HubSilence) || got[0].Command != "satelle sync" {
		t.Fatalf("AC3: %+v", got)
	}
	f.Hub = Hub{OK: false, UnreachableSince: attentionNow.Add(-time.Minute).Format(time.RFC3339)}
	if got := AttentionOf(f, attentionNow); got[0].Kind == AttentionHub {
		t.Fatalf("AC3: a hub silent for a minute is listed: %+v", got)
	}
	f.Hub = Hub{OK: false, AgeMS: (3 * time.Minute).Milliseconds()}
	if got := AttentionOf(f, attentionNow); got[0].Kind != AttentionHub {
		t.Fatalf("AC3: a stale replica three minutes old: %+v", got)
	}
}

func TestAC4AttentionJSONCarriesTheSameFields(t *testing.T) {
	got := AttentionOf(waitingFrame(), attentionNow)
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(got) {
		t.Fatalf("AC4: %d rows for %d items", len(rows), len(got))
	}
	for i, r := range rows {
		if r["id"] != got[i].ID || r["age"] != got[i].Age || r["cause"] != got[i].Cause || r["command"] != got[i].Command {
			t.Fatalf("AC4: row %v for %+v", r, got[i])
		}
	}
	if b, _ := json.Marshal(AttentionOf(Frame{Hub: Hub{OK: true}, Primary: livePrimary()}, attentionNow)); string(b) != "[]" {
		t.Fatalf("AC4: nothing waits: %s", b)
	}
}

func TestAC1TheFrameRecordsWhenARequestWasRaised(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog",
			Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}},
	}}
	p.Members = map[string]kernel.Member{"self": {}}
	p.Policies = map[string]struct {
		Mode, Role string
		Version    int
	}{"paid-service": {Mode: "decision", Role: "operator", Version: 1}}
	p.Screening.OpenCap = 3
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, "1111111111111111111111111111111111111111", nil
	}); err != nil {
		t.Fatal(err)
	}
	req, err := f.Ask("bob", factory.AskFile{Kind: "decision", Policy: "paid-service", Question: "Pay for the API?",
		Options: []factory.AndonOption{{ID: "pay"}, {ID: "stop"}}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := Build(s, Settings{})
	if len(fr.Approvals) != 1 || fr.Approvals[0].Raised == "" {
		t.Fatalf("AC1: approvals %+v", fr.Approvals)
	}
	got := AttentionOf(fr, time.Now())
	var row *Attention
	for i := range got {
		if got[i].ID == req.ID {
			row = &got[i]
		}
	}
	if row == nil || row.Age == "unknown" || row.Command != "satelle answer "+req.ID+" pay|stop" {
		t.Fatalf("AC1: request row %+v in %+v", row, got)
	}
}

func TestAC1HeldStoriesAndCandidatesBuiltFromTheLedgerNameTheCommandThatReleasesThem(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "my-repo", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	p := kernel.Process{Workflows: map[string]kernel.Flow{
		"delivery": {Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code",
			Stations: map[string]kernel.Station{"code": {Role: "developer", Next: "done"}, "done": {Terminal: true}}},
	}}
	p.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, strings.Repeat("e5", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	story := func(title string) string {
		r, err := f.NewStory("bob", factory.StoryFile{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	infra, notBuilt, launch, parked := story("Infrastructure"), story("Not built"), story("Launch"), story("Parked")
	if ok, err := f.InfrastructureHold(infra, "code", "every suited agent is out of quota", []string{"claude"}); !ok || err != nil {
		t.Fatalf("infrastructure hold: %v %v", ok, err)
	}
	if ok, err := f.DriverHold(notBuilt, "code", "the x action is not built yet"); !ok || err != nil {
		t.Fatalf("not-built hold: %v %v", ok, err)
	}
	if ok, err := f.LaunchHold(launch, "code", "the agent's executable is missing", nil); !ok || err != nil {
		t.Fatalf("launch hold: %v %v", ok, err)
	}
	if err := f.Park("bob", parked, "later"); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	heldAt := time.Date(2026, 12, 19, 7, 4, 0, 0, time.UTC)
	rev := strings.Repeat("f6", 20)
	s.Items["cnd_bbbbbbbb"] = &factory.Item{ID: "cnd_bbbbbbbb", Kind: "candidate", Member: "self", Workflow: "release", Station: "check",
		Train: &factory.Train{Revision: rev, Base: rev},
		Hold:  &factory.Hold{Station: "check", Obligation: "gate-failed", Evidence: `{"cause":"gate-failed","why":"tests failed"}`}}
	s.Events = append(s.Events, factory.Event{Sequence: uint64(len(s.Events)) + 1, Operation: factory.OpHold, Subject: "cnd_bbbbbbbb",
		At: heldAt.Format(time.RFC3339Nano)})
	fr := Build(s, Settings{})
	got := map[string]Attention{}
	for _, a := range AttentionOf(fr, attentionNow) {
		got[a.ID] = a
	}
	if c := got["cnd_bbbbbbbb"]; c.Kind != AttentionCandidate || c.Since != heldAt.Format(time.RFC3339) || c.Age != "3h44m" ||
		c.Command != "satelle unpark cnd_bbbbbbbb --why REASON" {
		t.Fatalf("AC1: held candidate %+v", c)
	}
	if _, listed := got[parked]; listed {
		t.Fatalf("AC1: a parked story waits on nobody: %+v", got[parked])
	}
	for _, id := range []string{infra, notBuilt, launch} {
		a, ok := got[id]
		if !ok || a.Kind != AttentionStory || a.Command != "satelle unpark "+id+" --why REASON" || a.Age == "unknown" {
			t.Fatalf("AC1: held story %s: %+v", id, a)
		}
		if err := f.Unpark("bob", id, "released"); err != nil {
			t.Fatalf("AC1: %s does not release %s: %v", a.Command, id, err)
		}
	}
}
