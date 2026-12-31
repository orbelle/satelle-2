package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	isRead = "This factory is being read."
	marker = "a-word-of-the-south"
)

type relay struct {
	word []byte
	cuts func()

	mu   sync.Mutex
	sent int
	saw  bool
	said bytes.Buffer
}

type questions relay

func (q *questions) Write(p []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.said.Write(p)
}

func (r *relay) asks() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.said.Reset()
	return r.said.String()
}

func (r *relay) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent += len(p)
	r.saw = r.saw || bytes.Contains(p, r.word)
	return len(p), nil
}

func (r *relay) takes() (sent int, saw bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sent, saw = r.sent, r.saw
	r.sent, r.saw = 0, false
	return sent, saw
}

func (l *large) relayed(word string) *relay {
	l.t.Helper()
	to, err := url.Parse(l.Server)
	if err != nil {
		l.t.Fatal(err)
	}
	at, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		l.t.Fatal(err)
	}
	r, held, ctx := &relay{word: []byte(word)}, sync.WaitGroup{}, l.t.Context()
	ctx, cut := context.WithCancel(ctx)
	r.cuts = func() {
		cut()
		at.Close()
		held.Wait()
	}
	l.t.Cleanup(r.cuts)
	held.Go(func() {
		for {
			from, err := at.Accept()
			if err != nil {
				return
			}
			database, err := net.Dial("tcp", to.Host)
			if err != nil {
				from.Close()
				continue
			}
			ends := func() {
				from.Close()
				database.Close()
			}
			unwatched := context.AfterFunc(ctx, ends)
			held.Go(func() {
				io.Copy(io.MultiWriter(database, (*questions)(r)), from)
				ends()
			})
			held.Go(func() {
				io.Copy(io.MultiWriter(r, from), database)
				ends()
				unwatched()
			})
		}
	})
	through := *to
	through.Host = at.Addr().String()
	l.Server = through.String()
	return r
}

func (l *large) sql() *pgx.Conn {
	l.t.Helper()
	conn, err := pgx.Connect(l.t.Context(), l.Owner)
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { conn.Close(l.t.Context()) })
	return conn
}

func (l *large) touches(do func(*relay)) map[string]int64 {
	l.t.Helper()
	conn := l.sql()
	counts := func() map[string]int64 {
		if _, err := conn.Exec(l.t.Context(), "SELECT pg_terminate_backend(pid, 10000) FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()"); err != nil {
			l.t.Fatal(err)
		}
		rows, err := conn.Query(l.t.Context(), `SELECT t.relname, t.seq_tup_read + (SELECT coalesce(sum(i.idx_tup_read), 0)::bigint FROM pg_stat_user_indexes i WHERE i.relid = t.relid)
			FROM pg_stat_user_tables t WHERE t.schemaname = 'cloud' AND (t.relname = 'events' OR t.relname LIKE 'state%' OR t.relname LIKE 'live%')`)
		if err != nil {
			l.t.Fatal(err)
		}
		found, name, n := map[string]int64{}, "", int64(0)
		if _, err := pgx.ForEachRow(rows, []any{&name, &n}, func() error { found[name] = n; return nil }); err != nil {
			l.t.Fatal(err)
		}
		return found
	}
	direct, before := l.Server, counts()
	r := l.relayed(marker)
	l.restart()
	do(r)
	r.cuts()
	l.Server = direct
	after := counts()
	for name, n := range before {
		after[name] -= n
	}
	return after
}

type visited struct{ path, route string }

var views = map[string]string{
	"/f/north/process":                                   "GET /f/{factory}/process",
	"/f/north/stories?ended=1":                           "GET /f/{factory}/stories",
	"/f/north/stories/sto_e0000001":                      "GET /f/{factory}/stories/{item}",
	"/f/north/status":                                    "GET /f/{factory}/status",
	"/f/north/agents":                                    "GET /f/{factory}/agents",
	"/f/north/workflows":                                 "GET /f/{factory}/workflows",
	"/f/north/epics":                                     "GET /f/{factory}/epics",
	"/f/north/tasks":                                     "GET /f/{factory}/tasks",
	"/f/north/inbox":                                     "GET /f/{factory}/inbox",
	"/f/north/needs?show=all":                            "GET /f/{factory}/needs",
	"/f/north/queues/monday":                             "GET /f/{factory}/queues/{name}",
	"/f/north/epics/epic-0":                              "GET /f/{factory}/epics/{key}",
	"/f/north/workflows/workflow-essay":                  "GET /f/{factory}/workflows/{key}",
	"/f/north/tasks/workflow-press":                      "GET /f/{factory}/tasks/{key}",
	"/f/north/now":                                       "GET /f/{factory}/now",
	"/f/north/machines/machine-900":                      "GET /f/{factory}/machines/{key}",
	"/f/north/agents/agent-scribe":                       "GET /f/{factory}/agents/{key}",
	"/f/north/members":                                   "GET /f/{factory}/members",
	"/f/north/members/member-ann":                        "GET /f/{factory}/members/{key}",
	"/f/north/issues/iss_00000001":                       "GET /f/{factory}/issues/{issue}",
	"/f/north/acts/act_00000000000000000000000000000001": "GET /f/{factory}/acts/{act}",
	"/f/north/needs/STORY/NUMBER":                        "GET /f/{factory}/needs/{item}/{number}",
}

