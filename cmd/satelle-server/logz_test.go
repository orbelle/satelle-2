package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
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
	all := strings.Join(secrets, " | ")
	issuer, at := oidctest.New(t, "satelle", "provider-secret-1"), testutil.Hold(t)
	configured(t, cloudtest.Empty(t))
	for name, value := range map[string]string{"BASE_URL": at.URL, "OIDC_ISSUER": issuer.URL, "OIDC_CLIENT_ID": issuer.ClientID, "OIDC_CLIENT_SECRET": issuer.ClientSecret} {
		t.Setenv("SATELLE_SERVER_"+name, value)
	}
	faults := map[string]error{
		"plain":    errors.New(all),
		"wrapped":  fmt.Errorf("%s: %w", all, errors.New(all)),
		"joined":   errors.Join(errors.New(all), errors.New(all)),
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

	for _, name := range []string{"plain", "wrapped", "joined", "database", "argument", "panic"} {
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
}
