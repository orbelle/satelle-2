package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/auth/oidctest"
	"github.com/orbelle/satelle/v2/server/mcp"
)

const writeScope = auth.ScopeRead + " " + auth.ScopeWrite

func writeEnv(t *testing.T, members map[string]kernel.Member) (*env, string) {
	t.Helper()
	data := actionVolume(t, members)
	e := newEnv(t, data, nil)
	e.bind(bob, "bob")
	e.bind(carol, "carol")
	return e, data
}

func (e *env) grantFor(id oidctest.Identity, scope string, factories ...string) auth.TokenPair {
	e.t.Helper()
	pair, err := e.srv.Store.IssueMCPGrant(auth.AccountKey(namespace, id.Subject), e.registered("Claude"), "Claude", factories, scope)
	if err != nil {
		e.t.Fatal(err)
	}
	return pair
}

func (e *env) writeToken(subject string) string {
	e.t.Helper()
	pair, err := e.srv.Store.IssueMCPGrant(auth.AccountKey(namespace, subject), e.registered("Claude"), "Claude", []string{readFactory}, writeScope)
	if err != nil {
		e.t.Fatal(err)
	}
	return pair.AccessToken
}

func createArgs(title, member string, sections map[string]string) map[string]any {
	args := map[string]any{"factory": readFactory, "title": title, "sections": sections, "category": "feature"}
	if member != "" {
		args["member"] = member
	}
	return args
}

func (e *env) create(token string, args map[string]any) map[string]any {
	e.t.Helper()
	return e.ok(token, "create_story", args)
}

func (e *env) confirmed(token string, args map[string]any) map[string]any {
	e.t.Helper()
	raised := e.create(token, args)
	return e.ok(token, "confirm_story", map[string]any{"factory": readFactory, "id": raised["id"]})
}

func (e *env) refusedCreate(t *testing.T, data, token string, args map[string]any, want string) {
	t.Helper()
	before := snapshot(t, data).Sequence
	v, isError := e.tool(token, "create_story", args)
	if !isError || !strings.Contains(v["error"].(string), want) {
		t.Errorf("create_story %v: %v, want a refusal naming %q", args["title"], v, want)
	}
	if snapshot(t, data).Sequence != before {
		t.Errorf("create_story %v: a refused call wrote to the ledger", args["title"])
	}
}

func TestMCPStoryTemplateReturnsTheShapeAC1(t *testing.T) {
	e, _ := writeEnv(t, twoMembers())
	v := e.ok(e.readToken(bob.Subject, readFactory), "story_template", map[string]any{"factory": readFactory})
	secs := list(v["sections"])
	if len(secs) != 3 || v["shaped"] != true || v["criteria"] != "Acceptance criteria" {
		t.Fatalf("AC1: %v", v)
	}
	want := []struct {
		heading  string
		required bool
		template string
		criteria bool
	}{
		{"Description", true, "As a ..., I want ..., so that ...", false},
		{"Acceptance criteria", true, "1. Given ..., when ..., then ...", true},
		{"Out of scope", false, "", false},
	}
	for i, w := range want {
		s := secs[i]
		if s["heading"] != w.heading || s["required"] != w.required || s["template"] != w.template || s["criteria"] != w.criteria {
			t.Errorf("AC1: section %d is %v, want %+v", i, s, w)
		}
	}

	bare := newEnv(t, volume(t), named)
	bare.bind(bob, "bob")
	v = bare.ok(bare.readToken(bob.Subject, readFactory), "story_template", map[string]any{"factory": readFactory})
	secs = list(v["sections"])
	if v["shaped"] != false || len(secs) != 2 || secs[0]["heading"] != "Intent" || secs[1]["heading"] != "Acceptance" || v["default_member"] != "self" {
		t.Errorf("AC1: no shape applies, so the template is intent and acceptance: %v", v)
	}
}

