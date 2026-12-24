package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/browsertest"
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

func TestAMachineRenewsItsLeaseWhileNoPageCanBeAnswered(t *testing.T) {
	d := cloudtest.Empty(t)
	configured(t, d)
	issuer := oidctest.New(t, "satelle", "provider-secret-1")
	server := httptest.NewUnstartedServer(nil)
	at := "http://" + server.Listener.Addr().String()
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
	work, err := open(t.Context(), &service.Service{Report: service.NewReport(cloud.ServerName), Log: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(work.Close)
	server.Config.Handler = work.Handler
	server.Start()
	t.Cleanup(server.Close)

	b := browsertest.New(t, nil)
	cloudtest.SignIn(b, issuer, at, cloudtest.Ann, "/")
	var device cloud.Device
	var given cloud.Credential
	asked(t, at+cloud.DevicePath, cloud.Asked{Machine: "nuc"}, &device)
	cloudtest.Confirm(b, at, device.Word, "approve")
	asked(t, at+cloud.TokenPath, cloud.Redeem{Code: device.Code}, &given)
	if given.Hub != at {
		t.Errorf("a server without the address of a hub tells machines %q, and not its own address", given.Hub)
	}
	machine := client.SignIn{Server: at, Hub: given.Hub, Token: given.Token}
	if _, err := machine.Join(t.Context(), "trial", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		t.Fatal(err)
	}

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
