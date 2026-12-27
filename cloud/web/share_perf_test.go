//go:build perf

package web_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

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
	text, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", p.group(), "cpu.stat"))
	if err != nil {
		p.t.Fatal(err)
	}
	used, err := strconv.Atoi(string(regexp.MustCompile(`usage_usec (\d+)`).FindSubmatch(text)[1]))
	if err != nil {
		p.t.Fatal(err)
	}
	return time.Duration(used) * time.Microsecond
}

func TestMachinesAndTheHealthCheckAreAnsweredWhileALongLedgerIsRead(t *testing.T) {
	const most = 3 * time.Second
	quota := "6.25%"
	if set := os.Getenv("SHARE"); set != "" {
		quota = set
	}
	folder := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", folder, "../../cmd/satelle-server").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	names := []string{"north", "south", "east", "west"}
	machines := []int{11, 1, 1, 1}
	ledgers := [][]ledger.Event{many(t, 76_500, 1_000), many(t, 3_488, 60), many(t, 1_609, 30), many(t, 244, 5)}
	for i, least := range []int{134, 6, 1, 0} {
		size := 0
		for _, e := range ledgers[i] {
			size += len(e.Evidence)
		}
		t.Logf("%s has %d events with %d MB of evidence", names[i], len(ledgers[i]), size/1e6)
		if size < least*1e6 {
			t.Fatalf("%s has less than %d MB", names[i], least)
		}
	}
	page := func(path string) func(*large, string) (*http.Request, error) {
		return func(l *large, address string) (*http.Request, error) {
			r, err := http.NewRequest(http.MethodGet, address+path, nil)
			if err == nil {
				r.AddCookie(l.browser.Cookie(l.server, "satelle-session"))
			}
			return r, err
		}
	}
	ways := []struct {
		name  string
		shows string
		ask   func(l *large, address string) (*http.Request, error)
	}{
		{"the factory", `/f/north/stories">Stories <span class="count">1000</span>`, page("/f/north/")},
		{"the menu", `<span class="tone-waiting">251 actions wait</span>`, page("/f/switch?of=south&at=")},
		{"the list of factories", `<a href="/f/north/needs">Actions</a></dt> <dd class="tone-waiting">251</dd>`, page("/f/")},
		{"an AI client", `{\"factory\":\"north\",\"needs_a_person\":501,`, func(l *large, address string) (*http.Request, error) {
			_, token, _ := granted(l.t, l.server, l.browser)
			r, err := http.NewRequest(http.MethodPost, address+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"factories","arguments":{}}}`))
			if err == nil {
				r.Header.Set("Authorization", "Bearer "+token)
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Accept", "application/json, text/event-stream")
			}
			return r, err
		}},
	}
	processors := make(chan int, runtime.NumCPU())
	for processor := 0; processor < runtime.NumCPU(); processor += 2 {
		processors <- processor
	}
	for _, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			t.Parallel()
			processor := <-processors
			t.Cleanup(func() { processors <- processor })
			l := largeOf(t, ledgers[0])
			for i, name := range names[1:] {
				cloudtest.Exec(t, l.Server, fmt.Sprintf("INSERT INTO cloud.factories (account, name) SELECT id, '%s' FROM cloud.accounts", name))
				cloudtest.Hold(t, l.Server, int64(i+2), ledgers[i+1])
			}
			awake(t, processor)
			server := pin(t, folder, cloud.ServerName, processor, "SATELLE_SERVER_BASE_URL="+l.server, "SATELLE_SERVER_DATABASE_URL="+l.Server, "SATELLE_SERVER_OIDC_ISSUER="+l.Issuer.URL,
				"SATELLE_SERVER_OIDC_CLIENT_ID="+l.Issuer.ClientID, "SATELLE_SERVER_OIDC_CLIENT_SECRET="+l.Issuer.ClientSecret, "SATELLE_SERVER_OIDC_NAMESPACE=stand-in",
				"SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann", "SATELLE_SERVER_HUB_URL=")
			type machine struct {
				client.SignIn
				factory string
			}
			var ours []machine
			for i, n := range machines {
				for range n {
					m := machine{signedIn(t, l.server, "", l.browser), names[i]}
					m.Server, m.Hub = server.address, server.address
					if _, err := m.Join(t.Context(), m.factory, ledgers[i][0], ""); err != nil {
						t.Fatal(err)
					}
					ours = append(ours, m)
				}
			}
			r, err := way.ask(l, server.address)
			if err != nil {
				t.Fatal(err)
			}
			server.share(quota)
			var mu sync.Mutex
			var health, primes []time.Duration
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			var calls sync.WaitGroup
			every := func(first time.Duration, call func(context.Context) error, what string, all *[]time.Duration) {
				calls.Go(func() {
					select {
					case <-time.After(first):
					case <-ctx.Done():
						return
					}
					for next := time.NewTicker(time.Second); ; {
						began := time.Now()
						answered, end := context.WithTimeout(t.Context(), most)
						err := call(answered)
						end()
						mu.Lock()
						if *all = append(*all, time.Since(began)); err != nil {
							t.Errorf("%s was answered after %s with %v", what, time.Since(began), err)
						}
						mu.Unlock()
						select {
						case <-next.C:
						case <-ctx.Done():
							next.Stop()
							return
						}
					}
				})
			}
			for i, m := range ours {
				every(time.Duration(i)*time.Second/time.Duration(len(ours)), func(ctx context.Context) error {
					_, err := m.Beat(ctx, m.factory, cloud.Beat{})
					return err
				}, "POST /v1/prime", &primes)
			}
			every(0, func(ctx context.Context) error {
				r, err := http.NewRequestWithContext(ctx, http.MethodGet, server.address+cloud.HealthPath, nil)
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
			}, "GET /healthz", &health)
			testutil.Until(t, 10*time.Millisecond, "every machine calls", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(primes) >= len(ours) && len(health) != 0
			}, func() string { return "" })
			mu.Lock()
			checked, beaten := len(health), len(primes)
			mu.Unlock()
			before, began := server.worked(), time.Now()
			answer, err := http.DefaultTransport.RoundTrip(r.WithContext(t.Context()))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(answer.Body)
			answer.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			whole, worked := time.Since(began), server.worked()-before
			mu.Lock()
			checked, beaten = len(health)-checked, len(primes)-beaten
			mu.Unlock()
			stop()
			calls.Wait()
			if answer.StatusCode != http.StatusOK || !strings.Contains(string(body), way.shows) {
				t.Errorf("the page answers %d, without %s:\n%s", answer.StatusCode, way.shows, body)
			}
			if checked < 2 || beaten < 2*len(ours) {
				t.Errorf("while the page was read only %d /healthz and %d /v1/prime were answered", checked, beaten)
			}
			slowest := func(all []time.Duration) (d time.Duration) {
				for _, one := range all {
					d = max(d, one)
				}
				return d
			}
			t.Logf("with %s of a processor it takes %s and %s of processor time, and the server at most %s; the slowest of %d /healthz takes %s, and of %d /v1/prime %s",
				quota, whole, worked, server.peak(), len(health), slowest(health), len(primes), slowest(primes))
		})
	}
}
