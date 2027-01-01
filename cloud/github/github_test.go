package github_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
)

const back = "https://server.example/github/connected"

func TestTheAppReadsEveryPageAndTellsGoneSuspendedAndAwayApart(t *testing.T) {
	t.Parallel()
	g := githubtest.New(t)
	app := g.App()
	g.SignsIn("ann")
	var all []githubtest.Repository
	for i := range int64(205) {
		all = append(all, githubtest.Repository{ID: i + 1, Name: fmt.Sprintf("acme/house-%d", i+1)})
		g.Installs(1000+i, fmt.Sprintf("org-%d", i), []string{"ann"})
	}
	g.Installs(7, "acme", []string{"bo"}, all...)
	reached, err := app.Reached(t.Context(), g.Code(back), back)
	if err != nil || len(reached) != 205 || reached[204].ID != 1204 || reached[204].Account != "org-204" {
		t.Errorf("ann reaches %d installations: %v", len(reached), err)
	}
	now, err := app.Look(t.Context(), 7)
	if err != nil || now.Account != "acme" || now.Gone || now.Suspended || len(now.Repositories) != 205 || now.Repositories[204].ID != 205 || now.Repositories[204].Name != "acme/house-205" {
		t.Errorf("the installation is read as %d repositories of %q: %v", len(now.Repositories), now.Account, err)
	}
	g.Suspends(7, true)
	if now, err := app.Look(t.Context(), 7); err != nil || !now.Suspended || now.Gone || now.Account != "acme" {
		t.Errorf("a suspended one is read as %+v: %v", now, err)
	}
	g.Suspends(7, false)
	for _, how := range []string{githubtest.Away, githubtest.Garbled} {
		g.Fails(how)
		if now, err := app.Look(t.Context(), 7); err == nil || now.Gone || now.Suspended {
			t.Errorf("while GitHub is %s the installation is read as %+v: %v", how, now, err)
		}
	}
	g.Fails(githubtest.Silent)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if now, err := app.Look(ctx, 7); err == nil || now.Gone || now.Suspended {
		t.Errorf("with no answer the installation is read as %+v: %v", now, err)
	}
	g.Fails("")
	g.Uninstalls(7)
	if now, err := app.Look(t.Context(), 7); err != nil || !now.Gone || now.Suspended {
		t.Errorf("an uninstalled one is read as %+v: %v", now, err)
	}
}

func TestATokenForGitIsNeverAskedForWithoutNamedRepositories(t *testing.T) {
	t.Parallel()
	g := githubtest.New(t)
	app := g.App()
	g.Installs(7, "acme", nil, githubtest.Repository{ID: 71, Name: "acme/north"}, githubtest.Repository{ID: 72, Name: "acme/barn"})
	before := len(g.Secrets())
	for _, none := range [][]int64{nil, {}} {
		if given, err := app.Token(t.Context(), 7, none, nil); err == nil || given.Token != "" || len(g.Secrets()) != before {
			t.Errorf("with no repository GitHub is asked for a token: %v", err)
		}
	}
	var fault github.Fault
	if given, err := app.Token(t.Context(), 7, []int64{71, 99}, nil); !errors.As(err, &fault) || fault.Status != http.StatusUnprocessableEntity || given.Token != "" {
		t.Errorf("a token for a repository outside the installation ends with %v", err)
	}
	given, err := app.Token(t.Context(), 7, []int64{71}, nil)
	if err != nil {
		t.Fatal(err)
	}
	repositories, permissions, ends := g.Given(given.Token)
	if !slices.Equal(repositories, []int64{71}) || !maps.Equal(permissions, map[string]string{"contents": "write", "metadata": "read"}) || !given.Ends.Equal(ends) || !ends.After(time.Now()) || "http://"+given.Host != g.URL {
		t.Errorf("the token is for %v at %q with %v until %v, and GitHub at %s ends it at %v", repositories, given.Host, permissions, given.Ends, g.URL, ends)
	}
}

