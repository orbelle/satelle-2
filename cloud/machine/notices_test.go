package machine_test

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type factory struct {
	cloudtest.Database
	t      *testing.T
	held   *store.Server
	ann    store.Account
	first  string
	second string
	events []ledger.Event
}

func made(t *testing.T) *factory {
	t.Helper()
	f := &factory{Database: cloudtest.Empty(t), t: t, events: cloudtest.Ledger(2, "{}")}
	f.held = f.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	t.Cleanup(f.held.Close)
	f.ann = cloudtest.AccountOf(t, f.held, cloudtest.Ann)
	f.first, f.second = cloudtest.Token(t, f.held, f.ann), cloudtest.Token(t, f.held, f.ann)
	return f
}

func handler(t *testing.T, address string) http.Handler {
	t.Helper()
	hub, err := store.OpenHub(t.Context(), address, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	return machine.New(&service.Service{Report: service.NewReport(cloud.ServerName), Log: log.New(t.Output(), "", 0)}, hub, nil)
}

func (f *factory) copy(address string) string {
	f.t.Helper()
	server := httptest.NewServer(handler(f.t, address))
	f.t.Cleanup(server.Close)
	return server.URL
}

func (f *factory) machine(at, token string) client.SignIn {
	return client.SignIn{Server: at, Hub: at, Token: token}
}

func (f *factory) beat(m client.SignIn, b cloud.Beat) cloud.Naming {
	f.t.Helper()
	n, err := m.Beat(f.t.Context(), "trial", b)
	must(f.t, err)
	return n
}

func (f *factory) joined(at string) (prime, worker client.SignIn, term uint64, host int64) {
	f.t.Helper()
	prime, worker = f.machine(at, f.first), f.machine(at, f.second)
	for _, m := range []client.SignIn{prime, worker} {
		_, err := m.Join(f.t.Context(), "trial", f.events[0], "")
		must(f.t, err)
	}
	term = f.beat(prime, cloud.Beat{Commands: true}).Term
	for _, h := range f.beat(worker, cloud.Beat{}).Hosts {
		if h.This {
			host = h.ID
		}
	}
	return prime, worker, term, host
}

func request(ctx context.Context, method, at, path, factory, token, body string) *http.Request {
	r, err := http.NewRequestWithContext(ctx, method, at+path+"?"+url.Values{"factory": {factory}}.Encode(), strings.NewReader(body))
	if err != nil {
		panic(err)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return r
}

func notices(body io.Reader) <-chan struct{} {
	heard := make(chan struct{}, 100)
	go func() {
		defer close(heard)
		for lines := bufio.NewScanner(body); lines.Scan(); {
			if strings.HasPrefix(lines.Text(), "data:") {
				heard <- struct{}{}
			}
		}
	}()
	return heard
}

func (f *factory) listens(at, token string) (heard <-chan struct{}, cut func()) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(f.t.Context())
	f.t.Cleanup(cancel)
	resp, err := http.DefaultClient.Do(request(ctx, http.MethodGet, at, cloud.NoticesPath, "trial", token, ""))
	must(f.t, err)
	f.t.Cleanup(func() { resp.Body.Close() })
	if kind := resp.Header.Get("Content-Type"); resp.StatusCode != http.StatusOK || kind != "text/event-stream" {
		f.t.Fatalf("the connection is answered %d %s", resp.StatusCode, kind)
	}
	return notices(resp.Body), cancel
}

func soon(t *testing.T, what string, heard <-chan struct{}) {
	t.Helper()
	select {
	case _, open := <-heard:
		if !open {
			t.Fatalf("%s: the connection ended", what)
		}
	case <-time.After(time.Second):
		t.Fatalf("%s: no notice came within a second", what)
	}
}

func TestAMachineIsToldWithinASecondOfEachThingThatIsForIt(t *testing.T) {
	t.Parallel()
	for name, addresses := range map[string]func(t *testing.T, f *factory) (listens, writes string){
		"through the same copy": func(_ *testing.T, f *factory) (string, string) {
			at := f.copy(f.Server)
			return at, at
		},
		"through another copy": func(_ *testing.T, f *factory) (string, string) {
			return f.copy(f.Server), f.copy(f.Server)
		},
		"through another copy, behind a pooler": func(t *testing.T, f *factory) (string, string) {
			address := cloudtest.Pooled(t, f.Server)
			deaf(t, f.Server, address)
			setup := f.Setup(cloudtest.Ann)
			setup.Address = address
			held, err := store.OpenServer(t.Context(), setup, nil, log.New(io.Discard, "", 0))
			must(t, err)
			t.Cleanup(held.Close)
			f.held = held
			return f.copy(address), f.copy(address)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := made(t)
			listens, writes := addresses(t, f)
			prime, worker, term, host := f.joined(writes)
			toPrime, _ := f.listens(listens, f.first)
			toWorker, _ := f.listens(listens, f.second)
			soon(t, "the prime connects", toPrime)
			soon(t, "the worker connects", toWorker)

			var lease int64
			send := func(what, id string) {
				must(t, f.held.Send(t.Context(), f.ann, "trial", cloud.Act{ID: id, What: what, About: "sto_00000001"}))
			}
			both := []<-chan struct{}{toPrime, toWorker}
			for _, one := range []struct {
				what string
				told []<-chan struct{}
				do   func()
			}{
				{"a lease is given", both[1:], func() {
					lease = f.beat(prime, cloud.Beat{Term: term, Commands: true, Gives: []cloud.Lease{{Event: 1, Host: host}}}).Leases[0].ID
				}},
				{"a lease has a result", both[:1], func() { f.beat(worker, cloud.Beat{Holds: []cloud.Lease{{ID: lease, Result: "done"}}}) }},
				{"a lease is taken", both[1:], func() { f.beat(prime, cloud.Beat{Term: term, Commands: true, Ends: []int64{lease}}) }},
				{"a machine has more places", both[:1], func() { f.beat(worker, cloud.Beat{Offer: offertest.Of(`{"items":2}`)}) }},
				{"an act", both[:1], func() { send(cloud.ActMove, "act_a") }},
				{"an answer", both[:1], func() { send(cloud.ActAnswer, "act_b") }},
				{"an act that was handed over is taken back", both[:1], func() {
					if acts := f.beat(prime, cloud.Beat{Term: term, Commands: true, Acts: true}).Acts; len(acts) != 2 {
						t.Fatalf("the prime is given %+v", acts)
					}
					must(t, f.held.TakeBack(t.Context(), f.ann, "trial", "act_a"))
				}},
				{"an order", both[:1], func() {
					_, err := worker.Order(t.Context(), "trial", cloud.Order{ID: "run_a", What: cloud.ActChange})
					must(t, err)
				}},
				{"a command", both[:1], func() {
					body := `{"id":"cmd_a","act":"apply"}`
					resp, err := http.DefaultClient.Do(request(t.Context(), http.MethodPost, writes, cloud.CommandsPath, "trial", f.second, body))
					must(t, err)
					defer resp.Body.Close()
					if text, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK {
						t.Fatalf("the command is answered %d %s", resp.StatusCode, text)
					}
				}},
				{"a lease comes before its event", nil, func() {
					f.beat(prime, cloud.Beat{Term: term, Commands: true, Gives: []cloud.Lease{{Event: 2, Host: host}}})
					time.Sleep(time.Second)
				}},
				{"the event of that lease", both[1:], func() {
					_, err := prime.Send(t.Context(), "trial", term, f.events[1:])
					must(t, err)
				}},
				{"the prime leaves", both, func() { f.beat(prime, cloud.Beat{Leaves: true}) }},
				{"another machine is prime", both, func() {
					if n := f.beat(worker, cloud.Beat{}); !n.Prime {
						t.Fatalf("the worker is not prime: %+v", n)
					}
				}},
			} {
				for i, heard := range both {
					if len(heard) != 0 {
						t.Fatalf("before %s, machine %d has a notice that nothing caused", one.what, i+1)
					}
				}
				one.do()
				for _, heard := range one.told {
					soon(t, one.what, heard)
				}
			}
		})
	}
}

