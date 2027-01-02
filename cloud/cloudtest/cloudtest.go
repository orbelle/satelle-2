package cloudtest

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/githubtest"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/oidc"
	"github.com/orbelle/satelle/v2/cloud/oidctest"
	"github.com/orbelle/satelle/v2/cloud/post"
	"github.com/orbelle/satelle/v2/cloud/posttest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/slacktest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/cloud/web"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Password = "database-password-1"

	slackPause = 20 * time.Millisecond
)

type Database struct {
	Owner      string
	Server     string
	Hub        string
	ServerRole string
	HubRole    string
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func Connect(t testing.TB, address string) *pgx.Conn {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		conn, err := pgx.Connect(context.Background(), address)
		if errors.Is(err, syscall.ECONNRESET) && time.Now().Before(deadline) {
			t.Logf("connecting again: %v", err)
			continue
		}
		must(t, err)
		return conn
	}
}

func Exec(t testing.TB, address string, statements ...string) {
	t.Helper()
	conn := Connect(t, address)
	defer conn.Close(context.Background())
	for _, s := range statements {
		if _, err := conn.Exec(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func Empty(t testing.TB) Database {
	t.Helper()
	pgtest.Shared(t).Place(t)
	return empty(t)
}

func empty(t testing.TB) Database {
	t.Helper()
	server := pgtest.Shared(t)
	name, err := server.Name()
	must(t, err)
	d := Database{ServerRole: name + "_server", HubRole: name + "_hub"}
	at := func(role string) string {
		u, err := url.Parse(server.Address)
		must(t, err)
		u.Path = "/" + name
		if role != "" {
			u.User = url.UserPassword(role, Password)
		}
		return u.String()
	}
	d.Owner, d.Server, d.Hub = at(""), at(d.ServerRole), at(d.HubRole)
	t.Cleanup(func() {
		if err := server.Remove(context.Background(), name); err != nil {
			t.Error(err)
		}
	})
	must(t, server.Make(context.Background(), "CREATE DATABASE "+name, "ALTER DATABASE "+name+" SET synchronous_commit = off", "CREATE ROLE "+d.ServerRole+" LOGIN CREATEROLE PASSWORD '"+Password+"'", "GRANT CREATE ON DATABASE "+name+" TO "+d.ServerRole))
	return d
}

//go:embed v2.3.4.sql
var before string

func Before(t testing.TB) Database {
	t.Helper()
	d := Empty(t)
	Exec(t, d.Server, "CREATE ROLE "+d.HubRole+" LOGIN PASSWORD '"+Password+"'", strings.NewReplacer("SERVER_ROLE", d.ServerRole, "HUB_ROLE", d.HubRole).Replace(before))
	return d
}

func Hold(t testing.TB, address string, factory int64, events []ledger.Event) {
	t.Helper()
	conn := Connect(t, address)
	defer conn.Close(context.Background())
	_, err := conn.CopyFrom(context.Background(), pgx.Identifier{"cloud", "events"}, []string{"factory", "sequence", "hash", "event"},
		pgx.CopyFromSlice(len(events), func(i int) ([]any, error) {
			text, err := json.Marshal(events[i])
			return []any{factory, int64(events[i].Sequence), events[i].Hash, string(text)}, err
		}))
	must(t, err)
}

func Migrated(t testing.TB) Database {
	t.Helper()
	return migrated(t, Empty(t))
}

func Common(t testing.TB) Database {
	t.Helper()
	return migrated(t, empty(t))
}

func migrated(t testing.TB, d Database) Database {
	t.Helper()
	d.Open(t, Ann, log.New(io.Discard, "", 0)).Close()
	return d
}

func (d Database) Setup(owner Person) store.Setup {
	return store.Setup{Address: d.Server, HubLogin: d.HubRole, HubPassword: Password,
		Owner: store.Owner{Namespace: "stand-in", Email: owner.Email, Principal: owner.Principal}}
}

func (d Database) Open(t testing.TB, owner Person, log cloud.Log) *store.Server {
	t.Helper()
	return opened(t, d.Setup(owner), nil, log)
}

func opened(t testing.TB, s store.Setup, tracer pgx.QueryTracer, log cloud.Log) *store.Server {
	t.Helper()
	for deadline := time.Now().Add(testutil.Patience); ; time.Sleep(100 * time.Millisecond) {
		held, err := store.OpenServer(t.Context(), s, tracer, log)
		if err != nil && strings.Contains(err.Error(), "SQLSTATE 53300") && time.Now().Before(deadline) {
			t.Logf("opening the server again: %v", err)
			continue
		}
		must(t, err)
		return held
	}
}

type Log struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *Log) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

type Person struct{ Subject, Email, Principal string }

var Ann = Person{"sub-ann", "ann@example.com", "ann"}

type Stage struct {
	Database
	Log    Log
	Report *service.Report

	HubReport *service.Report

	Version string
	Former  []string
	Leads   []string
	Ended   []string

	Fills    time.Duration
	Still    bool
	Idle     bool
	Settle   func()
	Site     web.Site
	Stop     func()
	Answered func()
	Issuer   *oidctest.Issuer
	Mail     *posttest.Resend
	Store    *blobtest.Store

	Slack    *slacktest.Slack
	Carriers []*slack.Carrier
	GitHub   *githubtest.GitHub

	Checks       []Check
	CheckFactory string

	t testing.TB
}

func New(t testing.TB) *Stage {
	t.Helper()
	return On(t, Migrated(t))
}

func On(t testing.TB, d Database) *Stage {
	t.Helper()
	return &Stage{Database: d, Issuer: oidctest.New(t, "satelle", "provider-secret-1"), t: t}
}

func (s *Stage) service(name string) *service.Service {
	return &service.Service{Report: service.NewReport(name), Log: log.New(&s.Log, "", 0)}
}

func (s *Stage) StartHub() *httptest.Server {
	s.t.Helper()
	at := s.service(cloud.HubName)
	s.HubReport = at.Report
	held, err := store.OpenHub(at.Report.Under(s.t.Context(), service.KindMachine, "notices"), s.Hub, at.Report)
	must(s.t, err)
	held.As(s.Version)
	var contents *blob.Store
	if s.Store != nil {
		contents = s.Store.Open(s.t)
	}
	hub := httptest.NewServer(at.Report.Watch(machine.New(at, held, contents)))
	s.t.Cleanup(func() {
		hub.Close()
		held.Close()
	})
	return hub
}

func (s *Stage) StartServer(owner Person, hub string) *httptest.Server {
	s.t.Helper()
	at := s.service(cloud.ServerName)
	s.Report = at.Report
	setup := s.Setup(owner)
	setup.CheckFactory = s.CheckFactory
	for _, c := range s.Checks {
		setup.Checks = append(setup.Checks, c.public())
	}
	held := opened(s.t, setup, at.Report, log.New(io.Discard, "", 0))
	held.As(s.Version)
	server := httptest.NewUnstartedServer(nil)
	c := web.Config{Base: "http://" + server.Listener.Addr().String(), Former: s.Former, Leads: s.Leads, Ended: s.Ended, Hub: hub, Namespace: "stand-in", Email: owner.Email, Principal: owner.Principal, Version: s.Version, Fills: s.Fills, Still: s.Still}
	running, stop := context.WithCancel(context.Background())
	if s.Idle {
		stop()
	}
	var works sync.WaitGroup
	s.Stop = func() {
		stop()
		works.Wait()
	}
	if s.Mail != nil {
		var err error
		c.Mail, err = post.New(post.Settings{Key: s.Mail.Key, Secret: s.Mail.Secret, Domain: s.Mail.Domain, Origin: s.Mail.URL, Base: c.Base}, held, at.Log)
		must(s.t, err)
		works.Go(func() { c.Mail.Run(running) })
	}
	if s.Store != nil {
		c.Contents = s.Store.Open(s.t)
	}
	if s.Slack != nil {
		c.Slack = slack.Start(s.Slack.App(), held, at, c.Base, slackPause)
		s.Carriers = append(s.Carriers, c.Slack)
	}
	if s.GitHub != nil {
		c.GitHub = s.GitHub.App()
	}
	site := web.New(c, &oidc.RP{Issuer: s.Issuer.URL, ClientID: s.Issuer.ClientID, ClientSecret: s.Issuer.ClientSecret}, at, held)
	s.Site = site
	works.Go(func() { site.Run(running) })
	s.Settle = func() {
		s.t.Helper()
		look := Connect(s.t, s.Database.Server)
		defer look.Close(context.Background())
		for left, until := true, time.Now().Add(testutil.Patience); ; time.Sleep(10 * time.Millisecond) {
			_, err := look.Exec(s.t.Context(), "UPDATE cloud.live l SET filling = clock_timestamp() WHERE filled IS NOT NULL AND stopped IS DISTINCT FROM sequence + 1 AND sequence < (SELECT sequence FROM cloud.events e WHERE e.factory = l.factory ORDER BY sequence DESC LIMIT 1)")
			must(s.t, err)
			must(s.t, site.Round(s.t.Context()))
			must(s.t, look.QueryRow(s.t.Context(), "SELECT EXISTS (SELECT FROM cloud.factories f LEFT JOIN cloud.live l ON l.factory = f.id WHERE l.filled IS NULL AND EXISTS (SELECT FROM cloud.events WHERE factory = f.id))").Scan(&left))
			if !left {
				return
			}
			if time.Now().After(until) {
				s.t.Fatal("the live rows were not filled")
			}
		}
	}
	var asked sync.RWMutex
	s.Answered = func() {
		asked.Lock()
		defer asked.Unlock()
	}
	watched := at.Report.Watch(site)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.RLock()
		defer asked.RUnlock()
		watched.ServeHTTP(w, r)
	})
	server.Start()
	s.t.Cleanup(func() {
		server.Close()
		if c.Slack != nil {
			c.Slack.Close()
		}
		stop()
		works.Wait()
		held.Close()
	})
	return server
}

