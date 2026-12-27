//go:build perf

package web_test

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func (p *pinned) group() string {
	p.t.Helper()
	text, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", p.pid))
	if err != nil {
		p.t.Fatal(err)
	}
	_, path, _ := strings.Cut(strings.TrimSpace(string(text)), "::")
	return path
}

func (p *pinned) share(quota string) {
	p.t.Helper()
	if out, err := exec.Command("systemctl", "--user", "set-property", "--runtime", filepath.Base(p.group()), "CPUQuotaPeriodSec=80ms", "CPUQuota="+quota).CombinedOutput(); err != nil {
		p.t.Fatalf("%v\n%s", err, out)
	}
}

func awake(t *testing.T, processor int) {
	t.Helper()
	cmd := exec.Command("chrt", "--idle", "0", "taskset", "-c", fmt.Sprint(processor), "sh", "-c", "while :; do :; done")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
}

func (p *pinned) worked() time.Duration {
	p.t.Helper()
	text, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", p.pid))
	if err != nil {
		p.t.Fatal(err)
	}
	fields, ticks := strings.Fields(string(text[bytes.LastIndexByte(text, ')')+1:])), 0
	for _, field := range fields[11:13] {
		n, err := strconv.Atoi(field)
		if err != nil {
			p.t.Fatal(err)
		}
		ticks += n
	}
	return time.Duration(ticks) * 10 * time.Millisecond
}

const (
	aPage    = 2 * time.Second
	aMachine = 3 * time.Second
)

func share() string { return cmp.Or(os.Getenv("SHARE"), "6.25%") }

func program(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", folder, "../../cmd/satelle-server").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return folder
}

type load struct {
	*large
	folder  string
	names   []string
	ledgers [][]ledger.Event
	hosts   []int
}

func loaded(t *testing.T, folder string, times, factories int) *load {
	t.Helper()
	now := time.Now()
	small := func(ended int) []ledger.Event { return grown(t, ended, 36, 1300, now) }
	l := &load{folder: folder, names: []string{"north", "south", "east", "west"}, hosts: []int{11, 1, 1, 1},
		ledgers: [][]ledger.Event{small(1900 * times), small(40), small(2), lived(t, 200, 900, 0)}}
	for i := len(l.names); i < factories; i++ {
		l.names, l.ledgers, l.hosts = append(l.names, fmt.Sprintf("other-%d", i)), append(l.ledgers, l.ledgers[2+i%2]), append(l.hosts, 0)
	}
	for i, events := range l.ledgers[:4] {
		size := 0
		for _, e := range events {
			size += len(e.Evidence)
		}
		t.Logf("%s has %d events with %d MB of evidence", l.names[i], len(events), size/1e6)
		if least := []int{134 * times, 6, 1, 0}[i]; size < least*1e6 {
			t.Fatalf("%s has less than %d MB", l.names[i], least)
		}
	}
	l.large = placed(t, l.ledgers[0])
	for i, name := range l.names[1:] {
		cloudtest.Exec(t, l.Server, fmt.Sprintf("INSERT INTO cloud.factories (account, name) SELECT id, '%s' FROM cloud.accounts", name))
		cloudtest.Hold(t, l.Server, int64(i+2), l.ledgers[i+1])
	}
	return l
}

type limited struct {
	*pinned
	machines []calling
	stop     context.CancelFunc
	calls    sync.WaitGroup

	mu             sync.Mutex
	health, primes []time.Duration
}

type calling struct {
	client.SignIn
	factory string
}

func (l *load) starts(processor int) *limited {
	l.t.Helper()
	s := &limited{pinned: pin(l.t, l.folder, cloud.ServerName, processor, "SATELLE_SERVER_BASE_URL="+l.server, "SATELLE_SERVER_DATABASE_URL="+l.Server, "SATELLE_SERVER_OIDC_ISSUER="+l.Issuer.URL,
		"SATELLE_SERVER_OIDC_CLIENT_ID="+l.Issuer.ClientID, "SATELLE_SERVER_OIDC_CLIENT_SECRET="+l.Issuer.ClientSecret, "SATELLE_SERVER_OIDC_NAMESPACE=stand-in",
		"SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann", "SATELLE_SERVER_HUB_URL=")}
	for i, n := range l.hosts {
		for range n {
			m := calling{signedIn(l.t, l.server, "", l.browser), l.names[i]}
			m.Server, m.Hub = s.address, s.address
			if _, err := m.Join(l.t.Context(), m.factory, l.ledgers[i][0], ""); err != nil {
				l.t.Fatal(err)
			}
			s.machines = append(s.machines, m)
		}
	}
	return s
}

