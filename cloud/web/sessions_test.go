package web_test

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	sessions        = "/f/north/sessions"
	mayMissSessions = "may miss some: a command inside a script is not seen, and neither is a machine without Satelle"
)

func record(id string, started time.Time, with ...func(*cloud.SessionRecord)) cloud.SessionRecord {
	s := cloud.SessionRecord{ID: id, Program: "quill", Started: started, Last: started.Add(time.Minute), Until: time.Now().Add(24 * time.Hour).Truncate(time.Second)}
	for _, one := range with {
		one(&s)
	}
	return s
}

func changed(s *cloud.SessionRecord) {
	s.Changes = append(s.Changes, cloud.SessionChange{Kind: "push", Count: 3, Last: s.Started})
}

func namesOne(s *cloud.SessionRecord) { s.Named = append(s.Named, "sto_1") }

func (f *factory) gives(records ...cloud.SessionRecord) {
	f.t.Helper()
	var b cloud.Beat
	for _, s := range records {
		raw, err := json.Marshal(s)
		f.must(err)
		b.Sessions = append(b.Sessions, raw)
	}
	n, err := f.at.Beat(f.t.Context(), f.name, b)
	f.must(err)
	if len(n.Sessions) != len(records) || slices.ContainsFunc(n.Sessions, func(a cloud.SessionAnswer) bool { return !a.Kept || a.ID != records[a.N].ID }) {
		f.t.Fatalf("of %d records the hub keeps %+v", len(records), n.Sessions)
	}
}

