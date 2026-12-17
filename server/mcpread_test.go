package server_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/mcp"
)

const (
	readFactory   = "satelle-2-factory"
	forwardedID   = "req_0000bbbb"
	legacyMember  = "legacy"
	largeBlobSize = mcp.MaxAttachment + 10
)

var readTools = []string{"list_members", "list_items", "get_item", "get_attachment", "get_ledger", "status", "list_requests", "story_template"}

type readFixture struct {
	evidenceFixture
	large string
}

func readVolume(t *testing.T) readFixture {
	t.Helper()
	x := readFixture{evidenceFixture: evidenceVolume(t)}
	f, err := factory.Open(x.data)
	if err != nil {
		t.Fatal(err)
	}
	x.large, err = f.PutBlob(bytes.Repeat([]byte("l"), largeBlobSize))
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	head := factory.HeadOf(s.Events)
	prev := head
	at := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)
	add := func(op, subject string, evidence any) {
		at = at.Add(time.Second)
		raw, _ := json.Marshal(evidence)
		e := ledger.Event{Sequence: prev.Seq + 1, Prev: prev.Hash, At: at.Format(time.RFC3339Nano), Actor: "satelle", ActorKind: ledger.KindSatelle,
			Host: "nuc", Session: "sess-3", Operation: op, Subject: subject, Evidence: string(raw)}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
		prev = factory.Head{Seq: e.Sequence, Hash: e.Hash}
	}
	add(factory.OpGateResult, x.story, factory.CheckResult{Gate: "bench", Kind: "check", Mode: kernel.Enforce, Result: "pass",
		Revision: itemRevision, Output: x.large})
	s.Items[forwardedID] = &factory.Item{ID: forwardedID, Kind: "request", Fields: map[string]string{"title": "Spend?"}, Andon: &factory.Andon{
		Kind: "decision", Question: "Spend on the paid reviewer?", Options: []factory.AndonOption{{ID: "yes"}, {ID: "no"}},
		Item: x.story, Asker: "claude", Status: "forwarded", Verdict: "forward", Screener: "agent:gemini", Family: "google"}}
	add("request.new", forwardedID, map[string]any{"item": x.story, "question": "Spend on the paid reviewer?"})
	s.Policy.Members[legacyMember] = "delivery"
	s.Sequence = prev.Seq
	if err := factory.NewFileStore(x.data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	return x
}

func readEnv(t *testing.T) (*env, readFixture) {
	t.Helper()
	x := readVolume(t)
	e := newEnv(t, x.data, nil)
	e.bind(bob, "bob")
	e.bind(dave, "worker")
	return e, x
}

func (e *env) readToken(id string, factories ...string) string {
	e.t.Helper()
	pair, err := e.srv.Store.IssueMCPGrant(auth.AccountKey(namespace, id), e.registered("Claude"), "Claude", factories, auth.ScopeRead)
	if err != nil {
		e.t.Fatal(err)
	}
	return pair.AccessToken
}

func (e *env) tool(token, name string, args map[string]any) (map[string]any, bool) {
	e.t.Helper()
	resp, out := e.mcp(mcpCall{token: token, body: rpc("tools/call", map[string]any{"name": name, "arguments": args})})
	if resp.StatusCode != 200 {
		e.t.Fatalf("%s: %s %v", name, resp.Status, out)
	}
	return resultText(e.t, out)
}

func (e *env) ok(token, name string, args map[string]any) map[string]any {
	e.t.Helper()
	v, isError := e.tool(token, name, args)
	if isError {
		e.t.Fatalf("%s %v: %v", name, args, v["error"])
	}
	return v
}

