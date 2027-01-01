package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestNoSecretAndNoTextOfACustomerIsShownOfAnError(t *testing.T) {
	secrets := []string{"re_a-key-of-the-mail", "postgres://satelle:a-login-word@db.example/satelle", "cy@customer.example", "The lamp in the hall flickers", "Take the green one instead"}
	issuer, at := oidctest.New(t, "satelle", "provider-secret-1"), testutil.Hold(t)
	hub := httptest.NewServer(http.NotFoundHandler())
	hub.Close()
	addresses := []string{strings.TrimPrefix(hub.URL, "http://"), strings.TrimPrefix(at.URL, "http://")}
	all := strings.Join(append(secrets, addresses...), " | ")
	_, away := http.Get(hub.URL)
	d := cloudtest.Empty(t)
	configured(t, d)
	t.Setenv("FLY_MACHINE_ID", "")
	t.Setenv("SATELLE_SERVER_HUB_URL", hub.URL)
	for name, value := range map[string]string{"BASE_URL": at.URL, "OIDC_ISSUER": issuer.URL, "OIDC_CLIENT_ID": issuer.ClientID, "OIDC_CLIENT_SECRET": issuer.ClientSecret} {
		t.Setenv("SATELLE_SERVER_"+name, value)
	}
	faults := map[string]error{
		"plain":    errors.New(all),
		"wrapped":  fmt.Errorf("%s: %w", all, errors.New(all)),
		"joined":   errors.Join(errors.New(all), errors.New(all)),
		"address":  fmt.Errorf("%s: %w", all, away),
		"database": fmt.Errorf("%s: %w", all, &pgconn.PgError{Code: "23505", Message: all, Detail: all}),
	}
	trial := func(ctx context.Context, s *service.Service) (service.Work, error) {
		work, err := open(ctx, s)
		if err != nil {
			return work, err
		}
		mux := http.NewServeMux()
		mux.Handle("/", work.Handler)
		for name, fault := range faults {
			mux.Handle("GET /trial/"+name, s.Machine(func(http.ResponseWriter, *http.Request) error { return fault }))
		}
		mux.HandleFunc("GET /trial/argument", func(http.ResponseWriter, *http.Request) { s.Log.Printf("a story was read: %s", all) })
		mux.HandleFunc("GET /trial/panic", func(http.ResponseWriter, *http.Request) { panic(all) })
		work.Handler = mux
		return work, nil
	}

	var logs cloudtest.Log
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() {
		ended <- service.Program{Name: cloud.ServerName, Open: trial}.Run(ctx, []string{"serve", "--addr", "127.0.0.1:0"}, io.Discard, &logs)
	}()
	defer func() {
		stop()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	}()
	testutil.Until(t, 20*time.Millisecond, "the server listens", func() bool {
		found := regexp.MustCompile(`requests listening on (\S+)`).FindStringSubmatch(logs.String())
		if found != nil {
			at.PassTo(found[1])
		}
		return found != nil
	}, logs.String)

	for _, name := range []string{"plain", "wrapped", "joined", "address", "database", "argument", "panic"} {
		before := logs.String()
		if resp, err := http.Get(at.URL + "/trial/" + name); err == nil {
			resp.Body.Close()
		}
		testutil.Until(t, 20*time.Millisecond, "the log has the whole text of "+name, func() bool {
			return strings.Contains(strings.TrimPrefix(logs.String(), before), all)
		}, logs.String)
	}
	b := browsertest.New(t, nil)
	cloudtest.SignIn(b, issuer, at.URL, cloudtest.Ann, "/")
	wanted := []string{"GET /trial/plain failed: ", "GET /trial/wrapped failed: ", "GET /trial/joined failed: ", "GET /trial/database failed: SQLSTATE 23505", "a story was read: (left out)", "the HTTP server reported a fault"}
	var page *browsertest.Page
	testutil.Until(t, 100*time.Millisecond, "the page has a line of each error", func() bool {
		page = b.Open(at.URL + cloud.LogzPath)
		for _, want := range wanted {
			if !strings.Contains(page.Body, want) {
				return false
			}
		}
		return true
	}, func() string { return page.Body })
	for _, secret := range append(secrets, "a-login-word") {
		if strings.Contains(page.Body, secret) {
			t.Errorf("the page holds %q:\n%s", secret, page.Body)
		}
	}

	cloudtest.Exec(t, d.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts")
	kinds := []string{`{"route":"GET /trial/plain","shows":"*errors.errorString","count":1}`, `{"route":"GET /trial/wrapped","shows":"*errors.errorString","count":1}`, `{"route":"GET /trial/joined","shows":"*errors.errorString","count":1}`,
		`{"route":"GET /trial/address","shows":"connection refused","count":1}`, `{"route":"GET /trial/database","shows":"SQLSTATE 23505","count":1}`, `{"route":"GET /trial/panic","shows":"the HTTP server reported a fault`}
	testutil.Until(t, 100*time.Millisecond, "the call gives each kind of error", func() bool {
		page = b.Open(at.URL + cloud.ServicesPath + "?factory=north")
		return !slices.ContainsFunc(kinds, func(kind string) bool { return !strings.Contains(page.Body, kind) })
	}, func() string { return page.Body })
	if !strings.Contains(page.Body, `"hub":{"answers":false}`) || !strings.Contains(page.Body, `"name":"satelle-server"`) || strings.Contains(page.Body, `"machine"`) {
		t.Errorf("of a hub that is away and a copy with no machine the call says\n%s", page.Body)
	}
	name, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	inside := regexp.MustCompile(`requests listening on (\S+)`).FindStringSubmatch(logs.String())[1]
	for _, held := range slices.Concat(secrets, addresses, []string{"a-login-word", name + " ", inside, "127.0.0.1", "listening on", "a story was read", "failed: "}) {
		if strings.Contains(page.Body, held) {
			t.Errorf("the call gives %q:\n%s", held, page.Body)
		}
	}
}
