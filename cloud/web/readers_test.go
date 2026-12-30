package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

const onlyReads = "This sign-in only reads."

func readsWith(b *browsertest.Browser, server, key string) *browsertest.Page {
	return b.Submit(b.Open(server+"/auth/key"), "/auth/key", url.Values{"key": {key}})
}

func (c *club) readerKey(name string) string {
	c.t.Helper()
	return c.keyOn(c.asks(c.ann, "north", url.Values{"do": {"reader"}, "name": {name}}))
}

func (c *club) reader(key string) *browsertest.Browser {
	c.t.Helper()
	b := browsertest.New(c.t, nil)
	if page := readsWith(b, c.server, key); page.Status != http.StatusSeeOther || page.Header.Get("Location") != "/f/north/" {
		c.t.Fatalf("the key of a reader is answered %d %s\n%s", page.Status, page.Header.Get("Location"), page.Body)
	}
	return b
}

func TestAReadersKeyIsShownOnceAndWhatItOpensEndsWithIt(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	seer := c.member("bo", "seer")
	if page := c.asks(seer, "north", url.Values{"do": {"reader"}, "name": {"theirs"}}); page.Status != http.StatusNotFound {
		t.Errorf("who does not manage adds a reader: %d", page.Status)
	}
	first := c.readerKey("looker")
	if page := c.ann.Open(c.server + "/f/north/members/member-looker"); page.Status != http.StatusOK || strings.Contains(page.Body, first) {
		t.Errorf("the view of the reader that is opened again answers %d\n%s", page.Status, page.Body)
	}

	b := browsertest.New(t, nil)
	foreign := &browsertest.Page{URL: &url.URL{Scheme: "https", Host: "evil.example", Path: "/"}}
	if page := b.Post(foreign, c.server+"/auth/key", url.Values{"key": {first}}); page.Status != http.StatusForbidden || b.Cookie(c.server, "satelle-session") != nil {
		t.Errorf("a form of another site signs a browser in: %d", page.Status)
	}
	asks := b.Open(c.server + "/auth/key")
	if page := b.Post(asks, "/auth/key?key="+first, nil); page.Status != http.StatusForbidden || b.Cookie(c.server, "satelle-session") != nil {
		t.Errorf("a key in the address signs a browser in: %d", page.Status)
	}
	wrong := strings.Repeat("w", len(first))
	if page := readsWith(b, c.server, wrong); page.Status != http.StatusForbidden || !strings.Contains(page.Body, "This is not the key of a reader") || strings.Contains(page.Body, wrong) {
		t.Errorf("a wrong key is answered %d\n%s", page.Status, page.Body)
	}

	came := readsWith(b, c.server, first)
	given := (&http.Response{Header: came.Header}).Cookies()
	if len(given) != 1 || given[0].MaxAge < 1 || given[0].MaxAge > 3600 || !given[0].HttpOnly {
		t.Fatalf("for the key a browser is given %v", came.Header)
	}
	at := b.Follow(came)
	if at.Status != http.StatusOK || at.URL.Path != "/f/north/" {
		t.Fatalf("the key leads to %s, which answers %d\n%s", at.URL, at.Status, at.Body)
	}
	secret := given[0].Value[strings.LastIndex(given[0].Value, ".")+1:]
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	var tables, held int
	if err := conn.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE rows LIKE '%' || $1 || '%' OR rows LIKE '%' || $2 || '%')
		FROM (SELECT query_to_xml(format('SELECT * FROM cloud.%I', tablename), true, true, '')::text AS rows FROM pg_tables WHERE schemaname = 'cloud') t`, first, secret).Scan(&tables, &held); err != nil {
		t.Fatal(err)
	}
	if tables == 0 || held != 0 {
		t.Errorf("%d of %d tables hold the key or what was given for it", held, tables)
	}
	for _, seen := range []string{came.URL.String(), came.Header.Get("Location"), at.URL.String(), at.Body, c.Log.String()} {
		if strings.Contains(seen, first) || strings.Contains(seen, wrong) || strings.Contains(seen, secret) {
			t.Errorf("the key, or what was given for it, stands in %s", seen)
		}
	}

	closed := func(when string, b *browsertest.Browser) {
		t.Helper()
		if page := b.Open(c.server + "/f/north/now"); page.Status != http.StatusSeeOther || !strings.HasPrefix(page.Header.Get("Location"), "/auth/login") {
			t.Errorf("%s the browser is answered %d\n%s", when, page.Status, page.Body)
		}
	}
	refused := func(when, key string) {
		t.Helper()
		if page := readsWith(browsertest.New(t, nil), c.server, key); page.Status != http.StatusForbidden {
			t.Errorf("%s the key is answered %d", when, page.Status)
		}
	}
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.readings SET expires = expires - interval '1 hour'")
	closed("after an hour", b)

	b = c.reader(first)
	second := c.keyOn(c.asks(c.ann, "north", url.Values{"do": {"rekey"}, "name": {"looker"}, "sure": {"yes"}}))
	closed("after the key was replaced", b)
	refused("after it was replaced", first)
	b = c.reader(second)
	c.gives(url.Values{"do": {"out"}, "name": {"looker"}})
	closed("after the reader was taken out", b)
	refused("after the reader was taken out", second)
	third := c.readerKey("looker")
	closed("after the reader was added again", b)
	refused("after the reader was added again", second)
	c.reader(third)
}

func TestAReaderSeesWhatTheRightSeeShowsAndNothingBeyond(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	c.north.finds(missing("quill", engine.KindLimit))
	seer := c.member("bo", "seer")
	key := c.readerKey("looker")
	parts := regexp.MustCompile(`(?s)<header.*?</header>|<form.*?</form>|<script.*?</script>|<[^>]*>|\b\d+[smhd]\b`)
	says := func(page *browsertest.Page) string {
		return strings.Join(strings.Fields(parts.ReplaceAllString(page.Body, " ")), " ")
	}
	paths := []string{"/f/north/", "/events?factory=north"}
	for _, path := range viewsOf {
		if path != "members" {
			paths = append(paths, "/f/north/"+path)
		}
	}
	for who, reader := range map[string]*browsertest.Browser{"a reader": c.reader(key), "a check": c.check(pair)} {
		c.onlySees(who, reader, seer, paths, says)
	}
	c.opensNothingElse(key)
	if s := c.posts(key, full); s.status != http.StatusUnauthorized {
		t.Errorf("the key of a reader posts an alert, and is answered %d %+v", s.status, s)
	}
}

func (c *club) onlySees(who string, reader, seer *browsertest.Browser, paths []string, says func(*browsertest.Page) string) {
	t := c.t
	t.Helper()
	for _, path := range paths {
		got, want := reader.Follow(reader.Open(c.server+path)), seer.Follow(seer.Open(c.server+path))
		if want.Status != http.StatusOK || got.Status != want.Status || got.URL.String() != want.URL.String() {
			t.Errorf("%s answers %s %d at %s, and a person with the right see %d at %s", path, who, got.Status, got.URL, want.Status, want.URL)
		}
		if strings.Contains(got.Body, `method="post"`) {
			t.Errorf("%s offers %s a form that changes something:\n%s", path, who, got.Body)
		}
		if says(got) != says(want) {
			t.Errorf("%s says to %s\n%s\nand to a person with the right see\n%s", path, who, says(got), says(want))
		}
	}
	if story := reader.Open(c.server + "/f/north/stories/sto_1"); !strings.Contains(says(story), "Ode to rain") {
		t.Errorf("the page of a story says to %s\n%s", who, says(story))
	}

	for _, path := range []string{"/f/north/members", "/f/north/members/member-bo", "/f/north/slack", "/f/north/github", "/f/south/", "/f/south/now", "/f/south/stories/sto_1", "/events?factory=south"} {
		c.sameAsNone(reader, who, path)
	}
	if list := reader.Open(c.server + "/f/"); list.Status != http.StatusOK || !strings.Contains(list.Body, "north") || strings.Contains(list.Body, "south") {
		t.Errorf("the list of the factories answers %s %d\n%s", who, list.Status, list.Body)
	}
	for _, path := range []string{"/settings", "/keys", "/clients", "/clients/change", "/device", "/oauth/authorize", cloud.LogzPath, "/replay"} {
		if page := reader.Open(c.server + path); page.Status != http.StatusForbidden || !strings.Contains(page.Body, onlyReads) {
			t.Errorf("%s answers %s %d\n%s", path, who, page.Status, page.Body)
		}
	}
}

func TestNothingThatAReaderSendsIsDoneOrRecorded(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	number := c.north.finds(missing("quill", engine.KindLimit))[0]
	var asked cloud.Device
	if status := post(t, c.server+cloud.DevicePath, cloud.Asked{Machine: "nut"}, &asked); status != http.StatusOK {
		t.Fatalf("a machine that asks is answered %d", status)
	}
	readers := map[string]*browsertest.Browser{"a reader": c.reader(c.readerKey("looker")), "a check": c.check(pair)}
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	kept := func() (rows string) {
		t.Helper()
		for _, table := range []string{"acts", "events", "cleared", "members", "invitations", "devices", "clients", "readings", "checks", "check_sessions"} {
			var text string
			if err := conn.QueryRow(t.Context(), "SELECT coalesce(string_agg(r::text, chr(10) ORDER BY r::text), '') FROM cloud."+table+" r").Scan(&text); err != nil {
				t.Fatal(err)
			}
			rows += table + ":\n" + text + "\n"
		}
		return rows
	}
	for who, reader := range readers {
		c.changesNothing(who, reader, number, asked.Word, kept)
	}
	if n := c.number("SELECT count(*) FROM cloud.visits WHERE account NOT IN (SELECT id FROM cloud.accounts)"); n != 0 || strings.Contains(c.Log.String(), "a visit to") {
		t.Errorf("%d visits of a check are recorded, and the log says\n%s", n, c.Log.String())
	}
}

func (c *club) changesNothing(who string, reader *browsertest.Browser, number uint64, word string, kept func() string) {
	t := c.t
	t.Helper()
	before := kept()
	page := reader.Open(c.server + "/f/north/stories/sto_1")
	refused := func(what string, got *browsertest.Page) {
		t.Helper()
		if got.Status != http.StatusForbidden || !strings.Contains(got.Body, onlyReads) {
			t.Errorf("%s of %s is answered %d\n%s", what, who, got.Status, got.Body)
		}
	}
	act := "/f/north/acts/act_" + strings.Repeat("1", 32)
	for what, sent := range map[string]struct {
		path   string
		values url.Values
	}{
		"a request":              {act, url.Values{"what": {"request"}, "text": {"A lamp"}}},
		"a start":                {act, url.Values{"what": {"start"}, "about": {"monday"}}},
		"an answer":              {act, url.Values{"what": {"answer"}, "about": {"sto_1"}, "answer": {"yes"}}},
		"a change of a story":    {"/f/north/stories/sto_1", url.Values{"title": {"Ode to snow"}}},
		"a clearing of a limit":  {fmt.Sprintf("/f/north/needs/%d/clear", number), url.Values{"event": {fmt.Sprint(number)}}},
		"an invitation":          {"/f/north/members", url.Values{"do": {"invite"}, "address": {"x@example.com"}, "name": {"x"}, "role": {"user"}}},
		"a removal of a machine": {"/f/north/machines/1/remove", url.Values{"sure": {"yes"}}},
		"a yes to a machine":     {"/device", url.Values{"user_code": {word}, "decision": {"approve"}}},
		"a yes to a client":      {"/oauth/authorize", url.Values{"decision": {"allow"}}},
		"a sign-out":             {"/auth/logout", nil},
	} {
		refused(what, reader.Post(page, sent.path, sent.values))
	}
	uploads := &browsertest.Page{URL: page.URL, Body: `<form method="post" action="` + act + `"></form>`}
	refused("an upload", reader.Upload(uploads, act, "files", url.Values{"what": {"tell"}, "about": {"sto_1"}}, browsertest.File{Name: "a.txt", Type: "text/plain", Content: strings.NewReader("a")}))
	if after := kept(); after != before {
		t.Errorf("what %s sent changed\n%s\nto\n%s", who, before, after)
	}
	if again := reader.Open(c.server + "/f/north/now"); again.Status != http.StatusOK {
		t.Errorf("after that the pages answer %s %d", who, again.Status)
	}
}
