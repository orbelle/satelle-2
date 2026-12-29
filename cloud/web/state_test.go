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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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
				io.Copy(database, from)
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
			FROM pg_stat_user_tables t WHERE t.schemaname = 'cloud' AND (t.relname = 'events' OR t.relname LIKE 'state%')`)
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

func TestTheMenuReadsNoLedgerAndAPageReadsNothingOfAnotherFactory(t *testing.T) {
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
	read := map[string]map[string]int64{}
	for _, ended := range []int{40, 400} {
		l := largeOf(t, north)
		l.beside("south", marked(ended))
		staffs(t, l.Owner)
		_, token, _ := granted(t, l.server, l.browser)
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
			if got := l.touches(do); got["events"] != 0 {
				t.Errorf("%s reads %d events of the ledgers", what, got["events"])
			}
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
			if was := read[path]; was != nil && !maps.Equal(got, was) {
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
		cloudtest.Exec(t, l.Owner, "DELETE FROM cloud.states")
		if got := l.touches(func(*relay) {
			if got := l.fetch("/f/", ""); got.status != http.StatusOK || strings.Count(got.body, isRead) != 2 {
				t.Errorf("the list of factories without a state answers %d, and not that both are being read:\n%s", got.status, got.body)
			}
		}); got["events"] != 0 {
			t.Errorf("the list of factories without a state reads %d events of the ledgers", got["events"])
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

func copied(t *testing.T, still bool, forms ...string) *copies {
	t.Helper()
	c := &copies{Stage: cloudtest.New(t), t: t}
	c.hub, c.Still = c.StartHub().URL, still
	for _, form := range forms {
		c.starts(form)
	}
	return c
}

func (c *copies) starts(form string) string {
	c.t.Helper()
	c.Form = form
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

func (c *copies) folded() (all []int) {
	c.t.Helper()
	for _, r := range c.reports {
		all = append(all, r.counted("satelle_state_events_total"))
	}
	return all
}

func (c *copies) worked(least int) (all []int) {
	c.t.Helper()
	testutil.Until(c.t, 5*time.Millisecond, "the copies count what they worked in", func() bool {
		all = c.folded()
		return sum(all) >= least
	}, func() string { return fmt.Sprintf("they count %v, and there are %d", all, least) })
	for _, stop := range c.stops {
		stop()
	}
	return c.folded()
}

func (c *copies) page(server int, path string) string {
	c.t.Helper()
	page := c.browser.Open(c.servers[server] + path)
	if page.Status != http.StatusOK {
		c.t.Fatalf("copy %d answers %d for %s:\n%s", server, page.Status, path, page.Body)
	}
	return page.Body
}

func sum(all []int) (n int) {
	for _, one := range all {
		n += one
	}
	return n
}

func TestTwoCopiesWorkEachEventIntoTheStateOnce(t *testing.T) {
	t.Parallel()
	c := copied(t, false, "", "")
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	for round := range 20 {
		for i := range 10 {
			f.story(fmt.Sprintf("sto_%d_%d", round, i), "")
		}
		f.send()
		want, open := fmt.Sprintf(`stories">Stories <span class="count">%d</span>`, 10*(round+1)), sync.WaitGroup{}
		for i := range c.servers {
			open.Go(func() {
				b := browsertest.New(t, nil)
				b.SetCookie(c.servers[i], c.browser.Cookie(c.servers[0], "satelle-session"))
				if page := b.Open(c.servers[i] + "/f/north/"); !strings.Contains(page.Body, want) {
					t.Errorf("copy %d does not show the %d stories: %d\n%s", i, 10*(round+1), page.Status, page.Body)
				}
			})
		}
		open.Wait()
	}
	if got := c.worked(len(f.kept)); sum(got) != len(f.kept) {
		t.Errorf("the copies worked %v events into the state, and there are %d", got, len(f.kept))
	}
}

func (c *copies) shown() (n int) {
	c.t.Helper()
	for _, r := range c.reports {
		n += r.counted("satelle_state_shown_total")
	}
	return n
}