func list(v any) []map[string]any {
	var out []map[string]any
	for _, x := range v.([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func TestMCPListFactoriesAC1(t *testing.T) {
	e, _ := readEnv(t)
	token := e.readToken(bob.Subject, readFactory, "other")
	rows := list(e.ok(token, "list_factories", nil)["factories"])
	if len(rows) != 1 {
		t.Fatalf("AC1: only the factory served and bound in is listed: %v", rows)
	}
	r := rows[0]
	counts, _ := r["counts"].(map[string]any)
	if r["factory"] != readFactory || !strings.HasPrefix(r["hub_id"].(string), "hub_") || r["policy"] != policyRev || r["mode"] == "" ||
		r["principal"] != "bob" || !slices.Contains(r["roles"].([]any), any("owner")) || counts == nil || counts["done"] == nil {
		t.Errorf("AC1: %v", r)
	}
	if rows := list(e.ok(e.readToken(dave.Subject, readFactory), "list_factories", nil)["factories"]); len(rows) != 0 {
		t.Errorf("AC1: an account bound to no person lists %v", rows)
	}
}

func TestMCPListMembersAC2(t *testing.T) {
	e, _ := readEnv(t)
	v := e.ok(e.readToken(bob.Subject, readFactory), "list_members", map[string]any{"factory": readFactory})
	got := map[string]map[string]any{}
	for _, m := range list(v["members"]) {
		got[m["name"].(string)] = m
	}
	self, member, legacy := got["self"], got["satelle-2"], got[legacyMember]
	if self == nil || self["control"] != true || self["origin"] != "https://github.com/orbelle/satelle-2-factory.git" || self["host"] != "github.com" || self["recorded"] != true {
		t.Errorf("AC2: the control repository: %v", self)
	}
	if member == nil || member["control"] != false || member["host"] != "github.com" || member["recorded"] != true {
		t.Errorf("AC2: a member: %v", member)
	}
	if legacy == nil || legacy["origin"] != "" || legacy["host"] != "" || legacy["recorded"] != false || legacy["default_workflow"] != "delivery" {
		t.Errorf("AC2: a member whose origin is not recorded: %v", legacy)
	}
	raw, _ := json.Marshal(v)
	if strings.Contains(string(raw), "ghp_secret") {
		t.Errorf("AC2: an origin's userinfo is returned: %s", raw)
	}
}

func TestMCPOriginHostAC2(t *testing.T) {
	for origin, want := range map[string]string{
		"https://github.com/orbelle/satelle-2.git":          "github.com",
		"git@GitHub.com:orbelle/satelle-2.git":              "github.com",
		"ssh://git@ssh.dev.azure.com:22/v3/org/project/rep": "ssh.dev.azure.com",
		"":                     "",
		"/srv/git/repo":        "",
		"not an origin at all": "",
	} {
		if got := mcp.OriginHost(origin); got != want {
			t.Errorf("AC2: OriginHost(%q) = %q, want %q", origin, got, want)
		}
	}
}

func TestMCPListItemsAC3(t *testing.T) {
	e, x := readEnv(t)
	token := e.readToken(bob.Subject, readFactory)
	v := e.ok(token, "list_items", map[string]any{"factory": readFactory})
	var ids []string
	for _, r := range list(v["rows"]) {
		ids = append(ids, r["id"].(string))
	}
	if !slices.Contains(ids, x.story) || v["total"].(float64) < 4 || v["next_cursor"] != "" {
		t.Fatalf("AC3: the first page: %v", v)
	}
	if rows := list(e.ok(token, "list_items", map[string]any{"factory": readFactory, "member": "satelle-2"})["rows"]); len(rows) != 1 || rows[0]["id"] != x.story {
		t.Errorf("AC3: the member filter: %v", rows)
	}
	seen := map[string]bool{}
	cursor := ""
	for range 10 {
		args := map[string]any{"factory": readFactory, "limit": 1, "sort": "id"}
		if cursor != "" {
			args["cursor"] = cursor
		}
		p := e.ok(token, "list_items", args)
		for _, r := range list(p["rows"]) {
			seen[r["id"].(string)] = true
		}
		if cursor, _ = p["next_cursor"].(string); cursor == "" {
			break
		}
	}
	if len(seen) != len(ids) {
		t.Errorf("AC3: paging by cursor saw %d of %d", len(seen), len(ids))
	}
	if v, isError := e.tool(token, "list_items", map[string]any{"factory": readFactory, "limit": 201}); !isError || !strings.Contains(v["error"].(string), "limit") {
		t.Errorf("AC3: a limit over 200: %v", v)
	}
	if v, isError := e.tool(token, "list_items", map[string]any{"factory": readFactory, "state": "nonsense"}); !isError {
		t.Errorf("AC3: an unknown state is accepted: %v", v)
	}
}

func TestMCPGetItemAC4(t *testing.T) {
	e, x := readEnv(t)
	token := e.readToken(bob.Subject, readFactory)
	v := e.ok(token, "get_item", map[string]any{"factory": readFactory, "item_id": x.story})
	item, _ := v["item"].(map[string]any)
	if item["id"] != x.story || item["member"] != "satelle-2" || item["evidence"] == nil || item["gates"] == nil {
		t.Fatalf("AC4: the item: %v", item)
	}
	events := list(v["events"])
	for _, ev := range events {
		if ev["item"] != x.story || ev["hash"] == "" || ev["prev"] == nil {
			t.Errorf("AC4: an event: %v", ev)
		}
	}
	cited := map[string]bool{}
	for _, a := range list(v["attachments"]) {
		cited[a["digest"].(string)] = true
	}
	if !cited[x.output] || !cited[x.binary] || !cited[x.large] || cited[x.html] || cited[x.freeText["park reason"]] {
		t.Errorf("AC4: the attachment list: %v", cited)
	}
	if _, more := v["next_after"]; more {
		t.Errorf("AC4: a whole item names a next page")
	}
	first := e.ok(token, "get_item", map[string]any{"factory": readFactory, "item_id": x.story, "limit": 2})
	after := first["next_after"].(float64)
	if got := list(first["events"]); len(got) != 2 || got[1]["seq"].(float64) != after {
		t.Fatalf("AC4: the first page of events: %v", first)
	}
	rest := list(e.ok(token, "get_item", map[string]any{"factory": readFactory, "item_id": x.story, "after": after})["events"])
	if len(rest) != len(events)-2 || rest[0]["seq"].(float64) <= after {
		t.Errorf("AC4: the events after %v: %d of %d", after, len(rest), len(events))
	}
	if v, isError := e.tool(token, "get_item", map[string]any{"factory": readFactory, "item_id": "sto_ffffffff"}); !isError || !strings.Contains(v["error"].(string), "sto_ffffffff") {
		t.Errorf("AC4: an unknown item: %v", v)
	}
}

func TestMCPGetAttachmentAC5(t *testing.T) {
	e, x := readEnv(t)
	token := e.readToken(bob.Subject, readFactory)
	get := func(item, sum string) (map[string]any, bool) {
		return e.tool(token, "get_attachment", map[string]any{"factory": readFactory, "item_id": item, "sha256": sum})
	}
	if v, isError := get(x.story, x.output); isError || v["encoding"] != mcp.EncodingText || v["body"] != "unit output" {
		t.Errorf("AC5: a text blob: %v", v)
	}
	if v, isError := get(x.story, blobSum(x.output)); isError || v["body"] != "unit output" {
		t.Errorf("AC5: a text blob named by its hex: %v", v)
	}
	v, isError := get(x.story, x.binary)
	if body, _ := base64.StdEncoding.DecodeString(fmt.Sprint(v["body"])); isError || v["encoding"] != mcp.EncodingBase64 || !bytes.Equal(body, []byte{0xff, 0xfe, 0x00, 0x01, 0x80}) {
		t.Errorf("AC5: a binary blob: %v", v)
	}
	for what, sum := range map[string]string{
		"uncited":                        x.uncited,
		"cited by another item":          x.html,
		"in a park reason (free text)":   x.freeText["park reason"],
		"in a request question":          x.freeText["request question"],
		"cited nowhere and held nowhere": factory.BlobDigest([]byte("nowhere")),
	} {
		if v, isError := get(x.story, sum); !isError || !strings.Contains(v["error"].(string), "no blob") {
			t.Errorf("AC5: a blob %s is not refused as not found: %v", what, v)
		}
	}
	if v, isError := get(requestID, x.freeText["request question"]); !isError || !strings.Contains(v["error"].(string), "no blob") {
		t.Errorf("AC5: a digest in a request's free text is served: %v", v)
	}
	if v, isError := get(x.story, x.large); !isError || !strings.Contains(v["error"].(string), fmt.Sprint(largeBlobSize)) {
		t.Errorf("AC5: a blob over 1 MiB is not refused naming its size: %v", v)
	}
}

func TestMCPLedgerStatusRequestsAC6(t *testing.T) {
	e, x := readEnv(t)
	token := e.readToken(bob.Subject, readFactory)
	v := e.ok(token, "get_ledger", map[string]any{"factory": readFactory, "limit": 3})
	events := list(v["events"])
	head, _ := v["head"].(map[string]any)
	if len(events) != 3 || events[0]["seq"].(float64) != 1 || events[1]["prev"] != events[0]["hash"] || events[2]["prev"] != events[1]["hash"] ||
		head["seq"].(float64) < 10 || !strings.HasPrefix(head["hash"].(string), "sha256:") || v["next_after"].(float64) != 3 {
		t.Fatalf("AC6: get_ledger: %v", v)
	}
	tail := e.ok(token, "get_ledger", map[string]any{"factory": readFactory, "after": head["seq"].(float64) - 1})
	if got := list(tail["events"]); len(got) != 1 || got[0]["hash"] != head["hash"] || tail["next_after"] != nil {
		t.Errorf("AC6: the last event is not the head: %v", tail)
	}
	if v, isError := e.tool(token, "get_ledger", map[string]any{"factory": readFactory, "after": head["seq"].(float64) + 5}); !isError {
		t.Errorf("AC6: after past the head: %v", v)
	}

	st := e.ok(token, "status", map[string]any{"factory": readFactory})
	ledgerFrame, _ := st["ledger"].(map[string]any)
	if st["policy"] != policyRev || st["counts"] == nil || st["stories"] == nil || ledgerFrame["head"] != head["hash"] {
		t.Errorf("AC6: status: %v", st)
	}

	reqs := list(e.ok(token, "list_requests", map[string]any{"factory": readFactory})["requests"])
	if len(reqs) != 1 || reqs[0]["id"] != forwardedID || reqs[0]["item"] != x.story {
		t.Fatalf("AC6: list_requests lists the forwarded request only: %v", reqs)
	}
	if sc, _ := reqs[0]["screening"].(map[string]any); sc["verdict"] != "forward" || sc["screener"] != "agent:gemini" || sc["family"] != "google" {
		t.Errorf("AC6: the screening: %v", reqs[0])
	}
}

func readArgs(x readFixture, factoryName string) map[string]map[string]any {
	return map[string]map[string]any{
		"list_members":   {"factory": factoryName},
		"list_items":     {"factory": factoryName},
		"get_item":       {"factory": factoryName, "item_id": x.story},
		"get_attachment": {"factory": factoryName, "item_id": x.story, "sha256": x.output},
		"get_ledger":     {"factory": factoryName},
		"status":         {"factory": factoryName},
		"list_requests":  {"factory": factoryName},
		"story_template": {"factory": factoryName},
	}
}

func TestMCPRefusesAnUnreachedFactoryAC7(t *testing.T) {
	e, x := readEnv(t)
	unnamed := e.readToken(bob.Subject, "other")
	unbound := e.readToken(dave.Subject, readFactory)
	args := readArgs(x, readFactory)
	for _, name := range readTools {
		for who, token := range map[string]string{"a grant not naming it": unnamed, "an account not bound in it": unbound} {
			v, isError := e.tool(token, name, args[name])
			if !isError || !strings.Contains(v["error"].(string), `"`+readFactory+`"`) {
				t.Errorf("AC7: %s with %s: %v", name, who, v)
			}
			if raw, _ := json.Marshal(v); strings.Contains(string(raw), x.story) || strings.Contains(string(raw), "unit output") {
				t.Errorf("AC7: %s with %s returned the factory's content: %s", name, who, raw)
			}
		}
	}
}

func TestMCPEveryReadToolWorksWithReadScopeAC8(t *testing.T) {
	e, x := readEnv(t)
	token := e.readToken(bob.Subject, readFactory)
	args := readArgs(x, readFactory)
	for _, name := range append([]string{"get_guide", "list_factories"}, readTools...) {
		resp, out := e.mcp(mcpCall{token: token, body: rpc("tools/call", map[string]any{"name": name, "arguments": args[name]})})
		if v, isError := resultText(t, out); resp.StatusCode != 200 || isError {
			t.Errorf("AC8: %s with satelle.read: %s %v", name, resp.Status, v)
		}
	}
	resp, out := e.mcp(mcpCall{token: token, body: rpc("tools/list", nil)})
	res, _ := out["result"].(map[string]any)
	for _, tl := range list(res["tools"]) {
		if hint, _ := tl["annotations"].(map[string]any); resp.StatusCode != 200 || hint["readOnlyHint"] != !slices.Contains(writingTools, tl["name"].(string)) {
			t.Errorf("AC8: %v is not read only", tl["name"])
		}
	}
}

func TestMCPGuideDescribesTheReadToolsAC9(t *testing.T) {
	e, _ := readEnv(t)
	guide := e.ok(e.readToken(bob.Subject, readFactory), "get_guide", nil)["guide"].(string)
	for _, name := range append([]string{"list_factories"}, readTools...) {
		if !strings.Contains(guide, "- "+name) {
			t.Errorf("AC9: the guide does not describe %s", name)
		}
	}
	for _, missing := range []string{"answer_request", "update_item", "attach:", "migrate_items", "bind_repository", "create_workspace", "create_agent", "list_documents", "marketplace_list"} {
		if !strings.Contains(guide, missing) {
			t.Errorf("AC9: the guide does not say %s is not offered", missing)
		}
	}
	for _, word := range []string{"factory", "member", "control repository", "not offered"} {
		if !strings.Contains(guide, word) {
			t.Errorf("AC9: the guide lacks %q", word)
		}
	}
}
