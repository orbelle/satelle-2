package server_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/server/web"
)

const (
	ledgerPath   = "/f/satelle-2-factory/ledger"
	itemRevision = "0123456789abcdef0123456789abcdef01234567"
	itemBase     = "fedcba9876543210fedcba9876543210fedcba98"
	requestID    = "req_0000aaaa"
)

type itemFixture struct {
	data                         string
	story, self, evil, plain     string
	present, check, judge, wait  uint64
	shape                        uint64
	output, prompt, context, out string
}

func itemVolume(t *testing.T, touches int) itemFixture {
	t.Helper()
	data := appliedVolume(t)
	ids := raiseFiles(t, data, factory.StoryFile{Title: "Show an item on the web"}, factory.StoryFile{Title: "Self story"},
		factory.StoryFile{Title: "Evil origin"}, factory.StoryFile{Title: "Plain http origin"})
	x := itemFixture{data: data, story: ids[0], self: ids[1], evil: ids[2], plain: ids[3],
		output: factory.BlobDigest([]byte("unit output")), prompt: factory.BlobDigest([]byte("judge prompt")),
		context: factory.BlobDigest([]byte("judge context")), out: factory.BlobDigest([]byte("judge output"))}
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	head := factory.HeadOf(s.Events)
	prev := head
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	add := func(actor, kind, op, subject, station string, epoch uint64, evidence any) uint64 {
		at = at.Add(time.Second)
		text, ok := evidence.(string)
		if !ok {
			raw, _ := json.Marshal(evidence)
			text = string(raw)
		}
		e := ledger.Event{Sequence: prev.Seq + 1, Prev: prev.Hash, At: at.Format(time.RFC3339Nano), Actor: actor, ActorKind: kind,
			Host: "nuc", Session: "sess-1", Operation: op, Subject: subject, Station: station, Epoch: epoch, Evidence: text}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
		prev = factory.Head{Seq: e.Sequence, Hash: e.Hash}
		return e.Sequence
	}
	s.Policy.Origins["evil"] = "javascript:alert(1)//github.com/orbelle/satelle-2"
	s.Policy.Origins["plain"] = "http://github.com/orbelle/satelle-2.git"
	s.Policy.Origins["userinfo"] = "https://bob:ghp_secret@github.com/orbelle/satelle-2.git"
	for id, member := range map[string]string{x.story: "satelle-2", x.self: "userinfo", x.evil: "evil", x.plain: "plain"} {
		it := s.Items[id]
		it.Member = member
		it.Revision = itemRevision
		it.Git = &factory.StoryGit{Branch: "story/" + id, Pushed: itemRevision, Base: itemBase}
	}
	it := s.Items[x.story]
	it.Fields["description"] = "As a reviewer I want the item page so that I trust the web."
	it.Criteria = []factory.Criterion{{ID: "AC1", Text: "the page shows the item"}, {ID: "AC2", Text: "the page lists presentations"}}
	it.Lease = &factory.Lease{Owner: "claude", Epoch: 2, Until: at.Add(time.Hour).UnixMilli(), Session: "sess-1"}
	s.Items[x.self].Hold = &factory.Hold{Station: "backlog", Obligation: "gate-failed", Role: "developer", Recovery: "rework it",
		Evidence: `{"cause":"gates","why":"unit rejected twice"}`}
	it.CheckWait = &factory.CheckWait{Gate: "review", Cause: "quota", Reset: "2026-12-18T20:00:00Z", Since: at}
	x.shape = add("satelle", ledger.KindSatelle, factory.OpGateResult, x.story, "intake", 1, factory.CheckResult{
		Gate: "story-shape", Kind: "check", Mode: kernel.Enforce, Result: "pass", Revision: itemBase, QueuedMS: 5, MS: 700,
		Findings: []factory.Finding{{ID: "S1", Text: "criteria are testable", Scope: "in-scope"}}})
	x.present = add("claude", ledger.KindAgent, factory.OpPresent, x.story, "backlog", 2,
		map[string]any{"epoch": 2, "revision": itemRevision, "base": itemBase, "policy": policyRev, "branch": "story/" + x.story})
	x.check = add("satelle", ledger.KindSatelle, factory.OpGateResult, x.story, "backlog", 2, factory.CheckResult{
		Gate: "unit", Kind: "check", Mode: kernel.Enforce, Result: "reject", Revision: itemRevision, Base: itemBase, Output: x.output,
		QueuedMS: 1500, MS: 42000, Cause: "tests failed",
		Findings: []factory.Finding{{ID: "F1", Text: "TestItemPage fails", Scope: "in-scope"}}})
	x.judge = add("satelle", ledger.KindSatelle, factory.OpGateResult, x.story, "review", 2, factory.CheckResult{
		Gate: "review", Kind: "judge", Mode: kernel.Observe, Result: "pass", Revision: itemRevision, Base: itemBase,
		QueuedMS: 10, MS: 90000, Presented: x.present, Round: 3,
		Reviews: []factory.ReviewAttempt{{Agent: "gemini", Prompt: x.prompt, Context: x.context, Output: x.out, Result: "pass"}}})
	x.wait = add("satelle", ledger.KindSatelle, factory.OpGateResult, x.story, "backlog", 2, factory.CheckResult{
		Gate: "review", Kind: "judge", Mode: kernel.Enforce, Result: "wait", Revision: itemRevision, Base: itemBase,
		Presented: x.present, Round: 1, Cause: "quota", Reset: "2026-12-18T20:00:00Z"})
	req := &factory.Item{ID: requestID, Kind: "request", Fields: map[string]string{"title": "Ship it?"}, Andon: &factory.Andon{
		Kind: "decision", Question: "Ship the item page?", Options: []factory.AndonOption{{ID: "yes", Label: "Ship"}, {ID: "no", Label: "Hold"}},
		Item: x.story, Asker: "claude", Status: "answered", Verdict: "needs-person", Screener: "gemini", Answer: "yes", AnsweredBy: "bob"}}
	s.Items[requestID] = req
	add("claude", ledger.KindAgent, "request.new", requestID, "", 0, map[string]any{"item": x.story, "question": req.Andon.Question})
	for i := range touches {
		actor, kind := "bob", ledger.KindPerson
		if i%2 == 1 {
			actor, kind = "claude", ledger.KindAgent
		}
		op := "item.touch"
		if i%5 == 0 {
			op = "item.note"
		}
		subject := x.self
		if i%3 == 0 {
			subject = x.story
		}
		add(actor, kind, op, subject, "backlog", 0, "{}")
	}
	s.Sequence = prev.Seq
	if err := factory.NewFileStore(data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	return x
}

func itemPath(id string) string { return storiesPath + "/" + id }

func TestItemPageShowsTheFrameItemAC1(t *testing.T) {
	x := itemVolume(t, 0)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	f, err := factory.Open(x.data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	it, err := frame.ItemOf(s, x.story, time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if it.Version != 1 || it.Intent != s.Items[x.story].Fields["description"] || it.Intent == "" || len(it.Criteria) != 2 || it.Lease == nil || len(it.Waits) == 0 {
		t.Fatalf("AC1: frame.Item lacks the fixture's detail: %+v", it)
	}
	resp, body := e.get(itemPath(x.story), nil, bobS)
	if resp.StatusCode != 200 {
		t.Fatalf("AC1: %s\n%s", resp.Status, body)
	}
	page := html.UnescapeString(body)
	for _, want := range []string{
		"<tr><th>Id</th><td>" + it.ID + "</td></tr>", "<tr><th>Kind</th><td>story</td></tr>", "Show an item on the web",
		"<tr><th>Member</th><td>satelle-2</td></tr>", "<tr><th>Workflow</th><td>delivery version 1</td></tr>",
		"<tr><th>State</th><td><span class=\"badge tone-" + web.StateTone(it.State) + "\">" + it.State + "</span></td></tr>", "<tr><th>Station</th><td>backlog</td></tr>",
		`<strong aria-current="step">backlog</strong> → done`,
		"claude epoch 2 until " + it.Lease.Until, it.Intent,
		"<li><strong>AC1</strong> the page shows the item</li>", "<li><strong>AC2</strong> the page lists presentations</li>",
		`<td>now</td><td>review</td><td class="wrap">quota</td><td class="num">2026-12-18T20:00:00Z</td>`,
		fmt.Sprintf(`<td>#%d</td><td>review</td><td class="wrap">quota</td><td class="num">2026-12-18T20:00:00Z</td>`, x.wait),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("AC1: the item page lacks %q", want)
		}
	}
	_, held := e.get(itemPath(x.self), nil, bobS)
	for _, want := range []string{"<tr><th>State</th><td><span class=\"badge tone-held\">held</span></td></tr>", "<tr><th>Station</th><td>backlog</td></tr>",
		"<tr><th>Obligation</th><td>gate-failed</td></tr>", "<tr><th>Reason</th><td class=\"wrap\">unit rejected twice</td></tr>",
		"<tr><th>Recovery role</th><td>developer</td></tr>", "<tr><th>Recovery</th><td class=\"wrap\">rework it</td></tr>"} {
		if !strings.Contains(html.UnescapeString(held), want) {
			t.Errorf("AC1: the held item's page lacks %q", want)
		}
	}
	if resp, _ := e.get(itemPath(x.story)+"/", nil, bobS); resp.StatusCode != 200 {
		t.Errorf("AC1: a trailing slash: %s", resp.Status)
	}
}

func TestItemPageListsPresentationsAndGatesAC2(t *testing.T) {
	x := itemVolume(t, 0)
	e := newEnv(t, x.data, nil)
	_, body := e.get(itemPath(x.story), nil, e.session(bob))
	page := html.UnescapeString(body)
	for _, want := range []string{
		fmt.Sprintf("<h3>#%d at backlog, round 1</h3>", x.present),
		"Revision <code>" + itemRevision + "</code> on base <code>" + itemBase + "</code> by claude",
		fmt.Sprintf(`<td>#%d</td><td>unit</td><td>check</td><td>enforce</td><td>reject</td><td class="wrap">tests failed</td><td class="num">1500</td><td class="num">42000</td><td><code>%s</code></td>`, x.check, x.output),
		"finding <strong>F1</strong> [in-scope] TestItemPage fails",
		fmt.Sprintf(`<td>#%d</td><td>review</td><td>judge</td><td>observe</td><td>pass</td><td class="wrap"><span class="empty">-</span></td><td class="num">10</td><td class="num">90000</td>`, x.judge),
		"reviewer gemini: <strong>pass</strong>; prompt <code>" + x.prompt + "</code> context <code>" + x.context + "</code> output <code>" + x.out + "</code>",
		fmt.Sprintf(`<td>#%d</td><td>review</td><td>judge</td><td>enforce</td><td>wait</td><td class="wrap">quota until 2026-12-18T20:00:00Z</td>`, x.wait),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("AC2: the item page lacks %q", want)
		}
	}
	unpresented := fmt.Sprintf(`<td>#%d</td><td>intake</td><td>story-shape</td><td>check</td><td>enforce</td><td>pass</td><td><code>%s</code></td><td class="wrap"><span class="empty">-</span></td><td class="num">5</td><td class="num">700</td><td><span class="empty">-</span></td>`, x.shape, itemBase)
	if i := strings.Index(page, "<h3>Gate results outside a presentation</h3>"); i < 0 || !strings.Contains(page[i:], unpresented) ||
		!strings.Contains(page[i:], "finding <strong>S1</strong> [in-scope] criteria are testable") {
		t.Errorf("AC2: the check gate recorded with no presentation is not on the item page:\n%s", page)
	}
	if strings.Contains(page, "round 3") {
		t.Errorf("AC2: a judge gate of another station overwrote the presentation's round")
	}
	if i, j := strings.Index(page, fmt.Sprintf("<td>#%d</td>", x.check)), strings.Index(page, fmt.Sprintf("<td>#%d</td>", x.judge)); i < 0 || j < i {
		t.Errorf("AC2: gate results are not in ledger order")
	}
	if !strings.Contains(page, "<li>#"+fmt.Sprint(x.check)+" gate.result gate unit at backlog output <a href=\"/f/satelle-2-factory/blobs/"+strings.TrimPrefix(x.output, "sha256:")+"\"><code>"+x.output+"</code></a></li>") {
		t.Errorf("AC2: the evidence blob of the unit result is not cited")
	}
}

func TestItemPageShowsRequestsAC3(t *testing.T) {
	x := itemVolume(t, 0)
	e := newEnv(t, x.data, nil)
	_, body := e.get(itemPath(x.story), nil, e.session(bob))
	want := "<tr><td><a href=\"/f/satelle-2-factory/requests/" + requestID + "\">" + requestID + `</a></td><td>decision</td><td class="wrap">Ship the item page?</td><td class="wrap">yes (Ship); no (Hold)</td>` +
		`<td>needs-person by gemini</td><td>answered</td><td class="wrap">yes</td><td>bob</td></tr>`
	if !strings.Contains(html.UnescapeString(body), want) {
		t.Errorf("AC3: the item page lacks the request row %q:\n%s", want, body)
	}
	_, other := e.get(itemPath(x.self), nil, e.session(bob))
	if !strings.Contains(other, "No requests raised on this item.") {
		t.Errorf("AC3: a request shows on an item it was not raised on")
	}
}

var anchor = regexp.MustCompile(`<a href="([^"]*)" rel="noreferrer">`)

func TestItemPageLinksOnlyAllowlistedForgesAC4(t *testing.T) {
	x := itemVolume(t, 0)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	_, body := e.get(itemPath(x.story), nil, bobS)
	links := anchor.FindAllStringSubmatch(html.UnescapeString(body), -1)
	want := []string{"https://github.com/orbelle/satelle-2/tree/story/" + x.story,
		"https://github.com/orbelle/satelle-2/commit/" + itemRevision, "https://github.com/orbelle/satelle-2/commit/" + itemRevision}
	if len(links) != len(want) {
		t.Fatalf("AC4: forge links %v, want %v", links, want)
	}
	for i, l := range links {
		if l[1] != want[i] {
			t.Errorf("AC4: link %d is %q, want %q", i, l[1], want[i])
		}
	}
	for name, id := range map[string]string{"userinfo": x.self, "javascript:": x.evil, "http": x.plain} {
		_, body := e.get(itemPath(id), nil, bobS)
		if anchor.MatchString(body) || strings.Contains(body, "javascript") || strings.Contains(body, "ghp_secret") {
			t.Errorf("AC4: the %s origin is linked or shown:\n%s", name, body)
		}
		if !strings.Contains(body, "<tr><th>Branch</th><td>story/"+id+" at "+itemRevision+"</td></tr>") ||
			!strings.Contains(body, "<tr><th>Revision</th><td>"+itemRevision+"</td></tr>") {
			t.Errorf("AC4: the %s origin's branch and revision are not plain text:\n%s", name, body)
		}
	}
}

var eventRow = regexp.MustCompile(`<tr><td class="num">(\d+)</td><td class="num">([^<]*)</td><td>([^<]*)</td><td>([^<]*)</td><td>([^<]*)</td><td>([^<]*)</td><td>([^<]*)</td><td>(?:<a href="[^"]*">)?([^<]*)(?:</a>)?</td><td>([^<]*)</td><td class="num">(\d+)</td><td>(?:<code>)?([^<]*)(?:</code>)?</td><td>(?:<code>)?([^<]*)(?:</code>)?</td><td><code>([^<]*)</code></td></tr>`)

func eventRows(body string) [][]string {
	return eventRow.FindAllStringSubmatch(strings.ReplaceAll(html.UnescapeString(body), `<span class="empty">-</span>`, ""), -1)
}

func TestEventsPagesShowEveryFieldPageAndFilterAC5(t *testing.T) {
	x := itemVolume(t, 260)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	f, err := factory.Open(x.data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	byseq := map[string]ledger.Event{}
	for _, ev := range s.Events {
		byseq[fmt.Sprint(ev.Sequence)] = ev
	}
	_, body := e.get(ledgerPath, nil, bobS)
	rows := eventRows(body)
	if len(rows) != 100 || rows[0][1] != "1" || rows[99][1] != "100" {
		t.Fatalf("AC5: the ledger's first page holds %d rows", len(rows))
	}
	for _, r := range rows {
		ev := byseq[r[1]]
		got := r[2:]
		want := []string{ev.At, ev.Actor, ev.ActorKind, ev.Host, ev.Session, ev.Operation, ev.Subject, ev.Station,
			fmt.Sprint(ev.Epoch), ev.EvidenceDigest(), ev.Prev, ev.Hash}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("AC5: event %s shows %q, want %q", r[1], got, want)
		}
	}
	next := regexp.MustCompile(`<a href="([^"]*)" rel="next">`).FindStringSubmatch(body)
	if next == nil {
		t.Fatal("AC5: no next page")
	}
	_, body = e.get(html.UnescapeString(next[1]), nil, bobS)
	if rows := eventRows(body); len(rows) != 100 || rows[0][1] != "101" {
		t.Fatalf("AC5: the second page starts at %v", rows[0][1])
	}

	check := func(path string, keep func(ledger.Event) bool) {
		t.Helper()
		var want []string
		for _, ev := range s.Events {
			if keep(ev) {
				want = append(want, fmt.Sprint(ev.Sequence))
			}
		}
		var got []string
		for {
			_, body := e.get(path, nil, bobS)
			for _, r := range eventRows(body) {
				got = append(got, r[1])
			}
			m := regexp.MustCompile(`<a href="([^"]*)" rel="next">`).FindStringSubmatch(body)
			if m == nil {
				break
			}
			path = html.UnescapeString(m[1])
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("AC5: %s shows %d events, want %d", path, len(got), len(want))
		}
	}
	check(ledgerPath+"?op=item.note", func(ev ledger.Event) bool { return ev.Operation == "item.note" })
	check(ledgerPath+"?actor=claude", func(ev ledger.Event) bool { return ev.Actor == "claude" })
	check(ledgerPath+"?item="+x.self+"&actor=bob", func(ev ledger.Event) bool { return ev.Subject == x.self && ev.Actor == "bob" })
	check(itemPath(x.story)+"/events", func(ev ledger.Event) bool { return ev.Subject == x.story })
	check(itemPath(x.story)+"/events?op=gate.result", func(ev ledger.Event) bool {
		return ev.Subject == x.story && ev.Operation == factory.OpGateResult
	})
	check(itemPath(x.story)+"/events?item="+x.self, func(ev ledger.Event) bool { return ev.Subject == x.story })
}

func TestChainCheckedAtStartAndVerifyNowAC6(t *testing.T) {
	x := itemVolume(t, 3)
	e := newEnv(t, x.data, nil)
	if !strings.Contains(e.logs.String(), "full chain check: All ") {
		t.Errorf("AC6: the server did not check the whole chain at start:\n%s", e.logs.String())
	}
	f, err := factory.Open(x.data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	seq, head := ledger.Head(s.Events)
	bobS := e.session(bob)
	_, body := e.get(ledgerPath, nil, bobS)
	line := fmt.Sprintf("chain verified from 1 to %d, head <code>%s</code>", seq, head)
	if !strings.Contains(body, line) || !regexp.MustCompile(`Last full check that passed \d{4}-\d\d-\d\dT[^ ]+ \(from 1 to `+fmt.Sprint(seq)+`\)`).MatchString(body) ||
		!strings.Contains(body, `<a href="`+ledgerPath+`/verify">Verify now</a>`) {
		t.Fatalf("AC6: the ledger page lacks the chain line, the last full check or Verify now:\n%s", body)
	}
	resp, body := e.get(ledgerPath+"/verify", nil, bobS)
	if resp.StatusCode != 200 || !strings.Contains(html.UnescapeString(body), fmt.Sprintf("All %d hashes match: chain verified from 1 to %d, head %s.", seq, seq, head)) {
		t.Fatalf("AC6: Verify now: %s\n%s", resp.Status, body)
	}
	if resp, _ := e.get(ledgerPath+"/verify", nil, bobS); resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("AC6: a second Verify now within the minute: %s", resp.Status)
	}
	if resp, _ := e.get(ledgerPath+"/verify", nil, e.session(bob)); resp.StatusCode != 200 {
		t.Errorf("AC6: another session's Verify now: %s", resp.Status)
	}
	req, _ := http.NewRequest("POST", e.ts.URL+ledgerPath+"/verify", nil)
	req.AddCookie(bobS)
	if resp := e.do(req); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("AC6: Verify now is a GET, a POST answered %s", resp.Status)
	}
}

