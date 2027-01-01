package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

var ann = engine.Actor{Name: "ann", Kind: ledger.KindPerson}

type book []ledger.Event

func (b *book) Read(after uint64) ([]ledger.Event, error) { return (*b)[after:], nil }

func (b *book) Append(events []ledger.Event) error {
	*b = append(*b, events...)
	return nil
}

type factory struct {
	*cloudtest.Stage
	t           *testing.T
	check       cloudtest.Check
	events      book
	kept        *engine.Book
	hub, server *httptest.Server
	real        http.Handler

	mu     sync.Mutex
	asked  []string
	gave   []string
	answer func(w http.ResponseWriter, r *http.Request) (done bool)
}

func newFactory(t *testing.T) *factory {
	t.Helper()
	f := &factory{Stage: cloudtest.New(t), t: t, check: cloudtest.NewCheck(t)}
	f.Still, f.Checks, f.CheckFactory = true, []cloudtest.Check{f.check}, "north"
	f.hub = f.StartHub()
	f.watch(f.hub, cloud.HubName)
	f.starts()
	f.SignIn(f.server.URL, cloudtest.Ann)
	cloudtest.Exec(t, f.Owner, "INSERT INTO cloud.factories (account, name) SELECT id, 'north' FROM cloud.accounts",
		"INSERT INTO cloud.credentials (hash, account, machine, signed) SELECT 'nut', id, 'nut', 'person' FROM cloud.accounts",
		`INSERT INTO cloud.hosts (factory, host, seen, serves, offer) SELECT f.id, c.id, clock_timestamp() + interval '1 hour', clock_timestamp() + interval '1 hour', '{"items":1}' FROM cloud.factories f, cloud.credentials c`,
		`INSERT INTO cloud.copies (name, copy, heard, health, figures) SELECT name, name, clock_timestamp() + interval '1 hour', json_build_object('name', name, 'machine', 'box-' || right(name, 3), 'database', true), ''
			FROM unnest(ARRAY['satelle-server', 'satelle-hub']) name`)
	set, err := engine.Load("../../cloud/pages/testdata/factory")
	if err != nil {
		t.Fatal(err)
	}
	if f.kept, err = engine.Open(&f.events, "nut", time.Now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.kept.Apply(set, ann); err != nil {
		t.Fatal(err)
	}
	if err := f.kept.Create("sto_00000001", engine.Created{Title: "Ode to rain", Revision: engine.Revision{ID: "rev"}}, ann); err != nil {
		t.Fatal(err)
	}
	cloudtest.Hold(t, f.Server, 1, f.events)
	f.Settle()
	f.asked, f.gave = nil, nil
	return f
}

func (f *factory) starts() {
	f.t.Helper()
	f.server = f.StartServer(cloudtest.Ann, f.hub.URL)
	f.watch(f.server, cloud.ServerName)
}

func (f *factory) watch(s *httptest.Server, name string) {
	real := s.Config.Handler
	f.real = real
	well := at(cloud.HealthPath, func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(cloud.Health{Name: name, Database: true})
	})
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.asked = append(f.asked, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		if f.answer != nil && f.answer(w, r) || well(w, r) {
			return
		}
		real.ServeHTTP(w, r)
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range (&http.Response{Header: w.Header()}).Cookies() {
			f.gave = append(f.gave, c.Value)
		}
	})
}

var ready = sync.OnceValues(func() (cache string, err error) {
	if cache, err = os.UserCacheDir(); err == nil {
		_, err = command{cache: cache, archives: pinned()}.playwright(context.Background())
	}
	return cache, err
})

func (f *factory) smoke(limit string) (code int, out, faults string) {
	f.t.Helper()
	cache, err := ready()
	if err != nil {
		f.t.Fatal(err)
	}
	var good, bad bytes.Buffer
	c := command{key: f.check.PEM(f.t), cache: cache, archives: pinned(), out: &good, err: &bad}
	code = c.run(f.t.Context(), []string{"-server", f.server.URL, "-hub", f.hub.URL, "-factory", "north", "-limit", limit})
	return code, good.String(), bad.String()
}

func at(path string, answer http.HandlerFunc) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		answer(w, r)
		return true
	}
}

