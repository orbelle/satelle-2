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
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sys/unix"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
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

func (p *pinned) clock() (time.Duration, error) {
	var at unix.Timespec
	err := unix.ClockGettime(int32(^p.pid<<3|2), &at)
	return time.Duration(at.Nano()), err
}

func (p *pinned) used() time.Duration {
	p.t.Helper()
	used, err := p.clock()
	if err != nil {
		p.t.Fatal(err)
	}
	return used
}

func (p *pinned) pauses(quota string) {
	p.t.Helper()
	percent, err := strconv.ParseFloat(strings.TrimSuffix(quota, "%"), 64)
	if err != nil {
		p.t.Fatal(err)
	}
	const period = 80 * time.Millisecond
	each := time.Duration(percent / 100 * float64(period))
	ctx, stop := context.WithCancel(context.Background())
	var holds sync.WaitGroup
	holds.Go(func() {
		defer syscall.Kill(p.pid, syscall.SIGCONT)
		var since time.Time
		next, used := time.NewTicker(period), time.Duration(0)
		defer next.Stop()
		reads := func() bool {
			var err error
			used, err = p.clock()
			return err == nil
		}
		if !reads() {
			return
		}
		may := used + each
		for ctx.Err() == nil {
			for stopped := false; ; {
				if !reads() {
					return
				}
				if !stopped && used >= may {
					syscall.Kill(p.pid, syscall.SIGSTOP)
					stopped, since = true, time.Now()
				}
				select {
				case <-next.C:
				case <-ctx.Done():
					return
				default:
					time.Sleep(100 * time.Microsecond)
					continue
				}
				break
			}
			if !reads() {
				return
			}
			if may = min(may, used) + each; may > used {
				syscall.Kill(p.pid, syscall.SIGCONT)
				if !since.IsZero() {
					p.stood.Add(int64(time.Since(since)))
					since = time.Time{}
				}
			}
		}
	})
	p.frees = sync.OnceFunc(func() {
		stop()
		holds.Wait()
	})
	ends, frees := p.ends, p.frees
	p.ends = sync.OnceFunc(func() {
		frees()
		ends()
	})
	p.t.Cleanup(p.ends)
}