func (s *limited) under(quota string) {
	s.t.Helper()
	s.share(quota)
	ctx, stop := context.WithCancel(s.t.Context())
	s.stop = stop
	s.t.Cleanup(func() {
		stop()
		s.calls.Wait()
	})
	every := func(first time.Duration, call func(context.Context) error, what string, all *[]time.Duration) {
		s.calls.Go(func() {
			select {
			case <-time.After(first):
			case <-ctx.Done():
				return
			}
			next := time.NewTicker(time.Second)
			defer next.Stop()
			for {
				began := time.Now()
				answered, end := context.WithTimeout(context.WithoutCancel(ctx), aMachine)
				err := call(answered)
				end()
				s.mu.Lock()
				if *all = append(*all, time.Since(began)); err != nil {
					s.t.Errorf("%s was answered after %s with %v", what, time.Since(began), err)
				}
				s.mu.Unlock()
				select {
				case <-next.C:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	for i, m := range s.machines {
		every(time.Duration(i)*time.Second/time.Duration(len(s.machines)), func(ctx context.Context) error {
			_, err := m.Beat(ctx, m.factory, cloud.Beat{})
			return err
		}, "POST /v1/prime", &s.primes)
	}
	every(0, func(ctx context.Context) error {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.address+cloud.HealthPath, nil)
		if err != nil {
			return err
		}
		answer, err := http.DefaultClient.Do(r)
		if err != nil {
			return err
		}
		answer.Body.Close()
		if answer.StatusCode != http.StatusOK {
			return fmt.Errorf("status %d", answer.StatusCode)
		}
		return nil
	}, "GET /healthz", &s.health)
	testutil.Until(s.t, 10*time.Millisecond, "every machine calls", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.primes) >= len(s.machines) && len(s.health) != 0
	}, func() string { return "" })
}

func (s *limited) said(quota string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t.Logf("with %s of a processor the server takes at most %s; the slowest of %d /healthz takes %s, and of %d /v1/prime %s",
		quota, s.peak(), len(s.health), slices.Max(s.health), len(s.primes), slices.Max(s.primes))
}

type way struct {
	name  string
	shows string
	part  int
	ask   func(l *load, address string) (*http.Request, error)
}

func (w way) most(all int) int {
	if w.part != 0 {
		return min(w.part, all)
	}
	return all
}

func opening(path string) func(*load, string) (*http.Request, error) {
	return func(l *load, address string) (*http.Request, error) {
		r, err := http.NewRequest(http.MethodGet, address+path, nil)
		if err == nil {
			r.AddCookie(l.browser.Cookie(l.server, "satelle-session"))
		}
		return r, err
	}
}

func (l *load) asks(s *limited, w way) (body string, took time.Duration) {
	l.t.Helper()
	r, err := w.ask(l, s.address)
	if err != nil {
		l.t.Fatal(err)
	}
	before, began := s.worked(), time.Now()
	answer, err := http.DefaultTransport.RoundTrip(r.WithContext(l.t.Context()))
	if err != nil {
		l.t.Fatal(err)
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		l.t.Fatal(err)
	}
	took = time.Since(began)
	l.t.Logf("%s takes %s and %s of processor time", w.name, took, s.worked()-before)
	if answer.StatusCode != http.StatusOK {
		l.t.Errorf("%s answers %d:\n%s", w.name, answer.StatusCode, text)
	}
	return string(text), took
}

var theFactory = way{"the first page of the factory", `/f/north/stories">Stories <span class="count">60</span>`, 1, opening("/f/north/")}

func TestTheFirstPageAfterAStartComesInTimeWhateverTheLengthOfTheLedger(t *testing.T) {
	folder := program(t)
	for i, times := range []int{1, 3} {
		t.Run(fmt.Sprintf("%d MB", 134*times), func(t *testing.T) {
			t.Parallel()
			processor := 2 * i
			l := loaded(t, folder, times, 4)
			awake(t, processor)
			l.Settle()
			opens := func(when string) {
				t.Helper()
				s := l.starts(processor)
				s.under(share())
				body, took := l.asks(s, theFactory)
				if !strings.Contains(body, theFactory.shows) || strings.Contains(body, "This factory is") || took > aPage {
					t.Errorf("%s the page comes after %s:\n%s", when, took, body)
				}
				s.stop()
				s.calls.Wait()
				s.said(share())
			}
			opens("after a start")

			s, last := l.starts(processor), l.ledgers[0][len(l.ledgers[0])-1]
			var m calling
			var n cloud.Naming
			testutil.Until(t, 100*time.Millisecond, "one of its machines may send", func() bool {
				for _, m = range s.machines[:l.hosts[0]] {
					var err error
					if n, err = m.Beat(t.Context(), m.factory, cloud.Beat{}); err != nil {
						t.Fatal(err)
					}
					if n.Prime {
						return true
					}
				}
				return false
			}, func() string { return "" })
			const day = 16_000
			life := l.ledgers[0][1:]
			life = life[:slices.IndexFunc(life, func(e ledger.Event) bool { return e.Subject != life[0].Subject })]
			at := 5 * len(life)
			for sent := 0; sent < day; sent += at {
				part := []ledger.Event{last}
				for i := range at {
					e := life[(sent+i)%len(life)]
					e.At, e.Subject = time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf("sto_f%07x", (sent+i)/len(life))
					part = ledger.Append(part, e)
				}
				if _, err := m.Send(t.Context(), m.factory, n.Term, part[1:]); err != nil {
					t.Fatal(err)
				}
				last = part[at]
			}
			testutil.Until(t, 100*time.Millisecond, "the state has every event", func() bool { return l.reached(last.Sequence) }, func() string { return "" })
			opens("after a day in which nobody opened it")
		})
	}
}

func TestTheMenuAndTheListComeInTimeWithManyFactories(t *testing.T) {
	folder := program(t)
	for i, factories := range []int{4, 20} {
		t.Run(fmt.Sprintf("%d factories", factories), func(t *testing.T) {
			t.Parallel()
			processor := 2 * i
			l := loaded(t, folder, 1, factories)
			awake(t, processor)
			l.Settle()
			for _, w := range []way{
				{"the menu", `<li`, 0, opening("/f/switch?of=south&at=")},
				{"the list of factories", `<li class="panel tile">`, 0, opening("/f/")},
				{"an AI client", `{\"factory\":`, 10, func(l *load, address string) (*http.Request, error) {
					_, token, _ := granted(l.t, l.server, l.browser)
					r, err := http.NewRequest(http.MethodPost, address+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factories","arguments":{}}}`))
					if err == nil {
						r.Header.Set("Authorization", "Bearer "+token)
						r.Header.Set("Content-Type", "application/json")
						r.Header.Set("Accept", "application/json, text/event-stream")
					}
					return r, err
				}},
			} {
				s := l.starts(processor)
				s.under(share())
				body, took := l.asks(s, w)
				if strings.Count(body, w.shows) != w.most(factories) || strings.Contains(body, "being read") || took > aPage {
					t.Errorf("%s comes after %s with %d factories:\n%s", w.name, took, strings.Count(body, w.shows), body)
				}
				s.stop()
				s.calls.Wait()
				s.said(share())
			}
		})
	}
}

func TestMachinesAndTheHealthCheckAreAnsweredWhileALongLedgerIsRead(t *testing.T) {
	l := loaded(t, program(t), 3, 4)
	awake(t, 0)
	s := l.starts(0)
	s.under(share())
	const while = 2 * time.Minute
	began, pages, whole := time.Now(), 0, uint64(len(l.ledgers[0]))
	for !l.reached(whole) && (time.Since(began) < while || os.Getenv("WHOLE") != "") {
		body, took := l.asks(s, theFactory)
		if took > aPage || !strings.Contains(body, isRead) && !l.reached(whole) {
			t.Errorf("while the ledger is read the page comes after %s:\n%s", took, body)
		}
		pages++
		time.Sleep(3 * time.Second)
	}
	if t.Logf("in %s %d pages came while the ledger was read", time.Since(began), pages); pages < 3 || !l.reached(500) {
		t.Errorf("only %d pages came while the ledger was read, or none of it was", pages)
	}
	s.stop()
	s.calls.Wait()
	s.said(share())
}

func (l *load) reached(sequence uint64) (reached bool) {
	l.t.Helper()
	conn, err := pgx.Connect(l.t.Context(), l.Server)
	if err != nil {
		l.t.Fatal(err)
	}
	defer conn.Close(l.t.Context())
	if err := conn.QueryRow(l.t.Context(), "SELECT EXISTS (SELECT FROM cloud.states WHERE factory = $1 AND sequence >= $2)", l.id, int64(sequence)).Scan(&reached); err != nil {
		l.t.Fatal(err)
	}
	return reached
}