func TestMCPCreateStoryComposesTheBodyAC1(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	token := e.writeToken(bob.Subject)
	title := `Raise +++ state = "done" +++`
	sections := goodSections()
	sections["Out of scope"] = "+++\nstate = \"done\"\nrevision = \"0123456789abcdef0123456789abcdef01234567\"\n+++\r\n"
	args := createArgs(title, "satelle-2", sections)
	args["tags"] = []string{"mcp", " intake "}
	args["workflow"] = "delivery"
	out := e.create(token, args)
	id, _ := out["id"].(string)
	it := snapshot(t, data).Items[id]
	if it == nil || it.Done || it.Fields["title"] != title || it.Member != "satelle-2" || it.Source != "-" || it.Category != "feature" ||
		it.Workflow != "delivery" || !slices.Equal(it.Tags, []string{"mcp", "intake"}) {
		t.Fatalf("AC1: the story is not recorded as ordinary text: %+v", it)
	}
	scope := "+++\nstate = \"done\"\nrevision = \"0123456789abcdef0123456789abcdef01234567\"\n+++"
	want := "## Description\n\n" + goodIntent + "\n\n## Acceptance criteria\n\n" + goodCriteria + "\n\n## Out of scope\n\n" + scope
	if it.Fields["body"] != want || it.Fields["description"] != goodIntent || it.Fields["acceptance-criteria"] != goodCriteria || it.Fields["out-of-scope"] != scope {
		t.Errorf("AC1: the hub did not derive the sections from the composed body:\n%q", it.Fields)
	}

	for name, c := range map[string]struct {
		key  string
		val  any
		want string
	}{
		"supersedes": {"supersedes", "sto_00000000", `unknown argument "supersedes": create_story takes factory, title, sections, member, workflow, tags, category`},
		"id":         {"id", "sto_00000000", `unknown argument "id"`},
		"state":      {"state", "done", `unknown argument "state"`},
	} {
		args := createArgs("Unknown "+name, "satelle-2", goodSections())
		args[c.key] = c.val
		e.refusedCreate(t, data, token, args, c.want)
	}
	undeclared := goodSections()
	undeclared["Notes"] = "extra"
	e.refusedCreate(t, data, token, createArgs("Undeclared", "satelle-2", undeclared), "declared: Description, Acceptance criteria, Out of scope")

	for name, c := range map[string]struct{ section, text string }{
		"heading":       {"Description", goodIntent + "\n## Acceptance criteria\n1. smuggled"},
		"any heading":   {"Description", goodIntent + "\n\n## Notes\nmore"},
		"backtick open": {"Description", goodIntent + "\n```\nopen"},
		"tilde open":    {"Acceptance criteria", goodCriteria + "\n~~~\nopen"},
		"last fence":    {"Out of scope", "```go\nunclosed"},
	} {
		s := goodSections()
		s[c.section] = c.text
		e.refusedCreate(t, data, token, createArgs("Round trip "+name, "satelle-2", s), `section "`+c.section+`"`)
	}
	fenced := goodSections()
	fenced["Out of scope"] = "```\n## not a heading\n```"
	id = e.create(token, createArgs("Fenced", "satelle-2", fenced))["id"].(string)
	if got := snapshot(t, data).Items[id].Fields["out-of-scope"]; got != fenced["Out of scope"] {
		t.Errorf("AC1: a closed fence did not round-trip: %q", got)
	}
}

func TestMCPCreateStoryNeedsIntakeAndWriteScopeAC2(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	e.refusedCreate(t, data, e.writeToken(carol.Subject), createArgs("No intake", "satelle-2", goodSections()), "lacks role intake")

	before := snapshot(t, data).Sequence
	resp, out := e.mcp(mcpCall{token: e.readToken(bob.Subject, readFactory),
		body: rpc("tools/call", map[string]any{"name": "create_story", "arguments": createArgs("Read only", "satelle-2", goodSections())})})
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) || out["error"] == nil {
		t.Errorf("AC2: a read grant calling create_story: %s %v", resp.Status, out)
	}
	if snapshot(t, data).Sequence != before {
		t.Error("AC2: a refused call wrote to the ledger")
	}
}