func deaf(t *testing.T, direct, pooled string) {
	t.Helper()
	hears, behind := cloudtest.Connect(t, direct), cloudtest.Connect(t, pooled)
	defer hears.Close(context.Background())
	defer behind.Close(context.Background())
	for _, conn := range []*pgx.Conn{hears, behind} {
		_, err := conn.Exec(t.Context(), "LISTEN something")
		must(t, err)
	}
	_, err := hears.Exec(t.Context(), "NOTIFY something")
	must(t, err)
	_, err = hears.WaitForNotification(t.Context())
	must(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if got, err := behind.WaitForNotification(ctx); err == nil {
		t.Fatalf("behind the pooler a LISTEN hears %+v, so it is no pooler in transaction mode", got)
	}
}

func TestAMachineThatConnectsAgainIsToldAtOnce(t *testing.T) {
	t.Parallel()
	f := made(t)
	at := f.copy(f.Server)
	prime, _, term, host := f.joined(at)
	heard, cut := f.listens(at, f.second)
	soon(t, "the first connection", heard)
	cut()
	for range heard {
		t.Error("nothing happened, and a notice came")
	}
	f.beat(prime, cloud.Beat{Term: term, Commands: true, Gives: []cloud.Lease{{Event: 1, Host: host}}})
	heard, _ = f.listens(at, f.second)
	soon(t, "the connection after a loss", heard)
}

type single struct {
	conns chan net.Conn
	once  sync.Once
}

func (s *single) Accept() (net.Conn, error) {
	if conn, ok := <-s.conns; ok {
		return conn, nil
	}
	return nil, net.ErrClosed
}

func (s *single) Close() error {
	s.once.Do(func() { close(s.conns) })
	return nil
}

func (s *single) Addr() net.Addr { return &net.TCPAddr{} }

func carry(to, from net.Conn, silence time.Duration) {
	defer to.Close()
	defer from.Close()
	part := make([]byte, 4096)
	for {
		if silence != 0 {
			from.SetReadDeadline(time.Now().Add(silence))
		}
		n, err := from.Read(part)
		if err != nil {
			return
		}
		if _, err := to.Write(part[:n]); err != nil {
			return
		}
	}
}

func TestASilentConnectionOutlivesAProxyThatCutsSilentOnes(t *testing.T) {
	t.Parallel()
	f := made(t)
	_, _, term, host := f.joined(f.copy(f.Server))
	synctest.Test(t, func(t *testing.T) {
		mine, front := net.Pipe()
		back, theirs := net.Pipe()
		ln := &single{conns: make(chan net.Conn, 1)}
		ln.conns <- theirs
		machines := handler(t, f.Server)
		server := &http.Server{Handler: machines, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: 2 * time.Minute}
		go server.Serve(ln)
		defer server.Close()
		go carry(back, front, 0)
		go carry(front, back, time.Minute)
		defer mine.Close()
		r := request(t.Context(), http.MethodGet, "http://server", cloud.NoticesPath, "trial", f.second, "")
		must(t, r.Write(mine))
		resp, err := http.ReadResponse(bufio.NewReader(mine), r)
		must(t, err)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("the connection is answered %d", resp.StatusCode)
		}
		heard := notices(resp.Body)
		time.Sleep(time.Second)
		soon(t, "the connection is made", heard)
		select {
		case _, open := <-heard:
			t.Fatalf("within 10 minutes with nothing to tell a notice came, or the connection ended (open: %v)", open)
		case <-time.After(10 * time.Minute):
		}
		gives, err := json.Marshal(cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: 1, Host: host}}})
		must(t, err)
		given := httptest.NewRecorder()
		machines.ServeHTTP(given, request(t.Context(), http.MethodPost, "http://server", cloud.PrimePath, "trial", f.first, string(gives)))
		if given.Code != http.StatusOK {
			t.Fatalf("the prime is answered %d %s", given.Code, given.Body)
		}
		soon(t, "a lease after 10 silent minutes", heard)
	})
}

