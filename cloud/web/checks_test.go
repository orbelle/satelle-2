package web_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

func newChecked(t *testing.T) (*club, cloudtest.Check) {
	t.Helper()
	pair := cloudtest.NewCheck(t)
	s := cloudtest.New(t)
	s.Checks, s.CheckFactory = []cloudtest.Check{pair}, "north"
	s.Store = blobtest.New(t)
	c := newClub(t, s)
	c.founded("south")
	return c, pair
}

func (c *club) check(pair cloudtest.Check) *browsertest.Browser {
	c.t.Helper()
	b := browsertest.New(c.t, nil)
	if page := pair.SignIn(c.t, b, c.server); page.Status != http.StatusSeeOther || page.Header.Get("Location") != "/f/north/" {
		c.t.Fatalf("the proof of a check is answered %d %s\n%s\n%s", page.Status, page.Header.Get("Location"), page.Body, c.Log.String())
	}
	return b
}

func (c *club) sessionOf(b *browsertest.Browser) string {
	c.t.Helper()
	cookie := b.Cookie(c.server, "satelle-session")
	if cookie == nil {
		c.t.Fatal("the browser has no session")
	}
	return cookie.Value
}

func (c *club) asksHub(method, path, session string, into any) int {
	c.t.Helper()
	r, err := http.NewRequestWithContext(c.t.Context(), method, c.hub+path, strings.NewReader("{}"))
	if err != nil {
		c.t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+session)
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer answer.Body.Close()
	if err := json.NewDecoder(answer.Body).Decode(into); err != nil {
		c.t.Fatal(err)
	}
	return answer.StatusCode
}

func TestAProofOfACheckSignsABrowserInOnceAndOnlyAtItsServer(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	members := c.number("SELECT count(*) FROM cloud.members") + c.number("SELECT count(*) FROM cloud.accounts")
	value := func() string { return cloudtest.Value(t, c.server) }
	twice := pair.Proof(t, c.server, value())
	b := browsertest.New(t, nil)
	came := cloudtest.Prove(b, c.server, twice)
	given := (&http.Response{Header: came.Header}).Cookies()
	if came.Status != http.StatusSeeOther || came.Header.Get("Location") != "/f/north/" || len(given) != 1 || given[0].MaxAge < 1 || given[0].MaxAge > 3600 || !given[0].HttpOnly {
		t.Fatalf("a proof is answered %d %v\n%s", came.Status, came.Header, came.Body)
	}
	if at := b.Follow(came); at.Status != http.StatusOK {
		t.Errorf("the proof leads to %s, which answers %d\n%s", at.URL, at.Status, at.Body)
	}
	if after := c.number("SELECT count(*) FROM cloud.members") + c.number("SELECT count(*) FROM cloud.accounts"); after != members {
		t.Errorf("the sign-in of a check made %d members or accounts", after-members)
	}

	stranger := cloudtest.NewCheck(t)
	old := pair.Proof(t, c.server, value())
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.challenges SET expires = now()")
	altered := pair.Proof(t, c.server, value())
	altered.Set("statement", altered.Get("statement")+" ")
	forged := pair.Proof(t, c.server, value())
	forged.Set("signature", base64.StdEncoding.EncodeToString(ed25519.Sign(stranger.Private, cloud.CheckMessage(forged.Get("statement")))))
	bare := pair.Proof(t, c.server, value())
	bare.Set("signature", base64.StdEncoding.EncodeToString(ed25519.Sign(pair.Private, []byte(bare.Get("statement")))))
	said := ""
	refused := func(what string, send func(b *browsertest.Browser) *browsertest.Page) {
		t.Helper()
		b := browsertest.New(t, nil)
		page := send(b)
		if said == "" {
			said = page.Body
		}
		if page.Status != http.StatusForbidden || page.Body != said || page.Header.Get("Set-Cookie") != "" {
			t.Errorf("a proof %s is answered %d %v\n%s", what, page.Status, page.Header, page.Body)
		}
	}
	for what, proof := range map[string]url.Values{
		"used twice":                    twice,
		"older than a minute":           old,
		"with a value nobody gave":      pair.Proof(t, c.server, "made up"),
		"for another server":            pair.Proof(t, "https://another.example", value()),
		"signed by another key":         forged,
		"altered after it was signed":   altered,
		"signed for no purpose":         bare,
		"of a key that is not set":      stranger.Proof(t, c.server, value()),
		"with nothing that can be read": {"statement": {"x"}, "signature": {"x"}},
	} {
		refused(what, func(b *browsertest.Browser) *browsertest.Page { return cloudtest.Prove(b, c.server, proof) })
	}
	refused("in the address", func(b *browsertest.Browser) *browsertest.Page {
		return b.Post(b.Open(c.server+"/"), "/auth/check?"+pair.Proof(t, c.server, value()).Encode(), nil)
	})
	refused("from a page of another site", func(b *browsertest.Browser) *browsertest.Page {
		foreign := &browsertest.Page{URL: &url.URL{Scheme: "https", Host: "evil.example", Path: "/"}}
		return b.Post(foreign, c.server+"/auth/check", pair.Proof(t, c.server, value()))
	})
	other := c.StartServer(cloudtest.Ann, c.hub).URL
	refused("sent to another server", func(b *browsertest.Browser) *browsertest.Page {
		page := cloudtest.Prove(b, other, pair.Proof(t, c.server, value()))
		page.Body = strings.ReplaceAll(page.Body, other, c.server)
		return page
	})
}

