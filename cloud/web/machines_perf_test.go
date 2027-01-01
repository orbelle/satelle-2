//go:build perf

package web_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type heard struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (s *heard) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.Write(p)
}

func (s *heard) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

type pinned struct {
	t       *testing.T
	name    string
	address string
	metrics string
	pid     int
	quiet   bool
	bounds  []string
	log     *heard
	gone    chan struct{}
	ends    func()
	frees   func()
	stood   atomic.Int64
}

var scopes = sync.OnceValue(func() bool { return exec.Command("systemctl", "--user", "show-environment").Run() == nil })

func pin(t *testing.T, folder, name string, processor int, settings ...string) *pinned {
	t.Helper()
	p := &pinned{t: t, name: name}
	p.begins(folder, fmt.Sprint(processor), settings...)
	return p
}

func (p *pinned) begins(folder, processors string, settings ...string) {
	p.t.Helper()
	if scopes() {
		p.bounds = []string{"MemoryMax=1G", "MemorySwapMax=0"}
	}
	p.starts(folder, processors, settings...)
	p.awaits()
}

func scope(bounds ...string) []string {
	line := []string{"systemd-run", "--user", "--scope", "--quiet"}
	for _, bound := range bounds {
		line = append(line, "-p", bound)
	}
	return line
}

func (p *pinned) starts(folder, processors string, settings ...string) {
	t, name := p.t, p.name
	t.Helper()
	line := []string{"taskset", "-c", processors, filepath.Join(folder, name), "serve", "--addr", "127.0.0.1:0", "--metrics-addr", "127.0.0.1:0"}
	if len(p.bounds) != 0 {
		line = append(scope(p.bounds...), line...)
	}
	cmd := exec.Command(line[0], line[1:]...)
	p.log, p.gone = &heard{}, make(chan struct{})
	cmd.Env, cmd.Stdout, cmd.Stderr = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "SATELLE_") }), settings...), p.log, p.log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p.pid = cmd.Process.Pid
	var ended error
	go func() {
		defer close(p.gone)
		ended = cmd.Wait()
	}()
	p.ends = sync.OnceFunc(func() {
		cmd.Process.Signal(syscall.SIGTERM)
		if <-p.gone; ended != nil {
			t.Errorf("%s ended with %v:\n%s", name, ended, p.said())
		}
	})
	t.Cleanup(p.ends)
}

func (p *pinned) said() string {
	if p.quiet {
		return "its log is not shown, because it may hold what the ledger says"
	}
	return p.log.String()
}

func (p *pinned) isGone() bool {
	select {
	case <-p.gone:
		return true
	default:
		return false
	}
}

func (p *pinned) hears() bool {
	at := regexp.MustCompile(`(?s)requests listening on (\S+)\n.*metrics listening on (\S+)\n`).FindStringSubmatch(p.log.String())
	if at != nil {
		p.address, p.metrics = "http://"+at[1], "http://"+at[2]
	}
	return at != nil
}

func (p *pinned) awaits() {
	p.t.Helper()
	testutil.Until(p.t, 10*time.Millisecond, p.name+" listens", func() bool { return p.hears() || p.isGone() }, p.said)
	if p.address == "" {
		p.t.Fatalf("%s ended before it listened:\n%s", p.name, p.said())
	}
}

func (p *pinned) peak() string {
	p.t.Helper()
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.pid))
	if err != nil {
		p.t.Fatal(err)
	}
	name, peak := regexp.MustCompile(`Name:\s+(\S+)`).FindSubmatch(status), regexp.MustCompile(`VmHWM:\s+(.*)`).FindSubmatch(status)
	if !strings.HasPrefix(p.name, string(name[1])) {
		p.t.Fatalf("the memory of %s is not that of %s", name[1], p.name)
	}
	return string(peak[1])
}

