package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
)

var olive = oidctest.Identity{Subject: "sub-olive", Email: "olive@example.com", EmailVerified: true}

func priorityEnv(t *testing.T) (*env, string) {
	t.Helper()
	data := actionVolume(t, twoMembers())
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "olive", kernel.Principal{Person: true, Roles: []string{"operator"}}); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	e.bind(carol, "carol")
	e.bind(olive, "olive")
	return e, data
}

func (e *env) raiseTagged(token, title string, tags ...string) string {
	e.t.Helper()
	args := createArgs(title, "satelle-2", goodSections())
	args["tags"] = tags
	return e.create(token, args)["id"].(string)
}

func rowPriorities(rows []map[string]any) map[string]string {
	out := map[string]string{}
	for _, r := range rows {
		out[r["id"].(string)] = r["priority"].(string)
	}
	return out
}

func TestMCPSetPriorityRecordsTheCommandsEventAC5(t *testing.T) {
	e, data := priorityEnv(t)
	raiser := e.writeToken(bob.Subject)
	inEpic := e.raiseTagged(raiser, "In the epic", "epic:ledger")
	plain := e.raiseTagged(raiser, "Plain")
	token := e.writeToken(olive.Subject)

	before := snapshot(t, data).Sequence
	out := e.ok(token, "set_priority", map[string]any{"factory": readFactory, "tag": "epic:ledger", "level": "urgent"})
	if out["tag"] != "epic:ledger" || out["level"] != "urgent" || out["set_by"] != "olive" || out["open"] != float64(1) {
		t.Fatalf("AC5: set_priority answered %v", out)
	}
	s := snapshot(t, data)
	e1 := s.Events[len(s.Events)-1]
	if s.Sequence != before+1 || e1.Operation != factory.OpPrioritySet || e1.Actor != "olive" || e1.Subject != "" || e1.Evidence != `{"level":"urgent","tag":"epic:ledger"}` {
		t.Fatalf("AC5: the hub recorded %d events, last %+v", s.Sequence-before, e1)
	}
	if p := s.TagPriorities["epic:ledger"]; p.Level != "urgent" || p.By != "olive" {
		t.Fatalf("AC5: the tag's priority %+v", p)
	}

	out = e.ok(token, "set_priority", map[string]any{"factory": readFactory, "story": plain, "level": "high"})
	if out["story"] != plain || out["priority"] != "high" {
		t.Fatalf("AC5: set_priority on a story answered %v", out)
	}
	s = snapshot(t, data)
	e2 := s.Events[len(s.Events)-1]
	if e2.Operation != factory.OpStoryTag || e2.Subject != plain || e2.Actor != "olive" || !strings.Contains(e2.Evidence, `"added":["priority:high"]`) {
		t.Fatalf("AC5: a story's priority is recorded as %+v", e2)
	}

	later := e.raiseTagged(raiser, "Raised later in the epic", "epic:ledger")
	page := e.ok(e.readToken(bob.Subject, readFactory), "list_items", map[string]any{"factory": readFactory})
	got := rowPriorities(list(page["rows"]))
	want := map[string]string{inEpic: "urgent", plain: "high", later: "urgent"}
	for id, level := range want {
		if got[id] != level {
			t.Errorf("AC5: list_items shows %s at %q, want %q (rows %v)", id, got[id], level, got)
		}
	}

	e.ok(token, "set_priority", map[string]any{"factory": readFactory, "tag": "epic:ledger", "level": "none"})
	s = snapshot(t, data)
	if last := s.Events[len(s.Events)-1]; last.Operation != factory.OpPriorityClear || len(s.TagPriorities) != 0 {
		t.Fatalf("AC5: level none recorded %+v, priorities %v", last, s.TagPriorities)
	}
	page = e.ok(e.readToken(bob.Subject, readFactory), "list_items", map[string]any{"factory": readFactory})
	if got := rowPriorities(list(page["rows"])); got[inEpic] != factory.NoPriority || got[plain] != "high" {
		t.Errorf("AC5: after the clear list_items shows %v", got)
	}
}