func everyView() map[string]string {
	all := maps.Clone(routes)
	maps.Copy(all, views)
	return all
}

func staffs(t *testing.T, owner string) {
	t.Helper()
	cloudtest.Exec(t, owner, "INSERT INTO cloud.credentials (id, hash, account, machine, signed) OVERRIDING SYSTEM VALUE SELECT 900, 'nut', id, 'nut', 'person' FROM cloud.accounts",
		`INSERT INTO cloud.hosts (factory, host, seen, serves, offer, agents) SELECT id, 900, clock_timestamp() + interval '1 hour', clock_timestamp() + interval '1 hour', '{"items":1}', '[{"name":"scribe","program":"quill","model":"goose","state":"working"}]' FROM cloud.factories`,
		"INSERT INTO cloud.issues (factory, id, key, kind, place, words, level, ended) SELECT id, 'iss_00000001', 'issue-room', 'room', 'desk', 'short of room', 1, clock_timestamp() FROM cloud.factories",
		`INSERT INTO cloud.acts (factory, id, account, principal, subject, act, back) SELECT id, 'act_00000000000000000000000000000001', account, 'ann', 'sto_e0000001', '{"what":"move","about":"sto_e0000001","to":"binned"}', clock_timestamp() FROM cloud.factories`)
}

func (l *large) every(factory string) map[string]visited {
	l.t.Helper()
	all := map[string]visited{}
	for listed, route := range everyView() {
		path := strings.Replace(listed, "/north/", "/"+factory+"/", 1)
		if strings.HasSuffix(path, "/STORY/NUMBER") {
			path = regexp.MustCompile(`/f/` + factory + `/needs/sto_[0-9a-f]+/\d+`).FindString(l.fetch("/f/"+factory+"/needs", "").body)
			if path == "" {
				l.t.Errorf("no question is open in %s", factory)
				continue
			}
		}
		all[listed] = visited{path, route}
	}
	return all
}

func TestEveryPageThatAFactoryLeadsToIsInTheListOfPages(t *testing.T) {
	t.Parallel()
	l := largeOf(t, grown(t, 40, 10, 100, time.Now()))
	staffs(t, l.Owner)
	listed := http.NewServeMux()
	for _, route := range slices.Compact(slices.Sorted(maps.Values(everyView()))) {
		listed.HandleFunc(route, http.NotFound)
	}
	link, shape := regexp.MustCompile(`(?:href|data-item)="([^"#]+)`), regexp.MustCompile(`[0-9a-f]*\d[0-9a-f]*`)
	seen, opened, todo := map[string]bool{}, map[string]int{}, []string{"/f/north/"}
	for _, at := range l.every("north") {
		if got := l.fetch(at.path, ""); !itself(got) {
			t.Errorf("%s of the list of pages answers %d:\n%s", at.path, got.status, got.body)
		}
		todo = append(todo, at.path)
	}
	for ; len(todo) != 0; todo = todo[1:] {
		at, err := url.Parse(todo[0])
		if err != nil {
			t.Fatal(err)
		}
		kind := shape.ReplaceAllString(at.Path, "N") + "?" + strings.Join(slices.Sorted(maps.Keys(at.Query())), "&")
		if seen[todo[0]] || opened[kind] == 3 {
			continue
		}
		seen[todo[0]] = true
		got := l.fetch(todo[0], "")
		if !itself(got) {
			t.Errorf("%s answers %d:\n%s", todo[0], got.status, got.body)
			continue
		}
		opened[kind]++
		if _, route := listed.Handler(httptest.NewRequest(http.MethodGet, at.Path, nil)); route == "" {
			t.Errorf("%s is a page of the factory and is not in the list of pages", todo[0])
		}
		for _, m := range link.FindAllStringSubmatch(got.body, -1) {
			to, err := at.Parse(html.UnescapeString(m[1]))
			if err != nil {
				t.Fatal(err)
			}
			if to.Host == "" && strings.HasPrefix(to.Path, "/f/north/") {
				todo = append(todo, to.RequestURI())
			}
		}
	}
	if t.Logf("%d pages of %d kinds were opened", len(seen), len(opened)); len(opened) < len(views) {
		t.Errorf("only %d kinds of pages were opened: %v", len(opened), opened)
	}
}