func Both(server, hub string) http.Handler {
	mux := http.NewServeMux()
	to := func(address string) http.Handler {
		at, _ := url.Parse(address)
		return &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(at)
			r.Out.Host = r.In.Host
		}}
	}
	mux.Handle("/", to(server))
	for _, path := range cloud.HubPaths {
		mux.Handle(path, to(hub))
	}
	return mux
}

func (s *Stage) SignIn(server string, who Person) *browsertest.Browser {
	s.t.Helper()
	b := browsertest.New(s.t, nil)
	if page := SignIn(b, s.Issuer, server, who, "/"); page.Status != http.StatusOK || !strings.Contains(page.Body, `aria-label="Account of `+who.Principal+`"`) {
		s.t.Fatalf("the sign-in ended at %s with %d:\n%s\n%s", page.URL, page.Status, page.Body, s.Log.String())
	}
	return b
}

func SignIn(b *browsertest.Browser, issuer *oidctest.Issuer, server string, who Person, to string) *browsertest.Page {
	issuer.SignIn(oidctest.Identity{Subject: who.Subject, Email: who.Email, EmailVerified: true})
	return b.Follow(b.Open(server + "/auth/login?" + url.Values{"to": {to}}.Encode()))
}

func Confirm(b *browsertest.Browser, server, word, decision string) (asked, done *browsertest.Page) {
	asked = b.Submit(b.Open(server+"/device"), "/device", url.Values{"user_code": {word}})
	if asked.Status != http.StatusOK {
		return asked, asked
	}
	return asked, b.Submit(asked, "/device", url.Values{"decision": {decision}})
}

func Ledger(n int, evidence string) []ledger.Event {
	var events []ledger.Event
	for range n {
		events = ledger.Append(events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: "noted", Subject: "sto_00000001", Evidence: evidence})
	}
	return events
}
