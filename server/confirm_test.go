package server_test

import (
	"encoding/json"
	"html"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func unconfirmedEnv(t *testing.T) (*env, string, []string) {
	t.Helper()
	data := actionVolume(t, twoMembers())
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "scout", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, title := range []string{"Confirmed on the web", "Confirmed over MCP"} {
		r, err := f.NewStory("scout", factory.StoryFile{Title: title, Member: "satelle-2", Category: "feature", Source: "-",
			Body: "## Description\n" + goodIntent + " " + title + "\n\n## Acceptance criteria\n" + goodCriteria})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	e.bind(carol, "carol")
	return e, data, ids
}

func confirmPath(id string) string { return itemPath(id) + "/confirm" }

func confirmEvents(t *testing.T, data, id string) []factory.Event {
	t.Helper()
	var out []factory.Event
	for _, ev := range snapshot(t, data).Events {
		if ev.Subject == id && ev.Operation == factory.OpStoryConfirm {
			out = append(out, ev)
		}
	}
	return out
}

func evidenceKeys(t *testing.T, ev factory.Event) []string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(ev.Evidence), &m); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(m))
}

func TestStoryConfirmAC5TheWebButtonAndConfirmStoryRecordTheCommandsEvent(t *testing.T) {
	e, data, ids := unconfirmedEnv(t)
	web, viaMCP := ids[0], ids[1]
	carolS, bobS := actor{e, e.session(carol)}, actor{e, e.session(bob)}

	_, body := e.get(itemPath(web), nil, carolS.session)
	page := html.UnescapeString(body)
	if !strings.Contains(page, "<tr><th>Inbox state</th><td>unconfirmed</td></tr>") || !strings.Contains(page, "<tr><th>Raised by</th><td>scout at ") ||
		strings.Contains(page, `action="`+confirmPath(web)+`"`) || !strings.Contains(page, "Confirming this story needs a person with role orchestrator, operator or owner.") {
		t.Fatalf("AC5: carol's view of the unconfirmed story:\n%s", mainOf(page))
	}
	if status, out := carolS.send(confirmPath(web), "", nil); status != 409 || !strings.Contains(out, "lacks role operator or orchestrator") {
		t.Fatalf("AC5: carol confirmed: %d %s", status, out)
	}
	if n := len(confirmEvents(t, data, web)); n != 0 {
		t.Fatalf("AC5: a refused confirm recorded %d events", n)
	}

	resp, body := e.get(itemPath(web), nil, bobS.session)
	page = html.UnescapeString(body)
	if !strings.Contains(page, `<form method="post" action="`+confirmPath(web)+`" class="confirm">`) || !strings.Contains(page, `<button type="submit">Confirm</button>`) ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "form-action 'self'") {
		t.Fatalf("AC5: bob's view lacks the Confirm button:\n%s", mainOf(page))
	}
	if status, out := bobS.send(confirmPath(web), "", nil); status != 303 {
		t.Fatalf("AC5: bob's confirm: %d %s", status, out)
	}
	byWeb := confirmEvents(t, data, web)
	if len(byWeb) != 1 || byWeb[0].Actor != "bob" || byWeb[0].Host != "web" || !strings.Contains(byWeb[0].Evidence, `"confirmed_by":"bob"`) {
		t.Fatalf("AC5: the web confirm recorded %+v", byWeb)
	}
	if it := snapshot(t, data).Items[web]; it.Unconfirmed != nil || it.Station == "" {
		t.Fatalf("AC5: the confirmed story is not queued: %+v", it)
	}

	if v, isError := e.tool(e.writeToken(carol.Subject), "confirm_story", map[string]any{"factory": readFactory, "id": viaMCP}); !isError {
		t.Fatalf("AC5: carol's confirm_story: %v", v)
	}
	out := e.ok(e.writeToken(bob.Subject), "confirm_story", map[string]any{"factory": readFactory, "id": viaMCP})
	if out["id"] != viaMCP || out["station"] == "" || out["inbox"] != "" {
		t.Fatalf("AC5: confirm_story answered %v", out)
	}
	byMCP := confirmEvents(t, data, viaMCP)
	if len(byMCP) != 1 || byMCP[0].Actor != "bob" || byMCP[0].Host != "mcp" || !strings.Contains(byMCP[0].Evidence, `"raised_by":"scout"`) {
		t.Fatalf("AC5: confirm_story recorded %+v", byMCP)
	}
	if !slices.Equal(evidenceKeys(t, byWeb[0]), evidenceKeys(t, byMCP[0])) ||
		!slices.Equal(evidenceKeys(t, byWeb[0]), []string{"confirmed_by", "over_limit", "raised_at", "raised_by", "revision"}) {
		t.Fatalf("AC5: the web and MCP events differ: %s / %s", byWeb[0].Evidence, byMCP[0].Evidence)
	}
	if v, isError := e.tool(e.writeToken(bob.Subject), "confirm_story", map[string]any{"factory": readFactory, "id": viaMCP}); !isError ||
		!strings.Contains(v["error"].(string), "already confirmed") {
		t.Fatalf("AC5: a second confirm_story: %v", v)
	}
}