func (l *large) beside(name string, events []ledger.Event) {
	l.t.Helper()
	conn := l.sql()
	var id int64
	if err := conn.QueryRow(l.t.Context(), "INSERT INTO cloud.factories (account, name) SELECT id, $1 FROM cloud.accounts RETURNING id", name).Scan(&id); err != nil {
		l.t.Fatal(err)
	}
	cloudtest.Hold(l.t, l.Owner, id, events)
	l.Settle()
	cloudtest.Exec(l.t, l.Owner, "VACUUM ANALYZE")
}

func TestTheMenuReadsNoMoreOfALongerLedgerAndAPageReadsNothingOfAnotherFactory(t *testing.T) {
	t.Parallel()
	now := time.Now()
	marked := func(ended int) (events []ledger.Event) {
		for _, e := range grown(t, ended, 10, 100, now) {
			if e.Evidence = strings.ReplaceAll(e.Evidence, "The text of a story.", "The text is "+marker+"."); e.Operation != engine.OpApplied {
				e.Evidence = strings.ReplaceAll(e.Evidence, "The title of a story", marker)
			}
			events = ledger.Append(events, e)
		}
		return events
	}
	north := grown(t, 100, 10, 100, now)
	const most = 40
	sums := map[string]bool{"GET /f/{factory}/stories": true, "GET /f/{factory}/performance": true, "GET /f/{factory}/performance/{key}": true}
	read, ledgers := map[string]map[string]int64{}, map[string]int64{}
	for _, ended := range []int{40, 400} {
		l := largeOf(t, north)
		l.beside("south", marked(ended))
		staffs(t, l.Owner)
		_, token, _ := granted(t, l.server, l.browser)
		cloudtest.Exec(t, l.Owner, "VACUUM ANALYZE")
		answers := func(what string, status int, body string) {
			t.Helper()
			if status != http.StatusOK || strings.Contains(body, "being read") {
				t.Errorf("%s answers %d:\n%s", what, status, body)
			}
		}
		for what, do := range map[string]func(*relay){
			"the menu":               func(*relay) { got := l.fetch("/f/switch?of=north&at=", ""); answers("the menu", got.status, got.body) },
			"the list of factories":  func(*relay) { got := l.fetch("/f/", ""); answers("the list", got.status, got.body) },
			"the answer to a client": func(*relay) { answers("the answer", http.StatusOK, l.call(token, "factories")) },
		} {
			got := l.touches(do)["events"]
			if was, before := ledgers[what]; got > most || before && got != was {
				t.Errorf("%s reads %d events of the ledgers, and %d with a tenth of the other factory", what, got, was)
			}
			ledgers[what] = got
		}
		direct := l.Server
		r := l.relayed(marker)
		l.restart()
		pages := l.every("north")
		r.cuts()
		l.Server = direct
		delete(pages, "/f/")
		for path, at := range pages {
			got := l.touches(func(r *relay) {
				got := l.fetch(at.path, "")
				answers(path, got.status, got.body)
				if sent, saw := r.takes(); sent == 0 || saw {
					t.Errorf("for %s the database sends %d bytes, and with them the other factory: %t", path, sent, saw)
				}
			})
			was := read[path]
			if more := got["live_items"] - was["live_items"]; was != nil && sums[at.route] && max(more, -more) == openStories {
				t.Logf("%s finds the ended stories by an index that also names the %d open ones of its own factory, or without it", path, openStories)
				got["live_items"] = was["live_items"]
			}
			if was != nil && !maps.Equal(got, was) {
				t.Errorf("%s reads %v, and with a tenth of the other factory %v", path, got, was)
			}
			read[path] = got
		}
		r = l.relayed(marker)
		l.restart()
		if got := l.fetch("/f/south/", ""); !strings.Contains(got.body, marker) {
			t.Errorf("the page of the other factory does not hold the word:\n%s", got.body)
		}
		if _, saw := r.takes(); !saw {
			t.Error("the word is not seen on its way from the database")
		}
		r.cuts()
		l.Server = direct
		l.restart()
		l.empties()
		if got := l.touches(func(*relay) {
			if got := l.fetch("/f/", ""); got.status != http.StatusOK || strings.Count(got.body, isRead) != 2 {
				t.Errorf("the list of factories without live rows answers %d, and not that both are being read:\n%s", got.status, got.body)
			}
		}); got["events"] > 4 {
			t.Errorf("the list of factories without live rows reads %d events of the ledgers", got["events"])
		}
	}
}

