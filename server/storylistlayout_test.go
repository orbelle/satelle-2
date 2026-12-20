package server_test

import (
	"encoding/json"
	"html"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

type reworkedFixture struct {
	data, tagged, plain string
}

func reworkedVolume(t *testing.T) reworkedFixture {
	t.Helper()
	data := appliedVolume(t)
	ids := raiseFiles(t, data, factory.StoryFile{Title: "Tagged and reworked", Tags: []string{"web", "cli"}},
		factory.StoryFile{Title: "Plain story", Member: "satelle-2"})
	x := reworkedFixture{data: data, tagged: ids[0], plain: ids[1]}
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
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	add := func(actor, op, station string, evidence any) uint64 {
		at = at.Add(time.Second)
		raw, _ := json.Marshal(evidence)
		e := ledger.Event{Sequence: prev.Seq + 1, Prev: prev.Hash, At: at.Format(time.RFC3339Nano), Actor: actor, ActorKind: ledger.KindAgent,
			Operation: op, Subject: x.tagged, Station: station, Epoch: 2, Evidence: string(raw)}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
		prev = factory.Head{Seq: e.Sequence, Hash: e.Hash}
		return e.Sequence
	}
	present := add("claude", factory.OpPresent, "backlog", map[string]any{"epoch": 2, "revision": itemRevision, "base": itemBase})
	add("satelle", factory.OpGateResult, "backlog", factory.CheckResult{Gate: "review", Kind: "judge", Mode: kernel.Enforce, Result: "reject",
		Revision: itemRevision, Base: itemBase, Presented: present, Round: 1,
		Reviews: []factory.ReviewAttempt{{Agent: "gemini", Family: "google", Result: "reject",
			Findings: []factory.Finding{{ID: "R1", Text: "the pills are missing", Scope: "in-scope"}}}}})
	add("satelle", factory.OpReturn, "backlog", map[string]any{"from": "backlog", "to": "backlog", "round": 1})
	it := s.Items[x.tagged]
	it.Rejections = map[string]int{"backlog": 1}
	it.Lease = &factory.Lease{Owner: "claude", Epoch: 2, Until: time.Now().Add(time.Hour).UnixMilli(), Session: "sess-9"}
	s.Sequence = prev.Seq
	if err := factory.NewFileStore(data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	return x
}

func TestOneFilterBoxTakesKeyValueTermsShownAsRemovableChipsAC1(t *testing.T) {
	x := reworkedVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	state := e.listJSON("q=reworked", bobS).Rows[0].State
	filter := "state:" + state + " station:backlog member:self tag:web order:id"
	resp, body := e.get(storiesPath+"?f="+url.QueryEscape(filter), nil, bobS)
	if resp.StatusCode != 200 || !strings.Contains(body, x.tagged) || strings.Contains(body, x.plain) {
		t.Fatalf("AC1: the filter box's terms do not filter the list: %s\n%s", resp.Status, body)
	}
	page := html.UnescapeString(body)
	if strings.Count(page, "<input") != 1 || !strings.Contains(page, `<input type="search" name="f" value="`+filter+`"`) {
		t.Errorf("AC1: the page does not have one filter box holding its terms:\n%s", body)
	}
	rest := "member=self&sort=id&state=" + state + "&station=backlog"
	for term, href := range map[string]string{
		"state:" + state:  "member=self&sort=id&station=backlog&tag=web",
		"station:backlog": "member=self&sort=id&state=" + state + "&tag=web",
		"member:self":     "sort=id&state=" + state + "&station=backlog&tag=web",
		"tag:web":         rest,
		"order:id":        "member=self&state=" + state + "&station=backlog&tag=web",
	} {
		chip := `<a class="term" href="` + storiesPath + "?" + href + `" title="remove ` + term + `">` + term + ` <span aria-hidden="true">×</span></a>`
		if !strings.Contains(page, chip) {
			t.Errorf("AC1: no chip removing %q (%s):\n%s", term, chip, body)
		}
	}
	if !strings.Contains(page, `<span class="count">1 / 1</span>`) {
		t.Errorf("AC1: the box does not count the stories shown of those matching:\n%s", body)
	}
	byBox, byParams := e.listJSON("f="+url.QueryEscape("tag:web reworked order:updated"), bobS), e.listJSON("tag=web&q=reworked", bobS)
	if !reflect.DeepEqual(byBox.Rows, byParams.Rows) || len(byBox.Rows) != 1 {
		t.Errorf("AC1: the box's terms and the query parameters list differently:\n%+v\n%+v", byBox.Rows, byParams.Rows)
	}
}

func TestTagsAreChipsUnderTheTitleAC2(t *testing.T) {
	x := reworkedVolume(t)
	e := newEnv(t, x.data, nil)
	_, body := e.get(storiesPath+"?sort=id", nil, e.session(bob))
	page := html.UnescapeString(body)
	want := `Tagged and reworked<br><span class="tags"><a class="tag" href="` + storiesPath + `?sort=id&tag=web">web</a><a class="tag" href="` + storiesPath + `?sort=id&tag=cli">cli</a></span></td>`
	if !strings.Contains(page, want) {
		t.Errorf("AC2: the tags are not chips under the title:\n%s", body)
	}
	if !strings.Contains(page, `Plain story</td>`) {
		t.Errorf("AC2: an untagged story shows tags:\n%s", body)
	}
}

func TestProgressPillsCountVisitsAndMarkRejectionsAC3(t *testing.T) {
	x := reworkedVolume(t)
	e := newEnv(t, x.data, nil)
	_, body := e.get(storiesPath+"?q=reworked", nil, e.session(bob))
	want := `<td class="pills"><span class="pill current" title="backlog: 2 visits, 1 rejections">backlog <b>2</b> <span class="rejected">✗1</span></span></td>`
	if !strings.Contains(html.UnescapeString(body), want) {
		t.Errorf("AC3: the progress is not one pill per station with its visits and rejection:\n%s", body)
	}
}

func TestStateBadgeAndColumnsWithMemberAndWhoOnTheStoryPageAC4(t *testing.T) {
	x := reworkedVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	row := e.listJSON("q=reworked", bobS).Rows[0]
	_, body := e.get(storiesPath+"?q=reworked", nil, bobS)
	if !strings.Contains(body, `<thead><tr><th>ID</th><th class="wrap">Title</th><th>State</th><th>Progress</th><th class="num">Updated</th></tr></thead>`) {
		t.Errorf("AC4: the columns are not ID, Title, State, Progress and Updated:\n%s", body)
	}
	if !strings.Contains(body, `<td><span class="badge tone-running">`+row.State+`</span></td>`) || row.State != "running" {
		t.Errorf("AC4: the state %q is not a coloured badge:\n%s", row.State, body)
	}
	if !strings.Contains(body, `<time datetime="`+row.Activity+`">`) {
		t.Errorf("AC4: the row does not show when it was updated:\n%s", body)
	}
	for _, gone := range []string{"<th>Member</th>", "<th>Who</th>", "claude"} {
		if strings.Contains(body, gone) {
			t.Errorf("AC4: the list still shows %q:\n%s", gone, body)
		}
	}
	_, item := e.get(itemPath(x.tagged), nil, bobS)
	for _, want := range []string{`<tr><th>Member</th><td>self</td></tr>`, `<tr><th>Who</th><td>claude (session sess-9)</td></tr>`,
		`<tr><th>State</th><td><span class="badge tone-running">running</span></td></tr>`} {
		if !strings.Contains(item, want) {
			t.Errorf("AC4: the story page lacks %q:\n%s", want, item)
		}
	}
}

func TestStoryPageShowsReviewRoundsAndTheRouteTakenWithTimesAC5(t *testing.T) {
	x := reworkedVolume(t)
	e := newEnv(t, x.data, nil)
	_, body := e.get(itemPath(x.tagged), nil, e.session(bob))
	page := html.UnescapeString(body)
	for _, want := range []string{
		"<h2>Review rounds</h2>",
		"at backlog, round 1</h3>",
		`reviewer gemini (google): <strong>reject</strong>`,
		`<li><strong>R1</strong> [in-scope] the pills are missing</li>`,
		"<h2>Route taken</h2>",
		`</td><td>item.place</td><td>backlog</td><td>bob</td></tr>`,
		`<td class="num">2026-12-20T09:00:03Z</td><td>item.return</td><td>backlog</td><td>satelle</td></tr>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("AC5: the story page lacks %q:\n%s", want, body)
		}
	}
}
