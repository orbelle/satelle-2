package web_test

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

type kept []ledger.Event

func (k *kept) Read(after uint64) ([]ledger.Event, error) { return (*k)[after:], nil }

func (k *kept) Append(events []ledger.Event) error {
	*k = append(*k, events...)
	return nil
}

type factory struct {
	t    *testing.T
	name string
	at   client.SignIn
	kept kept
	book *engine.Book
	sent int
}

var patron = engine.Actor{Name: "ann", Kind: ledger.KindPerson, Roles: []string{"patron"}}

func joined(t *testing.T, at client.SignIn, name string, with ...func(*engine.Set)) *factory {
	t.Helper()
	f := &factory{t: t, name: name, at: at}
	set, err := engine.Load("../pages/testdata/factory")
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range with {
		change(set)
	}
	if f.book, err = engine.Open(&f.kept, "nut", time.Now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.book.Apply(set, patron); err != nil {
		t.Fatal(err)
	}
	if _, err := at.Join(t.Context(), name, f.kept[0], ""); err != nil {
		t.Fatal(err)
	}
	f.sent = 1
	return f
}

func (f *factory) story(id, title string) {
	f.t.Helper()
	if err := f.book.Create(id, engine.Created{Title: title, Revision: engine.Revision{ID: "rev"}}, patron); err != nil {
		f.t.Fatal(err)
	}
}

func (f *factory) send() {
	f.t.Helper()
	if _, err := f.at.Send(f.t.Context(), f.name, 0, f.kept[f.sent:]); err != nil {
		f.t.Fatal(err)
	}
	f.sent = len(f.kept)
}

func missing(tool, kind string) engine.Trouble {
	return engine.Trouble{Key: "lacks-tool " + tool, Kind: kind, For: engine.ForOrchestrator, Title: "tool " + tool + ": missing", Follows: "No machine can do the work that needs it", Items: []string{"sto_1"}}
}

func (f *factory) finds(found ...engine.Trouble) (numbers []uint64) {
	f.t.Helper()
	f.must(f.book.Troubled(found, func(engine.Trouble) bool { return false }, machine))
	f.send()
	f.book.View(func(_ engine.Applied, state engine.State) {
		for _, t := range state.Troubles {
			numbers = append(numbers, t.ID)
		}
	})
	return numbers
}

func TestAPersonWhoIsNotSignedInComesBackToThePageTheyAskedForAC9(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	f := joined(t, signedIn(t, server, hub, s.SignIn(server, cloudtest.Ann)), "a & b/c")
	f.story("sto_1", "Ode to rain")
	f.send()
	asked := "/f/a%20&%20b%2Fc/stories?q=rain"
	b := browsertest.New(t, nil)
	for _, path := range []string{"/f/", asked, "/f/nothing/"} {
		if page := b.Open(server + path); page.Status != http.StatusSeeOther || !strings.HasPrefix(page.Header.Get("Location"), "/auth/login?to=") {
			t.Errorf("AC9: nobody asks for %s: %d %s", path, page.Status, page.Header.Get("Location"))
		}
	}
	s.Issuer.SignIn(annIdentity)
	page := b.Follow(b.Open(server + asked))
	if page.URL.RequestURI() != asked || page.Status != http.StatusOK || !strings.Contains(page.Body, ">Ode to rain</a>") {
		t.Errorf("AC9: the sign-in came back at %s with %d:\n%s", page.URL, page.Status, page.Body)
	}
	if page := b.Open(server + "/f/"); page.Status != http.StatusOK || !strings.Contains(page.Body, `<a href="/f/a%20&amp;%20b%2Fc/">a &amp; b/c</a>`) {
		t.Errorf("AC10: the list with the only factory answers %d:\n%s", page.Status, page.Body)
	}
	if out := b.Submit(page, "/auth/logout", nil); out.Status != http.StatusSeeOther || b.Open(server+asked).Status != http.StatusSeeOther {
		t.Errorf("AC9: after a sign-out from a page of the factory it is still shown: %d", out.Status)
	}
}

func TestAPageKeptFromAnEarlierSessionIsNotCurrentAC9(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	f := joined(t, signedIn(t, server, hub, b), "north")
	f.story("sto_1", "Ode to rain")
	f.send()
	for _, path := range []string{"/f/", "/f/north/", "/f/north/needs", "/f/north/stories", "/f/north/stories/sto_1"} {
		page := b.Open(server + path)
		send := func(tag string, script bool) (int, string) {
			t.Helper()
			r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			r.AddCookie(b.Cookie(server, "satelle-session"))
			if !script {
				r.AddCookie(&http.Cookie{Name: "satelle-plain", Value: "1"})
			}
			r.Header.Set("If-None-Match", tag)
			answer, err := http.DefaultTransport.RoundTrip(r)
			if err != nil {
				t.Fatal(err)
			}
			answer.Body.Close()
			return answer.StatusCode, answer.Header.Get("ETag")
		}
		tags := map[bool]string{}
		for _, script := range []bool{true, false} {
			_, tags[script] = send("", script)
			if code, _ := send(tags[script], script); tags[script] == "" || code != http.StatusNotModified {
				t.Errorf("AC5: %s has not changed in its session and answers %d, with scripts: %t", path, code, script)
			}
		}
		if out := b.Submit(page, "/auth/logout", nil); out.Status != http.StatusSeeOther {
			t.Fatalf("AC9: the sign-out from %s answers %d", path, out.Status)
		}
		b = s.SignIn(server, cloudtest.Ann)
		for script, tag := range tags {
			if code, _ := send(tag, script); code != http.StatusOK {
				t.Errorf("AC9: %s with the sign-out form of an ended session is still current: %d, with scripts: %t", path, code, script)
			}
		}
	}
}

func TestTheListLinksEachFactory(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	machine := signedIn(t, server, hub, b)
	for _, name := range []string{"north", "south"} {
		joined(t, machine, name)
	}
	list := b.Open(server + "/f/")
	if list.Status != http.StatusOK {
		t.Fatalf("with two factories the list answers %d", list.Status)
	}
	for _, name := range []string{"north", "south"} {
		if page := b.Click(list, name); page.URL.Path != "/f/"+name+"/" || !strings.Contains(page.Body, `title="`+name+`"><span>`+name+"</span>") {
			t.Errorf("the link of %s leads to %s:\n%s", name, page.URL, page.Body)
		}
	}
}

func TestAFactoryOfAnotherAccountIsNotThereAC11(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	bobs := s.StartServer(bob, hub).URL
	ann, other := s.SignIn(server, cloudtest.Ann), s.SignIn(bobs, bob)
	atAnn, atBob := signedIn(t, server, hub, ann), signedIn(t, bobs, hub, other)
	for _, f := range []*factory{joined(t, atAnn, "secret"), joined(t, atAnn, "same"), joined(t, atBob, "same")} {
		f.story("sto_1", "of "+f.at.Principal)
		f.send()
	}
	for _, path := range []string{"", "/", "/needs", "/stories", "/stories/sto_1", "/nothing"} {
		hidden, missing := other.Open(bobs+"/f/secret"+path), other.Open(bobs+"/f/absent"+path)
		hidden.Header.Del("Date")
		missing.Header.Del("Date")
		if path != "" && hidden.Status != http.StatusNotFound || hidden.Status != missing.Status ||
			strings.ReplaceAll(hidden.Body, "secret", "absent") != missing.Body ||
			strings.ReplaceAll(fmt.Sprint(hidden.Header), "secret", "absent") != fmt.Sprint(missing.Header) {
			t.Errorf("AC11: %s of a hidden factory answers %d %v, and of a missing one %d %v", path, hidden.Status, hidden.Header, missing.Status, missing.Header)
		}
	}
	for who, page := range map[string]*browsertest.Page{"ann": ann.Open(server + "/f/same/stories"), "bob": other.Open(bobs + "/f/same/stories")} {
		if !strings.Contains(page.Body, ">of "+who+"</a>") || strings.Count(page.Body, ">of ") != 1 {
			t.Errorf("AC11: %s reads of two factories with one name:\n%s", who, page.Body)
		}
	}
}

func TestAPageThatIsRefusedWhenItIsOpenedIsForgotten(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	f := joined(t, signedIn(t, server, hub, s.SignIn(server, cloudtest.Ann)), "north")
	f.story("sto_1", "Ode")
	f.send()
	c := chromium(t, s, server, "/f/north/stories")
	const kept = "Object.keys(localStorage).filter(name => name.startsWith('satelle-page ')).sort().join()"
	c.Wait("document.querySelector('#s-sto_1') && !document.querySelector('[data-reading]') && " + kept + " === 'satelle-page /f/north/stories'")
	c.Open(server + "/f/north/machines")
	c.Wait(kept + " === 'satelle-page /f/north/machines,satelle-page /f/north/stories'")
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.members (factory, account, name, role, ended) SELECT id, account, 'ann', 'admin', clock_timestamp() FROM cloud.factories")
	c.Open(server + "/f/north/stories")
	c.Wait("document.querySelector('h1').textContent === 'That did not work' && " + kept + " === 'satelle-page /f/north/machines'")
}

func TestThePagesLookLikeOneSiteAC12(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	out := browsertest.New(t, nil).Open(server + "/nothing")
	b := s.SignIn(server, cloudtest.Ann)
	machine := signedIn(t, server, hub, b)
	none := b.Open(server + "/f/")
	if !strings.Contains(none.Body, "No factory has joined yet") {
		t.Fatalf("AC12: the empty list:\n%s", none.Body)
	}
	joined(t, machine, "north")
	joined(t, machine, "south")
	pages := []*browsertest.Page{out, none}
	for _, path := range []string{"/device", "/nothing", "/f/", "/f/north/", "/f/north/needs", "/f/north/stories", "/f/nothing/"} {
		pages = append(pages, b.Open(server+path))
	}
	styles := regexp.MustCompile(`<link rel="stylesheet" href="([^"]+)">`)
	links := regexp.MustCompile(`<a href="[^"]*">(?:Start page|Keys|About|Clients)</a>`)
	want := styles.FindAllString(out.Body, -1)
	if !strings.Contains(strings.Join(want, ""), assets.Path("css/pages.css")) {
		t.Errorf("AC12: the sign-in page has the styles %v", want)
	}
	for i, page := range pages {
		header, _, _ := strings.Cut(page.Body, "</header>")
		if !slices.Equal(styles.FindAllString(page.Body, -1), want) {
			t.Errorf("AC12: %s has other styles", page.URL)
		}
		for _, part := range []string{`<a class="brand" href="/" aria-label="satelle, home">`, `<a class="skip" href="#main">`, "width=device-width"} {
			if !strings.Contains(header, part) {
				t.Errorf("AC12: the header of %s lacks %s", page.URL, part)
			}
		}
		if links.MatchString(header) || !strings.Contains(page.Body, `<main id="main" class="dash" tabindex="-1">`) {
			t.Errorf("AC12: %s has another frame:\n%s", page.URL, page.Body)
		}
		if signed := strings.Contains(header, `aria-label="Account of ann"`); signed != (i > 0) {
			t.Errorf("AC12: the header of %s names who is signed in: %t", page.URL, signed)
		}
	}
}

func TestEveryCopyAnswersWithWhatTheLedgerHoldsNowAC13(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	servers := []string{s.StartServer(cloudtest.Ann, hub).URL, s.StartServer(cloudtest.Ann, hub).URL}
	b := s.SignIn(servers[0], cloudtest.Ann)
	b.SetCookie(servers[1], b.Cookie(servers[0], "satelle-session"))
	f := joined(t, signedIn(t, servers[0], hub, b), "north")
	for i := range 1200 {
		f.story(fmt.Sprintf("sto_%d", i), "")
	}
	f.send()
	body := ""
	testutil.Until(t, 20*time.Millisecond, "the state holds all that was sent", func() bool {
		body = b.Open(servers[0] + "/f/north/stories").Body
		return strings.Contains(body, "1200 / 1200")
	}, func() string { return body })
	for round, want := range []string{"1200 / 1200", "1201 / 1201", "1202 / 1202"} {
		if round > 0 {
			f.story(fmt.Sprintf("sto_new_%d", round), "")
			f.send()
		}
		for i, server := range servers {
			if page := b.Open(server + "/f/north/stories"); !strings.Contains(page.Body, want) {
				t.Errorf("AC13: copy %d does not answer %q: %d", i, want, page.Status)
			}
		}
	}
}

func TestEveryListOfFactoriesIsByNameWhoeverOwnsThem(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	bob := personOf("bob")
	bobs := s.StartServer(bob, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	atAnn, atBob := signedIn(t, server, hub, b), signedIn(t, bobs, hub, s.SignIn(bobs, bob))
	ten := joined(t, atAnn, "factory-10", ranked)
	for _, f := range []*factory{ten, joined(t, atAnn, "Factory-3", ranked), joined(t, atBob, "factory-2", ranked)} {
		f.story("sto_1", "Ode to rain")
		f.send()
	}
	cloudtest.Exec(t, s.Owner, "INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, 'ann', 'admin' FROM cloud.factories f, cloud.accounts a WHERE f.name = 'factory-2' AND a.principal = 'ann'")
	session := connected(t, s, server, b)
	want := []string{"factory-2", "Factory-3", "factory-10"}
	ordered := func(where, text, each string) {
		t.Helper()
		var got []string
		for _, m := range regexp.MustCompile(each).FindAllStringSubmatch(text, -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s lists %q, not %q:\n%s", where, got, want, text)
		}
	}
	const tiles = `<li class="panel tile"><h2><a href="[^"]*">([^<]*)</a>`
	ordered("the page Factories", b.Open(server+"/f/").Body, tiles)
	ordered("the choice for a client", opened(t, b, server+"/clients", "client").Body, `>let it change ([^<]*)</a>`)
	told, _ := called(t, session, "factories", nil)
	ordered("the tool of a client", told, `"factory":"([^"]*)"`)
	ten.story("sto_2", "Ode to snow")
	ten.send()
	ordered("the page Factories, after one went on,", b.Open(server+"/f/").Body, tiles)
}