func TestAPageCostsWhatItShowsHoweverLongTheLedgerIs(t *testing.T) {
	t.Parallel()
	now := time.Now()
	type spent struct{ rows, bytes int }
	first := map[string]spent{}
	for _, ended := range []int{500, 5000} {
		l := largeOf(t, grown(t, ended, 10, 300, now))
		staffs(t, l.Owner)
		pages, relay := l.every("north"), l.relayed(marker)
		l.restart()
		for path, at := range pages {
			relay.takes()
			var got cost
			sent := math.MaxInt
			for range 5 {
				got = l.ask(at.path, at.route, "")
				again, _ := relay.takes()
				if sent = min(sent, again); !itself(got) || got.rows == 0 {
					t.Errorf("%s answers %d after %d rows:\n%s", path, got.status, got.rows, got.body)
				}
			}
			was, found := first[path]
			if !found {
				first[path] = spent{got.rows, sent}
				continue
			}
			t.Logf("%s reads %d rows and %d bytes, and with a tenth of the ledger %d and %d", path, got.rows, sent, was.rows, was.bytes)
			if float64(got.rows) > 1.2*float64(was.rows) || float64(sent) > 1.2*float64(was.bytes) {
				t.Errorf("%s reads %d rows and %d bytes, and with a tenth of the ledger %d and %d", path, got.rows, sent, was.rows, was.bytes)
			}
		}
	}
}

type copies struct {
	*cloudtest.Stage
	t       *testing.T
	hub     string
	servers []string
	reports []*large
	stops   []func()
	browser *browsertest.Browser
}

func copied(t *testing.T, still bool, versions ...string) *copies {
	t.Helper()
	c := &copies{Stage: cloudtest.New(t), t: t}
	c.hub, c.Still = c.StartHub().URL, still
	for _, version := range versions {
		c.starts(version)
	}
	return c
}

func (c *copies) starts(version string) string {
	c.t.Helper()
	c.Version = version
	server := c.StartServer(cloudtest.Ann, c.hub).URL
	if c.browser == nil {
		c.browser = c.SignIn(server, cloudtest.Ann)
	} else {
		c.browser.SetCookie(server, c.browser.Cookie(c.servers[0], "satelle-session"))
	}
	c.servers, c.reports = append(c.servers, server), append(c.reports, &large{Stage: &cloudtest.Stage{Report: c.Report}, t: c.t})
	c.stops = append(c.stops, c.Stop)
	return server
}

func (c *copies) page(server int, path string) string {
	c.t.Helper()
	page := c.browser.Open(c.servers[server] + path)
	if page.Status != http.StatusOK {
		c.t.Fatalf("copy %d answers %d for %s:\n%s", server, page.Status, path, page.Body)
	}
	return page.Body
}