func TestWhatACheckOpenedEndsAfterAnHourAndWithItsKey(t *testing.T) {
	t.Parallel()
	c, first := newChecked(t)
	second := cloudtest.NewCheck(t)
	opens := func(when string, b *browsertest.Browser, want bool) {
		t.Helper()
		page := b.Open(c.server + "/f/north/now")
		if open := page.Status == http.StatusOK; open != want || !open && !strings.HasPrefix(page.Header.Get("Location"), "/auth/login") {
			t.Errorf("%s the page answers %d\n%s", when, page.Status, page.Body)
		}
		status := http.StatusUnauthorized
		if want {
			status = http.StatusOK
		}
		var head cloud.Head
		if got := c.asksHub(http.MethodGet, cloud.HeadPath+"?factory=north", c.sessionOf(b), &head); got != status {
			t.Errorf("%s the hub answers %d", when, got)
		}
	}
	refused := func(when string, pair cloudtest.Check) {
		t.Helper()
		if page := pair.SignIn(t, browsertest.New(t, nil), c.server); page.Status != http.StatusForbidden {
			t.Errorf("%s the key signs in: %d", when, page.Status)
		}
	}
	starts := func(factory string, pairs ...cloudtest.Check) {
		t.Helper()
		c.Checks, c.CheckFactory = pairs, factory
		c.StartServer(cloudtest.Ann, c.hub)
	}

	b := c.check(first)
	opens("at first", b, true)
	cloudtest.Exec(t, c.Owner, "UPDATE cloud.check_sessions SET expires = expires - interval '1 hour'")
	opens("after an hour", b, false)

	b = c.check(first)
	starts("north", first, second)
	opens("with both keys", b, true)
	c.check(first)
	next := c.check(second)
	starts("north", second)
	opens("after its key was taken out", b, false)
	refused("after it was taken out", first)
	opens("after the other key was taken out", next, true)
	starts("south", second)
	opens("after another factory was set", next, false)
	starts("north", second)
	next = c.check(second)
	starts("")
	opens("with no key set", next, false)
	refused("with no key set", second)
}

func TestACheckReadsTheHeadOfItsFactoryAtTheHubAndNothingElse(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	session := c.sessionOf(c.check(pair))
	want, err := c.at.Head(t.Context(), "north")
	if err != nil {
		t.Fatal(err)
	}
	var head cloud.Head
	if status := c.asksHub(http.MethodGet, cloud.HeadPath+"?factory=north", session, &head); status != http.StatusOK || head != want || head.Sequence == 0 {
		t.Errorf("the check is answered %d %+v, and the machine of the factory %+v", status, head, want)
	}
	var said json.RawMessage
	for _, asked := range []string{"GET " + cloud.HeadPath + "?factory=south", "GET " + cloud.HeadPath + "?factory=nowhere", "GET " + cloud.HeadPath} {
		method, path, _ := strings.Cut(asked, " ")
		if status := c.asksHub(method, path, session, &said); status != http.StatusForbidden {
			t.Errorf("%s answers the check %d %s", asked, status, said)
		}
	}
	for _, route := range []string{"POST " + cloud.FactoriesPath, "POST " + cloud.EventsPath, "GET " + cloud.EventsPath, "GET " + cloud.HostsPath, "GET " + cloud.SessionsPath, "POST " + cloud.PrimePath, "GET " + cloud.NoticesPath,
		"POST " + cloud.OrdersPath, "POST " + cloud.CommandsPath, "GET " + cloud.CommandsPath, "DELETE " + cloud.CommandsPath, "POST " + cloud.HandBackPath, "POST " + cloud.LeadPath,
		"GET " + cloud.AttachmentsPath + strings.Repeat("a", 64)} {
		method, path, _ := strings.Cut(route, " ")
		if status := c.asksHub(method, path+"?factory=north", session, &said); status != http.StatusForbidden {
			t.Errorf("%s answers the check %d %s", route, status, said)
		}
	}
	for what, made := range map[string]string{"made up": cloud.CheckMark + "made-up", "without its mark": strings.TrimPrefix(session, cloud.CheckMark)} {
		if status := c.asksHub(http.MethodGet, cloud.HeadPath+"?factory=north", made, &said); status != http.StatusUnauthorized {
			t.Errorf("a session %s is answered %d %s", what, status, said)
		}
	}
}