func (p *pinned) waited() time.Duration {
	p.t.Helper()
	if !scopes() {
		return time.Duration(p.stood.Load())
	}
	text, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", p.group(), "cpu.stat"))
	if err != nil {
		p.t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^throttled_usec (\d+)$`).FindSubmatch(text)
	if m == nil {
		p.t.Fatal("the control group of the server does not count how long it was held back")
	}
	n, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil {
		p.t.Fatal(err)
	}
	return time.Duration(n) * time.Microsecond
}

func (p *pinned) share(quota string) {
	p.t.Helper()
	if !scopes() {
		if p.frees != nil {
			p.frees()
		}
		if quota != "100%" {
			p.pauses(quota)
		}
		return
	}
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
	if out, err := exec.Command("go", "build", "-o", folder, "../../cmd/satelle-server", "../../cmd/satelle-hub").CombinedOutput(); err != nil {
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
	quota    string
	stop     context.CancelFunc
	calls    sync.WaitGroup

	mu             sync.Mutex
	health, primes []time.Duration
}

type calling struct {
	client.SignIn
	factory string
}

func (l *large) settings(database string) []string {
	return []string{"SATELLE_SERVER_BASE_URL=" + l.server, "SATELLE_SERVER_DATABASE_URL=" + database, "SATELLE_SERVER_OIDC_ISSUER=" + l.Issuer.URL,
		"SATELLE_SERVER_OIDC_CLIENT_ID=" + l.Issuer.ClientID, "SATELLE_SERVER_OIDC_CLIENT_SECRET=" + l.Issuer.ClientSecret, "SATELLE_SERVER_OIDC_NAMESPACE=stand-in",
		"SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann", "SATELLE_SERVER_HUB_URL="}
}

func (l *load) starts(processor int) *limited {
	l.t.Helper()
	server := pin(l.t, l.folder, cloud.ServerName, processor, l.settings(l.Server)...)
	return l.joins(server, server)
}

func (l *load) joins(server, hub *pinned) *limited {
	l.t.Helper()
	s := &limited{pinned: hub}
	for i, n := range l.hosts {
		for range n {
			m := calling{signedIn(l.t, l.server, "", l.browser), l.names[i]}
			m.Server, m.Hub = server.address, hub.address
			if _, err := m.Join(l.t.Context(), m.factory, l.ledgers[i][0], ""); err != nil {
				l.t.Fatal(err)
			}
			s.machines = append(s.machines, m)
		}
	}
	return s
}

type pace struct {
	pause    time.Duration
	patience time.Duration
	beat     func(machine int, last cloud.Naming) cloud.Beat
	listens  bool
	records  func(context.Context) error
}

var eachSecond = pace{pause: time.Second, patience: aMachine, beat: func(int, cloud.Naming) cloud.Beat { return cloud.Beat{} }}

func (s *limited) listens(ctx context.Context, m calling) <-chan struct{} {
	s.t.Helper()
	notices, opened := make(chan struct{}, 1000), make(chan struct{})
	s.calls.Go(func() {
		err := m.Listen(ctx, m.factory, func() { close(opened) }, func() { notices <- struct{}{} })
		if ctx.Err() == nil {
			s.t.Errorf("the connection of a machine that listens ended: %v", err)
		}
	})
	select {
	case <-opened:
	case <-time.After(time.Minute):
		s.t.Fatal("a machine that listens is not answered")
	}
	return notices
}

func (p *pinned) ofMachines(metric string) (all float64) {
	p.t.Helper()
	answer, err := http.Get(p.metrics + "/metrics")
	if err != nil {
		p.t.Fatal(err)
	}
	defer answer.Body.Close()
	text, err := io.ReadAll(answer.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	if !bytes.Contains(text, []byte("# TYPE "+metric+" ")) {
		p.t.Fatalf("the metrics have no %s:\n%s", metric, text)
	}
	for _, one := range regexp.MustCompile(`(?m)^`+metric+`\{.*kind="machine".*\} (\S+)$`).FindAllSubmatch(text, -1) {
		n, err := strconv.ParseFloat(string(one[1]), 64)
		if err != nil {
			p.t.Fatal(err)
		}
		all += n
	}
	return all
}

func (s *limited) statements() float64 {
	s.t.Helper()
	all := s.ofMachines("satelle_database_statements_total")
	if all == 0 {
		s.t.Fatal("the metrics count no statement of a machine")
	}
	return all
}

func (s *limited) under(quota string, p pace) {
	s.t.Helper()
	s.share(quota)
	s.quota = quota
	s.callsOn(p)
}

func (s *limited) callsOn(p pace) {
	s.t.Helper()
	ctx, stop := context.WithCancel(s.t.Context())
	s.stop = stop
	s.t.Cleanup(func() {
		stop()
		s.calls.Wait()
	})
	starting := 0
	every := func(first, pause time.Duration, more <-chan struct{}, call func(context.Context) error, what string, all *[]time.Duration) {
		s.mu.Lock()
		starting++
		s.mu.Unlock()
		s.calls.Go(func() {
			select {
			case <-time.After(first):
			case <-ctx.Done():
				return
			}
			next := time.NewTicker(pause)
			defer next.Stop()
			for started := false; ; {
				began := time.Now()
				answered, end := context.WithTimeout(context.WithoutCancel(ctx), p.patience)
				err := call(answered)
				end()
				s.mu.Lock()
				if *all = append(*all, time.Since(began)); err != nil {
					s.t.Errorf("%s was answered after %s with %v", what, time.Since(began), err)
				}
				if !started && len(more) == 0 {
					started = true
					starting--
				}
				s.mu.Unlock()
				select {
				case <-next.C:
				case <-more:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	for i, m := range s.machines {
		var last cloud.Naming
		var notices <-chan struct{}
		if p.listens {
			notices = s.listens(ctx, m)
		}
		every(time.Duration(i)*p.pause/time.Duration(len(s.machines)), p.pause, notices, func(ctx context.Context) error {
			n, err := m.Beat(ctx, m.factory, p.beat(i, last))
			last = n
			return err
		}, "POST /v1/prime", &s.primes)
	}
	if p.records != nil {
		every(0, time.Second, nil, p.records, "POST /v1/events", new([]time.Duration))
	}
	every(0, time.Second, nil, func(ctx context.Context) error {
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
	testutil.Until(s.t, 10*time.Millisecond, "every machine has called, and called again for the notices it had", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return starting == 0
	}, func() string { return "" })
}

func (s *limited) rests() {
	s.stop()
	s.calls.Wait()
}

func (s *limited) ends() {
	s.t.Helper()
	s.rests()
	s.t.Logf("with %s of a processor %s takes at most %s; the slowest of %d /healthz takes %s, and of %d /v1/prime %s",
		s.quota, s.name, s.peak(), len(s.health), slices.Max(s.health), len(s.primes), slices.Max(s.primes))
	s.pinned.ends()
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
			r.Header.Set("Satelle-Sections", "whole")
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
			processor := 2 * i % runtime.NumCPU()
			l := loaded(t, folder, times, 4)
			awake(t, processor)
			l.Settle()
			opens := func(when string) {
				t.Helper()
				s := l.starts(processor)
				s.under(share(), eachSecond)
				body, took := l.asks(s, theFactory)
				if !strings.Contains(body, theFactory.shows) || strings.Contains(body, "This factory is") || took > aPage {
					t.Errorf("%s the page comes after %s:\n%s", when, took, body)
				}
				s.ends()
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
			s.pinned.ends()
			opens("after a day in which nobody opened it")
		})
	}
}

func TestTheMenuAndTheListComeInTimeWithManyFactories(t *testing.T) {
	folder := program(t)
	for i, factories := range []int{4, 20} {
		t.Run(fmt.Sprintf("%d factories", factories), func(t *testing.T) {
			t.Parallel()
			processor := 2 * i % runtime.NumCPU()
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
				s.under(share(), eachSecond)
				body, took := l.asks(s, w)
				if strings.Count(body, w.shows) != w.most(factories) || strings.Contains(body, "being read") || took > aPage {
					t.Errorf("%s comes after %s with %d factories:\n%s", w.name, took, strings.Count(body, w.shows), body)
				}
				s.ends()
			}
		})
	}
}

func TestMachinesAndTheHealthCheckAreAnsweredWhileALongLedgerIsRead(t *testing.T) {
	l := loaded(t, program(t), 3, 4)
	awake(t, 0)
	s := l.starts(0)
	s.under(share(), eachSecond)
	began, pages, whole := time.Now(), 0, uint64(len(l.ledgers[0]))
	for !l.reached(whole) {
		body, took := l.asks(s, theFactory)
		if took > aPage || !strings.Contains(body, isRead) && !l.reached(whole) {
			t.Errorf("while the ledger is read the page comes after %s:\n%s", took, body)
		}
		pages++
		time.Sleep(3 * time.Second)
	}
	if t.Logf("in %s %d pages came while the ledger was read", time.Since(began), pages); pages < 3 {
		t.Errorf("only %d pages came while the ledger was read", pages)
	}
	s.ends()
}

func (l *large) reached(sequence uint64) (reached bool) {
	l.t.Helper()
	conn, err := pgx.Connect(l.t.Context(), l.Server)
	if err != nil {
		l.t.Fatal(err)
	}
	defer conn.Close(l.t.Context())
	if err := conn.QueryRow(l.t.Context(), "SELECT EXISTS (SELECT FROM cloud.live WHERE factory = $1 AND filled IS NOT NULL AND sequence >= $2)", l.id, int64(sequence)).Scan(&reached); err != nil {
		l.t.Fatal(err)
	}
	return reached
}

func (l *load) removesMachines() {
	l.t.Helper()
	cloudtest.Exec(l.t, l.Owner, "DELETE FROM cloud.leases", "UPDATE cloud.primes SET until = clock_timestamp()", "UPDATE cloud.hosts SET removed = clock_timestamp(), serves = clock_timestamp()")
}

func lasting(t *testing.T) time.Duration {
	t.Helper()
	whole, err := time.ParseDuration(cmp.Or(os.Getenv("SHARE_FOR"), "5m"))
	if err != nil {
		t.Fatal(err)
	}
	return whole
}

func of(all []time.Duration, part int) time.Duration {
	all = slices.Sorted(slices.Values(all))
	return all[(len(all)-1)*part/100]
}

func TestAHundredAndTwentyMachinesAreAnsweredInTimeInAFactoryWithTwentyThousandStories(t *testing.T) {
	const (
		machines = 120
		stories  = 20_000
		aBeat    = time.Second
	)
	whole := lasting(t)
	folder := os.Getenv("SERVER_BEFORE")
	if folder == "" {
		folder = program(t)
	}
	events := grown(t, stories-openStories, 9, 0, time.Now())
	l := &load{large: placed(t, events), folder: folder, names: []string{"north"}, ledgers: [][]ledger.Event{events}, hosts: []int{machines}}
	l.Settle()
	awake(t, 0)
	text := strings.Repeat("What a machine can do. ", 125)
	for _, one := range []struct {
		name    string
		listens bool
		health  time.Duration
		calls   float64
		offer   func(machine int, now time.Time) string
	}{
		{"that ask", false, 200 * time.Millisecond, 0, func(machine int, now time.Time) string {
			return fmt.Sprintf(`{"items":2,"minute":%d,"can":%q}`, (now.Unix()+int64(machine))/60, text)
		}},
		{"that listen", true, 500 * time.Millisecond, 15, func(machine int, now time.Time) string {
			at := now.UTC().Format(time.RFC3339Nano)
			return fmt.Sprintf(`{"items":2,"has":["agent scribe","repository north","tool go"],"lacks":{"commit 1234":"tried at %s"},"can":%q,
				"load":{"at":%[1]q,"number":2,"most":2,"measures":[{"name":"cpu","value":%[3]d}]},
				"check":{"state":"passed","at":%[1]q,"parts":[{"name":"git","passed":true,"at":%[1]q},{"name":"tool go","passed":true,"at":%[1]q}]}}`, at, text, now.UnixMilli()%100)
		}},
	} {
		t.Run(one.name, func(t *testing.T) {
			l.t = t
			l.removesMachines()
			s := l.starts(0)
			beat := func(machine int, last cloud.Naming) cloud.Beat {
				b := cloud.Beat{Version: "v2.4.0", Duties: true, Acts: true, Commands: true, Agents: []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working}},
					Offer: offertest.Of(one.offer(machine, time.Now()))}
				if last.Prime {
					b.Term = last.Term
				}
				return b
			}
			p := pace{pause: 5 * time.Second, patience: 10 * time.Second, beat: beat, listens: one.listens}
			if one.listens {
				prime := s.machines[0]
				named, err := prime.Beat(t.Context(), prime.factory, beat(0, cloud.Naming{}))
				if err != nil || !named.Prime {
					t.Fatalf("the first machine is not prime: %+v %v", named, err)
				}
				last := events[len(events)-1:]
				p.records = func(ctx context.Context) error {
					last = ledger.Append(last, last[len(last)-1])[1:]
					_, err := prime.Send(ctx, prime.factory, named.Term, last)
					return err
				}
			}
			s.under(share(), p)
			s.mu.Lock()
			s.primes, s.health = nil, nil
			s.mu.Unlock()
			before, ran := s.used(), s.statements()
			time.Sleep(whole)
			used := s.used() - before
			s.mu.Lock()
			calls := float64(len(s.primes)) / machines / whole.Minutes()
			s.mu.Unlock()
			ran = (s.statements() - ran) / machines / whole.Minutes()
			s.ends()
			t.Logf("%d events; of %d /v1/prime half take less than %s and 95 of 100 less than %s; of %d /healthz half less than %s and 95 of 100 less than %s; the server used %s of processor time for each /v1/prime; each machine made %.1f calls and caused %.1f statements in a minute",
				len(events), len(s.primes), of(s.primes, 50), of(s.primes, 95), len(s.health), of(s.health, 50), of(s.health, 95), used/time.Duration(len(s.primes)), calls, ran)
			if p := of(s.primes, 95); p >= aBeat {
				t.Errorf("95 of 100 /v1/prime take up to %s", p)
			}
			if p := of(s.health, 95); p >= one.health {
				t.Errorf("95 of 100 /healthz take up to %s", p)
			}
			if one.listens && calls >= one.calls {
				t.Errorf("each machine that listens calls %.1f times in a minute", calls)
			}
		})
	}
}

type steps struct {
	mu    sync.Mutex
	given uint64
}

func (g *steps) beat(machines int) func(int, cloud.Naming) cloud.Beat {
	return func(_ int, last cloud.Naming) cloud.Beat {
		b := cloud.Beat{Version: "v2.4.0", Duties: true, Acts: true, Commands: true, Offer: offertest.Of(`{"items":2,"has":["agent scribe","repository north","tool go"]}`)}
		i := slices.IndexFunc(last.Hosts, func(h cloud.Host) bool { return h.This })
		if i < 0 {
			return b
		}
		if !last.Prime {
			for _, l := range last.Leases {
				if l.Host == last.Hosts[i].ID {
					b.Holds = append(b.Holds, cloud.Lease{ID: l.ID})
				}
			}
			return b
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		b.Term = last.Term
		works := map[int64]bool{}
		for n, l := range last.Leases {
			if n < machines/10 {
				b.Ends = append(b.Ends, l.ID)
			}
			works[l.Host] = true
		}
		for _, h := range last.Hosts {
			if len(works) < machines/2 && !h.This && !works[h.ID] {
				works[h.ID] = true
				g.given++
				b.Gives = append(b.Gives, cloud.Lease{Event: g.given, Host: h.ID})
			}
		}
		return b
	}
}

func TestTheFirstPageTakesNoLongerWithTwiceTheMachines(t *testing.T) {
	const few, many, loads, most = 10, 20, 20, 1.2
	events := grown(t, 20_000-openStories, 9, 0, time.Now())
	l := &load{large: placed(t, events), folder: program(t), names: []string{"north"}, ledgers: [][]ledger.Event{events}}
	l.Settle()
	awake(t, 0)
	last, given := events[len(events)-1:], &steps{}
	took := map[int][]time.Duration{}
	for _, machines := range []int{few, many, few, many} {
		l.removesMachines()
		l.hosts = []int{machines}
		s := l.starts(0)
		prime, beat := s.machines[0], given.beat(machines)
		named, err := prime.Beat(t.Context(), prime.factory, beat(0, cloud.Naming{}))
		if err != nil || !named.Prime {
			t.Fatalf("the first machine is not prime: %+v %v", named, err)
		}
		s.under(share(), pace{pause: 5 * time.Second, patience: 10 * time.Second, beat: beat, listens: true, records: func(ctx context.Context) error {
			last = ledger.Append(last, last[len(last)-1])[1:]
			_, err := prime.Send(ctx, prime.factory, named.Term, last)
			return err
		}})
		l.asks(s, theFactory)
		for range loads {
			body, one := l.asks(s, theFactory)
			if !strings.Contains(body, theFactory.shows) {
				t.Fatalf("the page is not whole:\n%s", body)
			}
			took[machines] = append(took[machines], one)
		}
		s.mu.Lock()
		s.t.Logf("%d machines made %d calls", machines, len(s.primes))
		s.mu.Unlock()
		s.ends()
	}
	median := func(machines int) time.Duration {
		all := took[machines]
		slices.Sort(all)
		return (all[len(all)/2-1] + all[len(all)/2]) / 2
	}
	t.Logf("half of %d loads take less than %s with %d machines, and of %d less than %s with %d", len(took[few]), median(few), few, len(took[many]), median(many), many)
	if more := float64(median(many)) / float64(median(few)); more > most {
		t.Errorf("with twice the machines the page takes %.2f times as long", more)
	}
}

const machinesAtTheHub = 20

func besideAHub(t *testing.T) (l *load, server, hub *limited) {
	t.Helper()
	events := grown(t, 20_000-openStories, 9, 0, time.Now())
	l = &load{large: placed(t, events), folder: program(t), names: []string{"north"}, ledgers: [][]ledger.Event{events}, hosts: []int{machinesAtTheHub}}
	l.Settle()
	l.Stop()
	awake(t, 0)
	awake(t, 1)
	const address = "https://hub.example"
	server = &limited{pinned: pin(t, l.folder, cloud.ServerName, 0, append(l.settings(l.Server), "SATELLE_SERVER_HUB_URL="+address)...)}
	hub = l.joins(server.pinned, pin(t, l.folder, cloud.HubName, 1, "SATELLE_HUB_BASE_URL="+address, "SATELLE_HUB_DATABASE_URL="+l.Hub))
	return l, server, hub
}

func TestTwentyMachinesWorkThroughTheHubWhileTheServerIsStopped(t *testing.T) {
	whole := lasting(t)
	l, server, hub := besideAHub(t)
	offer := offertest.Of(`{"items":2}`)
	calls := func(machine int, b cloud.Beat) cloud.Naming {
		t.Helper()
		b.Offer = offer
		n, err := hub.machines[machine].Beat(t.Context(), "north", b)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	term := calls(0, cloud.Beat{}).Term
	for i := range hub.machines[1:] {
		calls(i+1, cloud.Beat{})
	}
	var gives []cloud.Lease
	for _, host := range calls(0, cloud.Beat{Term: term}).Hosts {
		if !host.Prime {
			gives = append(gives, cloud.Lease{Event: uint64(len(gives) + 1), Host: host.ID})
		}
	}
	if given := calls(0, cloud.Beat{Term: term, Gives: gives}).Leases; len(given) != machinesAtTheHub-1 {
		t.Fatalf("the first machine gives %d leases", len(given))
	}
	held := make([]int64, machinesAtTheHub)
	for i := range hub.machines[1:] {
		own := calls(i+1, cloud.Beat{}).Leases
		if len(own) != 1 {
			t.Fatalf("machine %d has %d leases", i+1, len(own))
		}
		held[i+1] = own[0].ID
	}
	says := func(machine int) cloud.Beat {
		if machine == 0 {
			return cloud.Beat{Offer: offer, Term: term}
		}
		return cloud.Beat{Offer: offer, Holds: []cloud.Lease{{ID: held[machine]}}}
	}
	check := func(machine int, n cloud.Naming) {
		t.Helper()
		leases := 1
		if machine == 0 {
			leases = machinesAtTheHub - 1
			if there := slices.DeleteFunc(slices.Clone(n.Hosts), func(h cloud.Host) bool { return h.Gone || !h.Serves }); len(there) != machinesAtTheHub {
				t.Errorf("the prime sees %d machines", len(there))
			}
		}
		if n.Term != term || n.Prime != (machine == 0) {
			t.Errorf("machine %d is prime: %v, under number %d and not %d", machine, n.Prime, n.Term, term)
		}
		if len(n.Leases) != leases || slices.ContainsFunc(n.Leases, func(l cloud.Lease) bool {
			return l.Milliseconds <= 0 || machine != 0 && l.ID != held[machine]
		}) {
			t.Errorf("machine %d has the leases %+v", machine, n.Leases)
		}
	}
	last := l.events[len(l.events)-1:]
	hub.under(share(), pace{pause: 5 * time.Second, patience: 10 * time.Second, listens: true,
		beat: func(machine int, n cloud.Naming) cloud.Beat {
			if n.Term != 0 {
				check(machine, n)
			}
			return says(machine)
		},
		records: func(ctx context.Context) error {
			next := ledger.Append(last, last[0])[1:]
			_, err := hub.machines[0].Send(ctx, "north", term, next)
			if err == nil {
				last = next
			}
			return err
		}})
	server.pinned.ends()
	if _, err := http.Get(server.address + cloud.HealthPath); err == nil {
		t.Fatal("the server that was stopped answers")
	}
	hub.mu.Lock()
	hub.primes = nil
	hub.mu.Unlock()
	time.Sleep(whole)
	hub.rests()
	for i := range hub.machines {
		check(i, calls(i, says(i)))
	}
	head, err := hub.machines[0].Head(t.Context(), "north")
	if err != nil || head.Sequence != last[0].Sequence || last[0].Sequence < uint64(len(l.events))+uint64(whole/time.Second)/2 {
		t.Errorf("the hub has %d events, and the prime sent up to %d of them after %d: %v", head.Sequence, last[0].Sequence, len(l.events), err)
	}
	t.Logf("in %s without the server the hub took %d events; of %d /v1/prime half take less than %s, 95 of 100 less than %s, and the slowest %s",
		whole, last[0].Sequence-uint64(len(l.events)), len(hub.primes), of(hub.primes, 50), of(hub.primes, 95), slices.Max(hub.primes))
	hub.ends()
}

func TestTwentyMachinesAtTheHubDoNotSlowTheFirstPage(t *testing.T) {
	const (
		rounds = 4
		loads  = 10
		most   = 1.2
	)
	l, server, hub := besideAHub(t)
	server.share(share())
	calling := pace{pause: 5 * time.Second, patience: 10 * time.Second, beat: func(_ int, last cloud.Naming) cloud.Beat {
		b := cloud.Beat{Offer: offertest.Of(`{"items":2}`)}
		if last.Prime {
			b.Term = last.Term
		}
		return b
	}}
	opens := func() (took []time.Duration) {
		t.Helper()
		for range loads {
			body, one := l.asks(server, theFactory)
			if !strings.Contains(body, theFactory.shows) {
				t.Fatalf("the page is not that of the factory:\n%s", body)
			}
			took = append(took, one)
		}
		return took
	}
	hub.under(share(), calling)
	opens()
	hub.rests()
	const requests = "satelle_requests_total"
	counted := func() float64 {
		t.Helper()
		var now float64
		testutil.Until(t, 100*time.Millisecond, "the hub has counted each call", func() bool {
			was := now
			now = hub.ofMachines(requests)
			return now != 0 && now == was
		}, func() string { return "" })
		return now
	}
	before := counted()
	hub.primes = nil
	var quiet, busy []time.Duration
	for range rounds {
		time.Sleep(cloud.LeaseLife + 2*time.Second)
		quiet = append(quiet, opens()...)
		hub.callsOn(calling)
		busy = append(busy, opens()...)
		hub.rests()
	}
	if n := counted() - before; n != float64(len(hub.primes)) {
		t.Errorf("the hub counts %.0f requests of machines, and they made %d", n, len(hub.primes))
	}
	if n := server.ofMachines(requests); n != 0 {
		t.Errorf("the server counts %.0f requests of machines", n)
	}
	ratio := float64(of(busy, 50)) / float64(of(quiet, 50))
	t.Logf("%s of a processor each, %d events: of %d POST /v1/prime at the hub the median is %s and the 95th percentile %s; of %d first pages while %d machines call it is %s and %s, and of %d while none calls %s and %s; the medians are as %.2f to 1",
		share(), len(l.events), len(hub.primes), of(hub.primes, 50), of(hub.primes, 95), len(busy), machinesAtTheHub, of(busy, 50), of(busy, 95), len(quiet), of(quiet, 50), of(quiet, 95), ratio)
	if ratio > most {
		t.Errorf("while machines call the hub the first page takes %.2f times as long", ratio)
	}
	hub.ends()
}
