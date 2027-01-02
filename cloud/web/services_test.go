package web_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (c *club) keyOn(page *browsertest.Page) string {
	c.t.Helper()
	key := regexp.MustCompile(`<code class="invitation">([\w-]{43})</code>`).FindStringSubmatch(page.Body)
	if page.Status != http.StatusOK || key == nil || page.Header.Get("Cache-Control") != "no-store" {
		c.t.Fatalf("no key is shown: %d %v\n%s", page.Status, page.Header, page.Body)
	}
	return key[1]
}

func (c *club) service(name, role string) (key string) {
	c.t.Helper()
	return c.keyOn(c.asks(c.ann, "north", url.Values{"do": {"service"}, "name": {name}, "role": {role}}))
}

type receipt struct {
	cloud.Became
	Fault  string
	Wait   int `json:"wait_seconds"`
	status int
	header http.Header
	body   string
}

func (c *club) calls(method, path, key, body string) (s receipt) {
	c.t.Helper()
	r, err := http.NewRequestWithContext(c.t.Context(), method, c.server+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := json.Unmarshal(text, &s); err != nil {
		c.t.Fatalf("%s %s is answered %d %s", method, path, resp.StatusCode, text)
	}
	s.status, s.header, s.body = resp.StatusCode, resp.Header, string(text)
	return s
}

func (c *club) posts(key string, p cloud.Post) receipt {
	c.t.Helper()
	return c.calls(http.MethodPost, cloud.RequestsPath, key, encoded(c.t, p))
}

func (c *club) posted(key string, p cloud.Post) (request string) {
	c.t.Helper()
	s := c.posts(key, p)
	if s.status != http.StatusOK || s.Request == "" {
		c.t.Fatalf("%+v is answered %d %+v", p, s.status, s)
	}
	return s.Request
}

func (c *club) reads(key, request string) receipt {
	c.t.Helper()
	return c.calls(http.MethodGet, cloud.RequestsPath+"/"+request, key, "")
}

func (c *club) carriesOut() {
	c.t.Helper()
	n, err := c.at.Beat(c.t.Context(), "north", cloud.Beat{})
	if err == nil {
		n, err = c.at.Beat(c.t.Context(), "north", cloud.Beat{Term: n.Term, Acts: true, Clients: true, Members: true, Services: true, Readers: true, Questions: true, Slack: true, GitHub: true, Machines: true, Issues: true})
	}
	if err != nil {
		c.t.Fatal(err)
	}
	for _, a := range n.Acts {
		by := engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}
		var err error
		switch a.What {
		case cloud.ActMember:
			err = c.north.book.Member(a.To, staff.Membership{Who: a.About, Role: a.At, Maker: a.Maker, Service: a.Service, Reader: a.Reader}, by)
		case cloud.ActAlert:
			err = c.north.book.Alert(a.Alert.Fresh, engine.Alert{Title: a.Story.Title, Text: a.Story.Text, Link: a.Story.Link, Mark: a.Alert.Mark,
				Resolved: a.Alert.Kind == cloud.KindResolved, Question: a.Alert.Kind == cloud.KindQuestion, Notice: a.Alert.Notice, Count: a.Alert.Count}, by)
		case cloud.ActRequest, cloud.ActIssue:
			if a.What == cloud.ActIssue {
				by = engine.Actor{Name: ledger.KindSatelle, Kind: ledger.KindSatelle, Place: cloud.Web, Act: a.ID}
			}
			var id string
			var before uint64
			id, before, err = c.north.book.Request("sto_"+a.ID[4:12], engine.Created{Title: a.Story.Named(), Text: a.Story.Text, Origin: engine.Origin{Source: a.Story.Source, Name: a.Story.SourceName, Link: a.Story.Link}}, by)
			if err == nil && before != 0 {
				err = c.north.book.Act(staff.Ask, cloud.OpAskedAgain, id, map[string]string{"Link": a.Story.Link}, by)
			}
		case cloud.ActHeard:
			err = c.north.book.Hear(a.About, engine.Message{To: "north", Way: a.To, WayID: a.At, Text: a.Reason}, by, engine.Actor{Name: ledger.KindSatelle, Kind: ledger.KindSatelle, Act: a.ID})
		case cloud.ActTalk:
			err = c.north.book.Say(a.About, a.Reason, by)
		case cloud.ActCarried:
			err = c.north.book.MessageCarried(a.For, a.At, a.Reason, engine.Actor{Name: ledger.KindSatelle, Kind: ledger.KindSatelle, Act: a.ID})
		case cloud.ActSlack:
			err = c.north.book.Act(staff.Manage, cloud.OpSlack, "", map[string]string{"Did": a.To, "What": a.At}, by)
		case cloud.ActMachine:
			h, _ := cloud.Recorded(a.At)
			err = c.north.book.Note(engine.OpRemoved, "", engine.Removal{Worker: h.Worker(), Host: a.At, At: a.Made}, by)
		case cloud.ActGitHub:
			err = c.north.book.Act(staff.Manage, cloud.OpGitHub, "", map[string]string{"Did": a.To, "What": a.At}, by)
		}
		if errors.As(err, new(engine.Refusal)) {
			err = c.north.book.Note(cloud.OpRefused, "", map[string]string{"What": a.What, "Reason": err.Error()}, by)
		}
		if err != nil {
			c.t.Fatal(err)
		}
	}
	if len(n.Acts) != 0 {
		c.north.send()
	}
}