func listed(t *testing.T, at client.SignIn, factory, after string) (list cloud.SessionList) {
	t.Helper()
	r := asksWith(http.MethodGet, at.Hub+cloud.SessionsPath+"?"+url.Values{"factory": {factory}, "after": {after}}.Encode(), "", "Authorization", "Bearer "+at.Token)
	answer, err := http.DefaultClient.Do(r.WithContext(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	if err := json.NewDecoder(answer.Body).Decode(&list); err != nil || answer.StatusCode != http.StatusOK {
		t.Fatalf("the list of sessions is answered %d: %v", answer.StatusCode, err)
	}
	return list
}

func sessionsOn(body string) (ids []string, older string) {
	for _, m := range regexp.MustCompile(`<tr class="row"><td class="text"><span data-id="([^"]+)">`).FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	if m := regexp.MustCompile(`<a href="([^"]+)">Older</a>`).FindStringSubmatch(body); m != nil {
		older = html.UnescapeString(m[1])
	}
	return ids, older
}

func TestASessionThatAMachineSendsStandsOnThePageAndInTheListOfAMachine(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	page := c.server + sessions
	if empty := c.browser.Open(page); empty.Status != http.StatusOK || !strings.Contains(empty.Body, "No session has been recorded yet.") {
		t.Errorf("without a record the page answers %d:\n%s", empty.Status, empty.Body)
	}
	at := func(hour int) time.Time { return time.Date(2026, 12, 29, hour, 30, 0, 0, time.UTC) }
	given := cloud.SessionRecord{ID: "ses-<b>", Program: "quill 7", Started: at(8), Last: at(11), Ended: at(12), Named: []string{"sto_1", "req_2"},
		Changes: []cloud.SessionChange{{Kind: "push", Count: 41, Last: at(9)}, {Kind: "merge & apply", Count: 2, Last: at(10)}}, Log: "/home/ann/logs/one.jsonl", Fingerprint: "sha256:0a1b", Until: time.Date(2126, 1, 2, 3, 4, 0, 0, time.UTC)}
	c.factory.gives(given)
	body := c.browser.Open(page).Body
	for _, want := range []string{"ses-&lt;b&gt;", "quill 7 on nut", "<br>ann<", "2026-12-29 08:30 UTC", "2026-12-29 11:30 UTC", "2026-12-29 12:30 UTC", "2126-01-02 03:04 UTC", `<a href="/f/north/stories/sto_1">sto_1</a>, <a href="/f/north/stories/req_2">req_2</a>`,
		"push: 41, last", "2026-12-29 09:30 UTC", "merge &amp; apply: 2, last", "2026-12-29 10:30 UTC", given.Log, given.Fingerprint, mayMissSessions, "<h1>Sessions</h1>"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not show %q:\n%s", want, body)
		}
	}
	got, want := encoded(t, listed(t, c.factory.at, "north", "")), encoded(t, cloud.SessionList{Sessions: []cloud.Session{{SessionRecord: given, Machine: "nut", Person: "ann"}}})
	if got != want {
		t.Errorf("a machine reads\n%s\nand not\n%s", got, want)
	}
}

func TestThePageOfSessionsListsFirstThoseThatChangedSomethingAndNamedNothing(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	began := time.Now().Add(-10 * time.Hour).Truncate(time.Second)
	var all []cloud.SessionRecord
	var first, then []string
	for i := range 205 {
		id, with := fmt.Sprintf("ses-%03d", i), []func(*cloud.SessionRecord){}
		if i%5 < 3 {
			with = append(with, changed)
		}
		if i%5 > 1 {
			with = append(with, namesOne)
		}
		if i%5 < 2 {
			first = append(first, id)
		} else {
			then = append(then, id)
		}
		all = append(all, record(id, began.Add(time.Duration(i/2)*time.Minute), with...))
	}
	c.factory.gives(all...)
	started := map[string]time.Time{}
	for _, s := range all {
		started[s.ID] = s.Started
	}
	var shown []string
	path, after := sessions, ""
	for n, size := range []int{100, 100, 5} {
		ids, older := sessionsOn(c.browser.Open(c.server + path).Body)
		if len(ids) != size || (older == "") != (n == 2) {
			t.Fatalf("page %d has %d sessions, and leads on to %q", n+1, len(ids), older)
		}
		list := listed(t, c.factory.at, "north", after)
		var told []string
		for _, s := range list.Sessions {
			told = append(told, s.ID)
		}
		if !slices.Equal(told, ids) || (list.Next == "") != (n == 2) {
			t.Errorf("on page %d a machine reads\n%v\nand the page shows\n%v", n+1, told, ids)
		}
		shown, path, after = append(shown, ids...), older, list.Next
	}
	for part, want := range map[string][]string{"that changed something and named nothing": first, "of the others": then} {
		got := shown[:len(first)]
		if part == "of the others" {
			got = shown[len(first):]
		}
		if !slices.IsSortedFunc(got, func(a, b string) int { return started[b].Compare(started[a]) }) {
			t.Errorf("the sessions %s are not the newest first: %v", part, got)
		}
		if got = slices.Sorted(slices.Values(got)); !slices.Equal(got, want) {
			t.Errorf("the sessions %s are %v, and not %v", part, got, want)
		}
	}
	if got := c.browser.Open(c.server + sessions + "?after=x"); got.Status != http.StatusNotFound {
		t.Errorf("a place that is none answers %d", got.Status)
	}
}

func TestARecordWhoseTimeIsOverIsShownNowhereAndDeleted(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	s.Still = true
	hub := s.StartHub().URL
	c := counterAt(t, s, s.StartServer(cloudtest.Ann, hub).URL, hub)
	head := func() cloud.Head {
		t.Helper()
		head, err := c.factory.at.Head(t.Context(), "north")
		c.factory.must(err)
		return head
	}
	before := head()
	began := time.Now().Add(-time.Hour)
	c.factory.gives(record("ses-over", began, func(s *cloud.SessionRecord) { s.Until = time.Now().Add(-time.Second) }), record("ses-stays", began))
	stored := func() string {
		return (&large{Stage: c.Stage, t: t}).one("SELECT coalesce(string_agg(record->>'id', ' ' ORDER BY record->>'id'), '') FROM cloud.session_records")
	}
	if got := stored(); got != "ses-over ses-stays" {
		t.Fatalf("the records %q are stored", got)
	}
	shown := func() {
		t.Helper()
		if ids, _ := sessionsOn(c.browser.Open(c.server + sessions).Body); !slices.Equal(ids, []string{"ses-stays"}) {
			t.Errorf("the page shows %v", ids)
		}
		if list := listed(t, c.factory.at, "north", ""); len(list.Sessions) != 1 || list.Sessions[0].ID != "ses-stays" {
			t.Errorf("a machine reads %+v", list.Sessions)
		}
	}
	shown()
	c.Still = false
	c.StartServer(cloudtest.Ann, hub)
	testutil.Until(t, 10*time.Millisecond, "the record whose time is over is deleted", func() bool { return stored() == "ses-stays" }, stored)
	shown()
	if after := head(); after != before {
		t.Errorf("the ledger ends at %+v, and not at %+v", after, before)
	}
}

func TestRecordsThatArriveMakeNoOpenPageFetchItselfAgain(t *testing.T) {
	t.Parallel()
	c := newCounter(t)
	l := &large{Stage: c.Stage, t: t, server: c.server, browser: c.browser}
	c.factory.gives()
	paths := []string{"/f/north/changes", "/f/north/changes?all=1", "/f/north/changes?less=1", "/f/changes"}
	marks := func() (all []string) {
		for _, path := range paths {
			all = append(all, markOf(t, l.fetch(path, "")))
		}
		return all
	}
	looks := func() float64 { return l.metric("satelle_database_statements_total", "look") }
	before, seen := marks(), looks()
	sent := 0
	testutil.Until(t, 200*time.Millisecond, "the server has looked at the factory and at the list again", func() bool {
		sent++
		c.factory.gives(record(fmt.Sprint("ses-", sent), time.Now().Add(-time.Minute), changed))
		for i, mark := range marks() {
			if mark != before[i] {
				t.Errorf("after %d records the mark of %s is %s, and was %s", sent, paths[i], mark, before[i])
			}
		}
		return t.Failed() || looks() >= seen+8
	}, l.metrics)
	if ids, _ := sessionsOn(c.browser.Open(c.server + sessions).Body); len(ids) != min(sent, 100) {
		t.Errorf("of %d records the page shows %d", sent, len(ids))
	}
}

func TestThePageOfSessionsReadsAtMost200RowsAmong540000Records(t *testing.T) {
	t.Parallel()
	const all, unnamed, route = 540_000, 150, "GET /f/{factory}/sessions"
	l := largeOf(t, grown(t, 4, 10, 100, time.Now()))
	cloudtest.Exec(t, l.Owner, fmt.Sprintf(`INSERT INTO cloud.session_records (factory, key, unnamed, started, last, until, machine, record)
		SELECT 1, sha256(i::text::bytea), i < %d, at, at + interval '20 minutes', at + interval '30 days', 'machine-' || i %% 120, json_build_object('id', gen_random_uuid(), 'program', 'quill', 'started', at, 'last', at + interval '20 minutes', 'ended', at + interval '21 minutes',
			'named', CASE WHEN i < %[1]d THEN '[]'::json ELSE '["sto_00000001","sto_00000002"]' END, 'changes', json_build_array(json_build_object('kind', 'push', 'count', 3, 'last', at), json_build_object('kind', 'merge', 'count', 1, 'last', at)),
			'log', '/home/ann/.quill/projects/a-folder-of-the-desk/' || gen_random_uuid() || '.jsonl', 'fingerprint', encode(sha256(i::text::bytea), 'hex'), 'until', at + interval '30 days', 'person', 'ann')
		FROM generate_series(0, %d) i CROSS JOIN LATERAL (SELECT now() + interval '30 seconds' - i * interval '30 days' / %d AS at) a`, unnamed, all+18, all), "VACUUM ANALYZE cloud.session_records")
	t.Logf("%d records take %s, and %s of it are indexes", all, l.one("SELECT pg_size_pretty(pg_total_relation_size('cloud.session_records'))"), l.one("SELECT pg_size_pretty(pg_indexes_size('cloud.session_records'))"))
	opens := func(name, path string, least int) (older string) {
		t.Helper()
		var got cost
		touched := l.touches(func(*relay) { got = l.ask(path, route, "") })["session_records"]
		ids, older := sessionsOn(got.body)
		t.Logf("the page %s takes %d statements and reads %d rows of records", name, got.statements, touched)
		if len(ids) < least || got.statements == 0 || got.statements > 10 || touched < int64(len(ids)) || touched > 200 {
			t.Errorf("the page %s shows %d sessions, takes %d statements and reads %d rows of records", name, len(ids), got.statements, touched)
		}
		return older
	}
	older := opens("that comes first", sessions, 100)
	older = opens("that crosses the parts", older, 100)
	at, err := url.Parse(older)
	if err != nil {
		t.Fatal(err)
	}
	place := strings.Split(at.Query().Get("after"), ".")
	place[1] = fmt.Sprint(time.Now().Add(-30*24*time.Hour + 4*time.Minute).UnixMicro())
	if older = opens("that comes last", sessions+"?after="+strings.Join(place, "."), 40); older != "" {
		t.Errorf("the last page leads on to %s", older)
	}
}
