package server_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/mcp"
)

func inboxEnv(t *testing.T) (*env, string) {
	t.Helper()
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	p := actionProcess(twoMembers())
	flow := p.Workflows["delivery"]
	flow.Mode = kernel.Enforce
	p.Workflows["delivery"] = flow
	source := func(kernel.Authority, string) (kernel.Process, string, error) { return p, policyRev, nil }
	if _, err := f.ApplyPolicy("bob", "", source); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	e.bind(carol, "carol")
	return e, data
}

func missingCriteria() map[string]string {
	s := goodSections()
	delete(s, "Acceptance criteria")
	return s
}

func reviseForm(title string, sections map[string]string, why string) url.Values {
	form := storyForm(title, "satelle-2", sections)
	form.Set("why", why)
	return form
}

func revisePath(id string) string { return itemPath(id) + "/revise" }

func mainOf(page string) string {
	_, m, _ := strings.Cut(page, "<main")
	m, _, _ = strings.Cut(m, "</main>")
	return m
}

func countOps(s *factory.State, id, op string) int {
	n := 0
	for _, ev := range s.Events {
		if ev.Subject == id && ev.Operation == op {
			n++
		}
	}
	return n
}

var revisedLine = regexp.MustCompile(`Revised <a href="[^"]+">(sto_[0-9a-f]+)</a> to revision ([0-9]+)\.`)

