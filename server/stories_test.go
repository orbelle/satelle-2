package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/ledger"
)

const storiesPath = "/f/satelle-2-factory/stories"

type listPage struct {
	frame.Page
	Stale string `json:"stale"`
}

func raiseFiles(t *testing.T, data string, files ...factory.StoryFile) []string {
	t.Helper()
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, st := range files {
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	return ids
}

func (e *env) listJSON(query string, cookies ...*http.Cookie) listPage {
	e.t.Helper()
	resp, body := e.get(storiesPath+"?format=json&"+query, nil, cookies...)
	var p listPage
	if resp.StatusCode != 200 || json.Unmarshal([]byte(body), &p) != nil {
		e.t.Fatalf("story list %s: %s\n%s", query, resp.Status, body)
	}
	return p
}

func rowIDs(rows []frame.Row) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func labelledVolume(t *testing.T) (string, []string) {
	t.Helper()
	data := appliedVolume(t)
	ids := raiseFiles(t, data,
		factory.StoryFile{Title: "Fix the login page", Tags: []string{"web", "cli"}, Category: "feature"},
		factory.StoryFile{Title: "Ledger speed", Tags: []string{"cli"}, Category: "fix"},
		factory.StoryFile{Title: "Web chips", Tags: []string{"web"}, Category: "feature"})
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Park("bob", ids[2], "later"); err != nil {
		t.Fatal(err)
	}
	return data, ids
}

func TestStoryListJSONIsFrameListAC1(t *testing.T) {
	data, _ := labelledVolume(t)
	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "tag=web", "tag=cli&category=fix", "state=parked", "sort=id&limit=2", "q=web&sort=raised", "mine=1"} {
		v, _ := url.ParseQuery(query)
		q, err := frame.ParseQuery(v, "bob")
		if err != nil {
			t.Fatal(err)
		}
		want, err := frame.List(s, q, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		got := e.listJSON(query, bobS)
		gotRows, _ := json.Marshal(got.Rows)
		wantRows, _ := json.Marshal(want.Rows)
		if !bytes.Equal(gotRows, wantRows) || got.Next != want.Next || !slices.Equal(got.Counts, want.Counts) {
			t.Errorf("AC1 %q: the web's rows are not frame.List's:\n%s\n%s", query, gotRows, wantRows)
		}
	}
}

func TestStoryListFiltersInTheQueryStringAC2AC4AC7(t *testing.T) {
	data, ids := labelledVolume(t)
	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	resp, body := e.get(storiesPath+"?tag=web&category=feature", nil, bobS)
	if resp.StatusCode != 200 {
		t.Fatalf("%s\n%s", resp.Status, body)
	}
	if !strings.Contains(body, ids[0]) || !strings.Contains(body, ids[2]) || strings.Contains(body, ids[1]) {
		t.Errorf("AC2: tag=web&category=feature does not show only its stories:\n%s", body)
	}
	page := html.UnescapeString(body)
	for _, want := range []string{`name="category" value="feature"`, `<label>Tag <input name="tag" value="web"></label>`} {
		if !strings.Contains(page, want) {
			t.Errorf("AC2: the filter form does not keep %q:\n%s", want, body)
		}
	}
	for _, want := range []string{
		storiesPath + "?category=feature&state=queued&tag=web\">queued 1</a>",
		storiesPath + "?category=feature&state=parked&tag=web\">parked 1</a>",
		storiesPath + "?category=feature&state=running&tag=web\">running 0</a>",
		storiesPath + "?category=feature&tag=web\" aria-current=\"true\">all 2</a>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("AC4: no chip %q:\n%s", want, body)
		}
	}
	resp, body = e.get(storiesPath+"?category=feature&state=parked&tag=web", nil, bobS)
	if resp.StatusCode != 200 || !strings.Contains(body, ids[2]) || strings.Contains(body, ids[0]) {
		t.Errorf("AC4: the parked chip does not set the state filter:\n%s", body)
	}
	_, body = e.get(storiesPath+"?q=login", nil, bobS)
	row := fmt.Sprintf(`<tr><td><a href="%s/%s">%s</a></td><td class="wrap">Fix the login page</td><td>self</td><td>queued</td><td>backlog</td><td class="num">1/2</td><td class="num">r0/0</td><td><span class="empty">-</span></td><td class="num">`, storiesPath, ids[0], ids[0])
	if !strings.Contains(body, row) {
		t.Errorf("AC7: the row lacks id (linked), title, member, state, station, progress, round and rejections or who:\n%s", body)
	}
	p := e.listJSON("q=login", bobS)
	if len(p.Rows) != 1 || p.Rows[0].Activity == "" || !strings.Contains(body, p.Rows[0].Activity) {
		t.Errorf("AC7: the row lacks its last activity: %+v\n%s", p.Rows, body)
	}
	_, body = e.get(storiesPath+"?category=feature&tag=", nil, bobS)
	if !strings.Contains(body, ids[0]) || !strings.Contains(body, ids[2]) {
		t.Errorf("AC2: an empty tag field from the form filtered the list:\n%s", body)
	}
	if !strings.Contains(body, `<label>Tag <input name="tag" value=""></label>`) {
		t.Errorf("AC2: the filter form has no tag field to set:\n%s", body)
	}
	_, body = e.get(storiesPath, nil, bobS)
	if !strings.Contains(html.UnescapeString(body), storiesPath+`" aria-current="true">activity</a>`) {
		t.Errorf("AC5: the default sort is not marked as the current sort:\n%s", body)
	}
	resp, body = e.get(storiesPath+"?state=approval", nil, bobS)
	if resp.StatusCode != 400 || !strings.Contains(body, strings.Join(frame.States, ", ")) {
		t.Errorf("AC3: ?state=approval: %s %s", resp.Status, body)
	}
}