func TestRenewalsAreAnsweredInTimeUnderTheLoadOfPages(t *testing.T) {
	const (
		machines = 10
		open     = 20
		inFlight = 250
		beat     = 10 * time.Second
		whole    = 25 * time.Second
		most     = 5 * time.Second
	)
	processors := []int{0, 1}
	folder := os.Getenv("SERVICES_BEFORE")
	two := folder != ""
	if !two {
		folder = t.TempDir()
		if out, err := exec.Command("go", "build", "-o", folder, "../../cmd/satelle-server").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	l := newLarge(t, 10_000, 200)
	var held []client.SignIn
	for range machines {
		held = append(held, signedIn(t, l.server, "", l.browser))
	}
	settings := []string{"SATELLE_SERVER_BASE_URL=" + l.server, "SATELLE_SERVER_DATABASE_URL=" + l.Server, "SATELLE_SERVER_OIDC_ISSUER=" + l.Issuer.URL,
		"SATELLE_SERVER_OIDC_CLIENT_ID=" + l.Issuer.ClientID, "SATELLE_SERVER_OIDC_CLIENT_SECRET=" + l.Issuer.ClientSecret, "SATELLE_SERVER_OIDC_NAMESPACE=stand-in",
		"SATELLE_SERVER_OWNER_EMAIL=ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL=ann", "SATELLE_SERVER_HUB_URL="}
	if two {
		settings[len(settings)-1] += "https://hub.example"
	}
	session := l.browser.Cookie(l.server, "satelle-session")
	server := pin(t, folder, cloud.ServerName, processors[0], settings...)
	programs, hub := []*pinned{server}, server
	if two {
		hub = pin(t, folder, cloud.HubName, processors[1], "SATELLE_HUB_BASE_URL=https://hub.example", "SATELLE_HUB_DATABASE_URL="+l.Hub)
		programs = append(programs, hub)
	}
	for i := range held {
		held[i].Server, held[i].Hub = hub.address, hub.address
		if _, err := held[i].Join(t.Context(), "north", l.events[0], ""); err != nil {
			t.Fatal(err)
		}
	}
	first, err := held[0].Beat(t.Context(), "north", cloud.Beat{})
	if err != nil || !first.Prime {
		t.Fatalf("the first machine is not prime: %+v %v", first, err)
	}
	paths := []string{"/f/north/", "/f/north/needs", "/f/north/stories", "/f/north/stories/sto_00000000"}
	pages := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: inFlight}, Timeout: time.Minute}
	get := func(ctx context.Context, path, tag string) (cost, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, server.address+path, nil)
		if err != nil {
			return cost{}, err
		}
		r.AddCookie(session)
		r.Header.Set("Satelle-Sections", "whole")
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		answer, err := pages.Do(r)
		if err != nil {
			return cost{}, err
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(answer.Body)
		return cost{status: answer.StatusCode, body: string(body), tag: answer.Header.Get("ETag")}, err
	}
	for _, limit := range []bool{false, true} {
		name := "twenty open pages"
		if limit {
			name = fmt.Sprintf("twenty open pages, and pages without pause up to %d requests in flight", inFlight)
		}
		ctx, stop := context.WithTimeout(t.Context(), whole)
		var work sync.WaitGroup
		var mu sync.Mutex
		var renewals []time.Duration
		var answered, refused, failed atomic.Int64
		count := func(c cost, err error) {
			switch {
			case errors.Is(ctx.Err(), context.DeadlineExceeded):
			case err != nil:
				failed.Add(1)
			case c.status == http.StatusOK || c.status == http.StatusNotModified:
				answered.Add(1)
			case c.status == http.StatusServiceUnavailable:
				refused.Add(1)
			default:
				failed.Add(1)
			}
		}
		rest := func(d time.Duration) bool {
			select {
			case <-time.After(d):
				return true
			case <-ctx.Done():
				return false
			}
		}
		for i, m := range held {
			work.Go(func() {
				rest(time.Duration(i) * time.Second / machines)
				for ctx.Err() == nil {
					began := time.Now()
					n, err := m.Beat(t.Context(), "north", cloud.Beat{Term: first.Term})
					took := time.Since(began)
					mu.Lock()
					renewals = append(renewals, took)
					mu.Unlock()
					if err != nil || n.Prime != (i == 0) || n.Term != first.Term {
						t.Errorf("%s: a renewal of machine %d gives prime %v of number %d: %v", name, i, n.Prime, n.Term, err)
					}
					rest(time.Second - took)
				}
			})
		}
		work.Go(func() {
			for rest(time.Second) {
				l.events = ledger.Append(l.events, l.events[len(l.events)-1])
				if _, err := held[0].Send(t.Context(), "north", first.Term, l.events[len(l.events)-1:]); err != nil {
					t.Errorf("%s: an event of the prime is not taken: %v", name, err)
					return
				}
			}
		})
		for i := range open {
			work.Go(func() {
				path, tag, mark := paths[i%len(paths)], "", ""
				if !rest(time.Duration(i) * beat / open) {
					return
				}
				for ok := true; ok; ok = rest(beat) {
					said, err := get(ctx, changes, "")
					count(said, err)
					_, next, _ := strings.Cut(said.body, `"mark":"`)
					next, _, _ = strings.Cut(next, `"`)
					if err == nil && said.status == http.StatusOK && next != mark {
						page, err := get(ctx, path, tag)
						count(page, err)
						mark, tag = next, page.tag
					}
				}
			})
		}
		if limit {
			for i := range inFlight - machines {
				work.Go(func() {
					for n := i; ctx.Err() == nil; n++ {
						count(get(ctx, paths[n%len(paths)], ""))
					}
				})
			}
		}
		work.Wait()
		stop()
		slices.Sort(renewals)
		n := len(renewals)
		t.Logf("%s: of %d renewals half take less than %s, 99 of 100 less than %s, and the slowest %s; %d pages were answered, %d refused and %d failed", name, n,
			renewals[n/2], renewals[n*99/100], renewals[n-1], answered.Load(), refused.Load(), failed.Load())
		for _, p := range programs {
			t.Logf("%s: %s has used at most %s", name, p.name, p.peak())
		}
		if renewals[n-1] > most {
			t.Errorf("%s: a renewal takes %s, and the lease is good for %s", name, renewals[n-1], cloud.LeaseLife)
		}
	}
}
