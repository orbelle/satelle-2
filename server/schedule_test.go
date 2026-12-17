package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/mcp"
)

func lastOpOf(t *testing.T, data, id, op string) ledger.Event {
	t.Helper()
	s := snapshot(t, data)
	for i := len(s.Events) - 1; i >= 0; i-- {
		if ev := s.Events[i]; ev.Subject == id && ev.Operation == op {
			return ev
		}
	}
	t.Fatalf("no %s event for %s", op, id)
	return ledger.Event{}
}

func lease(t *testing.T, data, id, owner string) {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	head := factory.HeadOf(s.Events)
	it := s.Items[id]
	it.Epoch++
	it.Lease = &factory.Lease{Owner: owner, Epoch: it.Epoch, Until: time.Now().Add(time.Hour).UnixMilli()}
	e := ledger.Event{Sequence: head.Seq + 1, Prev: head.Hash, At: time.Now().UTC().Format(time.RFC3339Nano), Actor: "satelle", ActorKind: ledger.KindSatelle,
		Host: "nuc", Session: "sess-lease", Operation: factory.OpClaim, Subject: id, Station: it.Station, Evidence: `{"for":"` + owner + `"}`}
	e.Hash = ledger.HashOf(e)
	s.Events = append(s.Events, e)
	s.Sequence = e.Sequence
	if err := factory.NewFileStore(data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
}

func scheduleArgs(id, why string) map[string]any {
	return map[string]any{"factory": readFactory, "id": id, "why": why}
}

func TestMCPParkAndUnparkRecordWhatTheCommandLineRecordsAC2(t *testing.T) {
	e, data := inboxEnv(t)
	pair := e.grantFor(bob, writeScope, readFactory)
	id := e.create(pair.AccessToken, createArgs("Placed then parked", "satelle-2", goodSections()))["id"].(string)
	if it := snapshot(t, data).Items[id]; it.Station != "code" {
		t.Fatalf("AC2: the story is not placed: %+v", it)
	}

	out := e.ok(pair.AccessToken, "park_story", scheduleArgs(id, "waits for the tag story"))
	s := snapshot(t, data)
	it := s.Items[id]
	ev := lastOpOf(t, data, id, factory.OpPark)
	if it.Hold == nil || it.Hold.Obligation != factory.Parked || it.Hold.Evidence != "waits for the tag story" || it.Hold.Recovery != "satelle unpark "+id {
		t.Fatalf("AC2: park_story did not park the story: %+v", it.Hold)
	}
	if ev.Actor != "bob" || ev.ActorKind != ledger.KindPerson || ev.Station != "code" || ev.Evidence != `{"why":"waits for the tag story"}` ||
		ev.Host != mcp.Host || ev.Session != pair.Grant.ID {
		t.Errorf("AC2: the park event: %+v", ev)
	}
	if out["id"] != id || out["op"] != factory.OpPark || out["station"] != "code" || out["member"] != "satelle-2" {
		t.Errorf("AC2: the park answer: %v", out)
	}

	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Claim("bob", factory.Claim{Item: id, Interactive: true}); err == nil || !strings.Contains(err.Error(), "is held at code") {
		t.Errorf("AC2: a parked story was claimable: %v", err)
	}
	if _, err := f.Claim("bob", factory.Claim{Interactive: true}); err == nil {
		t.Errorf("AC2: the driver's claim found the parked story")
	}

	out = e.ok(pair.AccessToken, "unpark_story", scheduleArgs(id, "the tag story landed"))
	it = snapshot(t, data).Items[id]
	ev = lastOpOf(t, data, id, factory.OpUnpark)
	if it.Hold != nil || it.Station != "code" || ev.Actor != "bob" || ev.Station != "code" || ev.Evidence != `{"why":"the tag story landed"}` ||
		ev.Host != mcp.Host || ev.Session != pair.Grant.ID || out["station"] != "code" {
		t.Errorf("AC2: unpark_story: %+v %+v %v", it.Hold, ev, out)
	}
}

func TestMCPParkAndUnparkInTheInboxAC2(t *testing.T) {
	e, data := inboxEnv(t)
	token := e.writeToken(bob.Subject)
	id := e.create(token, createArgs("Returned then parked", "satelle-2", missingCriteria()))["id"].(string)
	out := e.ok(token, "park_story", scheduleArgs(id, "not yet"))
	if it := snapshot(t, data).Items[id]; !it.ParkedInInbox() || out["inbox"] != factory.Parked {
		t.Fatalf("AC2: parking in the inbox: %+v %v", it, out)
	}
	if ev := lastOpOf(t, data, id, factory.OpPark); ev.Evidence != `{"why":"not yet"}` || ev.Actor != "bob" {
		t.Errorf("AC2: the inbox park event: %+v", ev)
	}
	out = e.ok(token, "unpark_story", scheduleArgs(id, "now"))
	if it := snapshot(t, data).Items[id]; it.ParkedInInbox() || out["inbox"] == factory.Parked {
		t.Errorf("AC2: unparking from the inbox: %+v %v", it, out)
	}
	if ev := lastOpOf(t, data, id, factory.OpUnpark); ev.Evidence != `{"why":"now"}` || ev.Actor != "bob" {
		t.Errorf("AC2: the inbox unpark event: %+v", ev)
	}
}

func TestMCPSchedulingRefusesWithoutRoleOrScopeAC3(t *testing.T) {
	e, data := inboxEnv(t)
	id := e.create(e.writeToken(bob.Subject), createArgs("Not carol's", "satelle-2", goodSections()))["id"].(string)
	carolToken, readToken, bobToken := e.writeToken(carol.Subject), e.readToken(bob.Subject, readFactory), e.writeToken(bob.Subject)
	before := snapshot(t, data).Sequence
	for _, tool := range []string{"park_story", "unpark_story"} {
		v, isError := e.tool(carolToken, tool, scheduleArgs(id, "mine"))
		if msg, _ := v["error"].(string); !isError || !strings.Contains(msg, "lacks role orchestrator or operator") {
			t.Errorf("AC3: carol's %s: %v", tool, v)
		}
		resp, out := e.mcp(mcpCall{token: readToken, body: rpc("tools/call", map[string]any{"name": tool, "arguments": scheduleArgs(id, "read only")})})
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) || out["error"] == nil {
			t.Errorf("AC3: a read grant calling %s: %s %v", tool, resp.Status, out)
		}
		for name, args := range map[string]map[string]any{
			"no why":      {"factory": readFactory, "id": id},
			"no id":       {"factory": readFactory, "why": "x"},
			"unknown arg": {"factory": readFactory, "id": id, "why": "x", "tags": []string{"a"}},
		} {
			if v, isError := e.tool(bobToken, tool, args); !isError {
				t.Errorf("AC3: %s %s: %v", tool, name, v)
			}
		}
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC3: a refused call wrote to the ledger")
	}
}

