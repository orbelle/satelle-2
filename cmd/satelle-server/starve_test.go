package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func asked(t *testing.T, address string, body, into any) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(address, "application/json", strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s answers %d: %v", address, resp.StatusCode, err)
	}
}

func few(t *testing.T, saw func(r *http.Request)) (d cloudtest.Database, work service.Work, at string, b *browsertest.Browser, machine client.SignIn) {
	t.Helper()
	d = cloudtest.Empty(t)
	configured(t, d)
	issuer := oidctest.New(t, "satelle", "provider-secret-1")
	server := httptest.NewUnstartedServer(nil)
	at = "http://" + server.Listener.Addr().String()
	small, err := url.Parse(d.Server)
	if err != nil {
		t.Fatal(err)
	}
	q := small.Query()
	q.Set("pool_max_conns", "4")
	small.RawQuery = q.Encode()
	for name, value := range map[string]string{"DATABASE_URL": small.String(), "BASE_URL": at, "OIDC_ISSUER": issuer.URL, "OIDC_CLIENT_ID": issuer.ClientID, "OIDC_CLIENT_SECRET": issuer.ClientSecret} {
		t.Setenv("SATELLE_SERVER_"+name, value)
	}
	work, err = open(t.Context(), &service.Service{Report: service.NewReport(cloud.ServerName), Log: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(work.Close)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saw(r)
		work.Handler.ServeHTTP(w, r)
	})
	server.Start()
	t.Cleanup(server.Close)

	b = browsertest.New(t, nil)
	cloudtest.SignIn(b, issuer, at, cloudtest.Ann, "/")
	var device cloud.Device
	var given cloud.Credential
	asked(t, at+cloud.DevicePath, cloud.Asked{Machine: "nut"}, &device)
	cloudtest.Confirm(b, at, device.Word, "approve")
	asked(t, at+cloud.TokenPath, cloud.Redeem{Code: device.Code}, &given)
	if given.Hub != at {
		t.Errorf("a server without the address of a hub tells machines %q, and not its own address", given.Hub)
	}
	machine = client.SignIn{Server: at, Hub: given.Hub, Token: given.Token}
	if _, err := machine.Join(t.Context(), "trial", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		t.Fatal(err)
	}
	return d, work, at, b, machine
}

func TestAMachineRenewsItsLeaseWhileNoPageCanBeAnswered(t *testing.T) {
	d, work, at, b, machine := few(t, func(*http.Request) {})
	holder, err := pgx.Connect(t.Context(), d.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background())
	if _, err := holder.Exec(t.Context(), "BEGIN; LOCK TABLE cloud.sessions IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	const pages, most = 80, 72
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	refused := make(chan *http.Response, pages)
	session := b.Cookie(at, "satelle-session")
	for range pages {
		go func() {
			r, _ := http.NewRequestWithContext(ctx, http.MethodGet, at+"/f/", nil)
			r.AddCookie(session)
			if resp, err := http.DefaultTransport.RoundTrip(r); err == nil {
				resp.Body.Close()
				refused <- resp
			}
		}()
	}
	for range pages - most {
		select {
		case resp := <-refused:
			if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") == "" {
				t.Fatalf("a page over the limit is answered %d %v", resp.StatusCode, resp.Header)
			}
		case <-time.After(time.Minute):
			t.Fatal("no page over the limit is refused")
		}
	}
	patient, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	if n, err := machine.Beat(patient, "trial", cloud.Beat{}); err != nil || !n.Prime {
		t.Errorf("while no page can be answered the renewal gives %+v: %v", n, err)
	}
	if _, err := work.Known(patient); err != nil {
		t.Errorf("while no page can be answered the check of the service says: %v", err)
	}
}

func TestCallsThatWaitForOneFactoryKeepNobodyElseWaiting(t *testing.T) {
	const beats, changes = 50, 5
	came := make(chan struct{}, beats+changes+1)
	d, work, at, b, machine := few(t, func(r *http.Request) {
		if r.URL.Query().Get("factory") == "trial" && r.URL.Path == cloud.PrimePath || r.Method == http.MethodPost && r.URL.Path == "/f/trial/members" {
			came <- struct{}{}
		}
	})
	if _, err := machine.Join(t.Context(), "other", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		t.Fatal(err)
	}
	const members = "/f/trial/members"
	page := b.Open(at + members)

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
	for range changes {
		waiting.Go(func() {
			if done := b.Submit(page, members, url.Values{"do": {"keys-on"}}); done.Status != http.StatusSeeOther {
				t.Errorf("a change of the members that waited is answered %d:\n%s", done.Status, done.Body)
			}
		})
	}
	for range beats + changes {
		<-came
	}
	testutil.Until(t, 10*time.Millisecond, "a machine and a person wait for the factory", func() (both bool) {
		if err := holder.QueryRow(t.Context(), "SELECT count(*) >= 2 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())").Scan(&both); err != nil {
			t.Fatal(err)
		}
		return both
	}, func() string { return "" })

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
			"a page": func(ctx context.Context) error {
				r, err := http.NewRequestWithContext(ctx, http.MethodGet, at+"/f/", nil)
				if err != nil {
					return err
				}
				r.AddCookie(b.Cookie(at, "satelle-session"))
				resp, err := http.DefaultTransport.RoundTrip(r)
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return fmt.Errorf("status %d", resp.StatusCode)
				}
				return nil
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
