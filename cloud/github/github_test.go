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
		if given, err := app.Token(t.Context(), 7, none); err == nil || given.Token != "" || len(g.Secrets()) != before {
			t.Errorf("with no repository GitHub is asked for a token: %v", err)
		}
	}
	var fault github.Fault
	if given, err := app.Token(t.Context(), 7, []int64{71, 99}); !errors.As(err, &fault) || fault.Status != http.StatusUnprocessableEntity || given.Token != "" {
		t.Errorf("a token for a repository outside the installation ends with %v", err)
	}
	given, err := app.Token(t.Context(), 7, []int64{71})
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
	_, faults["a token for git with a wrong private key"] = wrong.Token(t.Context(), 7, []int64{71})
	for _, how := range []string{githubtest.Away, githubtest.Garbled} {
		code := g.Code(back)
		g.Fails(how)
		reaches("a code while GitHub is "+how, app, code)
		_, faults["an installation while GitHub is "+how] = app.Look(t.Context(), 7)
		_, faults["a token for git while GitHub is "+how] = app.Token(t.Context(), 7, []int64{71})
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