func TestMCPCreateStoryMemberRulesAC3(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	token := e.writeToken(bob.Subject)
	for _, member := range []string{"", "nope"} {
		e.refusedCreate(t, data, token, createArgs("Member "+member, member, goodSections()), "satelle-2, self")
	}

	one, _ := writeEnv(t, map[string]kernel.Member{"satelle-2": {Origin: "https://github.com/orbelle/satelle-2.git"}})
	if out := one.create(one.writeToken(bob.Subject), createArgs("One member", "", goodSections())); out["member"] != "satelle-2" {
		t.Errorf("AC3: one declared member is not the default: %v", out)
	}

	bare := volume(t)
	e2 := newEnv(t, bare, named)
	e2.bind(bob, "bob")
	token2 := e2.writeToken(bob.Subject)
	omitted := e2.create(token2, map[string]any{"factory": readFactory, "title": "No policy", "sections": map[string]string{"Intent": "intent"}})["id"].(string)
	given := e2.create(token2, map[string]any{"factory": readFactory, "title": "No policy named", "member": "satelle-9", "sections": map[string]string{"Intent": "intent"}})["id"].(string)
	s := snapshot(t, bare)
	if s.Items[omitted].Member != "self" || s.Items[given].Member != "satelle-9" {
		t.Errorf("AC3: with no policy an omitted member is self and a named one as given: %+v %+v", s.Items[omitted], s.Items[given])
	}
}

func TestMCPCreateStoryRunsTheStartGateAC4(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	token := e.writeToken(bob.Subject)
	good := e.confirmed(token, createArgs("Complete", "satelle-2", goodSections()))
	s := snapshot(t, data)
	id := good["id"].(string)
	if good["station"] != "code" || good["state"] != stateOf(t, s, id) || len(good["findings"].([]any)) != 0 || s.Items[id].Station != "code" {
		t.Errorf("AC4: a complete story is not placed without findings: %v", good)
	}
	missing := goodSections()
	delete(missing, "Acceptance criteria")
	held := e.confirmed(token, createArgs("Missing criteria", "satelle-2", missing))
	findings, _ := json.Marshal(held["findings"])
	if len(held["findings"].([]any)) == 0 || !strings.Contains(strings.ToLower(string(findings)), "acceptance-criteria") || held["station"] == "" {
		t.Errorf("AC4: the empty required section's finding is not named: %v", held)
	}
	flagged := false
	for _, ev := range snapshot(t, data).Events {
		if ev.Subject == held["id"] && ev.Operation == factory.OpWouldRefuse {
			flagged = true
		}
	}
	if !flagged {
		t.Error("AC4: in observe the story missing a required section is not flagged by its start gate")
	}

	bare := volume(t)
	e2 := newEnv(t, bare, named)
	e2.bind(bob, "bob")
	out := e2.create(e2.writeToken(bob.Subject), map[string]any{"factory": readFactory, "title": "Unplaced",
		"sections": map[string]string{"Intent": "intent", "Acceptance": "- it works"}})
	if it := snapshot(t, bare).Items[out["id"].(string)]; it.Station != "" || it.Workflow != "" || out["station"] != "" {
		t.Errorf("AC4: with no policy the story is not unplaced: %+v %v", it, out)
	}
}

func TestMCPCreateStoryEventNamesThePersonHostAndGrantAC5(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	pair := e.grantFor(bob, writeScope, readFactory)
	id := e.create(pair.AccessToken, createArgs("Attributed", "satelle-2", goodSections()))["id"].(string)
	found := false
	for _, ev := range snapshot(t, data).Events {
		raw, _ := json.Marshal(ev)
		if bytes.Contains(raw, []byte("Claude")) {
			t.Errorf("AC5: the client's name is written to the ledger: %s", raw)
		}
		if ev.Operation == "story.new" && ev.Subject == id {
			found = true
			if ev.Actor != "bob" || ev.ActorKind != ledger.KindPerson || ev.Host != mcp.Host || ev.Session != pair.Grant.ID {
				t.Errorf("AC5: story.new is not attributed to the person and the grant: %+v", ev)
			}
		}
	}
	if !found {
		t.Fatal("AC5: no story.new")
	}
	grants, err := e.srv.Store.ListGrants()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(grants, func(g hub.GrantInfo) bool { return g.ID == pair.Grant.ID })
	if i < 0 || grants[i].ClientName != "Claude" || grants[i].Kind != hub.KindMCP {
		t.Errorf("AC5: hub grants ls does not resolve the session to the client: %+v", grants)
	}
}

type midCall struct {
	e      *env
	token  string
	grant  string
	change func()
}