func TestNoFaultOfGitHubNamesACodeATokenOrAKey(t *testing.T) {
	t.Parallel()
	g := githubtest.New(t)
	app := g.App()
	g.SignsIn("ann")
	g.Installs(7, "acme", []string{"ann"}, githubtest.Repository{ID: 71, Name: "acme/north"})
	other := githubtest.New(t)
	wrong, err := github.New(github.App{URL: g.URL, API: g.URL, ID: githubtest.ID, Slug: githubtest.Slug, ClientID: githubtest.ClientID, ClientSecret: "another-secret"}, other.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	faults := map[string]error{}
	reaches := func(when string, a *github.App, code string) {
		t.Helper()
		_, faults[when] = a.Reached(t.Context(), code, back)
	}
	reaches("a code that is not known", app, "code-of-nobody")
	reaches("a wrong client secret", wrong, g.Code(back))
	reaches("a code for another address", app, g.Code("https://elsewhere.example/"))
	_, faults["a wrong private key"] = wrong.Look(t.Context(), 7)
	_, faults["a token for git with a wrong private key"] = wrong.Token(t.Context(), 7, []int64{71}, nil)
	for _, how := range []string{githubtest.Away, githubtest.Garbled} {
		code := g.Code(back)
		g.Fails(how)
		reaches("a code while GitHub is "+how, app, code)
		_, faults["an installation while GitHub is "+how] = app.Look(t.Context(), 7)
		_, faults["a token for git while GitHub is "+how] = app.Token(t.Context(), 7, []int64{71}, nil)
		g.Fails("")
	}
	secrets := append(append(g.Secrets(), other.Secrets()...), "code-of-nobody", "another-secret", "Bearer", "ey")
	for when, err := range faults {
		if err == nil {
			t.Errorf("%s is no fault", when)
			continue
		}
		for _, secret := range secrets {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("the fault of %s holds %q: %v", when, secret, err)
			}
		}
	}
}

func TestTheAppTellsWhoMayWriteToARepository(t *testing.T) {
	t.Parallel()
	g := githubtest.New(t)
	app := g.App()
	g.Installs(7, "acme", nil, githubtest.Repository{ID: 71, Name: "acme/north"})
	for permission, want := range map[string]bool{"admin": true, "write": true, "read": false, "none": false} {
		g.Permits("acme/north", "some[one]", permission)
		if may, err := app.Writes(t.Context(), 7, "acme/north", "some[one]"); err != nil || may != want {
			t.Errorf("that an account with the permission %s may write is %v: %v", permission, may, err)
		}
	}
	if may, err := app.Writes(t.Context(), 7, "acme/north", "nobody"); err != nil || may {
		t.Errorf("that an unknown account may write is %v: %v", may, err)
	}
	g.Permits("acme/north", "ann", "admin")
	for _, how := range []string{githubtest.Away, githubtest.Garbled} {
		g.Fails(how)
		var fault github.Fault
		if may, err := app.Writes(t.Context(), 7, "acme/north", "ann"); !errors.As(err, &fault) || may {
			t.Errorf("while GitHub is %s, that ann may write is %v: %v", how, may, err)
		}
		g.Fails("")
	}
	g.Uninstalls(7)
	if may, err := app.Writes(t.Context(), 7, "acme/north", "ann"); err == nil || may {
		t.Errorf("once the App is uninstalled, that ann may write is %v: %v", may, err)
	}
}

func TestOnlyWhatTheWebhookSecretSignedCountsAsFromGitHub(t *testing.T) {
	t.Parallel()
	g := githubtest.New(t)
	body := []byte(`{"action":"labeled"}`)
	signed := func(app *github.App, signature string) bool {
		return app.Signed(http.Header{"X-Hub-Signature-256": {signature}}, body)
	}
	good := githubtest.Sign(g.WebhookSecret, body)
	app := g.App()
	if !signed(app, good) {
		t.Error("what the secret signed does not count")
	}
	for what, signature := range map[string]string{"nothing": "", "no kind": strings.TrimPrefix(good, "sha256="), "a part": good[:len(good)-2], "another secret": githubtest.Sign("another", body), "another body": githubtest.Sign(g.WebhookSecret, body[1:])} {
		if signed(app, signature) {
			t.Errorf("a signature with %s counts", what)
		}
	}
	g.WebhookSecret = ""
	for _, signature := range []string{"", good, githubtest.Sign("", body)} {
		if signed(g.App(), signature) {
			t.Errorf("an App without a secret accepts the signature %q", signature)
		}
	}
}