func TestStoryListPagesByCursorAC6(t *testing.T) {
	data := appliedVolume(t)
	var titles []string
	for i := range 7 {
		titles = append(titles, fmt.Sprintf("story %d", i))
	}
	raise(t, data, titles...)
	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	resp, body := e.get(storiesPath+"?limit=201", nil, bobS)
	if resp.StatusCode != 400 || !strings.Contains(body, "limit must be 1 to 200") {
		t.Errorf("AC6: limit 201: %s %s", resp.Status, body)
	}
	_, body = e.get(storiesPath+"?limit=3&sort=id", nil, bobS)
	p := e.listJSON("limit=3&sort=id", bobS)
	if len(p.Rows) != 3 || p.Next == "" || !strings.Contains(html.UnescapeString(body), storiesPath+"?cursor="+p.Next+"&limit=3&sort=id\" rel=\"next\"") {
		t.Fatalf("AC6: the first page does not link the next by its cursor (%d rows, next %q):\n%s", len(p.Rows), p.Next, body)
	}
	seen := rowIDs(p.Rows)
	for p.Next != "" {
		raise(t, data, fmt.Sprintf("added after %d rows", len(seen)))
		p = e.listJSON("limit=3&sort=id&cursor="+url.QueryEscape(p.Next), bobS)
		seen = append(seen, rowIDs(p.Rows)...)
	}
	if len(seen) != 7 || len(slices.Compact(slices.Sorted(slices.Values(seen)))) != 7 {
		t.Errorf("AC6: paged %v, want the 7 stories that existed, each once", seen)
	}
	resp, _ = e.get(storiesPath+"?cursor=forged", nil, bobS)
	if resp.StatusCode != 400 {
		t.Errorf("AC6: a forged cursor: %s", resp.Status)
	}
}

func TestAppendFromAnotherProcess(t *testing.T) {
	data := os.Getenv("SATELLE_TEST_APPEND_TO")
	if data == "" {
		return
	}
	raise(t, data, "appended by another process")
}

func appendFromAnotherProcess(t *testing.T, data string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestAppendFromAnotherProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "SATELLE_TEST_APPEND_TO="+data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("another process: %v\n%s", err, out)
	}
}

func TestCachedVerifiedSnapshotAC8(t *testing.T) {
	data, _ := labelledVolume(t)
	e := newEnv(t, data, nil)
	bobS := e.session(bob)
	view := factory.View(&factory.Factory{Dir: data})
	before := e.listJSON("", bobS)
	loads, own := view.Loads(), view.Own()
	for range 5 {
		e.listJSON("tag=web", bobS)
		e.get("/f/satelle-2-factory", nil, bobS)
	}
	if view.Loads() != loads {
		t.Errorf("AC8: steady-state reads read state.json %d times", view.Loads()-loads)
	}
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.NewStory("bob", factory.StoryFile{Title: "written by this server's process"}); err != nil {
		t.Fatal(err)
	}
	after := e.listJSON("", bobS)
	if view.Loads() != loads || view.Own() != own+1 || after.Total != before.Total+1 || after.Seq <= before.Seq {
		t.Errorf("AC8: an own write was not taken from its appended events (loads %d, own %d, total %d after %d)",
			view.Loads()-loads, view.Own()-own, after.Total, before.Total)
	}

	appendFromAnotherProcess(t, data)
	external := e.listJSON("", bobS)
	if view.Loads() != loads+1 || external.Total != after.Total+1 || external.Stale != "" {
		t.Errorf("AC8: another process's append was not read and verified whole (loads %d, total %d after %d, stale %q)",
			view.Loads()-loads, external.Total, after.Total, external.Stale)
	}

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
	events := doc["Events"].([]any)
	events[2].(map[string]any)["Evidence"] = `{"edited":"on disk"}`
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
	stale := e.listJSON("", bobS)
	if stale.Stale == "" || !strings.Contains(stale.Stale, "event 3") || stale.Seq != external.Seq || stale.Total != external.Total {
		t.Errorf("AC8: an edited historical event was served as verified: stale %q at %d (verified %d)", stale.Stale, stale.Seq, external.Seq)
	}
	_, body := e.get(storiesPath, nil, bobS)
	if !strings.Contains(body, "Stale: the ledger on disk did not verify") {
		t.Errorf("AC8: the page does not mark the snapshot stale:\n%s", body)
	}
	if resp, _ := e.get("/f/satelle-2-factory", nil, bobS); resp.StatusCode != 503 {
		t.Errorf("AC8: the home page served an unverified ledger: %s", resp.Status)
	}
	if s, err := view.Verified(); s == nil || err == nil || s.Sequence != external.Seq {
		t.Errorf("AC8: the view does not keep the last verified snapshot with its fault: %v", err)
	}
	if err := os.WriteFile(path+".edit", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".edit", path); err != nil {
		t.Fatal(err)
	}
	if again := e.listJSON("", bobS); again.Stale != "" || again.Seq != external.Seq {
		t.Errorf("AC8: the restored ledger is still stale: %q", again.Stale)
	}
}

