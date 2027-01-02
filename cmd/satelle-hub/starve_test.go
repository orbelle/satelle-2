package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestCallsThatWaitForOneFactoryKeepNoOtherMachineWaiting(t *testing.T) {
	d := cloudtest.Empty(t)
	server := d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	defer server.Close()
	token := cloudtest.Token(t, server, cloudtest.AccountOf(t, server, cloudtest.Ann))
	small, err := url.Parse(d.Hub)
	if err != nil {
		t.Fatal(err)
	}
	q := small.Query()
	q.Set("pool_max_conns", "4")
	small.RawQuery = q.Encode()
	t.Setenv("SATELLE_HUB_BASE_URL", "https://hub.example")
	t.Setenv("SATELLE_HUB_DATABASE_URL", small.String())
	work, err := open(t.Context(), &service.Service{Report: service.NewReport(cloud.HubName), Log: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer work.Close()
	const beats = 50
	came := make(chan struct{}, beats)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("factory") == "trial" && r.URL.Path == cloud.PrimePath {
			came <- struct{}{}
		}
		work.Handler.ServeHTTP(w, r)
	}))
	defer hub.Close()
	machine := client.SignIn{Server: "https://server.example", Hub: hub.URL, Token: token}
	for _, name := range []string{"trial", "other"} {
		if _, err := machine.Join(t.Context(), name, cloudtest.Ledger(1, "{}")[0], ""); err != nil {
			t.Fatal(err)
		}
	}
	holder, err := pgx.Connect(t.Context(), d.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background())
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock(id) FROM cloud.factories WHERE name = 'trial'"); err != nil {
		t.Fatal(err)
	}
	var waiting sync.WaitGroup
	for range beats {
		waiting.Go(func() {
			if _, err := machine.Beat(t.Context(), "trial", cloud.Beat{}); err != nil {
				t.Errorf("a call that waited is answered with %v", err)
			}
		})
	}
	for range beats {
		<-came
	}
	testutil.Until(t, 10*time.Millisecond, "a machine waits for the factory", func() (waits bool) {
		if err := holder.QueryRow(t.Context(), "SELECT count(*) >= 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())").Scan(&waits); err != nil {
			t.Fatal(err)
		}
		return waits
	}, nil)
	for range 3 {
		for name, asks := range map[string]func(ctx context.Context) error{
			"the health check": func(ctx context.Context) error {
				_, err := work.Known(ctx)
				return err
			},
			"a call for another factory": func(ctx context.Context) error {
				_, err := machine.Beat(ctx, "other", cloud.Beat{})
				return err
			},
		} {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			if err := asks(ctx); err != nil {
				t.Errorf("while calls wait for one factory %s is answered with %v", name, err)
			}
			cancel()
		}
	}
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_unlock_all()"); err != nil {
		t.Fatal(err)
	}
	waiting.Wait()
}
