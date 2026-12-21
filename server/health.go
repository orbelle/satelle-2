package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/metrics"
	"github.com/orbelle/satelle/v2/server/web"
)

const (
	HealthzPath          = "/healthz"
	DiagnosticsPath      = "/v1/diagnostics"
	DefaultHealthTimeout = 2 * time.Second
	MachineSetting       = "FLY_MACHINE_ID"

	CheckOK      = "ok"
	CheckTimeout = "timeout"
	CheckFailed  = "unreachable"
	CheckUnused  = "not used"

	StorePostgres = "postgres"
	StoreBlobs    = "blobs"
)

type Check struct {
	Status           string  `json:"status"`
	Store            string  `json:"store"`
	RoundTripSeconds float64 `json:"round_trip_seconds,omitempty"`
}

type Healthz struct {
	Status   string                     `json:"status"`
	Failing  []string                   `json:"failing,omitempty"`
	Name     string                     `json:"name"`
	Version  string                     `json:"version"`
	Commit   string                     `json:"commit,omitempty"`
	Commands int                        `json:"commands"`
	Machine  string                     `json:"machine,omitempty"`
	Checks   map[string]Check           `json:"checks"`
	Summary  map[string]metrics.Summary `json:"summary"`
}

type Uptime struct {
	MachineSeconds float64 `json:"machine_seconds,omitempty"`
	ProcessSeconds float64 `json:"process_seconds"`
}

type PostgresDiagnostics struct {
	Check
	Pool *ledgerpg.PoolUse `json:"pool,omitempty"`
}

type LedgerHead struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash,omitempty"`
	Status   string `json:"status"`
}

type Diagnostics struct {
	Name     string                           `json:"name"`
	Version  string                           `json:"version"`
	Commit   string                           `json:"commit,omitempty"`
	Commands int                              `json:"commands"`
	Machine  string                           `json:"machine,omitempty"`
	Uptime   Uptime                           `json:"uptime"`
	Postgres PostgresDiagnostics              `json:"postgres"`
	Blobs    Check                            `json:"blobs"`
	Requests map[string][]metrics.RouteWindow `json:"requests"`
	Usage    map[string]metrics.Usage         `json:"usage"`
	Process  metrics.ProcessCPU               `json:"process"`
	Heap     metrics.Heap                     `json:"heap"`
	Summary  map[string]metrics.Summary       `json:"summary"`
	Ledger   LedgerHead                       `json:"ledger"`
}

type health struct {
	name    string
	build   web.Build
	machine string
	timeout time.Duration
	ledger  *ledgerpg.DB
	blobs   blobstore.Prober
	head    func() (factory.Head, error)
	metrics *metrics.Metrics
	auth    hub.Authenticator
	log     *log.Logger
	started time.Time

	mu      sync.Mutex
	failing string
}

type probe struct {
	check Check
	err   error
}

func (h *health) check(ctx context.Context) (postgres, blobs probe) {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	postgres, blobs = probe{check: Check{Status: CheckUnused, Store: hub.StoreVolume}}, probe{check: Check{Status: CheckUnused, Store: hub.StoreVolume}}
	var wg sync.WaitGroup
	if h.ledger != nil {
		wg.Go(func() {
			d, err := h.ledger.Check(ctx)
			postgres = outcome(ctx, hub.StorePostgres, d, err)
		})
	}
	if h.blobs != nil {
		wg.Go(func() {
			start := time.Now()
			err := h.blobs.Probe(ctx)
			blobs = outcome(ctx, hub.StoreTigris, time.Since(start), err)
		})
	}
	wg.Wait()
	return postgres, blobs
}

func outcome(ctx context.Context, store string, d time.Duration, err error) probe {
	c := Check{Status: CheckOK, Store: store, RoundTripSeconds: d.Seconds()}
	switch {
	case err == nil:
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		c.Status = CheckTimeout
	default:
		c.Status = CheckFailed
	}
	return probe{check: c, err: err}
}

func (h *health) logf(format string, args ...any) {
	if h.log != nil {
		h.log.Printf(format, args...)
	}
}

