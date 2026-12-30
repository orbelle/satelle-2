package web_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	replayLink = `href="/replay"`
	itsRows    = "SELECT string_agg(to_jsonb(i)::text, '' ORDER BY i.id) FROM cloud.live_items i JOIN cloud.factories f ON f.id = i.factory WHERE f.name = 'north'"
	spoils     = "UPDATE cloud.live_items SET title = 'A wrong title' WHERE id = 'sto_1'"
)

func numberIn(l *large, factory string) string {
	l.t.Helper()
	return l.one("SELECT id::text FROM cloud.factories WHERE name = $1", factory)
}

func replayEnds(t *testing.T, open func() string) (body string) {
	t.Helper()
	testutil.Until(t, 20*time.Millisecond, "the page says that the replay ended", func() bool {
		body = open()
		return strings.Contains(body, "ended at ")
	}, func() string { return body })
	return body
}

func TestOnlyTheOwnerOfTheServerStartsAReplay(t *testing.T) {
	t.Parallel()
	c := newClub(t, cloudtest.New(t))
	c.founded("south")
	l := &large{Stage: c.Stage, t: t}
	member, visitor := c.member("bo", "admin"), browsertest.New(t, nil)
	cloudtest.Exec(t, c.Owner, spoils)
	before, north := l.one(itsRows), numberIn(l, "north")
	replays := func() string { return l.one("SELECT count(*)::text FROM cloud.replays") }

	if page := visitor.Open(c.server + "/replay"); page.Status != http.StatusSeeOther || !strings.HasPrefix(page.Header.Get("Location"), "/auth/login") {
		t.Errorf("a visitor is answered %d and led to %q", page.Status, page.Header.Get("Location"))
	}
	settings := member.Open(c.server + "/settings")
	if settings.Status != http.StatusOK || strings.Contains(settings.Body, replayLink) {
		t.Errorf("the settings of a member answer %d and lead to the replay:\n%s", settings.Status, settings.Body)
	}
	form := url.Values{"form": {settings.Field("form")}, "factory": {north}}
	for what, page := range map[string]*browsertest.Page{"who opens the page": member.Open(c.server + "/replay"), "who starts a replay": member.Post(settings, "/replay", form)} {
		if page.Status != http.StatusForbidden || !strings.Contains(page.Body, "Only the owner of this server") {
			t.Errorf("a member with every right in the factory %s is answered %d:\n%s", what, page.Status, page.Body)
		}
	}
	if n := replays(); n != "0" || l.one(itsRows) != before {
		t.Errorf("a member started %s replays", n)
	}

	settings = c.ann.Open(c.server + "/settings")
	if !strings.Contains(settings.Body, replayLink) {
		t.Fatalf("the settings of the owner do not lead to the replay:\n%s", settings.Body)
	}
	page := c.ann.Open(c.server + "/replay")
	if done := c.ann.Submit(page, "/replay", url.Values{"factory": {north}}); done.Status != http.StatusSeeOther || done.Header.Get("Location") != "/replay" {
		t.Fatalf("the owner is answered %d:\n%s", done.Status, done.Body)
	}
	replayEnds(t, func() string { return c.ann.Open(c.server + "/replay").Body })
	if n, of := replays(), l.one("SELECT string_agg(factory::text, ' ') FROM cloud.replays"); n != "1" || of != north {
		t.Errorf("the owner started %s replays, of %s and not of %s", n, of, north)
	}
	if title := l.one("SELECT title FROM cloud.live_items WHERE id = 'sto_1' AND factory = $1", north); title != "Ode to rain" {
		t.Errorf("after the replay the story is called %q", title)
	}
}