func TestTheConnectionIsRefusedAsTheCallForTheContentIs(t *testing.T) {
	t.Parallel()
	f := made(t)
	at := f.copy(f.Server)
	_, _, _, host := f.joined(at)
	revoked := cloudtest.Token(t, f.held, f.ann)
	must(t, f.held.Revoke(t.Context(), revoked))
	public, _, err := ed25519.GenerateKey(nil)
	must(t, err)
	word := store.Secret()[:8]
	_, err = f.held.AskKey(t.Context(), f.ann.ID, cloud.NewKey{Name: "other", Public: public, Factory: "other", Machine: "nut"}, word)
	must(t, err)
	_, _, err = f.held.DecideKey(t.Context(), word, f.ann.ID, true)
	must(t, err)
	value, err := f.held.Challenge(t.Context())
	must(t, err)
	keyed, err := f.held.SignInWithKey(t.Context(), cloud.Statement{Key: cloud.Fingerprint(public), Host: "nut", Value: value}, "", func([]byte) bool { return true })
	must(t, err)
	must(t, f.held.Remove(t.Context(), f.ann.ID, "trial", host))
	for _, one := range []struct {
		what, token, factory string
		status               int
	}{
		{"no sign-in", "", "trial", http.StatusUnauthorized},
		{"a revoked sign-in", revoked, "trial", http.StatusUnauthorized},
		{"a key for another factory", keyed.Token, "trial", http.StatusForbidden},
		{"a factory that has not joined", f.first, "nowhere", http.StatusNotFound},
		{"a removed machine", f.second, "trial", http.StatusNotFound},
	} {
		answer := func(method, path, body string) (int, string) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			resp, err := http.DefaultClient.Do(request(ctx, method, at, path, one.factory, one.token, body))
			must(t, err)
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return resp.StatusCode, ""
			}
			text, err := io.ReadAll(resp.Body)
			must(t, err)
			return resp.StatusCode, string(text)
		}
		status, text := answer(http.MethodGet, cloud.NoticesPath, "")
		called, want := answer(http.MethodPost, cloud.PrimePath, "{}")
		if status != one.status || status != called || text != want {
			t.Errorf("%s: the connection is answered %d %s, and the call for the content %d %s", one.what, status, text, called, want)
		}
	}
}

func TestMoreMachinesListenThanTheServerHasConnectionsToItsDatabase(t *testing.T) {
	t.Parallel()
	f := made(t)
	small, err := url.Parse(f.Server)
	must(t, err)
	q := small.Query()
	q.Set("pool_max_conns", "2")
	small.RawQuery = q.Encode()
	at := f.copy(small.String())
	prime, _, term, host := f.joined(at)
	var all []<-chan struct{}
	for range 10 {
		heard, _ := f.listens(at, f.second)
		all = append(all, heard)
	}
	for _, heard := range all {
		soon(t, "a machine connects", heard)
	}
	patient, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	if _, err := prime.Beat(patient, "trial", cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: 1, Host: host}}}); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("while 10 machines listen the prime is not answered")
		}
		t.Fatal(err)
	}
	for _, heard := range all {
		soon(t, "a lease is given", heard)
	}
}