func TestMCPListItemsByTagsIsTheCommandLinesRowsAC4(t *testing.T) {
	e, data := inboxEnv(t)
	token := e.writeToken(bob.Subject)
	tagged := map[string][]string{
		"Epic and sprint": {"epic:intake", "sprint:7"},
		"Epic only":       {"epic:intake"},
		"Sprint only":     {"sprint:7", "priority:1"},
		"All three":       {"epic:intake", "sprint:7", "priority:1"},
		"Untagged":        nil,
	}
	for title, tags := range tagged {
		args := createArgs(title, "satelle-2", goodSections())
		if tags != nil {
			args["tags"] = tags
		}
		e.create(token, args)
	}
	for _, tags := range [][]string{{"epic:intake", "sprint:7"}, {"priority:1"}, {"epic:intake"}, {"sprint:8"}} {
		out := e.ok(token, "list_items", map[string]any{"factory": readFactory, "tag": tags})
		var got []string
		for _, r := range out["rows"].([]any) {
			got = append(got, r.(map[string]any)["id"].(string))
		}
		page, err := frame.List(snapshot(t, data), frame.Query{Tags: tags}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, r := range page.Rows {
			want = append(want, r.ID)
			if it := snapshot(t, data).Items[r.ID]; slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(it.Tags, tag) }) {
				t.Errorf("AC4: %s lacks %v", r.ID, tags)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("AC4: list_items tag %v gave %v, the command line gives %v", tags, got, want)
		}
	}
	if out := e.ok(token, "list_items", map[string]any{"factory": readFactory, "tag": []string{"epic:intake", "sprint:7"}}); len(out["rows"].([]any)) != 2 {
		t.Errorf("AC4: two stories carry epic:intake and sprint:7: %v", out["rows"])
	}
}

func TestMCPGuideSaysTagsGroupStoriesAndNamesTheToolsAC5(t *testing.T) {
	e, _ := inboxEnv(t)
	guide := e.ok(e.writeToken(bob.Subject), "get_guide", nil)["guide"].(string)
	for _, want := range []string{"tags are how stories are grouped", "epic:", "sprint:", "priority:", "- park_story(factory, id, why)", "- unpark_story(factory, id, why)"} {
		if !strings.Contains(guide, want) {
			t.Errorf("AC5: the guide lacks %q", want)
		}
	}
}

func TestMCPParkUnderALiveLeaseAnswersAsTheCommandLineAC6(t *testing.T) {
	e, data := inboxEnv(t)
	token := e.writeToken(bob.Subject)
	id := e.create(token, createArgs("Leased", "satelle-2", goodSections()))["id"].(string)
	lease(t, data, id, "claude")
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, data).Sequence
	cli := f.Park("bob", id, "stop it")
	if cli == nil || !strings.Contains(cli.Error(), "is leased by claude until its session ends; park it after") {
		t.Fatalf("AC6: the command line's park: %v", cli)
	}
	v, isError := e.tool(token, "park_story", scheduleArgs(id, "stop it"))
	if msg, _ := v["error"].(string); !isError || msg != "refused: "+cli.Error() {
		t.Errorf("AC6: park_story said %q, the command line says %q", v["error"], "refused: "+cli.Error())
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC6: a refused park wrote to the ledger")
	}
}