func TestTheLogNamesTheKeyOfEachCheckAndNeverItsProofOrSession(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	stranger := cloudtest.NewCheck(t)
	var secrets []string
	sends := func(proof url.Values) (line string, b *browsertest.Browser) {
		t.Helper()
		before := len(c.Log.String())
		b = browsertest.New(t, nil)
		cloudtest.Prove(b, c.server, proof)
		var said cloud.Statement
		json.Unmarshal([]byte(proof.Get("statement")), &said)
		for _, secret := range []string{proof.Get("statement"), proof.Get("signature"), said.Value} {
			if secret != "" {
				secrets = append(secrets, secret)
			}
		}
		if line = c.Log.String()[before:]; strings.Count(line, "\n") != 1 {
			t.Errorf("for one sign-in the log says %q", line)
		}
		return line, b
	}
	good := pair.Proof(t, c.server, cloudtest.Value(t, c.server))
	line, b := sends(good)
	if !strings.Contains(line, "signed in with the key "+pair.Fingerprint()+" to the factory north") {
		t.Errorf("for a check that signs in the log says %q", line)
	}
	_, session, _ := strings.Cut(c.sessionOf(b), ".")
	secrets = append(secrets, session)
	unnamed := pair.Proof(t, c.server, cloudtest.Value(t, c.server))
	unnamed.Set("statement", `{"key": "not a fingerprint", "server": "`+c.server+`"}`)
	for _, sent := range []struct {
		proof     url.Values
		key, says string
	}{
		{good, pair.Fingerprint(), "was used before"},
		{stranger.Proof(t, c.server, cloudtest.Value(t, c.server)), stranger.Fingerprint(), "no such key is in use"},
		{pair.Proof(t, "https://another.example", cloudtest.Value(t, c.server)), pair.Fingerprint(), "for another server"},
		{unnamed, "no key that is named", "was used before"},
		{url.Values{"statement": {"unreadable-statement"}, "signature": {"unreadable-signature"}}, "no key that is named", "cannot be read"},
	} {
		if line, _ := sends(sent.proof); !strings.Contains(line, sent.key) || !strings.Contains(line, "was refused") || !strings.Contains(line, sent.says) {
			t.Errorf("for a sign-in that is refused the log says %q, and not %s and %q", line, sent.key, sent.says)
		}
	}
	for _, secret := range secrets {
		if strings.Contains(c.Log.String(), secret) {
			t.Errorf("the log holds %s", secret)
		}
	}
	conn, err := pgx.Connect(t.Context(), c.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(t.Context())
	open := cloudtest.Value(t, c.server)
	var tables, held int
	if err := conn.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE rows LIKE '%' || $1 || '%' OR rows LIKE '%' || $2 || '%')
		FROM (SELECT query_to_xml(format('SELECT * FROM cloud.%I', tablename), true, true, '')::text AS rows FROM pg_tables WHERE schemaname = 'cloud') t`, session, open).Scan(&tables, &held); err != nil {
		t.Fatal(err)
	}
	if tables == 0 || held != 0 {
		t.Errorf("%d of %d tables hold the session or the value", held, tables)
	}
}

func TestACheckSignsInForTheMainAddressOrAFormerOne(t *testing.T) {
	t.Parallel()
	c, pair := newChecked(t)
	c.Former = []string{old}
	c.server = c.StartServer(cloudtest.Ann, c.hub).URL
	for _, at := range []string{c.server, old} {
		for server, want := range map[string]int{c.server: http.StatusSeeOther, old: http.StatusSeeOther, "https://another.example": http.StatusForbidden} {
			b := browsertest.New(t, front{t, c.server})
			page := cloudtest.Prove(b, at, pair.Proof(t, server, cloudtest.Value(t, c.server)))
			if page.Status != want || (b.Cookie(at, "satelle-session") != nil) != (want == http.StatusSeeOther) {
				t.Errorf("a proof for %s is answered %d %v at %s", server, page.Status, page.Header, at)
			}
		}
	}
}
