package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/web/assets"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

var annIdentity = oidctest.Identity{Subject: "sub-ann", Email: "ann@example.com", EmailVerified: true}

func encoded(t *testing.T, body any) string {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func post(t *testing.T, address string, body, into any) int {
	t.Helper()
	resp, err := http.Post(address, "application/json", strings.NewReader(encoded(t, body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(into)
	return resp.StatusCode
}

func TestAC3OnlyTheOwnersVerifiedEmailSignsIn(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	for name, who := range map[string]oidctest.Identity{
		"another person":       {Subject: "sub-eve", Email: "eve@example.com", EmailVerified: true},
		"an unverified email":  {Subject: "sub-eve", Email: "ann@example.com"},
		"nobody with an email": {Subject: "sub-eve", EmailVerified: true},
	} {
		b := browsertest.New(t, nil)
		s.Issuer.SignIn(who)
		page := b.Follow(b.Open(server + "/auth/login"))
		if page.Status != http.StatusForbidden || !strings.Contains(page.Body, "only the owner of this server and whoever a factory has invited") {
			t.Errorf("AC3: %s: %d\n%s", name, page.Status, page.Body)
		}
		if start := b.Open(server + "/"); !offersSignIn(start) {
			t.Errorf("AC3: %s has a session:\n%s", name, start.Body)
		}
	}
	s.SignIn(server, cloudtest.Person{Subject: "sub-ann", Email: "ANN@example.com", Principal: "ann"})
	b := browsertest.New(t, nil)
	for _, page := range []*browsertest.Page{b.Open(server + "/nothing")} {
		if csp := page.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self'") || page.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("AC3: a page is sent with %v", page.Header)
		}
	}
}

func TestAC3ASignInIsBoundToTheBrowserThatStartedIt(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	s.Issuer.SignIn(oidctest.Identity{Subject: "sub-ann", Email: "ann@example.com", EmailVerified: true})
	attacker := browsertest.New(t, nil)
	away := attacker.Open(server + "/auth/login")
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(away.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	answer := resp.Header.Get("Location")
	victim := browsertest.New(t, nil)
	victim.Open(server + "/auth/login")
	for name, b := range map[string]*browsertest.Browser{"a browser with another sign-in": victim, "a browser with none": browsertest.New(t, nil)} {
		if page := b.Open(answer); page.Status != http.StatusBadRequest || b.Cookie(server, "satelle-session") != nil {
			t.Errorf("AC3: %s took the answer: %d", name, page.Status)
		}
	}
	if page := attacker.Open(answer); page.Status != http.StatusSeeOther {
		t.Errorf("AC3: the browser that started: %d\n%s", page.Status, page.Body)
	}
	s.Issuer.Tamper("", nil, true)
	if page := cloudtest.SignIn(browsertest.New(t, nil), s.Issuer, server, cloudtest.Ann, "/"); page.Status != http.StatusBadGateway {
		t.Errorf("AC3: a token with a forged signature: %d", page.Status)
	}
}

func TestAC3RedirectsGoOnlyToPathsOfTheServer(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	for to, want := range map[string]string{
		"/device": "/device", "/events?factory=a%20b": "/events?factory=a%20b", "/": "/", "": "/f/", "https://evil.example": "/f/", "//evil.example": "/f/",
		"/\\evil.example": "/f/", "/\t/evil.example": "/f/", "evil": "/f/", "javascript:alert(1)": "/f/", "http:/evil.example": "/f/",
	} {
		b := browsertest.New(t, nil)
		s.Issuer.SignIn(oidctest.Identity{Subject: "sub-ann", Email: "ann@example.com", EmailVerified: true})
		page := b.Open(server + "/auth/login?" + url.Values{"to": {to}}.Encode())
		resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(page.Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := b.Open(resp.Header.Get("Location")).Header.Get("Location"); got != want {
			t.Errorf("AC3: to %q leads to %q, and not to %q", to, got, want)
		}
	}
}

func TestAC3AFormFromAnotherSiteIsRefusedAndSignOutEndsTheSession(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	b := s.SignIn(server, cloudtest.Ann)
	session := b.Cookie(server, "satelle-session")
	other := s.SignIn(server, cloudtest.Ann)
	stolen := other.Open(server + "/").Field("form")
	var asked cloud.Device
	post(t, server+cloud.DevicePath, cloud.Asked{Machine: "nuc"}, &asked)
	page := b.Open(server + "/")
	for name, form := range map[string]url.Values{"none": {}, "a wrong one": {"form": {"x"}}, "one of another session": {"form": {stolen}}} {
		form.Set("user_code", asked.Word)
		form.Set("decision", "approve")
		for _, path := range []string{"/device", "/auth/logout"} {
			if got := b.Post(page, path, form); got.Status != http.StatusForbidden {
				t.Errorf("AC3: %s took a form with %s: %d", path, name, got.Status)
			}
		}
	}
	if out := b.Submit(page, "/auth/logout", nil); out.Status != http.StatusSeeOther {
		t.Errorf("AC3: sign out: %d", out.Status)
	}
	b.SetCookie(server, session)
	if page := b.Open(server + "/"); !offersSignIn(page) {
		t.Errorf("AC3: the session goes on after its sign-out:\n%s", page.Body)
	}
}

func TestAC4TheBrowserShowsTheMachineAndTheAnswerDecides(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	server := s.StartServer(cloudtest.Ann, "https://hub.example").URL
	b := browsertest.New(t, nil)
	if page := cloudtest.SignIn(b, s.Issuer, server, cloudtest.Ann, "/device"); page.URL.Path != "/device" || page.Status != http.StatusOK {
		t.Fatalf("AC4: the sign-in came back at %s with %d", page.URL, page.Status)
	} else if form := regexp.MustCompile(`<form class="([a-z]+)" method="post" action="/device">`).FindStringSubmatch(page.Body); form == nil {
		t.Errorf("AC4: the page has no form for the code:\n%s", page.Body)
	} else {
		sheet := httptest.NewRecorder()
		assets.Handler().ServeHTTP(sheet, httptest.NewRequest(http.MethodGet, assets.Path("css/pages.css"), nil))
		for _, rule := range []string{" {", " label {", " input {"} {
			if !strings.Contains(sheet.Body.String(), "\n."+form[1]+rule) {
				t.Errorf("AC4: the form for the code has no rule .%s%s", form[1], rule)
			}
		}
	}
	for decision, want := range map[string]int{"approve": http.StatusOK, "deny": http.StatusForbidden} {
		var asked cloud.Device
		var got cloud.Credential
		if status := post(t, server+cloud.DevicePath, cloud.Asked{Machine: "nuc <b>"}, &asked); status != http.StatusOK || asked.Address != server+"/device" {
			t.Fatalf("AC4: %d %+v", status, asked)
		}
		if status := post(t, server+cloud.TokenPath, cloud.Redeem{Code: asked.Code}, &got); status != http.StatusTooEarly {
			t.Errorf("AC4: before it is confirmed: %d", status)
		}
		page, done := cloudtest.Confirm(b, server, strings.ToLower(asked.Word), decision)
		if !strings.Contains(page.Body, "<strong>nuc &lt;b&gt;</strong>") || done.Status != http.StatusOK {
			t.Errorf("AC4: %s: %d\n%s", decision, done.Status, page.Body)
		}
		if status := post(t, server+cloud.TokenPath, cloud.Redeem{Code: asked.Code}, &got); status != want {
			t.Errorf("AC4: after %s: %d", decision, status)
		}
		if decision == "approve" && (got.Principal != "ann" || got.Hub != "https://hub.example" || got.Token == "") {
			t.Errorf("AC1: the machine is told %q %q", got.Principal, got.Hub)
		}
	}
	if page, _ := cloudtest.Confirm(b, server, "BBBB-BBBB", "approve"); page.Status != http.StatusNotFound {
		t.Errorf("AC4: a code that nobody was given: %d", page.Status)
	}
	if status := post(t, server+cloud.DevicePath, cloud.Asked{Machine: "nuc\n"}, &struct{}{}); status != http.StatusBadRequest {
		t.Errorf("AC4: a name that cannot be shown: %d", status)
	}
}

func signedIn(t *testing.T, server, hub string, b *browsertest.Browser) client.SignIn {
	t.Helper()
	var asked cloud.Device
	var got cloud.Credential
	post(t, server+cloud.DevicePath, cloud.Asked{Machine: "nuc"}, &asked)
	cloudtest.Confirm(b, server, asked.Word, "approve")
	if status := post(t, server+cloud.TokenPath, cloud.Redeem{Code: asked.Code}, &got); status != http.StatusOK {
		t.Fatalf("the sign-in ended with %d", status)
	}
	return client.SignIn{Server: server, Hub: hub, Principal: got.Principal, Token: got.Token}
}

func TestAC7TheListShowsTheFactoriesOfItsAccountAndACopyServesTheSame(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server, copied := s.StartServer(cloudtest.Ann, hub).URL, s.StartServer(cloudtest.Ann, hub).URL
	bob := cloudtest.Person{Subject: "sub-bob", Email: "bob@example.com", Principal: "bob"}
	bobs := s.StartServer(bob, hub).URL
	b := s.SignIn(server, cloudtest.Ann)
	events := cloudtest.Ledger(3, "{}")
	machine := signedIn(t, server, hub, b)
	for _, name := range []string{"a & b", "other"} {
		if _, err := machine.Join(t.Context(), name, events[0], ""); err != nil {
			t.Fatal(err)
		}
	}
	if head, err := machine.Send(t.Context(), "a & b", 0, events[1:]); err != nil || head.Sequence != 3 {
		t.Fatalf("%+v %v", head, err)
	}
	const link = "/events?factory=a+%26+b"
	if page := b.Open(server + "/f/"); !strings.Contains(page.Body, `<a href="/f/a%20&amp;%20b/">a &amp; b</a>`) || !strings.Contains(page.Body, `<a href="/f/other/">other</a>`) {
		t.Fatalf("AC7: the list:\n%s", page.Body)
	}
	b.SetCookie(copied, b.Cookie(server, "satelle-session"))
	for _, at := range []string{server, copied} {
		var got []ledger.Event
		if answer := b.Open(at + link); json.Unmarshal([]byte(answer.Body), &got) != nil || !slices.Equal(got, events) {
			t.Errorf("AC7: %s reads %d %s", at, answer.Status, answer.Body)
		}
	}
	if answer := b.Open(server + link + "&after=3"); answer.Body != "[]\n" {
		t.Errorf("AC7: after the last event: %s", answer.Body)
	}
	other := s.SignIn(bobs, bob)
	if page := other.Open(bobs + "/f/"); page.Status != http.StatusOK || strings.Contains(page.Body, "a &amp; b") {
		t.Errorf("AC7: bob sees the factory of ann:\n%s", page.Body)
	}
	if answer := other.Open(bobs + link); answer.Status != http.StatusNotFound {
		t.Errorf("AC7: bob reads the factory of ann: %d %s", answer.Status, answer.Body)
	}
	if answer := browsertest.New(t, nil).Open(server + link); answer.Status != http.StatusSeeOther {
		t.Errorf("AC7: nobody reads the factory of ann: %d %s", answer.Status, answer.Body)
	}
}

func TestAC5TheHubAsksForACredentialAndSaysWhatItRefuses(t *testing.T) {
	t.Parallel()
	s := cloudtest.New(t)
	hub := s.StartHub().URL
	server := s.StartServer(cloudtest.Ann, hub).URL
	machine := signedIn(t, server, hub, s.SignIn(server, cloudtest.Ann))
	events := cloudtest.Ledger(3, "{}")
	if _, err := (client.SignIn{Server: server, Hub: hub, Token: "x"}).Join(t.Context(), "trial", events[0], ""); client.Status(err) != http.StatusUnauthorized || !strings.Contains(err.Error(), "satelle login "+server) {
		t.Errorf("AC5: a wrong credential: %v", err)
	}
	if _, err := machine.Head(t.Context(), "trial"); client.Status(err) != http.StatusNotFound {
		t.Errorf("AC5: a factory that has not joined: %v", err)
	}
	if _, err := machine.Join(t.Context(), "trial", events[0], ""); err != nil {
		t.Fatal(err)
	}
	if _, err := machine.Join(t.Context(), "trial", cloudtest.Ledger(1, "other")[0], ""); client.Status(err) != http.StatusConflict {
		t.Errorf("AC5: another ledger of the same name: %v", err)
	}
	if _, err := machine.Send(t.Context(), "trial", 0, events[2:]); client.Status(err) != http.StatusConflict || !strings.Contains(err.Error(), "event 2 is next") {
		t.Errorf("AC5: a gap: %v", err)
	}
	if text := s.Log.String(); text != "" {
		t.Errorf("AC5: the services log what they refuse as their own fault:\n%s", text)
	}
}