func (m midCall) call(t *testing.T, args map[string]any) (map[string]any, bool) {
	t.Helper()
	reach := func(slug, principal string) (mcp.Place, error) {
		s, err := factory.Open(m.e.data)
		if err != nil {
			return mcp.Place{}, err
		}
		st, err := s.Snapshot()
		if err != nil {
			return mcp.Place{}, err
		}
		apply := func(ctx context.Context, by hub.Caller, c hub.Command) (hub.Result, error) {
			m.change()
			return hub.Server{Factory: m.e.srv.Factory}.Local(ctx, by, c)
		}
		return mcp.Place{Factory: slug, Principal: principal, Roles: st.Authority[principal].Roles, State: st, Apply: apply}, nil
	}
	h := &mcp.Handler{Base: m.e.ts.URL, Store: m.e.srv.Store, Reach: reach, Tools: mcp.Tools()}
	body, _ := json.Marshal(rpc("tools/call", map[string]any{"name": "create_story", "arguments": args}))
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+m.token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 {
		t.Fatalf("mid-call: %d %v", rec.Code, out)
	}
	return resultText(t, out)
}

func TestMCPCreateStoryRechecksTheGrantUnderTheLockAC6(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	acct := auth.AccountKey(namespace, bob.Subject)
	cases := map[string]func(grant string){
		"revoked": func(grant string) {
			if err := e.srv.Store.RevokeGrant(grant); err != nil {
				t.Fatal(err)
			}
		},
		"narrowed": func(grant string) {
			if left, err := e.srv.Store.RemoveFactory(grant, readFactory); err != nil || !slices.Equal(left, []string{"other"}) {
				t.Fatalf("narrow: %v %v", left, err)
			}
		},
		"unbound": func(string) {
			if err := os.Remove(filepath.Join(e.data, "auth", "bindings", acct+".json")); err != nil {
				t.Fatal(err)
			}
		},
	}
	for _, name := range []string{"revoked", "narrowed", "unbound"} {
		e.bind(bob, "bob")
		pair := e.grantFor(bob, writeScope, readFactory, "other")
		before := snapshot(t, data).Sequence
		v, isError := midCall{e: e, token: pair.AccessToken, grant: pair.Grant.ID, change: func() { cases[name](pair.Grant.ID) }}.call(t,
			createArgs("Mid-call "+name, "satelle-2", goodSections()))
		if !isError || !strings.Contains(v["error"].(string), auth.ErrGrantEnded.Error()) {
			t.Errorf("AC6: %s between the call's start and the write: %v", name, v)
		}
		if snapshot(t, data).Sequence != before {
			t.Errorf("AC6: %s: the call wrote to the ledger", name)
		}
	}
	e.bind(bob, "bob")
	pair := e.grantFor(bob, writeScope, readFactory)
	if v, isError := (midCall{e: e, token: pair.AccessToken, change: func() {}}).call(t, createArgs("Mid-call live", "satelle-2", goodSections())); isError {
		t.Errorf("AC6: a live grant is refused: %v", v)
	}
}

func TestMCPLiveChecksGrantFactoryScopeAndBindingAC6(t *testing.T) {
	e, _ := writeEnv(t, twoMembers())
	write := e.grantFor(bob, writeScope, readFactory)
	read := e.grantFor(bob, auth.ScopeRead, readFactory)
	if err := e.srv.Store.MCPLive(write.Grant.ID, readFactory, "bob"); err != nil {
		t.Fatalf("AC6: a live write grant: %v", err)
	}
	for name, err := range map[string]error{
		"another factory":  e.srv.Store.MCPLive(write.Grant.ID, "other", "bob"),
		"another actor":    e.srv.Store.MCPLive(write.Grant.ID, readFactory, "carol"),
		"read scope":       e.srv.Store.MCPLive(read.Grant.ID, readFactory, "bob"),
		"an unknown grant": e.srv.Store.MCPLive("nope", readFactory, "bob"),
	} {
		if !errors.Is(err, auth.ErrGrantEnded) {
			t.Errorf("AC6: %s: %v", name, err)
		}
	}
}

func TestMCPCreateStoryDigestCoversTheSectionsAC7(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	token := e.writeToken(bob.Subject)
	first := e.create(token, createArgs("Same title", "satelle-2", goodSections()))["id"].(string)
	e.refusedCreate(t, data, token, createArgs("Same title", "satelle-2", goodSections()), "already raised as "+first)
	other := goodSections()
	other["Out of scope"] = "Everything else."
	if second := e.create(token, createArgs("Same title", "satelle-2", other))["id"].(string); second == first {
		t.Error("AC7: stories differing in sections share an id")
	}
}