func TestAnEventThatCannotBeReadIsTakenAndThePagesSayTheyAreBehind(t *testing.T) {
	t.Parallel()
	c := copied(t, false, "")
	at := signedIn(t, c.servers[0], c.hub, c.browser)
	f, south := joined(t, at, "north"), joined(t, at, "south")
	f.story("sto_1", "Ode to rain")
	f.send()
	bad := f.kept[len(f.kept)-1]
	bad.Subject, bad.Evidence = "sto_2", "{"
	f.kept = ledger.Append(f.kept, bad)
	f.send()
	number := len(f.kept)
	next := f.kept[1]
	next.Subject, next.Evidence = "sto_3", strings.Replace(next.Evidence, "Ode to rain", "Sonnet of dust", 1)
	f.kept = ledger.Append(f.kept, next)
	f.send()
	south.story("sto_9", "Ballad")
	south.send()

	since := fmt.Sprintf("is behind since event %d", number)
	if body := c.page(0, "/f/north/"); !strings.Contains(body, "This page "+since) || !strings.Contains(body, `stories">Stories <span class="count">2</span>`) {
		t.Errorf("Active does not go on with the stories that the event is not about, and say from which event on it is behind:\n%s", body)
	}
	if body := c.page(0, "/f/north/stories"); !strings.Contains(body, "This list "+since) || strings.Contains(body, "The menu") || !strings.Contains(body, "Ode to rain") || !strings.Contains(body, "Sonnet of dust") {
		t.Errorf("the list does not show the stories that the event is not about, and from which event on it is behind:\n%s", body)
	}
	if body := c.page(0, "/f/north/stories/sto_1"); !strings.Contains(body, "This page "+since) || !strings.Contains(body, "Ode to rain") {
		t.Errorf("the page of a story does not go on without the event:\n%s", body)
	}
	if body := c.page(0, "/f/south/stories"); !strings.Contains(body, "Ballad") || strings.Contains(body, "is behind") {
		t.Errorf("the other factory is affected:\n%s", body)
	}

	good := f.kept[1]
	good.Subject = "sto_2"
	mended := ledger.Append(ledger.Append(slices.Clone(f.kept[:number-1]), good), next)
	conn := (&large{Stage: c.Stage, t: t}).sql()
	for _, e := range mended[number-1:] {
		text, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(t.Context(), "UPDATE cloud.events SET hash = $1, event = $2 WHERE factory = 1 AND sequence = $3", e.Hash, string(text), int64(e.Sequence)); err != nil {
			t.Fatal(err)
		}
	}
	if body := c.page(0, "/f/north/stories"); !strings.Contains(body, since) {
		t.Errorf("the same program tries the event again:\n%s", body)
	}
	c.starts("v2.9.9")
	body := ""
	testutil.Until(t, 20*time.Millisecond, "a later program goes on", func() bool {
		body = c.page(1, "/f/north/stories")
		return strings.Count(body, "Ode to rain</a>") == 2 && strings.Contains(body, "Sonnet of dust") && !strings.Contains(body, "is behind")
	}, func() string { return body })
}

func TestEveryPageOfAFactorySaysThatItIsBehindAnEventThatCannotBeRead(t *testing.T) {
	t.Parallel()
	l := largeOf(t, grown(t, 40, 10, 100, time.Now()))
	staffs(t, l.Owner)
	before := tileOf(l.fetch("/f/", "").body)
	bad := l.events[len(l.events)-1]
	bad.Evidence = "{"
	l.events = ledger.Append(l.events, bad)
	cloudtest.Hold(t, l.Server, l.id, l.events[len(l.events)-1:])
	pages := l.every("north")
	delete(pages, "/f/")
	for _, at := range pages {
		since := fmt.Sprintf(" is behind since event %d", len(l.events))
		says := "This page" + since
		if at.route == "GET /f/{factory}/stories" {
			says = "This list" + since
		}
		if got := l.fetch(at.path, ""); !itself(got) || !strings.Contains(got.body, says) {
			t.Errorf("%s answers %d and does not say that it is behind:\n%s", at.path, got.status, got.body)
		}
	}
	if tile := tileOf(l.fetch("/f/", "").body); !strings.Contains(tile, "<dt>") || tile != before {
		t.Errorf("the tile of the factory says:\n%s\nand before the event\n%s", tile, before)
	}
}

func tileOf(body string) string {
	return regexp.MustCompile(`(?s)<li class="panel tile">.*?</li>`).FindString(body)
}

func TestAPageThatSaysHowFarItsFactoryIsReadReadsNoEventOfTheLedger(t *testing.T) {
	t.Parallel()
	l := placed(t, grown(t, 600, 10, 100, time.Now()))
	none := fmt.Sprintf("So far 0 of the %d events", len(l.events))
	for _, path := range []string{"", "stories", "machines/schedule-x", "stories?q=12"} {
		got := l.touches(func(*relay) {
			if got := l.fetch("/f/north/"+path, ""); got.status != http.StatusOK || !strings.Contains(got.body, none) {
				t.Errorf("/f/north/%s answers %d, and not how far the factory is read:\n%s", path, got.status, got.body)
			}
		})
		if got["events"] >= 10 {
			t.Errorf("/f/north/%s reads %d rows of the %d events", path, got["events"], len(l.events))
		}
	}
}