func TestNoStartAndNoPageStartsAReplay(t *testing.T) {
	t.Parallel()
	c := copied(t, false, "")
	l := &large{Stage: c.Stage, t: t}
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	f.story("sto_1", "Ode to rain")
	f.send()
	c.Settle()
	cloudtest.Exec(t, c.Owner, spoils)
	before := l.one(itsRows)
	conn := cloudtest.Connect(t, c.Owner)
	defer conn.Close(t.Context())
	held, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(t.Context())
	if _, err := held.Exec(t.Context(), "LOCK TABLE cloud.replays IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}

	c.starts(" of the next release")
	c.Settle()
	for server := range c.servers {
		if body := c.page(server, "/f/north/stories"); !strings.Contains(body, "A wrong title") {
			t.Errorf("copy %d does not show the rows as they are:\n%s", server, body)
		}
		c.page(server, "/f/north/now")
		c.page(server, "/settings")
	}
	c.Settle()
	if after := l.one(itsRows); after != before {
		t.Errorf("the rows are\n%s\nand were\n%s", after, before)
	}
	if waits := l.one("SELECT count(*)::text FROM pg_locks WHERE NOT granted AND relation = 'cloud.replays'::regclass"); waits != "0" {
		t.Errorf("%s statements ask for the replays although nobody started one", waits)
	}
	if made := l.one("SELECT count(*)::text FROM pg_class WHERE relnamespace = 'cloud'::regnamespace AND starts_with(relname, 'remade')"); made != "0" {
		t.Errorf("%s tables of a replay were made", made)
	}
}

func TestThePagesAreAnsweredWhileAReplayRunsAndSayHowFarItIs(t *testing.T) {
	t.Parallel()
	c := copied(t, true, "")
	l := &large{Stage: c.Stage, t: t}
	f := joined(t, signedIn(t, c.servers[0], c.hub, c.browser), "north")
	f.story("sto_1", "Ode to rain")
	for i := range 600 {
		f.story(fmt.Sprintf("sto_more_%d", i), "More")
	}
	f.send()
	c.Settle()
	const inPart, atEnd = 1, 2
	cloudtest.Exec(t, c.Owner, spoils,
		`CREATE FUNCTION cloud.holds() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			PERFORM pg_advisory_xact_lock(77, CASE WHEN NEW.ended IS NULL THEN 1 ELSE 2 END);
			RETURN NEW;
		END $$`,
		"CREATE TRIGGER holds BEFORE UPDATE ON cloud.replays FOR EACH ROW WHEN (NEW.ended IS NOT NULL OR OLD.reached > 0 AND NEW.reached = OLD.reached) EXECUTE FUNCTION cloud.holds()")
	conn := cloudtest.Connect(t, c.Owner)
	defer conn.Close(t.Context())
	does := func(statement string, at int) {
		t.Helper()
		if _, err := conn.Exec(t.Context(), statement, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []int{inPart, atEnd} {
		does("SELECT pg_advisory_lock(77, $1)", at)
	}
	reaches := func(at int) {
		t.Helper()
		testutil.Until(t, 5*time.Millisecond, fmt.Sprintf("the replay comes to %d", at), func() bool {
			return l.one("SELECT count(*)::text FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND classid = 77 AND objid = $1", at) == "1"
		}, func() string { return c.Log.String() })
	}
	b := browsertest.New(t, &http.Transport{ResponseHeaderTimeout: 30 * time.Second})
	b.SetCookie(c.servers[0], c.browser.Cookie(c.servers[0], "satelle-session"))
	open := func(path string) string {
		t.Helper()
		page := b.Open(c.servers[0] + path)
		if page.Status != http.StatusOK {
			t.Errorf("while the replay runs %s answers %d:\n%s", path, page.Status, page.Body)
		}
		return page.Body
	}
	pages := func(when string) {
		t.Helper()
		if body := open("/f/north/stories?q=sto_1"); !strings.Contains(body, "A wrong title") {
			t.Errorf("%s the list does not show the rows of before:\n%s", when, body)
		}
		for _, path := range []string{"/f/", "/f/north/now", "/f/north/stories/sto_1", "/settings"} {
			open(path)
		}
	}

	if done := b.Submit(b.Open(c.servers[0]+"/replay"), "/replay", url.Values{"factory": {numberIn(l, "north")}}); done.Status != http.StatusSeeOther {
		t.Fatalf("the replay is answered %d:\n%s", done.Status, done.Body)
	}
	reaches(inPart)
	pages("between two parts")
	if body := open("/replay"); !strings.Contains(body, "runs since ") || !strings.Contains(body, fmt.Sprintf("event 500 of %d", len(f.kept))) || strings.Contains(body, "Write anew") {
		t.Errorf("while the replay runs the page says:\n%s", body)
	}
	f.story("sto_late", "Ode to snow")
	f.send()
	if body := open("/f/north/stories?q=sto_late"); !strings.Contains(body, "Ode to snow") {
		t.Errorf("a story that came while the replay runs is not on the next load of the list:\n%s", body)
	}
	does("SELECT pg_advisory_unlock(77, $1)", inPart)
	reaches(atEnd)
	pages("while the rows are exchanged")
	if body := open("/replay"); !strings.Contains(body, "runs since ") {
		t.Errorf("while the rows are exchanged the page says:\n%s", body)
	}
	does("SELECT pg_advisory_unlock(77, $1)", atEnd)
	if body := replayEnds(t, func() string { return open("/replay") }); !strings.Contains(body, fmt.Sprintf("with event %d", len(f.kept))) || !strings.Contains(body, "Write anew") {
		t.Errorf("after the replay the page says:\n%s", body)
	}
	for q, title := range map[string]string{"sto_1": "Ode to rain", "sto_late": "Ode to snow"} {
		if body := open("/f/north/stories?q=" + q); !strings.Contains(body, title) {
			t.Errorf("after the replay the list does not show %s:\n%s", title, body)
		}
	}
	for change, says := range map[string]string{
		"ended = now(), fault = 'event 7 cannot be worked in'": "event 7 cannot be worked in. The rows are as they were before.",
		"ended = NULL, told = now() - interval '2 minutes'":    "cut off after event ",
	} {
		cloudtest.Exec(t, c.Owner, "UPDATE cloud.replays SET "+change)
		if body := open("/replay"); !strings.Contains(body, says) || strings.Contains(body, "runs since ") || !strings.Contains(body, "Write anew") {
			t.Errorf("after a replay with %s the page says:\n%s", change, body)
		}
	}
}