func (c *club) opensNothingElse(key string) {
	c.t.Helper()
	for path, method := range map[string]string{"/mcp": http.MethodPost, cloud.KeysPath: http.MethodGet, cloud.EventsPath + "?factory=north": http.MethodGet} {
		want := http.StatusUnauthorized
		if strings.HasPrefix(path, cloud.EventsPath) {
			want = http.StatusMisdirectedRequest
		}
		r, _ := http.NewRequestWithContext(c.t.Context(), method, c.server+path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			c.t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			c.t.Errorf("%s answers the key of a service with %d, and not %d", path, resp.StatusCode, want)
		}
	}
}

var full = cloud.Post{Title: "The disk is full", Text: "95 %", Mark: "disk", Link: "https://watch.example/1"}

func wordOf(mark string) cloud.Post {
	return cloud.Post{Title: "Version 2 is out", Text: "Version 1 stays.", Kind: cloud.KindWord, Mark: mark, Ends: time.Now().Add(6 * time.Hour).Round(time.Second).UTC(), From: "machine hall, role user, program notes"}
}

func (c *club) tells(key string, p cloud.Post) {
	c.t.Helper()
	if s := c.posts(key, p); s.status != http.StatusOK || strings.TrimSpace(s.body) != `{"taken":true}` {
		c.t.Errorf("a word is answered %d %s", s.status, s.body)
	}
}

func (c *club) words() []cloud.Act {
	c.t.Helper()
	n, err := c.at.Beat(c.t.Context(), "north", cloud.Beat{})
	if err == nil {
		n, err = c.at.Beat(c.t.Context(), "north", cloud.Beat{Term: n.Term, Acts: true, Kinds: []string{cloud.ActWord}})
	}
	if err != nil {
		c.t.Fatal(err)
	}
	return n.Acts
}