func TestAPageThatDoesNotShowTheFactoryFailsWithWhatItSaid(t *testing.T) {
	t.Parallel()
	f := newFactory(t)
	all := []string{"Active", "Stories", "Machines"}
	answers := func(answer http.HandlerFunc) func() {
		return func() { f.answer = at("/f/north/machines", answer) }
	}
	for _, c := range []struct {
		what  string
		harm  func()
		fails []string
		says  string
	}{
		{"leads to a sign-in", answers(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/device?state=a-secret-state", http.StatusSeeOther)
		}), []string{"Machines"}, "/f/north/machines leads to " + f.server.URL + "/"},
		{"answers with an error", answers(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "the lamp is out", http.StatusInternalServerError)
		}), []string{"Machines"}, "/f/north/machines answers 500: the lamp is out"},
		{"shows no data", answers(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "an empty room") }), []string{"Machines"}, "and says: an empty room"},
		{"is being read", func() {
			f.answer = nil
			from := len(f.events)
			for n := range 6_000 {
				if err := f.kept.Describe("sto_00000001", "verse", []string{fmt.Sprintf("mood:%d", n)}, ann); err != nil {
					t.Fatal(err)
				}
			}
			cloudtest.Hold(t, f.Server, 1, f.events[from:])
			cloudtest.Exec(t, f.Owner, "DELETE FROM cloud.live_events", "DELETE FROM cloud.live_revisions", "DELETE FROM cloud.live_schedules", "DELETE FROM cloud.live_sets", "DELETE FROM cloud.live_items", "DELETE FROM cloud.live", "DELETE FROM cloud.replays")
			f.starts()
		}, all, "being read."},
		{"is behind", func() {
			f.Settle()
			bad := f.events[len(f.events)-1]
			bad.Evidence = "{"
			cloudtest.Hold(t, f.Server, 1, ledger.Append(slices.Clone(f.events), bad)[len(f.events):])
		}, all, " is behind"},
	} {
		c.harm()
		code, out, faults := f.smoke("0")
		if code != failed || strings.Contains(faults, "a-secret-state") {
			t.Errorf("when a page %s the command ends with %d:\n%s", c.what, code, faults)
		}
		for _, page := range all {
			fault := regexp.MustCompile(`(?m)^smoke: ` + page + `: .*$`).FindString(faults)
			if bad := slices.Contains(c.fails, page); bad && !strings.Contains(fault, c.says) || !bad && fault != "" || bad == strings.Contains(out, page+" ") {
				t.Errorf("when a page %s the command says of %s %q:\n%s\n%s", c.what, page, fault, out, faults)
			}
		}
	}
}

func TestAServiceThatDoesNotAnswerWellIsNamed(t *testing.T) {
	t.Parallel()
	f := newFactory(t)
	refuses := func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "the database is away", http.StatusServiceUnavailable)
	}
	for _, c := range []struct {
		what  string
		harm  func()
		fault string
	}{
		{"both are ill", func() { f.answer = at(cloud.HealthPath, refuses) }, "smoke: satelle-server: /healthz answers 503: the database is away\nsmoke: satelle-hub: /healthz answers 503: the database is away\n"},
		{"the hub refuses the head", func() { f.answer = at(cloud.HeadPath, refuses) }, "smoke: the head of north at satelle-hub: /v1/head answers 503: the database is away\n"},
		{"the addresses are the wrong way round", func() { f.answer, f.hub = nil, f.server }, `smoke: satelle-hub: /healthz answers 200: {"name":"satelle-server"`},
		{"the hub is gone", func() { f.hub = f.StartHub(); f.hub.Close() }, "smoke: satelle-hub: Get "},
	} {
		c.harm()
		if code, out, faults := f.smoke("0"); code != failed || !strings.Contains(faults, c.fault) || !strings.Contains(out, "Active ") {
			t.Errorf("when %s the command ends with %d:\n%s\n%s", c.what, code, out, faults)
		}
	}
}

func TestTheKeyComesFromTheEnvironmentAndIsNeverShown(t *testing.T) {
	t.Parallel()
	f := newFactory(t)
	good, stranger := f.check, cloudtest.NewCheck(t)
	for _, c := range []struct {
		check cloudtest.Check
		code  int
	}{{good, passed}, {stranger, failed}} {
		f.check = c.check
		code, out, faults := f.smoke("0")
		if code != c.code {
			t.Errorf("the command ends with %d, and not %d:\n%s\n%s", code, c.code, out, faults)
		}
		secrets := append(strings.Fields(c.check.PEM(t)), c.check.Secret())
		for _, given := range f.gave {
			_, session, _ := strings.Cut(given, ".")
			secrets = append(secrets, session)
		}
		for _, secret := range slices.DeleteFunc(secrets, func(s string) bool { return len(s) < 20 }) {
			if strings.Contains(out+faults, secret) {
				t.Errorf("the command shows a secret:\n%s\n%s", out, faults)
			}
		}
	}
	if len(f.gave) == 0 {
		t.Error("the server gave no session")
	}
}

func TestTheScriptEndsAsItsCommandDoes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ args, key, says string }{
		{"", "", "usage: smoke "},
		{"-server https://a.example -hub https://b.example -factory north -limit 1s", "", keyName + " holds no private key"},
		{"-server https://a.example -hub https://b.example -factory north -limit 1s", "not-a-key", keyName + " holds no private key"},
	} {
		script := exec.Command("sh", append([]string{filepath.Join("..", "..", "scripts", "smoke.sh")}, strings.Fields(c.args)...)...)
		script.Env = append(testutil.ToolchainEnv(), keyName+"="+c.key)
		out, err := script.CombinedOutput()
		if script.ProcessState == nil {
			t.Fatal(err)
		}
		if code := script.ProcessState.ExitCode(); code != misused || !strings.Contains(string(out), c.says) || c.key != "" && strings.Contains(string(out), c.key) {
			t.Errorf("with %q the script ends with %d:\n%s", c.args, code, out)
		}
	}
}