func fixtureLedger(t *testing.T, data string, stories, events int) {
	t.Helper()
	raise(t, data, "template")
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var template *factory.Item
	for _, it := range s.Items {
		if it.Kind == factory.StoryKind {
			template = it
		}
	}
	head := factory.HeadOf(s.Events)
	prev := head
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	add := func(op, subject, station string) {
		at = at.Add(time.Second)
		e := ledger.Event{Sequence: prev.Seq + 1, Prev: prev.Hash, At: at.Format(time.RFC3339Nano), Actor: "bob", ActorKind: ledger.KindPerson,
			Operation: op, Subject: subject, Station: station, Evidence: "{}"}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
		prev = factory.Head{Seq: e.Sequence, Hash: e.Hash}
	}
	per := events / stories
	members, categories, tags := []string{"self", "satelle-2"}, []string{"feature", "fix", "chore"}, []string{"web", "cli", "ledger", "tui"}
	for i := range stories {
		it := *template
		it.ID = fmt.Sprintf("sto_%08x", 0x10000000+i)
		it.Fields = map[string]string{"title": fmt.Sprintf("Fixture story %d about %s", i, tags[i%len(tags)])}
		it.Member, it.Category, it.Tags = members[i%len(members)], categories[i%len(categories)], []string{tags[i%len(tags)]}
		switch i % 5 {
		case 0:
			it.Done, it.Station = true, "done"
		case 1:
			it.Hold = &factory.Hold{Station: "backlog", Obligation: factory.Parked, Evidence: "later"}
		}
		s.Items[it.ID] = &it
		add("story.new", it.ID, "")
		for range per - 1 {
			add("item.touch", it.ID, it.Station)
		}
	}
	s.Sequence = prev.Seq
	if err := factory.NewFileStore(data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
}

func TestStoryListAtTenThousandStoriesAC9(t *testing.T) {
	data := appliedVolume(t)
	fixtureLedger(t, data, 10_000, 100_000)
	began := time.Now()
	e := newEnv(t, data, nil)
	startup := time.Since(began)
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	bobS := e.session(bob)
	timed := func(query string) (time.Duration, string) {
		start := time.Now()
		resp, body := e.get(storiesPath+query, nil, bobS)
		took := time.Since(start)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %s", query, resp.Status)
		}
		return took, body
	}
	first, body := timed("")
	if !strings.Contains(body, "rel=\"next\"") || strings.Count(body, "<tr><td><a href=") != frame.DefaultLimit {
		t.Errorf("AC9: the first page does not show %d rows and a next link", frame.DefaultLimit)
	}
	filtered, body := timed("?tag=ledger&state=parked&member=self&q=fixture")
	if !strings.Contains(body, "<tr><td><a href=") {
		t.Errorf("AC9: the filtered page is empty:\n%s", body)
	}
	t.Logf("AC9: 10000 stories, 100000 events: snapshot verified and index built at start in %s; first page %s, filtered page %s; live heap with the snapshot and index %.1f MiB (bounds x%d: the race detector instruments every access when built in)",
		startup.Round(time.Millisecond), first.Round(time.Microsecond), filtered.Round(time.Microsecond), float64(m.HeapAlloc)/(1<<20), raceFactor)
	if startup > 5*time.Second*raceFactor {
		t.Errorf("AC9: start took %s", startup)
	}
	if first > 200*time.Millisecond*raceFactor || filtered > 200*time.Millisecond*raceFactor {
		t.Errorf("AC9: first page %s, filtered page %s", first, filtered)
	}
	if !strings.Contains(e.logs.String(), "story index built in") {
		t.Errorf("AC9: the server did not build the index at start:\n%s", e.logs.String())
	}
}
