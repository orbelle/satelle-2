//go:build perf

package web_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	ledgers := [][]ledger.Event{many(t, 69_470, 1_000), many(t, 3_488, 60), many(t, 1_609, 30), many(t, 244, 5)}
	for i, events := range ledgers {
		size := 0
		for _, e := range events {
			size += len(e.Evidence)
		}
		t.Logf("%s has %d events with %d MB of evidence", names[i], len(events), size>>20)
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
		name string
		ask  func(l *large, address string) (*http.Request, error)
	}{
		{"the factory", page("/f/north/")},
		{"the menu", page("/f/switch?of=south&at=")},
		{"the list of factories", page("/f/")},
		{"an AI client", func(l *large, address string) (*http.Request, error) {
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
	for i, way := range ways {
		t.Run(way.name, func(t *testing.T) {
			t.Parallel()
			l := largeOf(t, ledgers[0])
			for i, name := range names[1:] {
				cloudtest.Exec(t, l.Server, fmt.Sprintf("INSERT INTO cloud.factories (account, name) SELECT id, '%s' FROM cloud.accounts", name))
				cloudtest.Hold(t, l.Server, int64(i+2), ledgers[i+1])
			}
			processor := 2 * i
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
			every := func(first time.Duration, call func()) {
				calls.Go(func() {
					select {
					case <-time.After(first):
					case <-ctx.Done():
						return
					}
					for next := time.NewTicker(time.Second); ; {
						call()
						select {
						case <-next.C:
						case <-ctx.Done():
							next.Stop()
							return
						}
					}
				})
			}
			took := func(all *[]time.Duration, began time.Time, what string, err error) {
				d := time.Since(began)
				mu.Lock()
				defer mu.Unlock()
				*all = append(*all, d)
				if err != nil || d > most {
					t.Errorf("%s was answered after %s with %v", what, d, err)
				}
			}
			for i, m := range ours {
				every(time.Duration(i)*time.Second/time.Duration(len(ours)), func() {
					began := time.Now()
					_, err := m.Beat(t.Context(), m.factory, cloud.Beat{})
					took(&primes, began, "POST /v1/prime", err)
				})
			}
			every(0, func() {
				began := time.Now()
				answer, err := http.Get(server.address + cloud.HealthPath)
				if err == nil {
					answer.Body.Close()
					if answer.StatusCode != http.StatusOK {
						err = fmt.Errorf("status %d", answer.StatusCode)
					}
				}
				took(&health, began, "GET /healthz", err)
			})
			testutil.Until(t, 10*time.Millisecond, "every machine calls", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(primes) >= len(ours) && len(health) != 0
			}, func() string { return "" })
			before, began := server.worked(), time.Now()
			answer, err := http.DefaultTransport.RoundTrip(r.WithContext(t.Context()))
			if err != nil {
				t.Fatal(err)
			}
			answer.Body.Close()
			whole, worked := time.Since(began), server.worked()-before
			stop()
			calls.Wait()
			if answer.StatusCode != http.StatusOK {
				t.Errorf("the page answers %d", answer.StatusCode)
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