func TestAPageOverItsLimitFailsAndTheOthersSayTheirTime(t *testing.T) {
	t.Parallel()
	f := newFactory(t)
	f.answer = at("/f/north/machines", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	code, out, faults := f.smoke("10s")
	if code != failed || faults != "smoke: Machines: /f/north/machines took longer than the limit of 10s\n" {
		t.Errorf("the command ends with %d:\n%s", code, faults)
	}
	for _, page := range []string{"Active", "Stories", "the page of a story"} {
		if !regexp.MustCompile(`(?m)^` + page + ` [\d.]+m?s$`).MatchString(out) {
			t.Errorf("the command does not say how long %s took:\n%s", page, out)
		}
	}
}

func TestTheServicesAreOnlyReadAndEachPageIsOpenedOnce(t *testing.T) {
	t.Parallel()
	f := newFactory(t)
	held := func() (events int) {
		conn := cloudtest.Connect(t, f.Owner)
		defer conn.Close(t.Context())
		if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM cloud.events").Scan(&events); err != nil {
			t.Fatal(err)
		}
		return events
	}
	before := held()
	if code, out, faults := f.smoke("0"); code != passed {
		t.Fatalf("the command ends with %d:\n%s\n%s", code, out, faults)
	}
	if after := held(); after != before {
		t.Errorf("the ledger has %d events, and had %d", after, before)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	asked := slices.DeleteFunc(slices.Clone(f.asked), func(one string) bool {
		return strings.HasPrefix(one, "GET ") && !strings.HasPrefix(one, "GET /f/") && !strings.HasPrefix(one, "GET /v1/")
	})
	if want := []string{"POST " + cloud.ChallengePath, "POST " + checkPath, "GET " + cloud.ServicesPath, "GET " + cloud.HeadPath,
		"GET /f/north/", "GET /f/north/stories", "GET /f/north/machines", "GET /f/north/stories/sto_00000001"}; !slices.Equal(asked, want) {
		t.Errorf("the services were asked %q, and not %q", asked, want)
	}
}

func TestAServiceThatDoesNotDoWellIsNamed(t *testing.T) {
	t.Parallel()
	f := newFactory(t)
	hub := f.hub
	const well = "UPDATE cloud.copies SET heard = clock_timestamp() + interval '1 hour', health = health || '{\"database\": true}'"
	last := f.events[len(f.events)-1]
	rows := func(behind int) string {
		return fmt.Sprintf("UPDATE cloud.live SET sequence = %d, named = %[1]d", int(last.Sequence)-behind)
	}
	services := func(faults string) string {
		all := slices.DeleteFunc(strings.SplitAfter(faults, "\n"), func(line string) bool {
			return regexp.MustCompile(`^smoke: (Active|Stories|Machines|the page of a story|satelle-hub: Get |the head of )`).MatchString(line)
		})
		return strings.Join(all, "")
	}
	for _, c := range []struct {
		what, limit string
		harm        func()
		faults      string
	}{
		{"no copy of the hub is heard", "0", func() {
			cloudtest.Exec(t, f.Owner, "UPDATE cloud.copies SET heard = clock_timestamp() - interval '2 minutes' WHERE name = 'satelle-hub'")
		},
			"smoke: satelle-hub: no copy of it is heard\n"},
		{"a copy has no database", "0", func() {
			cloudtest.Exec(t, f.Owner, "UPDATE cloud.copies SET health = health || '{\"database\": false}' WHERE name = 'satelle-server'")
		},
			"smoke: a copy of satelle-server on box-ver: its database does not answer\n"},
		{"the rows stay behind", "2s", func() { cloudtest.Exec(t, f.Owner, rows(1)) },
			"smoke: the live rows of north: they are 1 events behind since " + last.At[:len("2026-12-30T09:17:00")] + "Z\n"},
		{"the rows catch up", "30s", func() {
			cloudtest.Exec(t, f.Owner, rows(1))
			asked := 0
			f.answer = at(cloud.ServicesPath, func(w http.ResponseWriter, r *http.Request) {
				if asked++; asked == 2 {
					cloudtest.Exec(t, f.Owner, rows(0))
				}
				f.real.ServeHTTP(w, r)
			})
		}, ""},
		{"the hub does not answer", "0", func() { hub.Close() },
			"smoke: satelle-hub for satelle-server: it does not answer at the address that the server has for it\n"},
		{"the server does the work of the hub", "0", func() {
			cloudtest.Exec(t, f.Owner, "DELETE FROM cloud.copies WHERE name = 'satelle-hub'")
			f.server = f.StartServer(cloudtest.Ann, "")
			f.watch(f.server, cloud.ServerName)
			f.hub = f.server
		}, ""},
	} {
		f.answer = nil
		cloudtest.Exec(t, f.Owner, well, rows(0))
		c.harm()
		code, out, faults := f.smoke(c.limit)
		want := failed
		if c.faults == "" {
			want = passed
		}
		if got := services(faults); code != want || got != c.faults || want == passed && faults != "" {
			t.Errorf("when %s the command ends with %d:\n%s\n%s", c.what, code, out, faults)
		}
	}
}