func TestAServiceKeyIsShownOnceAndEndsWhenItIsReplacedOrTakenAway(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	seer := c.member("bo", "seer")
	if page := c.asks(seer, "north", url.Values{"do": {"service"}, "name": {"theirs"}, "role": {"user"}}); page.Status != http.StatusNotFound {
		t.Errorf("who does not manage adds a service: %d", page.Status)
	}
	first := c.service("monitor", "user")
	c.posted(first, full)
	if page := c.ann.Open(c.server + "/f/north/members"); strings.Contains(page.Body, first) || !strings.Contains(page.Body, "<b>kind</b>:service") {
		t.Errorf("the page that is opened again shows\n%s", page.Body)
	}
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	var tables, held int
	if err := conn.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE query_to_xml(format('SELECT * FROM cloud.%I', tablename), true, true, '')::text LIKE '%' || $1 || '%')
		FROM pg_tables WHERE schemaname = 'cloud'`, first).Scan(&tables, &held); err != nil {
		t.Fatal(err)
	}
	if tables == 0 || held != 0 {
		t.Errorf("%d of %d tables hold the key", held, tables)
	}
	c.opensNothingElse(first)
	stranger := browsertest.New(t, nil)
	stranger.SetCookie(c.server, &http.Cookie{Name: "satelle-session", Value: first})
	if page := stranger.Open(c.server + "/f/north/"); page.Status == http.StatusOK {
		t.Errorf("the key opens a page:\n%s", page.Body)
	}
	if page := readsWith(stranger, c.server, first); page.Status != http.StatusForbidden {
		t.Errorf("the key signs a browser in: %d\n%s", page.Status, page.Body)
	}
	ended := func(when, key string) {
		t.Helper()
		if s := c.posts(key, full); s.status != http.StatusUnauthorized {
			t.Errorf("%s the key is answered %d %+v", when, s.status, s)
		}
	}
	if page := c.asks(c.ann, "north", url.Values{"do": {"rekey"}, "name": {"monitor"}}); !strings.Contains(page.Body, "Replace the key of monitor in north?") {
		t.Errorf("nobody is asked before the key is replaced: %d\n%s", page.Status, page.Body)
	}
	c.posted(first, full)
	second := c.keyOn(c.asks(c.ann, "north", url.Values{"do": {"rekey"}, "name": {"monitor"}, "sure": {"yes"}}))
	ended("after it was replaced", first)
	c.posted(second, full)
	c.gives(url.Values{"do": {"out"}, "name": {"monitor"}})
	ended("after the service was taken out", second)
	third := c.service("monitor", "user")
	ended("after the service was added again", second)
	c.posted(third, full)
	ended("with none at all", "")
}

func TestMembersSaysWhenAServiceLastPosted(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	last := func(name string) string {
		t.Helper()
		body := c.ann.Open(c.server + "/f/north/members").Body
		_, row, _ := strings.Cut(body, `id="member-`+name+`"`)
		row, _, _ = strings.Cut(row, "</tr>")
		cell := regexp.MustCompile(`<b>last</b>:([^<]*)<|<td class="updated"><time data-ago[^>]*>([^<]*)</time></td>`).FindStringSubmatch(row)
		if cell == nil {
			t.Fatalf("%s is not listed with its last post:\n%s", name, body)
		}
		return cell[1] + cell[2]
	}
	ago := func(when, name string, least time.Duration) {
		t.Helper()
		says := last(name)
		if d, err := time.ParseDuration(strings.ReplaceAll(says, " ", "")); err != nil || d < least || d > least+15*time.Minute {
			t.Errorf("%s %s last posted %q ago, and not %s", when, name, says, least)
		}
	}
	const back = 30 * time.Minute
	passes := func() {
		t.Helper()
		cloudtest.Exec(t, c.Owner, "UPDATE cloud.acts SET made = made - interval '30 minutes'", "UPDATE cloud.visits SET at = at - interval '30 minutes'")
	}
	key := c.service("monitor", "user")
	if got := last("monitor"); got != "not posted yet" {
		t.Errorf("before its first post it says %q", got)
	}
	c.posted(key, full)
	ago("after a post", "monitor", 0)
	passes()
	ago("half an hour later", "monitor", back)
	if s := c.posts(key, cloud.Post{Title: "Fine", Text: "a", Kind: cloud.KindResolved, Mark: "other"}); s.status != http.StatusNotFound {
		t.Errorf("a mark that no request has is answered %d %+v", s.status, s)
	}
	ago("after a post that was refused", "monitor", back)

	busy := c.service("sensor", "user")
	fault := func(n int) cloud.Post { return cloud.Post{Title: "Fault", Text: "a", Mark: fmt.Sprint(n)} }
	for n := range store.StartsAnHour {
		c.posted(busy, fault(n))
	}
	above := func(n int) {
		t.Helper()
		if s := c.posts(busy, fault(n)); s.status != http.StatusTooManyRequests {
			t.Errorf("a post above the limit is answered %d %+v", s.status, s)
		}
	}
	above(store.StartsAnHour)
	passes()
	ago("half an hour after its posts", "sensor", back)
	above(store.StartsAnHour + 1)
	ago("after a post that is only counted", "sensor", 0)

	cloudtest.Exec(t, c.Owner, "DELETE FROM cloud.visits")
	ago("with no visit recorded", "monitor", 2*back)
}

func TestAPostIsAnsweredWithItsRequestOrWithWhatIsWrong(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key := c.service("monitor", "user")
	if id := c.posted(key, full); !regexp.MustCompile(`^sto_[0-9a-f]{8}$`).MatchString(id) {
		t.Errorf("the answer names the request %q", id)
	}
	with := func(change func(*cloud.Post)) string {
		p := full
		change(&p)
		return encoded(t, p)
	}
	word := func(change func(*cloud.Post)) string {
		p := wordOf("word")
		change(&p)
		return encoded(t, p)
	}
	for name, one := range map[string]struct {
		body   string
		status int
		says   string
	}{
		"no JSON":                {"disk full", http.StatusBadRequest, "JSON"},
		"a field that is wrong":  {`{"title":"a","message":"b"}`, http.StatusBadRequest, `"message"`},
		"another encoding":       {"{\"title\":\"a\",\"text\":\"\xe9\"}", http.StatusBadRequest, "UTF-8"},
		"no title":               {with(func(p *cloud.Post) { p.Title = " " }), http.StatusBadRequest, "title"},
		"a title of two lines":   {with(func(p *cloud.Post) { p.Title = "a\nb" }), http.StatusBadRequest, "title"},
		"a long title":           {with(func(p *cloud.Post) { p.Title = strings.Repeat("a", 256) }), http.StatusBadRequest, "title"},
		"no text":                {with(func(p *cloud.Post) { p.Text = "" }), http.StatusBadRequest, "text"},
		"a zero byte":            {with(func(p *cloud.Post) { p.Text = "a\x00" }), http.StatusBadRequest, "zero byte"},
		"another kind":           {with(func(p *cloud.Post) { p.Kind = "warning" }), http.StatusBadRequest, "kind"},
		"a long mark":            {with(func(p *cloud.Post) { p.Mark = strings.Repeat("a", 256) }), http.StatusBadRequest, "mark"},
		"another link":           {with(func(p *cloud.Post) { p.Link = "javascript:alert(1)" }), http.StatusBadRequest, "link"},
		"resolved with no mark":  {with(func(p *cloud.Post) { p.Kind, p.Mark = cloud.KindResolved, "" }), http.StatusBadRequest, "mark"},
		"a question of no mark":  {with(func(p *cloud.Post) { p.Kind, p.Mark = cloud.KindQuestion, "" }), http.StatusBadRequest, "mark"},
		"a word of no mark":      {word(func(p *cloud.Post) { p.Mark = "" }), http.StatusBadRequest, "mark"},
		"a word of no end":       {word(func(p *cloud.Post) { p.Ends = time.Time{} }), http.StatusBadRequest, "needs ends"},
		"a word that is over":    {word(func(p *cloud.Post) { p.Ends = time.Now().Add(-time.Second) }), http.StatusBadRequest, "ends is over"},
		"a word that never ends": {word(func(p *cloud.Post) { p.Ends = time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("", -10*60*60)) }), http.StatusBadRequest, "year 9999"},
		"an end that is no time": {`{"title":"a","text":"b","kind":"word","mark":"c","ends":"soon","from":"d"}`, http.StatusBadRequest, "ends a time such as"},
		"a word from nowhere":    {word(func(p *cloud.Post) { p.From = "" }), http.StatusBadRequest, "from is one line"},
		"a word from two lines":  {word(func(p *cloud.Post) { p.From = "a\nb" }), http.StatusBadRequest, "from is one line"},
		"an alert with an end":   {with(func(p *cloud.Post) { p.Ends = time.Now().Add(time.Hour) }), http.StatusBadRequest, "ends and from"},
		"an alert with a from":   {with(func(p *cloud.Post) { p.From = "a" }), http.StatusBadRequest, "ends and from"},
		"resolved of no request": {with(func(p *cloud.Post) { p.Kind, p.Mark = cloud.KindResolved, "other" }), http.StatusNotFound, "no request has this mark"},
		"the longest text":       {with(func(p *cloud.Post) { p.Text = strings.Repeat("a", 100<<10) }), http.StatusOK, ""},
		"one byte more":          {with(func(p *cloud.Post) { p.Text = strings.Repeat("a", 100<<10+1) }), http.StatusRequestEntityTooLarge, "102400 bytes"},
		"a huge body":            {strings.Repeat(" ", 1<<20+1), http.StatusRequestEntityTooLarge, "larger"},
	} {
		if s := c.calls(http.MethodPost, cloud.RequestsPath, key, one.body); s.status != one.status || !strings.Contains(s.Fault, one.says) {
			t.Errorf("%s is answered %d %q", name, s.status, s.Fault)
		}
	}
	add := func(role string) string {
		return c.asks(c.ann, "north", url.Values{"do": {"service"}, "name": {"other"}, "role": {role}}).Body
	}
	if page := add("seer"); !strings.Contains(page, "does not give the right ask") {
		t.Errorf("a service is added with a role that does not let it post:\n%s", page)
	}
	asks := full
	asks.Kind = cloud.KindQuestion
	asked := c.posted(key, asks)
	set := *c.north.set()
	set.Roles = map[string][]string{"patron": {}, "user": {"follow"}, "admin": staff.Rights()}
	set.Requests = nil
	c.north.applies(&set)
	for _, p := range []cloud.Post{full, wordOf("word")} {
		if s := c.posts(key, p); s.status != http.StatusForbidden || !strings.Contains(s.Fault, "ask") {
			t.Errorf("a service whose role lost the right is answered %d %q", s.status, s.Fault)
		}
	}
	set.Roles["user"] = []string{"ask", "follow"}
	c.north.applies(&set)
	for _, p := range []cloud.Post{full, wordOf("word")} {
		if s := c.posts(key, p); s.status != http.StatusConflict || !strings.Contains(s.Fault, "names no workflow for requests") {
			t.Errorf("a factory that takes no requests answers %d %q", s.status, s.Fault)
		}
	}
	if s := c.posts(key, asks); s.status != http.StatusOK || s.Request != asked {
		t.Errorf("a factory that takes no requests answers a question that was asked before %d %+v", s.status, s)
	}
	if asks.Mark = "new"; c.posts(key, asks).status != http.StatusConflict {
		t.Error("a factory that takes no requests takes a new question")
	}
}

func (f *factory) set() (set *engine.Set) {
	f.book.View(func(applied engine.Applied, _ engine.State) { set = applied.Sets[applied.Current] })
	return set
}

func (f *factory) applies(set *engine.Set) {
	f.t.Helper()
	next := *set
	if _, err := f.book.Apply(&next, patron); err != nil {
		f.t.Fatal(err)
	}
	f.send()
}

func TestARepeatedAlertIsAnsweredWithItsOpenRequestWhileNoMachineIsPrime(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key := c.service("monitor", "user")
	var all sync.WaitGroup
	var ids [4]string
	for i := range ids {
		all.Go(func() {
			if s := c.posts(key, full); s.status == http.StatusOK {
				ids[i] = s.Request
			}
		})
	}
	all.Wait()
	if ids[0] == "" || len(slices.Compact(ids[:])) != 1 {
		t.Fatalf("one fault is answered with the requests %q", ids)
	}
	fine := full
	fine.Kind = cloud.KindResolved
	if got := c.posted(key, fine); got != ids[0] {
		t.Errorf("it is noted as resolved in %s, and not in %s", got, ids[0])
	}
	if s := c.reads(key, ids[0]); s.status != http.StatusOK || s.State != "waits for a machine" || s.Mark != "disk" {
		t.Errorf("before a machine took it the service reads %d %+v", s.status, s)
	}
	c.carriesOut()
	if s := c.reads(key, ids[0]); s.State != "open" || s.Request != ids[0] || s.Count != 4 || s.Step != "idea" || s.Resolved.IsZero() || s.Last.IsZero() {
		t.Errorf("after a machine took it the service reads %+v", s)
	}
}

func TestAServiceReadsOnlyWhatBecameOfItsOwnRequests(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key, other := c.service("monitor", "admin"), c.service("sensor", "user")
	own, theirs, waits := c.posted(key, full), c.posted(other, full), ""
	c.carriesOut()
	waits = c.posted(other, cloud.Post{Title: "Another", Text: "a"})
	none := c.reads(key, "sto_none")
	for name, id := range map[string]string{"of another service": theirs, "of another service that waits": waits, "of a person": "sto_1"} {
		if s := c.reads(key, id); s.status != http.StatusNotFound || s.Fault != none.Fault || none.status != s.status || s.Request != "" {
			t.Errorf("a request %s is answered %d %+v", name, s.status, s)
		}
	}
	if s := c.reads(key, own); s.status != http.StatusOK || s.State != "open" || s.Step != "idea" || s.Count != 1 {
		t.Errorf("the own request is answered %d %+v", s.status, s)
	}
	again := c.posted(key, full)
	if err := c.north.book.Move(own, "binned", "", "no fault", patron); err != nil {
		t.Fatal(err)
	}
	c.north.send()
	if s := c.reads(key, own); again != own || s.State != "ended" || !s.Ended || s.Step != "binned" {
		t.Errorf("the closed request is answered %+v", s)
	}
	predicted := c.posted(key, full)
	c.carriesOut()
	if s := c.reads(key, own); s.Request != predicted || s.State != "open" || s.Earlier != own || s.Count != 2 {
		t.Errorf("an alert that came as its request closed is in %s, and is answered %+v", predicted, s)
	}
	unmarked := c.posted(key, cloud.Post{Title: "No mark", Text: "a"})
	set := *c.north.set()
	set.Requests = nil
	c.north.applies(&set)
	c.carriesOut()
	if s := c.reads(key, unmarked); s.State != "refused" || !strings.Contains(s.Reason, "names no workflow for requests") {
		t.Errorf("the refused request is answered %+v", s)
	}
}

func TestAServiceKeepsItsKeyAndReachesOnlyItsOwnRequestsOnceTheFactoryDescribesNoRole(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key := c.service("monitor", "admin")
	c.posted(key, full)
	c.carriesOut()
	set := *c.north.set()
	set.Roles = nil
	c.north.applies(&set)
	other := c.service("sensor", "")
	own, theirs := c.posted(key, full), c.posted(other, full)
	c.carriesOut()
	for name, one := range map[string]struct {
		key, own, theirs string
		count            int
	}{"that had a role": {key, own, theirs, 2}, "without a role": {other, theirs, own, 1}} {
		if s := c.reads(one.key, one.own); s.status != http.StatusOK || s.State != "open" || s.Step != "idea" || s.Count != one.count {
			t.Errorf("a service %s reads of its own request %d %+v", name, s.status, s)
		}
		none := c.reads(one.key, "sto_none")
		for whose, id := range map[string]string{"of the other service": one.theirs, "of a person": "sto_1"} {
			if s := c.reads(one.key, id); s.status != http.StatusNotFound || s.Fault != none.Fault || s.Request != "" {
				t.Errorf("a service %s reads of the request %s %d %+v", name, whose, s.status, s)
			}
		}
		c.opensNothingElse(one.key)
	}
}

func TestWhatAServicePostsAboveTheLimitIsCountedInOneRequestAndItIsToldToWait(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key := c.service("monitor", "user")
	fault := func(n int) cloud.Post {
		return cloud.Post{Title: fmt.Sprintf("Fault %d", n), Text: "a", Mark: fmt.Sprint(n)}
	}
	first := c.posted(key, fault(1))
	for n := 2; n <= 20; n++ {
		c.posted(key, fault(n))
	}
	above := func(n int) string {
		t.Helper()
		s := c.posts(key, fault(n))
		if s.status != http.StatusTooManyRequests || s.Request == "" || s.Wait < 3000 || s.Wait > 3600 || s.header.Get("Retry-After") != fmt.Sprint(s.Wait) {
			t.Errorf("post %d is answered %d %+v", n, s.status, s)
		}
		return s.Request
	}
	notice := above(21)
	if again := above(22); again != notice {
		t.Errorf("the posts above the limit are counted in %s and %s", notice, again)
	}
	if got := c.posted(key, fault(1)); got != first {
		t.Errorf("a repeat of an open request is in %s, and not in %s", got, first)
	}
	c.posted(c.service("sensor", "user"), fault(1))
	c.carriesOut()
	if again := above(23); again != notice {
		t.Errorf("after a machine took them the next is counted in %s, and not in %s", again, notice)
	}
	c.carriesOut()
	if s := c.reads(key, notice); s.State != "open" || s.Count != 3 {
		t.Errorf("the notice is %+v", s)
	}
	if page := c.ann.Open(c.server + "/f/north/inbox"); !strings.Contains(page.Body, "monitor posts too much") || strings.Contains(page.Body, "Fault 21") {
		t.Errorf("the inbox shows\n%s", page.Body)
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.acts SET made = made - interval '1 hour'")
	c.posted(key, fault(24))
}

func TestAQuestionPostedAgainIsAnsweredWithItsFirstRequest(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key, other := c.service("monitor", "user"), c.service("sensor", "user")
	c.carriesOut()
	asks := cloud.Post{Title: "Which disk?", Text: "May it be cleared?", Kind: cloud.KindQuestion, Mark: full.Mark}
	first := c.posted(key, asks)
	again := func(when string) {
		t.Helper()
		before := len(c.north.kept)
		if got := c.posted(key, asks); got != first {
			t.Errorf("%s the question is answered with %s, and not with %s", when, got, first)
		}
		c.carriesOut()
		if len(c.north.kept) != before {
			t.Errorf("%s the question that came again added %d events", when, len(c.north.kept)-before)
		}
	}
	if got := c.posted(key, asks); got != first {
		t.Errorf("before a machine took it the question is answered with %s, and not with %s", got, first)
	}
	before := len(c.north.kept)
	c.carriesOut()
	if n := len(c.north.kept) - before; n != 1 {
		t.Errorf("one question that was posted twice added %d events", n)
	}
	again("while its request is open")
	if s := c.reads(key, first); s.State != "open" || s.Mark != asks.Mark || s.Count != 0 || !s.Last.IsZero() {
		t.Errorf("the question is read as %+v", s)
	}
	alert := c.posted(key, full)
	if repeated := c.posted(key, full); alert == first || repeated != alert {
		t.Errorf("the alerts with the mark of the question %s are in %s and %s", first, alert, repeated)
	}
	if theirs := c.posted(other, asks); theirs == first || theirs == alert {
		t.Errorf("the question of another service is in %s", theirs)
	}
	c.carriesOut()
	if s := c.reads(key, alert); s.Count != 2 {
		t.Errorf("the alert is read as %+v", s)
	}
	c.north.must(c.north.book.Move(first, "binned", "", "answered", patron))
	c.north.send()
	again("after its end")
}

func TestAServiceReadsTheAnswersToItsRequestAndNothingElseOfTheFactory(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key, other := c.service("monitor", "user"), c.service("sensor", "user")
	id := c.posted(key, cloud.Post{Title: "Which disk?", Text: "May it be cleared?", Kind: cloud.KindQuestion, Mark: "disk"})
	c.carriesOut()
	if s := c.reads(key, id); s.status != http.StatusOK || len(s.Messages) != 0 {
		t.Errorf("before an answer the service reads %d %s", s.status, s.body)
	}
	ann := engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{engine.Orchestrator}}
	conductor := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	writes := func(text string, by engine.Actor) {
		t.Helper()
		_, err := c.north.book.WriteMessage(id, text, by)
		c.north.must(err)
	}
	tells := func(text string, by engine.Actor) {
		t.Helper()
		_, err := c.north.book.Tell(id, text, by)
		c.north.must(err)
	}
	writes("The one in the hall.\nClear it.", ann)
	tells("hidden: be quick", ann)
	tells("hidden: look at the lamp", conductor)
	c.north.must(c.north.book.Move(id, "binned", "", "hidden: it was answered", patron))
	writes("And the red one.", conductor)
	_, err := c.north.book.ReceiveMessage(id, engine.Message{From: "eve", To: "north", Way: "chat", WayID: "1", Text: "hidden: hello"}, machine)
	c.north.must(err)
	writes("hidden: hello eve", ann)
	c.north.send()

	var want []cloud.Answered
	c.north.book.View(func(_ engine.Applied, state engine.State) {
		for _, m := range state.Items[id].Messages[:2] {
			want = append(want, cloud.Answered{Text: m.Text, At: m.At.UTC()})
		}
	})
	s := c.reads(key, id)
	if s.status != http.StatusOK || s.State != "ended" || !slices.Equal(s.Messages, want) || want[0].Text != "The one in the hall.\nClear it." || want[1].Text != "And the red one." {
		t.Errorf("the service reads %d %s, and not the messages %+v", s.status, s.body, want)
	}
	for _, e := range c.north.kept {
		for _, name := range []string{e.Actor, e.Host} {
			if name != "" && name != "monitor" && strings.Contains(s.body, name) {
				t.Errorf("the service reads the name %q in %s", name, s.body)
			}
		}
	}
	for _, not := range []string{"hidden", "eve"} {
		if strings.Contains(s.body, not) {
			t.Errorf("the service reads %q in %s", not, s.body)
		}
	}
	none := c.reads(other, "sto_none")
	if s := c.reads(other, id); s.status != http.StatusNotFound || s.body != none.body {
		t.Errorf("another service reads %d %s", s.status, s.body)
	}
	c.gives(url.Values{"do": {"out"}, "name": {"monitor"}})
	if s := c.reads(key, id); s.status != http.StatusUnauthorized || len(s.Messages) != 0 {
		t.Errorf("a service that was taken out reads %d %s", s.status, s.body)
	}
}

func TestAWordIsTakenOnceAndTouchesNoRequest(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key, other := c.service("monitor", "user"), c.service("sensor", "user")
	asks := cloud.Post{Title: "Which disk?", Text: "May it be cleared?", Kind: cloud.KindQuestion, Mark: full.Mark}
	alert, question := c.posted(key, full), c.posted(key, asks)
	c.carriesOut()
	before, asked := len(c.north.kept), c.reads(key, question).body

	said, theirs := wordOf(full.Mark), wordOf(full.Mark)
	said.Link, theirs.From = "https://watch.example/2", "monitor"
	c.tells(key, said)
	c.tells(key, said)
	c.tells(other, theirs)
	c.carriesOut()
	if n := len(c.north.kept) - before; n != 0 {
		t.Errorf("the words added %d events", n)
	}
	if s := c.reads(key, alert); s.Count != 1 {
		t.Errorf("after a word with its mark the alert is read as %+v", s)
	}
	if s := c.reads(key, question); s.body != asked {
		t.Errorf("after a word with its mark the question is read as %s, and not as %s", s.body, asked)
	}

	given := c.words()
	if len(given) != 2 {
		t.Fatalf("the words of two services are handed on as %+v", given)
	}
	for i, want := range []struct {
		by   string
		post cloud.Post
	}{{"monitor", said}, {"sensor", theirs}} {
		a, p := given[i], want.post
		if a.What != cloud.ActWord || a.By != want.by || a.About != "" || a.Alert != nil || a.Word == nil || a.Story == nil ||
			*a.Word != (cloud.Word{Mark: p.Mark, Ends: p.Ends, From: p.From}) || a.Story.Title != p.Title || a.Story.Text != p.Text || a.Story.Link != p.Link {
			t.Errorf("the word %+v of %s is handed on as %+v %+v %+v", p, want.by, a, a.Word, a.Story)
		}
	}
	for _, a := range given {
		c.north.must(c.north.book.Note(cloud.OpRefused, "", map[string]string{"What": a.What}, engine.Actor{Name: a.By, Kind: ledger.KindPerson, Place: cloud.Web, Act: a.ID}))
	}
	c.north.send()
	c.tells(key, said)
	if again := c.words(); len(again) != 0 {
		t.Errorf("a word that was carried out and posted again is handed on as %+v", again)
	}

	c.tells(key, wordOf("lamp"))
	lamp := full
	lamp.Mark = "lamp"
	if id := c.posted(key, lamp); id == alert || id == question || c.posted(key, lamp) != id {
		t.Errorf("an alert with the mark of a word is in %s", id)
	}
}

func TestWordsAndRequestsOfAServiceShareOneLimit(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	key := c.service("monitor", "user")
	fault := func(n int) cloud.Post { return cloud.Post{Title: "Fault", Text: "a", Mark: fmt.Sprint(n)} }
	for n := range store.StartsAnHour - 1 {
		c.posted(key, fault(n))
	}
	first, next := wordOf("first"), wordOf("next")
	c.tells(key, first)
	if s := c.posts(key, next); s.status != http.StatusTooManyRequests || s.Request != "" || strings.Contains(s.body, "taken") || !strings.Contains(s.Fault, "was not kept") ||
		s.Wait < 3000 || s.Wait > 3600 || s.header.Get("Retry-After") != fmt.Sprint(s.Wait) {
		t.Errorf("a word above the limit is answered %d %s", s.status, s.body)
	}
	c.tells(key, first)
	c.carriesOut()
	if page := c.ann.Open(c.server + "/f/north/inbox"); !strings.Contains(page.Body, "Fault") || strings.Contains(page.Body, "posts too much") {
		t.Errorf("after a word above the limit the inbox shows\n%s", page.Body)
	}
	if s := c.posts(key, fault(store.StartsAnHour)); s.status != http.StatusTooManyRequests || s.Request == "" {
		t.Errorf("an alert above the limit is answered %d %s", s.status, s.body)
	}
	if given := c.words(); len(given) != 1 || given[0].Word.Mark != first.Mark {
		t.Errorf("the words that are handed on are %+v", given)
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.acts SET made = made - interval '1 hour'")
	c.tells(key, next)
}