func TestMCPCreateStoryLinksNothingAndTheGuideSaysHowAC8(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	token := e.writeToken(bob.Subject)
	old := e.create(token, createArgs("Old", "satelle-2", goodSections()))["id"].(string)
	replacement := goodSections()
	replacement["Out of scope"] = "Replaces " + old + "."
	id := e.create(token, createArgs("Replacement", "satelle-2", replacement))["id"].(string)
	for _, ev := range snapshot(t, data).Events {
		if ev.Subject == id && strings.Contains(ev.Evidence, "supersed") {
			t.Errorf("AC8: create_story linked the stories: %+v", ev)
		}
	}
	guide := e.ok(token, "get_guide", nil)["guide"].(string)
	if !strings.Contains(guide, "satelle story cancel OLD --superseded-by NEW") || !strings.Contains(guide, "nothing in create_story links") {
		t.Errorf("AC8: the guide does not say how a replacement is linked:\n%s", guide)
	}
}

var cleanupTools = []string{"cancel_story", "resume_story", "close_candidate", "close_request"}

var writingTools = []string{"create_story", "revise_story", "confirm_story", "set_priority", "tag_story", "park_story", "unpark_story", "cancel_story", "resume_story", "retry_story", "close_candidate", "close_request"}

func TestMCPOnlyTheIntakeAndSchedulingToolsWriteAC9(t *testing.T) {
	e, _ := writeEnv(t, twoMembers())
	resp, out := e.mcp(mcpCall{token: e.writeToken(bob.Subject), body: rpc("tools/list", nil)})
	res, _ := out["result"].(map[string]any)
	var writers, names []string
	for _, tl := range list(res["tools"]) {
		name := tl["name"].(string)
		names = append(names, name)
		if hint, _ := tl["annotations"].(map[string]any); hint["readOnlyHint"] != true {
			writers = append(writers, name)
		}
		for _, verb := range []string{"update", "move", "attach", "cancel", "answer", "advance", "close"} {
			if strings.HasPrefix(name, verb) && !slices.Contains(cleanupTools, name) {
				t.Errorf("AC9: tool %s offers %s", name, verb)
			}
		}
	}
	if resp.StatusCode != 200 || !slices.Equal(writers, writingTools) || !slices.Contains(names, "story_template") {
		t.Errorf("AC9: writing tools %v of %v", writers, names)
	}
	for _, tl := range mcp.Tools() {
		if tl.Write != slices.Contains(writingTools, tl.Name) {
			t.Errorf("AC9: tool %s writes: %v", tl.Name, tl.Write)
		}
	}
}

func TestMCPStoryTemplateNamesCategoriesAndTagsAC10(t *testing.T) {
	e, data := writeEnv(t, twoMembers())
	v := e.ok(e.readToken(bob.Subject, readFactory), "story_template", map[string]any{"factory": readFactory})
	cats, _ := json.Marshal(v["categories"])
	if string(cats) != `["feature","fix"]` || v["require_category"] != true || v["tags"] == nil {
		t.Fatalf("AC10: %v", v)
	}
	if members, _ := json.Marshal(v["members"]); string(members) != `["satelle-2","self"]` {
		t.Errorf("AC10: members %s", members)
	}
	sections := map[string]string{}
	for _, sec := range list(v["sections"]) {
		if sec["required"] == true {
			sections[sec["heading"].(string)] = map[string]string{"Description": goodIntent, "Acceptance criteria": goodCriteria}[sec["heading"].(string)]
		}
	}
	args := map[string]any{"factory": readFactory, "title": "First time", "member": "satelle-2", "sections": sections, "category": texts(v["categories"])[1]}
	out := e.create(e.writeToken(bob.Subject), args)
	if it := snapshot(t, data).Items[out["id"].(string)]; it.Category != "fix" || it.Returned != nil || len(out["findings"].([]any)) != 0 {
		t.Errorf("AC10: a story built from the template does not pass the start gate first time: %+v %v", it, out)
	}
}

func texts(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
