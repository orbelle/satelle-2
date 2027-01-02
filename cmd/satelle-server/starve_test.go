package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func few(t *testing.T, conns int, saw func(r *http.Request)) (d cloudtest.Database, work service.Work, at string, b *browsertest.Browser, machine client.SignIn) {
	t.Helper()
	d = cloudtest.Empty(t)
	configured(t, d)
	stage := cloudtest.On(t, d)
	stage.Hub = d.Server
	server := httptest.NewUnstartedServer(nil)
	at = "http://" + server.Listener.Addr().String()
	small, err := url.Parse(d.Server)
	if err != nil {
		t.Fatal(err)
	}
	q := small.Query()
	q.Set("pool_max_conns", fmt.Sprint(conns))
	q.Set("application_name", d.ServerRole)
	small.RawQuery = q.Encode()
	hub := stage.StartHub().URL
	for name, value := range map[string]string{"DATABASE_URL": small.String(), "BASE_URL": at, "HUB_URL": hub, "OIDC_ISSUER": stage.Issuer.URL, "OIDC_CLIENT_ID": stage.Issuer.ClientID, "OIDC_CLIENT_SECRET": stage.Issuer.ClientSecret} {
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

	b = stage.SignIn(at, cloudtest.Ann)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	machine, err = client.Login(t.Context(), at, false, func(_ string, args ...any) {
		for _, a := range args {
			if word, ok := a.(string); ok && regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`).MatchString(word) {
				cloudtest.Confirm(b, at, word, "approve")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := machine.Join(t.Context(), "trial", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
		t.Fatal(err)
	}
	return d, work, at, b, machine
}

func TestTheServerKnowsAndTellsHowItDoesWhileNoPageCanBeAnswered(t *testing.T) {
	d, work, at, b, _ := few(t, 4, func(*http.Request) {})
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
	if _, err := work.Known(patient); err != nil {
		t.Errorf("while no page can be answered the check of the service says: %v", err)
	}
	if err := work.Tell(patient, cloud.Copy{Health: cloud.Health{Name: cloud.ServerName}, ID: "box"}); err != nil {
		t.Errorf("while no page can be answered the server cannot tell how it does: %v", err)
	}
}

func TestChangesThatWaitForOneFactoryKeepNobodyElseWaiting(t *testing.T) {
	const changes = 5
	came := make(chan struct{}, changes)
	d, work, at, b, _ := few(t, 4, func(r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/f/trial/members" {
			came <- struct{}{}
		}
	})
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
	for range changes {
		waiting.Go(func() {
			if done := b.Submit(page, members, url.Values{"do": {"keys-on"}}); done.Status != http.StatusSeeOther {
				t.Errorf("a change of the members that waited is answered %d:\n%s", done.Status, done.Body)
			}
		})
	}
	for range changes {
		<-came
	}
	testutil.Until(t, 10*time.Millisecond, "a person waits for the factory", func() (waits bool) {
		if err := holder.QueryRow(t.Context(), "SELECT count(*) >= 1 FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())").Scan(&waits); err != nil {
			t.Fatal(err)
		}
		return waits
	}, func() string { return "" })

	for range 3 {
		for name, asks := range map[string]func(ctx context.Context) error{
			"the health check": func(ctx context.Context) error {
				_, err := work.Known(ctx)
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
				t.Errorf("while changes wait for one factory %s is answered with %v", name, err)
			}
			cancel()
		}
	}
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_unlock_all()"); err != nil {
		t.Fatal(err)
	}
	waiting.Wait()
}

func TestTheServerOpensConnectionsOnlyForPeopleAndForTheState(t *testing.T) {
	d, work, at, b, machine := few(t, 1, func(*http.Request) {})
	holder, err := pgx.Connect(t.Context(), d.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close(context.Background())
	look := cloudtest.Connect(t, d.Owner)
	defer look.Close(context.Background())
	opened := func(where string) (n int) {
		t.Helper()
		if err := look.QueryRow(t.Context(), "SELECT count(*) FROM pg_stat_activity WHERE application_name = $1"+where, d.ServerRole).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := holder.Exec(t.Context(), "BEGIN; LOCK TABLE cloud.live IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	const people, state, pages = 1, 6, 8
	ctx, cancel := context.WithCancel(t.Context())
	var waiting sync.WaitGroup
	defer waiting.Wait()
	defer cancel()
	session := b.Cookie(at, "satelle-session")
	for range pages {
		waiting.Go(func() {
			r, _ := http.NewRequestWithContext(ctx, http.MethodGet, at+"/f/trial/now", nil)
			r.AddCookie(session)
			if resp, err := http.DefaultTransport.RoundTrip(r); err == nil {
				resp.Body.Close()
			}
		})
	}
	testutil.Until(t, 10*time.Millisecond, "every connection for the state waits", func() bool { return opened(" AND wait_event_type = 'Lock'") >= state }, nil)
	patient, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	for _, path := range cloud.HubPaths {
		r, err := http.NewRequestWithContext(patient, http.MethodGet, at+path+"?factory=trial", nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+machine.Token)
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if n := opened(""); n > people+state {
			t.Errorf("after %s the server has %d connections, and %d are for people and %d for the state", path, n, people, state)
		}
	}
	if _, err := holder.Exec(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	waiting.Wait()
	if n := opened(""); n != people+state {
		t.Fatalf("%d connections are open once the pages are answered, and another one shows only when it is more than %d", n, people+state)
	}
	for name, does := range map[string]func() error{
		"asking whether its database answers": func() error {
			_, err := work.Known(patient)
			return err
		},
		"telling how it does": func() error {
			return work.Tell(patient, cloud.Copy{Health: cloud.Health{Name: cloud.ServerName}, ID: "box"})
		},
	} {
		if err := does(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if n := opened(""); n > people+state {
			t.Errorf("after %s the server has %d connections, and %d are for people and %d for the state", name, n, people, state)
		}
	}
}