func TestItemPageShowsTheInboxHistoryAndAFilledReviseFormAC1(t *testing.T) {
	e, data := inboxEnv(t)
	bobS := actor{e, e.session(bob)}
	id, raised := bobS.raise(storyForm("Returned story", "satelle-2", missingCriteria()))
	if !strings.Contains(raised, "<tr><th>Inbox</th><td>unconfirmed</td></tr>") {
		t.Fatalf("AC1: the raised story does not wait unconfirmed:\n%s", raised)
	}
	bobS.confirm(id)
	if it := snapshot(t, data).Items[id]; it.InboxState() != factory.InboxReturned {
		t.Fatalf("AC1: the story is not returned to the inbox: %+v", it)
	}
	resp, body := e.get(itemPath(id), nil, bobS.session)
	page := html.UnescapeString(body)
	if resp.StatusCode != 200 {
		t.Fatalf("AC1: %s", resp.Status)
	}
	for _, want := range []string{
		"<tr><th>Inbox state</th><td>returned</td></tr>", "<tr><th>Current revision</th><td>1</td></tr>",
		"<h3>Findings on revision 1</h3>", "acceptance-criteria",
		"<h3>Revision history</h3>", `<td class="num">1</td><td>#`, " story.new</td>", `<td>bob</td><td>web</td><td class="wrap">raised</td>`,
		`<form method="post" action="` + revisePath(id) + `" class="story">`, `name="title" value="Returned story"`,
		`<option value="satelle-2" selected>`, `<option value="feature" selected>`,
		`name="section:Description" rows="8" placeholder="As a ..., I want ..., so that ...">` + goodIntent + `</textarea>`,
		`name="section:Acceptance criteria" rows="8" placeholder="1. Given ..., when ..., then ..."></textarea>`,
		`name="why"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("AC1: the returned story's page lacks %q", want)
		}
	}
	if h := resp.Header.Get("Content-Security-Policy"); !strings.Contains(h, "form-action 'self'") {
		t.Errorf("AC1: the page with a form does not limit form-action: %s", h)
	}

	form := storyForm("Parked story", "satelle-2", goodSections())
	form.Set("park", "on")
	parked, _ := bobS.raise(form)
	bobS.confirm(parked)
	_, body = e.get(itemPath(parked), nil, bobS.session)
	if page := html.UnescapeString(body); !strings.Contains(page, "<tr><th>Inbox state</th><td>parked</td></tr>") || !strings.Contains(page, "parked at submission by bob") ||
		!strings.Contains(page, `name="section:Acceptance criteria" rows="8" placeholder="1. Given ..., when ..., then ...">`+goodCriteria+`</textarea>`) {
		t.Errorf("AC1: the parked story's page does not show its state and current revision:\n%s", mainOf(page))
	}

	held := id
	for round, why := range []string{"second try", "third try"} {
		sections := missingCriteria()
		sections["Out of scope"] = why
		if status, out := bobS.send(revisePath(held), "apply", reviseForm("Returned story", sections, why)); status != 200 {
			t.Fatalf("AC1: revise round %d: %d\n%s", round+2, status, out)
		}
	}
	it := snapshot(t, data).Items[held]
	_, body = e.get(itemPath(held), nil, bobS.session)
	page = html.UnescapeString(body)
	if it.InboxState() != factory.InboxHeld || !strings.Contains(page, "<tr><th>Inbox state</th><td>held</td></tr>") ||
		!strings.Contains(page, "<tr><th>Current revision</th><td>3</td></tr>") || !strings.Contains(page, `<td class="num">3</td><td>#`) ||
		!strings.Contains(page, `<td>bob</td><td>web</td><td class="wrap">third try</td>`) || strings.Contains(mainOf(page), "<form") {
		t.Errorf("AC1: the held story's page: %s\n%s", it.InboxState(), mainOf(page))
	}
}

func TestReviseFromTheWebAfterConfirmationAC2(t *testing.T) {
	e, data := inboxEnv(t)
	bobS := actor{e, e.session(bob)}
	id, _ := bobS.raise(storyForm("Fix me", "satelle-2", missingCriteria()))
	bobS.confirm(id)
	before := snapshot(t, data).Sequence

	form := reviseForm("Fixed", goodSections(), "")
	if status, out := bobS.send(revisePath(id), "review", form); status != http.StatusBadRequest || !strings.Contains(out, "every revision records why") {
		t.Errorf("AC2: a revision without a reason: %d\n%s", status, mainOf(out))
	}
	bad := goodSections()
	bad["Out of scope"] = "text\n## Smuggled\nmore"
	if status, out := bobS.send(revisePath(id), "review", reviseForm("Fixed", bad, "smuggle")); status != http.StatusBadRequest || !strings.Contains(out, "would not read back as written") {
		t.Errorf("AC2: a section that would not read back: %d\n%s", status, mainOf(out))
	}
	form.Set("why", "add the criteria")
	status, confirm := bobS.send(revisePath(id), "review", form)
	if status != 200 || !strings.Contains(confirm, "Record the revision") || !strings.Contains(confirm, "<tr><th>Why</th><td class=\"wrap\">add the criteria</td></tr>") {
		t.Fatalf("AC2: the review step is not a confirmation: %d\n%s", status, mainOf(confirm))
	}
	if snapshot(t, data).Sequence != before {
		t.Fatal("AC2: a refused or reviewed revision wrote to the ledger")
	}
	if resp, _ := e.post(revisePath(id), bobS.session, "https://evil.example", url.Values{"csrf": {bobS.csrf(itemPath(id))}, "step": {"apply"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("AC2: a cross-origin POST: %s", resp.Status)
	}
	if resp, _ := e.get(revisePath(id), nil, bobS.session); resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != itemPath(id) {
		t.Errorf("AC2: a GET of the revise path does not lead to the item page: %s %s", resp.Status, resp.Header.Get("Location"))
	}
	status, done := bobS.send(revisePath(id), "apply", form)
	m := revisedLine.FindStringSubmatch(done)
	s := snapshot(t, data)
	it := s.Items[id]
	if status != 200 || m == nil || m[1] != id || m[2] != "2" {
		t.Fatalf("AC2: the result page does not name the revision: %d\n%s", status, mainOf(done))
	}
	want := "## Description\n\n" + goodIntent + "\n\n## Acceptance criteria\n\n" + goodCriteria
	if it.Fields["body"] != want || it.Fields["title"] != "Fixed" || it.Fields["acceptance-criteria"] != goodCriteria || it.Station != "code" || it.Revised != 1 {
		t.Errorf("AC2: the revision is not the composed body, placed: %+v", it)
	}
	for _, line := range []string{"<tr><th>Revision</th><td>2</td></tr>", "<tr><th>State</th><td>" + stateOf(t, s, id) + "</td></tr>",
		"<tr><th>Inbox</th><td>placed</td></tr>", "<tr><th>Station</th><td>code</td></tr>", "No shape findings."} {
		if !strings.Contains(done, line) {
			t.Errorf("AC2: the result page lacks %q", line)
		}
	}

	other, _ := bobS.raise(storyForm("Still short", "satelle-2", missingCriteria()))
	bobS.confirm(other)
	sections := missingCriteria()
	sections["Out of scope"] = "nothing"
	_, done = bobS.send(revisePath(other), "apply", reviseForm("Still short", sections, "scope only"))
	if !strings.Contains(done, "<tr><th>Inbox</th><td>returned</td></tr>") || !strings.Contains(strings.ToLower(done), "acceptance-criteria") {
		t.Errorf("AC2: the result page does not name the state and the findings:\n%s", mainOf(done))
	}
}

func TestMCPReviseStoryInTheInboxAndRefusedOncePlacedAC3(t *testing.T) {
	e, data := inboxEnv(t)
	token := e.writeToken(bob.Subject)
	id := e.confirmed(token, createArgs("Through MCP", "satelle-2", missingCriteria()))["id"].(string)
	out := e.ok(token, "revise_story", map[string]any{"factory": readFactory, "id": id, "title": "Through MCP, fixed", "sections": goodSections(), "why": "add the criteria"})
	s := snapshot(t, data)
	it := s.Items[id]
	if out["id"] != id || out["revision"] != float64(2) || out["station"] != "code" || out["inbox"] != "" || out["member"] != "satelle-2" ||
		it.Station != "code" || it.Fields["title"] != "Through MCP, fixed" || it.Category != "feature" || countOps(s, id, factory.OpStoryRevise) != 1 {
		t.Fatalf("AC3: revise_story: %v %+v", out, it)
	}

	before := snapshot(t, data).Sequence
	v, isError := e.tool(token, "revise_story", map[string]any{"factory": readFactory, "id": id, "title": "Too late", "sections": goodSections(), "why": "late"})
	msg, _ := v["error"].(string)
	if !isError || !strings.Contains(msg, "placed at code") || !strings.Contains(msg, "create_story") || !strings.Contains(msg, "satelle story cancel "+id+" --superseded-by NEW") {
		t.Errorf("AC3: a placed story: %v", v)
	}
	for name, args := range map[string]map[string]any{
		"unknown arg": {"factory": readFactory, "id": id, "title": "x", "sections": goodSections(), "why": "x", "park": true},
		"no why":      {"factory": readFactory, "id": id, "title": "x", "sections": goodSections()},
		"no id":       {"factory": readFactory, "title": "x", "sections": goodSections(), "why": "x"},
	} {
		if v, isError := e.tool(token, "revise_story", args); !isError {
			t.Errorf("AC3: %s: %v", name, v)
		}
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC3: a refused revise_story wrote to the ledger")
	}
}

func TestParkAtSubmissionFromTheWebAndMCPAC4(t *testing.T) {
	e, data := inboxEnv(t)
	bobS := actor{e, e.session(bob)}
	_, page := e.get(newStoryPath, nil, bobS.session)
	if !strings.Contains(page, `<input type="checkbox" name="park" value="on">`) {
		t.Errorf("AC4: the new-story form offers no park")
	}
	form := storyForm("Parked from the web", "satelle-2", goodSections())
	form.Set("park", "on")
	_, confirm := bobS.send(newStoryPath, "review", form)
	if !strings.Contains(confirm, `<input type="hidden" name="park" value="on">`) || !strings.Contains(confirm, "<tr><th>Parked</th><td class=\"wrap\">yes") {
		t.Errorf("AC4: the confirmation does not carry park:\n%s", mainOf(confirm))
	}
	web, done := bobS.raise(form)
	bobS.confirm(web)
	mcpID := e.confirmed(e.writeToken(bob.Subject), map[string]any{"factory": readFactory, "title": "Parked from MCP", "member": "satelle-2",
		"sections": goodSections(), "category": "feature", "park": true})
	s := snapshot(t, data)
	for _, id := range []string{web, mcpID["id"].(string)} {
		if it := s.Items[id]; !it.ParkedInInbox() || it.Station != "" {
			t.Errorf("AC4: %s is not parked in the inbox: %+v", id, it)
		}
	}
	if !strings.Contains(done, "<tr><th>Inbox</th><td>unconfirmed</td></tr>") || mcpID["inbox"] != factory.Parked {
		t.Errorf("AC4: the answers do not say parked: %v\n%s", mcpID, mainOf(done))
	}
	placed := e.confirmed(e.writeToken(bob.Subject), createArgs("Not parked", "satelle-2", goodSections()))
	if it := snapshot(t, data).Items[placed["id"].(string)]; it.Station != "code" {
		t.Errorf("AC4: without park the story is not placed: %+v", it)
	}
}

func TestRevisingNeedsIntakeOrOperatorAndWriteScopeAC5(t *testing.T) {
	e, data := inboxEnv(t)
	bobS := actor{e, e.session(bob)}
	id, _ := bobS.raise(storyForm("Not yours", "satelle-2", missingCriteria()))
	bobS.confirm(id)
	carolS := actor{e, e.session(carol)}
	_, body := e.get(itemPath(id), nil, carolS.session)
	page := mainOf(html.UnescapeString(body))
	if strings.Contains(page, "<form") || !strings.Contains(page, "needs a person with role intake or operator") || !strings.Contains(page, "<td>returned</td>") {
		t.Errorf("AC5: carol sees a revise form:\n%s", page)
	}
	before := snapshot(t, data).Sequence
	status, out := carolS.send(revisePath(id), "apply", reviseForm("Hijacked", goodSections(), "mine now"))
	if status != http.StatusConflict || !strings.Contains(out, "refused by the hub") || !strings.Contains(out, "lacks role intake or operator") {
		t.Errorf("AC5: carol's POST: %d\n%s", status, mainOf(out))
	}
	args := map[string]any{"factory": readFactory, "id": id, "title": "Hijacked", "sections": goodSections(), "why": "mine now"}
	if v, isError := e.tool(e.writeToken(carol.Subject), "revise_story", args); !isError || !strings.Contains(v["error"].(string), "lacks role intake or operator") {
		t.Errorf("AC5: carol's revise_story: %v", v)
	}
	resp, rpcOut := e.mcp(mcpCall{token: e.readToken(bob.Subject, readFactory), body: rpc("tools/call", map[string]any{"name": "revise_story", "arguments": args})})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) || rpcOut["error"] == nil {
		t.Errorf("AC5: a read grant calling revise_story: %s %v", resp.Status, rpcOut)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC5: a refused revision wrote to the ledger")
	}
}

func TestPlacedStoryPageOffersNoEditAC6(t *testing.T) {
	e, data := inboxEnv(t)
	bobS := actor{e, e.session(bob)}
	id, _ := bobS.raise(storyForm("Placed", "satelle-2", goodSections()))
	bobS.confirm(id)
	if snapshot(t, data).Items[id].Station != "code" {
		t.Fatal("AC6: the story is not placed")
	}
	resp, body := e.get(itemPath(id), nil, bobS.session)
	lower := strings.ToLower(mainOf(body))
	for _, control := range []string{"<form", "<button", "<textarea", "<input", "method=\"post\"", "/revise"} {
		if strings.Contains(lower, control) {
			t.Errorf("AC6: the placed story's page offers %q", control)
		}
	}
	if strings.Contains(resp.Header.Get("Content-Security-Policy"), "form-action") {
		t.Errorf("AC6: the placed story's page allows a form")
	}
}

func TestRevisionEventsNameThePersonHostAndSessionAC7(t *testing.T) {
	e, data := inboxEnv(t)
	bobS := actor{e, e.session(bob)}
	webID, _ := bobS.raise(storyForm("From the web", "satelle-2", missingCriteria()))
	if status, out := bobS.send(revisePath(webID), "apply", reviseForm("From the web", goodSections(), "web revision")); status != 200 {
		t.Fatalf("AC7: %d\n%s", status, out)
	}
	pair := e.grantFor(bob, writeScope, readFactory)
	mcpID := e.create(pair.AccessToken, createArgs("From MCP", "satelle-2", missingCriteria()))["id"].(string)
	e.ok(pair.AccessToken, "revise_story", map[string]any{"factory": readFactory, "id": mcpID, "title": "From MCP", "sections": goodSections(), "why": "mcp revision"})
	var webEv, mcpEv *ledger.Event
	for _, ev := range snapshot(t, data).Events {
		if ev.Operation != factory.OpStoryRevise {
			continue
		}
		switch ev.Subject {
		case webID:
			webEv = &ev
		case mcpID:
			mcpEv = &ev
		}
	}
	if webEv == nil || mcpEv == nil {
		t.Fatalf("AC7: revisions missing: %v %v", webEv, mcpEv)
	}
	if webEv.Actor != "bob" || webEv.ActorKind != ledger.KindPerson || webEv.Host != "web" || !strings.HasPrefix(webEv.Session, "web-") ||
		!strings.Contains(webEv.Evidence, `"why":"web revision"`) {
		t.Errorf("AC7: the web revision: %+v", webEv)
	}
	if mcpEv.Actor != "bob" || mcpEv.ActorKind != ledger.KindPerson || mcpEv.Host != mcp.Host || mcpEv.Session != pair.Grant.ID ||
		!strings.Contains(mcpEv.Evidence, `"why":"mcp revision"`) {
		t.Errorf("AC7: the MCP revision: %+v", mcpEv)
	}
}

func TestToolsListNamesTheWritersAndTheGuideDescribesTheInboxAC8(t *testing.T) {
	e, _ := inboxEnv(t)
	token := e.writeToken(bob.Subject)
	resp, out := e.mcp(mcpCall{token: token, body: rpc("tools/list", nil)})
	res, _ := out["result"].(map[string]any)
	var writers []string
	for _, tl := range list(res["tools"]) {
		if hint, _ := tl["annotations"].(map[string]any); hint["readOnlyHint"] != true {
			writers = append(writers, tl["name"].(string))
		}
	}
	if resp.StatusCode != 200 || !slices.Equal(writers, writingTools) {
		t.Errorf("AC8: writing tools %v", writers)
	}
	guide := e.ok(token, "get_guide", nil)["guide"].(string)
	for _, want := range []string{"- revise_story(factory, id, title, sections, member, workflow, tags, category, why)", "The inbox:", "parked", "returned", "held",
		"The freeze: acceptance is frozen once a story is placed", "park = true"} {
		if !strings.Contains(guide, want) {
			t.Errorf("AC8: the guide lacks %q", want)
		}
	}
}