func TestTwoCopiesWorkOutWhatActiveShowsOnceForEachBatch(t *testing.T) {
	t.Parallel()
	const batches, pages = 20, 20
	c := copied(t, false, "", "")
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	loads := func(want string) {
		t.Helper()
		var open sync.WaitGroup
		for i := range pages * len(c.servers) {
			open.Go(func() {
				server := c.servers[i%len(c.servers)]
				b := browsertest.New(t, nil)
				b.SetCookie(server, c.browser.Cookie(c.servers[0], "satelle-session"))
				if page := b.Open(server + "/f/north/"); !strings.Contains(page.Body, want) {
					t.Errorf("a page does not show %q: %d\n%s", want, page.Status, page.Body)
				}
			})
		}
		open.Wait()
	}
	loads("Active")
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.hosts SET seen = clock_timestamp() + interval '1 hour'", "UPDATE cloud.primes SET until = clock_timestamp() + interval '1 hour'")
	loads("Active")
	before := c.shown()
	for i := range batches {
		f.story(fmt.Sprint("sto_", i), "")
		f.story(fmt.Sprint("sto_more_", i), "")
		f.send()
		loads(fmt.Sprintf(`stories">Stories <span class="count">%d</span>`, 2*(i+1)))
	}
	c.worked(len(f.kept))
	if got := c.shown() - before; got != batches {
		t.Errorf("for %d batches what Active shows was worked out %d times", batches, got)
	}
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

	behind := fmt.Sprintf("This page is behind: event %d cannot be read", number)
	if body := c.page(0, "/f/north/stories"); !strings.Contains(body, behind) || !strings.Contains(body, "Ode to rain") || strings.Contains(body, "Sonnet of dust") {
		t.Errorf("the page does not show the state before the event:\n%s", body)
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
	if body := c.page(0, "/f/north/stories"); !strings.Contains(body, behind) {
		t.Errorf("the same program tries the event again:\n%s", body)
	}
	c.Version = "v2.9.9"
	c.starts("")
	if body := c.page(1, "/f/north/stories"); !strings.Contains(body, "Sonnet of dust") || strings.Contains(body, "is behind") {
		t.Errorf("a later program does not go on:\n%s", body)
	}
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
	behind := fmt.Sprintf("This page is behind: event %d cannot be read", len(l.events))
	pages := l.every("north")
	delete(pages, "/f/")
	for _, at := range pages {
		if got := l.fetch(at.path, ""); !itself(got) || !strings.Contains(got.body, behind) {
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

func TestAStateThatIsMissingDamagedOrOfAnotherFormIsMadeAgainByOneCopy(t *testing.T) {
	t.Parallel()
	events := grown(t, 600, 10, 100, time.Now())
	for name, does := range map[string]struct {
		harm, form string
		unmet      bool
	}{
		"missing": {harm: "DELETE FROM cloud.states"},
		"damaged": {harm: "UPDATE cloud.state_items SET body = '\\x00'", unmet: true},
		"another": {harm: "SELECT 1", form: " of the next release"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := copied(t, true, "")
			cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts")
			staffs(t, c.Owner)
			cloudtest.Hold(t, c.Owner, 1, events)
			c.Settle()
			before := tileOf(c.page(0, "/f/"))
			if !strings.Contains(before, "<dt>") || strings.Contains(before, isRead) {
				t.Fatalf("before the harm the tile of the factory says:\n%s", before)
			}
			cloudtest.Exec(t, c.Owner, does.harm)
			c.servers, c.reports, c.browser = nil, nil, nil
			c.starts(does.form)
			c.starts(does.form)
			within := browsertest.New(t, &http.Transport{ResponseHeaderTimeout: 2 * time.Second, DisableKeepAlives: true})
			for _, server := range c.servers {
				within.SetCookie(server, c.browser.Cookie(c.servers[0], "satelle-session"))
			}
			c.browser = within
			for i := range c.servers {
				if tile := tileOf(c.page(i, "/f/")); does.unmet && tile != before || !does.unmet && !strings.Contains(tile, isRead) {
					t.Errorf("before a page met the harm, the tile of copy %d says:\n%s\nand before the harm\n%s", i, tile, before)
				}
			}
			for i := range c.servers {
				for path := range everyView() {
					if path == "/f/" {
						continue
					}
					if body := c.page(i, path); !strings.Contains(body, isRead) {
						t.Errorf("copy %d answers %s without the line that the factory is being read:\n%s", i, path, body)
					}
				}
				if tile := tileOf(c.page(i, "/f/")); !strings.Contains(tile, isRead) {
					t.Errorf("the tile of copy %d does not say that the factory is being read:\n%s", i, tile)
				}
			}
			c.Still = false
			c.starts(does.form)
			c.starts(does.form)
			for i := range c.servers {
				body := ""
				testutil.Until(t, 20*time.Millisecond, "the page comes", func() bool {
					body = c.page(i, "/f/north/")
					return !strings.Contains(body, isRead)
				}, func() string { return body })
				if !strings.Contains(body, `stories">Stories <span class="count">60</span>`) || strings.Contains(body, "is behind") {
					t.Errorf("copy %d does not show the factory:\n%s", i, body)
				}
			}
			if got := c.worked(len(events)); sum(got) != len(events) {
				t.Errorf("the copies worked %v events into the new state, and there are %d", got, len(events))
			}
		})
	}
}

func TestCopiesOfTwoReleasesTakeEventsAndShowRightPages(t *testing.T) {
	t.Parallel()
	c := copied(t, false, "", " of the next release")
	of := []*factory{}
	for i, server := range c.servers {
		at := signedIn(t, server, "", c.browser)
		at.Hub = []string{c.hub, server}[i]
		of = append(of, joined(t, at, []string{"north", "south"}[i]))
	}
	for round := range 3 {
		for i, name := range []string{"north", "south"} {
			of[i].story(fmt.Sprintf("sto_%d", round), "Ode "+strconv.Itoa(round))
			of[i].send()
			for server := range c.servers {
				if body := c.page(server, "/f/"+name+"/stories"); !strings.Contains(body, "Ode "+strconv.Itoa(round)) || strings.Contains(body, isRead) {
					t.Errorf("round %d: copy %d does not show the event of %s:\n%s", round, server, name, body)
				}
			}
		}
	}
	want := len(of[0].kept) + len(of[1].kept)
	for i, n := range c.worked(len(c.servers) * want) {
		if n != want {
			t.Errorf("copy %d worked %d events into its state, and there are %d", i, n, want)
		}
	}
}

func (l *large) repeats(n int) {
	l.t.Helper()
	var news, last []ledger.Event
	seen := map[string]bool{}
	for _, e := range slices.Backward(l.events) {
		if !seen[e.Subject] && e.Operation == engine.OpDescribed {
			last = append(last, e)
		}
		seen[e.Subject] = true
	}
	for i := range n {
		l.events = ledger.Append(l.events, last[i%len(last)])
		news = append(news, l.events[len(l.events)-1])
	}
	cloudtest.Hold(l.t, l.Server, l.id, news)
}

func TestWorkingInCostsNoMoreStatementsThanBefore(t *testing.T) {
	t.Parallel()
	l := largeOf(t, grown(t, 40, 10, 100, time.Now()))
	staffs(t, l.Owner)
	for i := range 12 {
		l.machine(fmt.Sprint("nut-", i), "")
	}
	var sent []string
	for i := range 10 {
		sent = append(sent, fmt.Sprintf("act_%032x", 16+i))
		cloudtest.Exec(t, l.Owner, fmt.Sprintf(`INSERT INTO cloud.acts (factory, id, account, principal, subject, act) SELECT id, '%s', account, 'ann', 'sto_%08x', '{"what":"move","about":"sto_%08[2]x","to":"binned"}' FROM cloud.factories`, sent[i], i))
	}
	l.browser.SetCookie(l.server+"/f/north/", &http.Cookie{Name: "satelle-sent", Value: strings.Join(sent, "."), Path: "/f/north"})
	if page := l.browser.Open(l.server + "/f/north/"); strings.Count(page.Body, "waits for a machine") < len(sent) {
		t.Fatalf("Active does not have a line for each of %d acts: %d\n%s", len(sent), page.Status, page.Body)
	}
	l.Settle()
	for _, c := range []struct{ events, most int }{{1, 29}, {500, 74}} {
		l.repeats(c.events)
		before, folded, shown := l.metric("satelle_database_statements_total", "state"), l.counted("satelle_state_events_total"), l.counted("satelle_state_shown_total")
		l.Settle()
		got := int(l.metric("satelle_database_statements_total", "state") - before)
		t.Logf("%d events cost %d statements", c.events, got)
		if folded, shown = l.counted("satelle_state_events_total")-folded, l.counted("satelle_state_shown_total")-shown; folded != c.events || shown != 1 {
			t.Errorf("of %d events %d are worked in, and what they show is worked out %d times", c.events, folded, shown)
		}
		if got == 0 || got > c.most {
			t.Errorf("%d events cost %d statements until the numbers are there, and may cost %d", c.events, got, c.most)
		}
	}
}