func (h *health) healthz(ctx context.Context) Healthz {
	postgres, blobs := h.check(ctx)
	out := Healthz{Status: CheckOK, Name: h.name, Version: h.build.Version, Commit: h.build.Commit, Commands: hub.CommandSet,
		Machine: h.machine, Checks: map[string]Check{StorePostgres: postgres.check, StoreBlobs: blobs.check}, Summary: h.summary()}
	var causes []string
	for _, p := range []struct {
		name string
		probe
	}{{StorePostgres, postgres}, {StoreBlobs, blobs}} {
		if s := p.check.Status; s != CheckOK && s != CheckUnused {
			out.Failing = append(out.Failing, p.name)
			causes = append(causes, fmt.Sprintf("%s %s (%v)", p.name, s, p.err))
		}
	}
	if len(out.Failing) > 0 {
		out.Status = "unavailable"
	}
	if ctx.Err() != nil {
		return out
	}
	h.mu.Lock()
	now := strings.Join(out.Failing, ", ")
	changed := now != h.failing
	h.failing = now
	h.mu.Unlock()
	switch {
	case changed && now == "":
		h.logf("healthz: every dependency answers again")
	case changed:
		h.logf("healthz: unavailable: %s", strings.Join(causes, "; "))
	}
	return out
}

func (h *health) serveHealthz(w http.ResponseWriter, r *http.Request) {
	out := h.healthz(r.Context())
	status := http.StatusOK
	if len(out.Failing) > 0 {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set(CommitHeader, out.Commit)
	w.Header().Set(CommandsHeader, strconv.Itoa(out.Commands))
	writeJSON(w, status, out)
}

func (h *health) Diagnostics(ctx context.Context) Diagnostics {
	postgres, blobs := h.check(ctx)
	out := Diagnostics{Name: h.name, Version: h.build.Version, Commit: h.build.Commit, Commands: hub.CommandSet, Machine: h.machine,
		Uptime:   Uptime{MachineSeconds: machineUptime(), ProcessSeconds: time.Since(h.started).Seconds()},
		Postgres: PostgresDiagnostics{Check: postgres.check}, Blobs: blobs.check,
		Requests: map[string][]metrics.RouteWindow{"last_5m": h.metrics.Recent(5 * time.Minute), "last_60m": h.metrics.Recent(time.Hour)},
		Usage:    map[string]metrics.Usage{"last_5m": h.metrics.Usage(5 * time.Minute), "last_60m": h.metrics.Usage(time.Hour)},
		Process:  metrics.Process(), Heap: metrics.ReadHeap(), Summary: h.summary()}
	if h.ledger != nil {
		use := h.ledger.PoolUse()
		out.Postgres.Pool = &use
	}
	out.Ledger.Status = "unavailable"
	if s := postgres.check.Status; h.head != nil && (s == CheckOK || s == CheckUnused) {
		if head, err := h.readHead(ctx); err == nil {
			out.Ledger = LedgerHead{Sequence: head.Seq, Hash: head.Hash, Status: CheckOK}
		}
	}
	return out
}

func (h *health) summary() map[string]metrics.Summary {
	return map[string]metrics.Summary{"last_5m": h.metrics.Summary(5 * time.Minute), "last_60m": h.metrics.Summary(time.Hour)}
}

func (h *health) readHead(ctx context.Context) (factory.Head, error) {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	type answer struct {
		head factory.Head
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		head, err := h.head()
		done <- answer{head, err}
	}()
	select {
	case a := <-done:
		return a.head, a.err
	case <-ctx.Done():
		return factory.Head{}, ctx.Err()
	}
}

func (h *health) serveDiagnostics(w http.ResponseWriter, r *http.Request) {
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || bearer == "" || h.auth == nil || len(r.Header.Values("Authorization")) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if principal, err := h.auth.Authenticate(bearer); err != nil || principal == "" {
		status, msg := http.StatusUnauthorized, "unauthenticated"
		switch {
		case errors.Is(err, hub.ErrNotMember):
			status, msg = http.StatusForbidden, "not a member of this factory"
		case errors.Is(err, hub.ErrScoped):
			status, msg = http.StatusForbidden, hub.ErrScoped.Error()
		}
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	writeJSON(w, http.StatusOK, h.Diagnostics(r.Context()))
}

func (h *health) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+HealthzPath, h.serveHealthz)
	mux.HandleFunc("GET "+DiagnosticsPath, h.serveDiagnostics)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, _ := json.Marshal(v)
	hd := w.Header()
	hd.Set("Content-Type", "application/json")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

func machineUptime() float64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return v
}
