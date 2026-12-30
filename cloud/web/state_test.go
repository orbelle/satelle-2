package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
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
			if more := got["live_items"] - was["live_items"]; at.route == "GET /f/{factory}/stories" && more > 0 && more <= openStories {
				t.Logf("%s finds the ended stories by an index that also names the %d open ones of its own factory", path, more)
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
		cloudtest.Exec(t, l.Owner, "DELETE FROM cloud.states")
		if got := l.fetch("/f/", ""); got.status != http.StatusOK || strings.Contains(got.body, isRead) || strings.Count(got.body, ">Running</a></dt>") != 2 {
			t.Errorf("without the states of before the list of factories answers %d, and not with the numbers of both:\n%s", got.status, got.body)
		}
		cloudtest.Exec(t, l.Owner, "DELETE FROM cloud.live_events", "DELETE FROM cloud.live_items", "DELETE FROM cloud.live_schedules", "DELETE FROM cloud.live_sets", "DELETE FROM cloud.live")
		if got := l.touches(func(*relay) {
			if got := l.fetch("/f/", ""); got.status != http.StatusOK || strings.Count(got.body, isRead) != 2 {
				t.Errorf("the list of factories without a state answers %d, and not that both are being read:\n%s", got.status, got.body)
			}
		}); got["events"] > 4 {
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

func TestTheLoopOfTwoCopiesLeavesWhatActiveShowsOfAFilledFactory(t *testing.T) {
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
	for i := range batches {
		f.story(fmt.Sprint("sto_", i), "")
		f.story(fmt.Sprint("sto_more_", i), "")
		f.send()
		loads(fmt.Sprintf(`stories">Stories <span class="count">%d</span>`, 2*(i+1)))
	}
	cloudtest.Exec(t, c.Owner, `INSERT INTO cloud.hosts (factory, host, seen, serves, offer) SELECT f.id, c.id, clock_timestamp() + interval '1 hour', clock_timestamp() + interval '1 hour', '{"items":1}' FROM cloud.factories f, cloud.credentials c ON CONFLICT DO NOTHING`)
	loads(fmt.Sprintf(`stories">Stories <span class="count">%d</span>`, 2*batches))
	c.worked(len(f.kept))
	if got := c.shown(); got != 0 {
		t.Errorf("for %d batches what Active shows was worked out %d times to be stored", batches, got)
	}
	l := &large{Stage: c.Stage, t: t}
	if held := l.one("SELECT concat_ws(' ', bool_and(menu IS NULL AND numbers IS NULL), max(sequence), (SELECT count(*) FROM cloud.state_rows), (SELECT count(*) FROM cloud.state_lines)) FROM cloud.states"); held != fmt.Sprintf("t %d 0 0", len(f.kept)) {
		t.Errorf("without a menu and numbers, up to event, with rows and lines of Active, the state is stored so: %s, and there are %d events", held, len(f.kept))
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

	since, behind := fmt.Sprintf("is behind since event %d", number), fmt.Sprintf("is behind: event %d cannot be read", number)
	if body := c.page(0, "/f/north/"); !strings.Contains(body, "This page "+since) || !strings.Contains(body, `stories">Stories <span class="count">2</span>`) {
		t.Errorf("Active does not go on with the stories that the event is not about, and say from which event on it is behind:\n%s", body)
	}
	if body := c.page(0, "/f/north/stories"); !strings.Contains(body, "This list "+since) || strings.Contains(body, "The menu") || !strings.Contains(body, "Ode to rain") || !strings.Contains(body, "Sonnet of dust") {
		t.Errorf("the list does not show the stories that the event is not about, and from which event on it is behind:\n%s", body)
	}
	if body := c.page(0, "/f/north/stories/sto_1"); !strings.Contains(body, "This page "+behind) || !strings.Contains(body, "The menu "+since) || !strings.Contains(body, "Ode to rain") {
		t.Errorf("the page of a story does not show the state before the event:\n%s", body)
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
	c.Version = "v2.9.9"
	c.starts("")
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
		behind := []string{fmt.Sprintf("This page is behind: event %d cannot be read", len(l.events)), "The menu" + since}
		switch at.route {
		case "GET /f/{factory}/stories":
			behind = []string{"This list" + since}
		case "GET /f/{factory}/{$}", "GET /f/{factory}/now":
			behind = []string{"This page" + since}
		}
		if got := l.fetch(at.path, ""); !itself(got) || slices.ContainsFunc(behind, func(says string) bool { return !strings.Contains(got.body, says) }) {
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

func TestAStateThatIsMissingDamagedOrOfAnUnknownFormIsMadeAgainByOneCopy(t *testing.T) {
	t.Parallel()
	events := grown(t, 600, 10, 100, time.Now())
	none := fmt.Sprintf("So far 0 of the %d events", len(events))
	for name, does := range map[string]struct {
		harm, form string
	}{
		"missing": {harm: "DELETE FROM cloud.states"},
		"damaged": {harm: "WITH menus AS (UPDATE cloud.states SET menu = '\\x00') UPDATE cloud.state_items SET body = '\\x00'"},
		"unknown": {harm: "DELETE FROM cloud.forms", form: " of the next release"},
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
			asks := func(by http.RoundTripper) {
				next := browsertest.New(t, by)
				for _, server := range c.servers {
					next.SetCookie(server, c.browser.Cookie(c.servers[0], "satelle-session"))
				}
				c.browser = next
			}
			asks(&http.Transport{ResponseHeaderTimeout: 2 * time.Second, DisableKeepAlives: true})
			for i := range c.servers {
				for path, route := range everyView() {
					if path == "/f/" {
						continue
					}
					body := c.page(i, path)
					if !strings.Contains(body, `>Stories <span class="count">60</span>`) || strings.Contains(body, "is behind") {
						t.Errorf("copy %d does not answer %s with the menu from the live rows:\n%s", i, path, body)
					}
					if route == "GET /f/{factory}/{$}" || route == "GET /f/{factory}/now" || route == "GET /f/{factory}/stories" {
						if strings.Contains(body, isRead) {
							t.Errorf("copy %d does not answer %s from the live rows:\n%s", i, path, body)
						}
						continue
					}
					if !strings.Contains(body, isRead) || !strings.Contains(body, none) || strings.Count(body, "<div data-reading>") != 1 {
						t.Errorf("copy %d answers %s without one skeleton and the line that the factory is being read, and how far:\n%s", i, path, body)
					}
				}
				if tile := tileOf(c.page(i, "/f/")); tile != before {
					t.Errorf("after the harm the tile of copy %d says:\n%s\nand before it\n%s", i, tile, before)
				}
			}
			asks(nil)
			c.Still = false
			c.starts(does.form)
			c.starts(does.form)
			for i := range c.servers {
				body := ""
				testutil.Until(t, 20*time.Millisecond, "the page comes", func() bool {
					body = c.page(i, "/f/north/workflows")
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

func (c *copies) replaces(server int, form string) func() bool {
	c.t.Helper()
	c.stops[server]()
	c.starts(form)
	last := len(c.servers) - 1
	c.servers[server] = c.servers[last]
	c.servers = c.servers[:last]
	return c.Round
}

func tileFor(factory, body string) string {
	for _, tile := range regexp.MustCompile(`(?s)<li class="panel tile">.*?</li>`).FindAllString(body, -1) {
		if strings.Contains(tile, `href="/f/`+factory+`/"`) {
			return tile
		}
	}
	return ""
}

func TestPagesStayWhileAReleaseWithAnotherFormReplacesTheCopies(t *testing.T) {
	t.Parallel()
	const later = " of the next release"
	c := copied(t, true, "", "")
	ledgers := map[string][]ledger.Event{"north": grown(t, 600, 10, 100, time.Now()), "south": grown(t, 40, 10, 100, time.Now())}
	for i, name := range []string{"north", "south"} {
		cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, '"+name+"' FROM cloud.accounts")
		cloudtest.Hold(t, c.Owner, int64(i+1), ledgers[name])
	}
	staffs(t, c.Owner)
	c.Settle()
	arrives := func(name, title string) (number int) {
		t.Helper()
		e := ledgers[name][1]
		e.Subject = fmt.Sprintf("sto_f%07x", len(ledgers[name]))
		e.Evidence = strings.Replace(e.Evidence, "The title of a story", title, 1)
		ledgers[name] = ledger.Append(ledgers[name], e)
		number = len(ledgers[name])
		cloudtest.Hold(t, c.Owner, map[string]int64{"north": 1, "south": 2}[name], ledgers[name][number-1:])
		return number
	}
	from := func(number int) string {
		return fmt.Sprintf("behind: the events from %d on are still being read", number)
	}
	const stories, flows = "/f/north/stories", "/f/north/workflows"

	before := c.Round
	c.replaces(0, later)
	first := arrives("north", "Ode to rain")
	if body := c.page(0, stories); !strings.Contains(body, "The title of a story") || !strings.Contains(body, "Ode to rain") || strings.Contains(body, "is behind") {
		t.Errorf("the new copy does not show the event in its list:\n%s", body)
	}
	if body := c.page(0, flows); !strings.Contains(body, "This page is "+from(first)) || strings.Contains(body, "The menu") {
		t.Errorf("the new copy does not say that the page of workflows, and not its menu, is behind from event %d on:\n%s", first, body)
	}
	for _, server := range []int{1, 0} {
		if body := c.page(server, stories); !strings.Contains(body, "Ode to rain") || strings.Contains(body, "is behind") {
			t.Errorf("copy %d does not show the event that the copy of the release before worked in:\n%s", server, body)
		}
		if body := c.page(server, flows); strings.Contains(body, "is behind") {
			t.Errorf("copy %d does not show the state that the copy of the release before made:\n%s", server, body)
		}
	}
	for server := range c.servers {
		c.opensAll(server, "north", "with one copy replaced", func(string, string) {})
	}

	before()
	round := c.replaces(1, later)
	second := arrives("north", "Sonnet of dust")
	for server := range c.servers {
		c.opensAll(server, "north", "with both copies replaced", func(path, body string) {
			if path == "/f/" {
				if tile := tileFor("north", body); !strings.Contains(tile, "<dt>") || strings.Contains(tile, "Behind") {
					t.Errorf("the tile of copy %d says:\n%s", server, tile)
				}
			} else if path == "/f/north/" || path == "/f/north/now" || strings.HasPrefix(path, stories+"?") || path == stories {
				if strings.Contains(body, "is behind") {
					t.Errorf("copy %d says on %s that it is behind:\n%s", server, path, body)
				}
			} else if !strings.Contains(body, from(second)) {
				t.Errorf("copy %d does not say on %s that it is behind from event %d on:\n%s", server, path, second, body)
			}
		})
	}

	arrives("south", "Ballad of salt")
	alone, switched := false, false
	for n := 0; !switched; n++ {
		if n == 30 {
			t.Fatal("the new state is not made after 30 rounds")
		}
		round()
		south, north := c.page(0, "/f/south/workflows"), c.page(0, flows)
		switched = !strings.Contains(north, "is behind")
		if list := c.page(0, stories); !strings.Contains(list, "Sonnet of dust") || strings.Contains(list, "is behind") || !switched && !strings.Contains(north, "This page is "+from(second)) {
			t.Errorf("after round %d the list of the long ledger does not show the event, or its other pages do not say that they are behind:\n%s\n%s", n, list, north)
		}
		alone = alone || !switched && !strings.Contains(south, "is behind")
		for server := range c.servers {
			c.opensAll(server, "north", fmt.Sprintf("after round %d", n), func(string, string) {})
		}
	}
	if !alone {
		t.Error("the factory with the short ledger waited for the other")
	}
	c.Settle()
	for server := range c.servers {
		for _, name := range []string{"north", "south"} {
			if tile := tileFor(name, c.page(server, "/f/")); !strings.Contains(tile, "<dt>") || strings.Contains(tile, "Behind") {
				t.Errorf("at the end the tile of %s on copy %d says:\n%s", name, server, tile)
			}
		}
	}
}

func TestAFactoryStaysOnTheStateBeforeWhileTheNewOneCannotReachTheLastEvent(t *testing.T) {
	t.Parallel()
	l := largeOf(t, grown(t, 40, 10, 100, time.Now()))
	const bad = 5
	cloudtest.Exec(t, l.Owner, fmt.Sprintf(`UPDATE cloud.events SET event = jsonb_set(event::jsonb, '{evidence}', '"{"')::text WHERE sequence = %d`, bad))
	cloudtest.Hold(t, l.Owner, l.id, ledger.Append(l.events, l.events[1])[len(l.events):])
	l.Form = " of the next release"
	l.restart()
	l.Settle()
	behind := fmt.Sprintf("This page is behind: the events from %d on are not shown, because event %d cannot be read.", len(l.events)+1, bad)
	if got := l.fetch("/f/north/workflows", ""); !itself(got) || !strings.Contains(got.body, `>Stories <span class="count">61</span>`) || !strings.Contains(got.body, behind) || strings.Contains(got.body, "The menu is") {
		t.Errorf("the page answers %d and does not show all stories in its menu, and why the rest of it is behind:\n%s", got.status, got.body)
	}
	if tile := tileOf(l.fetch("/f/", "").body); !strings.Contains(tile, "<dt>") {
		t.Errorf("the tile does not show the numbers of the state before:\n%s", tile)
	}
}

func TestPagesAreShownFromAStateThatAnEarlierReleaseWrote(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"v2.3.349", "v2.3.350", "v2.3.353", "v2.3.359"} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			c := copied(t, true, " of the next release", " of the next release")
			cloudtest.Exec(t, c.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts")
			cloudtest.StateOf(t, c.Owner, version)
			staffs(t, c.Owner)
			var text string
			if err := (&large{Stage: c.Stage, t: t}).sql().QueryRow(t.Context(), "SELECT event FROM cloud.events ORDER BY sequence DESC LIMIT 1").Scan(&text); err != nil {
				t.Fatal(err)
			}
			var last ledger.Event
			if err := json.Unmarshal([]byte(text), &last); err != nil {
				t.Fatal(err)
			}
			events := []ledger.Event{last}
			for range 5000 {
				events = ledger.Append(events, last)
			}
			cloudtest.Hold(t, c.Owner, 1, events[1:])
			behind := fmt.Sprintf("the events from %d on are still being read", last.Sequence+1)
			for server := range c.servers {
				c.opensAll(server, "north", "from the state of "+version, func(path, body string) {
					if !strings.Contains(body, behind) || path == "/f/" && !strings.Contains(body, "<dt>") {
						t.Errorf("copy %d does not show %s and that it is behind from event %d on:\n%s", server, path, last.Sequence+1, body)
					}
				})
				story := c.page(server, "/f/north/stories/sto_00000002")
				for _, word := range []string{"The title of a story", "The text of a story", "inking"} {
					if !strings.Contains(story, word) {
						t.Errorf("copy %d does not show %q of an open story:\n%s", server, word, story)
					}
				}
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
	held := l.Database.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	t.Cleanup(held.Close)
	for _, c := range []struct{ events, most int }{{1, 29}, {500, 75}} {
		l.repeats(c.events)
		for more := true; more; {
			var err error
			if more, err = held.Mend(t.Context(), l.id); err != nil {
				t.Fatal(err)
			}
		}
		before, folded, shown := l.statements(), l.counted("satelle_state_events_total"), l.counted("satelle_state_shown_total")
		l.Settle()
		got := l.statements() - before
		t.Logf("%d events cost %d statements", c.events, got)
		if folded, shown = l.counted("satelle_state_events_total")-folded, l.counted("satelle_state_shown_total")-shown; folded != c.events || shown != 0 {
			t.Errorf("of %d events %d are worked in, and what Active shows of them is worked out %d times to be stored", c.events, folded, shown)
		}
		if got == 0 || got > c.most {
			t.Errorf("%d events cost %d statements until the numbers are there, and may cost %d", c.events, got, c.most)
		}
	}
}