func TestMCPSetPriorityNeedsTheRoleAndTheScopeAC5(t *testing.T) {
	e, data := priorityEnv(t)
	id := e.raiseTagged(e.writeToken(bob.Subject), "In the sprint", "sprint:1")
	before := snapshot(t, data).Sequence
	for _, args := range []map[string]any{
		{"factory": readFactory, "tag": "sprint:1", "level": "high"},
		{"factory": readFactory, "story": id, "level": "high"},
	} {
		v, isError := e.tool(e.writeToken(carol.Subject), "set_priority", args)
		if !isError || !strings.Contains(v["error"].(string), "lacks role orchestrator or operator") {
			t.Errorf("AC5: carol's set_priority %v: %v", args, v)
		}
	}
	token := e.writeToken(olive.Subject)
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"factory": readFactory, "level": "high"}, "name a tag or a story"},
		{map[string]any{"factory": readFactory, "tag": "sprint:1", "story": id, "level": "high"}, "name a tag or a story"},
		{map[string]any{"factory": readFactory, "tag": "sprint:1", "level": "soon"}, "is not one of urgent, high, low"},
		{map[string]any{"factory": readFactory, "story": "sto_00000000", "level": "high"}, "no story"},
		{map[string]any{"factory": readFactory, "tag": "sprint:1", "level": "none"}, "has no priority"},
	} {
		v, isError := e.tool(token, "set_priority", c.args)
		if !isError || !strings.Contains(v["error"].(string), c.want) {
			t.Errorf("AC5: set_priority %v: %v, want %q", c.args, v, c.want)
		}
	}
	args := map[string]any{"factory": readFactory, "tag": "sprint:1", "level": "high"}
	resp, rpcOut := e.mcp(mcpCall{token: e.readToken(olive.Subject, readFactory), body: rpc("tools/call", map[string]any{"name": "set_priority", "arguments": args})})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) || rpcOut["error"] == nil {
		t.Errorf("AC5: a read grant calling set_priority: %s %v", resp.Status, rpcOut)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC5: a refused set_priority wrote to the ledger")
	}
	guide := e.ok(token, "get_guide", nil)["guide"].(string)
	if !strings.Contains(guide, "set_priority(factory, tag or story, level)") || !slices.Contains(writingTools, "set_priority") {
		t.Errorf("AC5: the guide does not name set_priority:\n%s", guide)
	}
}

func TestMCPSetPriorityOnAStoryReplacesEveryOtherPriorityTagAtTheHubAC5(t *testing.T) {
	e, data := priorityEnv(t)
	raiser := e.writeToken(bob.Subject)
	urgent := e.raiseTagged(raiser, "Urgent already", factory.PriorityUrgent)
	high := e.raiseTagged(raiser, "High already", factory.PriorityHigh)
	token := e.writeToken(olive.Subject)

	out := e.ok(token, "set_priority", map[string]any{"factory": readFactory, "story": urgent, "level": "high"})
	if out["priority"] != "high" {
		t.Fatalf("AC5: set_priority answered %v", out)
	}
	s := snapshot(t, data)
	if tags := s.Items[urgent].Tags; slices.Contains(tags, factory.PriorityUrgent) || !slices.Contains(tags, factory.PriorityHigh) {
		t.Fatalf("AC5: the story carries %v", tags)
	}
	if last := s.Events[len(s.Events)-1]; !strings.Contains(last.Evidence, `"removed":["priority:urgent"]`) {
		t.Fatalf("AC5: recorded %+v", last)
	}

	before := snapshot(t, data).Sequence
	v, isError := e.tool(e.writeToken(carol.Subject), "set_priority", map[string]any{"factory": readFactory, "story": high, "level": "high"})
	if !isError || !strings.Contains(v["error"].(string), "lacks role orchestrator or operator") {
		t.Errorf("AC5: carol setting an unchanged priority: %v", v)
	}
	v, isError = e.tool(token, "set_priority", map[string]any{"factory": readFactory, "story": high, "level": "high"})
	if !isError || !strings.Contains(v["error"].(string), "nothing changes") {
		t.Errorf("AC5: an unchanged priority: %v", v)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC5: a refused set_priority wrote to the ledger")
	}
}