func (c *copies) opensAll(server int, factory, when string, shows func(path, body string)) {
	c.t.Helper()
	l := &large{t: c.t, browser: c.browser, server: c.servers[server]}
	var open sync.WaitGroup
	defer open.Wait()
	for _, at := range l.every(factory) {
		open.Go(func() {
			got := l.fetch(at.path, "")
			if !itself(got) {
				c.t.Errorf("%s copy %d answers %d for %s:\n%s", when, server, got.status, at.path, got.body)
				return
			}
			shows(at.path, got.body)
		})
	}
}

func tileFor(factory, body string) string {
	for _, tile := range regexp.MustCompile(`(?s)<li class="panel tile">.*?</li>`).FindAllString(body, -1) {
		if strings.Contains(tile, `href="/f/`+factory+`/"`) {
			return tile
		}
	}
	return ""
}

func (l *large) empties() {
	l.t.Helper()
	for _, table := range []string{"live_values", "live_troubles", "live_strays", "live_sections", "live_events", "live_revisions", "live_schedules", "live_sets", "live_items", "live", "replays"} {
		cloudtest.Exec(l.t, l.Owner, "DELETE FROM cloud."+table)
	}
}

func TestEveryPageAndEveryToolAnswersWithoutTheTablesOfTheOldState(t *testing.T) {
	t.Parallel()
	l := largeOf(t, grown(t, 40, 10, 100, time.Now()))
	staffs(t, l.Owner)
	withoutOldState(t, l.Owner)
	l.restart()
	for path, at := range l.every("north") {
		if got := l.fetch(at.path, ""); !itself(got) || strings.Contains(got.body, "behind") {
			t.Errorf("%s answers %d:\n%s", path, got.status, got.body)
		}
	}
	a := l.asker()
	for tool := range callsOf {
		l.call(a.token, tool)
	}
	a.asClient(`"services":{}`)
	for _, name := range query.Names() {
		parts := `"` + name + `":{}`
		if name == "work" {
			parts = `"work":{"where":{"id":"sto_00000000"}}`
		}
		if said, err := a.asMachine(parts); err != nil && !strings.Contains(err.Error(), "does not answer "+name) || err == nil && said[name].Rows == nil {
			t.Errorf("a machine that asks for %s gets %v: %v", name, said, err)
		}
		if said := a.asClient(parts)[name]; said.Rows == nil {
			t.Errorf("an AI client that asks for %s gets %+v", name, said)
		}
	}
}

func withoutOldState(t *testing.T, owner string) {
	t.Helper()
	var tables []string
	if err := cloudtest.Connect(t, owner).QueryRow(t.Context(), "SELECT array_agg('DROP TABLE cloud.' || quote_ident(relname) || ' CASCADE') FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND relkind = 'r' AND (relname IN ('states', 'forms') OR relname LIKE 'state\\_%')").Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if len(tables) < 3 {
		t.Fatalf("the old state has the tables %q", tables)
	}
	cloudtest.Exec(t, owner, tables...)
}

var (
	ofTheLedger = regexp.MustCompile(`cloud\.events`)
	writesRows  = regexp.MustCompile(`(?:INSERT INTO|UPDATE|DELETE FROM) cloud\.(?:live|state|form|replays)\w*|cloud\.raises\(`)
)

func TestAFilledFactoryThatNobodyOpensIsNotAskedForNewEvents(t *testing.T) {
	t.Parallel()
	l := largeOf(t, grown(t, 40, 10, 100, time.Now()))
	l.beside("south", grown(t, 10, 10, 100, time.Now()))
	staffs(t, l.Owner)
	pages := l.every("north")
	r := l.relayed(marker)
	l.Still, l.Fills = false, 100*time.Millisecond
	l.restart()
	const statements = "satelle_database_statements_total"
	testutil.Until(t, 5*time.Millisecond, "the rounds of the server", func() bool { return l.metric(statements, "fill") >= 20 }, l.metrics)
	said := r.asks()
	if !strings.Contains(said, "cloud.live_items") {
		t.Fatalf("the rounds are not seen in what the server asks:\n%s", said)
	}
	if found := ofTheLedger.FindString(said); found != "" {
		t.Errorf("while nobody opens a page the server asks for %s:\n%s", found, said)
	}
	for path, at := range pages {
		if got := l.fetch(at.path, ""); !itself(got) {
			t.Errorf("%s answers %d:\n%s", path, got.status, got.body)
		}
	}
	said = r.asks()
	if !ofTheLedger.MatchString(said) {
		t.Errorf("the pages are not seen in what the server asks:\n%s", said)
	}
	if found := writesRows.FindAllString(said, -1); len(found) != 0 {
		t.Errorf("the loads of the pages write %q", found)
	}
}