func alterEvidence(t *testing.T, data string, seq int) {
	t.Helper()
	path := filepath.Join(data, "state.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	doc["Events"].([]any)[seq-1].(map[string]any)["Evidence"] = `{"altered":"on disk"}`
	edited, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".edit", edited, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".edit", path); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyNowNamesTheAlteredSequenceAC7(t *testing.T) {
	x := itemVolume(t, 3)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	alterEvidence(t, x.data, int(x.check))
	resp, body := e.get(ledgerPath+"/verify", nil, bobS)
	want := fmt.Sprintf("Sequence %d does not match: hash does not match its content.", x.check)
	if resp.StatusCode != 200 || !strings.Contains(body, want) {
		t.Fatalf("AC7: Verify now does not name sequence %d: %s\n%s", x.check, resp.Status, body)
	}
	if !strings.Contains(body, "Stale: the ledger on disk did not verify") {
		t.Errorf("AC7: the ledger page does not mark the snapshot stale")
	}
	_, body = e.get(ledgerPath, nil, bobS)
	if !strings.Contains(body, `<p role="alert" class="failed">The last full check failed at `) || !strings.Contains(body, want) {
		t.Errorf("AC7: after a failing Verify now the ledger page does not surface the failure:\n%s", body)
	}
	if !regexp.MustCompile(`Last full check that passed \d{4}-\d\d-\d\dT[^ ]+ \(from 1 to \d+\)`).MatchString(body) {
		t.Errorf("AC7: the ledger page does not keep the last passing check apart from the failing one:\n%s", body)
	}
}

func TestLedgerExportRecomputesToTheHeadAC8(t *testing.T) {
	x := itemVolume(t, 5)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	token, _ := e.accessToken(bob)
	dir := filepath.Join(t.TempDir(), "runtime")
	if err := replica.Join(t.Context(), dir, e.ts.URL, token); err != nil {
		t.Fatalf("AC8: join: %v", err)
	}
	rs, err := replica.Snapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	status := frame.Build(rs, frame.Settings{Now: time.Now()})

	resp, body := e.get("/f/satelle-2-factory/ledger.jsonl?after=0", nil, bobS)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/jsonl") {
		t.Fatalf("AC8: %s %s", resp.Status, resp.Header.Get("Content-Type"))
	}
	var events []ledger.Event
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var ev hub.Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("AC8: a line is not a /v1/events event: %v\n%s", err, sc.Text())
		}
		var keys map[string]json.RawMessage
		_ = json.Unmarshal(sc.Bytes(), &keys)
		if len(keys) != 13 {
			t.Fatalf("AC8: a line carries %d keys, not the envelope's 12 and hash", len(keys))
		}
		recomputed := ev.Envelope.Event("")
		recomputed.Hash = ledger.HashOf(recomputed)
		if recomputed.Hash != ev.Hash {
			t.Fatalf("AC8: event %d's hash does not recompute", ev.Seq)
		}
		events = append(events, recomputed)
	}
	if err := ledger.Verify(events); err != nil {
		t.Fatalf("AC8: the exported chain: %v", err)
	}
	seq, head := ledger.Head(events)
	_, page := e.get(ledgerPath, nil, bobS)
	if !strings.Contains(page, fmt.Sprintf("chain verified from 1 to %d, head <code>%s</code>", seq, head)) {
		t.Errorf("AC8: the recomputed head %d %s is not the page's", seq, head)
	}
	if status.Ledger.Seq != seq || status.Ledger.Head != head {
		t.Errorf("AC8: the replica's status reports %d %s, the export recomputes %d %s", status.Ledger.Seq, status.Ledger.Head, seq, head)
	}

	_, tail := e.get(fmt.Sprintf("/f/satelle-2-factory/ledger.jsonl?after=%d", seq-2), nil, bobS)
	lines := strings.Split(strings.TrimSpace(tail), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], fmt.Sprintf(`{"seq":%d,`, seq-1)) {
		t.Errorf("AC8: after=%d returned %d lines", seq-2, len(lines))
	}
	if resp, _ := e.get(fmt.Sprintf("/f/satelle-2-factory/ledger.jsonl?after=%d", seq+1), nil, bobS); resp.StatusCode != http.StatusConflict {
		t.Errorf("AC8: after beyond the head: %s", resp.Status)
	}
}

func TestItemAndLedgerPagesAccessAC9(t *testing.T) {
	x := itemVolume(t, 0)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	for _, path := range []string{itemPath("sto_00000000"), itemPath("sto_00000000") + "/events", itemPath("nothing"), itemPath(x.story) + "/other"} {
		if resp, _ := e.get(path, nil, bobS); resp.StatusCode != 404 {
			t.Errorf("AC9: %s = %s, want 404", path, resp.Status)
		}
	}
	aliceS := e.session(alice)
	for _, path := range []string{itemPath(x.story), itemPath(x.story) + "/events", ledgerPath, ledgerPath + "/verify",
		"/f/satelle-2-factory/ledger.jsonl?after=0", itemPath("sto_00000000")} {
		if resp, body := e.get(path, nil, aliceS); resp.StatusCode != 403 || !strings.Contains(body, "not a member of this factory") {
			t.Errorf("AC9: unbound %s = %s %q", path, resp.Status, body)
		}
	}
}
