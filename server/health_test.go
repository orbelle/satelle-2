package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/orbelle/satelle/v2/blobstore/s3store/s3fake"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/server"
	"github.com/orbelle/satelle/v2/server/auth"
	"github.com/orbelle/satelle/v2/server/ledgerpg"
	"github.com/orbelle/satelle/v2/server/metrics"
)

const (
	healthVersion = "2.4.1"
	healthCommit  = "c0ffee1234567890c0ffee1234567890c0ffee12"
	healthMachine = "e784079b449483"
)

type stallingBucket struct {
	*s3fake.Fake
	stall    atomic.Bool
	released atomic.Int32
}

func (b *stallingBucket) GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if b.stall.Load() {
		<-ctx.Done()
		b.released.Add(1)
		return nil, ctx.Err()
	}
	return b.Fake.GetObject(ctx, in, opts...)
}

func withBuild(c *server.Config) {
	c.Version, c.Commit, c.Machine, c.HealthTimeout = healthVersion, healthCommit, healthMachine, 300*time.Millisecond
}

func (e *env) healthz() (int, server.Healthz, string) {
	e.t.Helper()
	resp, body := e.get(server.HealthzPath, nil)
	var h server.Healthz
	if err := json.Unmarshal([]byte(body), &h); err != nil {
		e.t.Fatalf("GET /healthz: %s %q: %v", resp.Status, body, err)
	}
	return resp.StatusCode, h, body
}

func (e *env) diagnostics(token string) (int, server.Diagnostics, string) {
	e.t.Helper()
	header := map[string]string{}
	if token != "" {
		header["Authorization"] = "Bearer " + token
	}
	resp, body := e.get(server.DiagnosticsPath, header)
	var d server.Diagnostics
	if resp.StatusCode == 200 {
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			e.t.Fatalf("GET %s: %q: %v", server.DiagnosticsPath, body, err)
		}
	}
	return resp.StatusCode, d, body
}

func noneIn(t *testing.T, what, body string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(body, s) {
			t.Errorf("%s carries %q:\n%s", what, s, body)
		}
	}
}

func TestAC1AC2HealthzAnswersOnlyWhenPostgresAndTheBucketAnswer(t *testing.T) {
	u := pgtest.Schema(t)
	bucket := &stallingBucket{Fake: s3fake.New()}
	e := newEnv(t, emptyVolume(t), withDatabase(u, withBuild, func(c *server.Config) {
		c.BlobBucket, c.BlobEndpoint, c.BlobClient = bucketName, bucketEndpoint, bucket
	}))
	closed := false
	t.Cleanup(func() {
		if !closed {
			e.srv.Close()
		}
	})
	token, _ := e.accessToken(bob)
	if _, err := e.client(token).Init(t.Context(), "press"); err != nil {
		t.Fatal(err)
	}
	pg, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := pg.User.Password()
	secrets := []string{u, pg.Host, password, bucketName, "bucket-endpoint", clientSecret, token, "10.1.2.3", "no such host"}

	status, h, body := e.healthz()
	if status != 200 || h.Status != "ok" || len(h.Failing) != 0 {
		t.Fatalf("AC1: with Postgres and the bucket answering, /healthz = %d %s", status, body)
	}
	if h.Checks[server.StorePostgres].Status != server.CheckOK || h.Checks[server.StorePostgres].Store != hub.StorePostgres ||
		h.Checks[server.StoreBlobs].Status != server.CheckOK || h.Checks[server.StoreBlobs].Store != hub.StoreTigris {
		t.Errorf("AC1: checks %+v", h.Checks)
	}
	if h.Version != healthVersion || h.Commit != healthCommit || h.Commands != hub.CommandSet || h.Machine != healthMachine || h.Name != "satelle-server" {
		t.Errorf("AC2: /healthz names %+v", h)
	}
	noneIn(t, "AC1: a 200 /healthz", body, secrets...)

	bucket.Break(errors.New("dial tcp 10.1.2.3:443: lookup bucket-endpoint.invalid: no such host"))
	status, h, body = e.healthz()
	if status != http.StatusServiceUnavailable || !slices.Equal(h.Failing, []string{server.StoreBlobs}) || h.Checks[server.StoreBlobs].Status != server.CheckFailed {
		t.Errorf("AC1: with the bucket unreachable, /healthz = %d %s", status, body)
	}
	if h.Commit != healthCommit || h.Commands != hub.CommandSet {
		t.Errorf("AC2: a 503 /healthz names %+v", h)
	}
	noneIn(t, "AC1: a 503 /healthz", body, secrets...)
	if !strings.Contains(e.logs.String(), "healthz: unavailable: blobs unreachable") {
		t.Errorf("AC1: the cause is not logged:\n%s", e.logs.String())
	}

	bucket.Break(nil)
	bucket.RemoveBucket(true)
	status, h, body = e.healthz()
	if status != http.StatusServiceUnavailable || !slices.Equal(h.Failing, []string{server.StoreBlobs}) || h.Checks[server.StoreBlobs].Status != server.CheckFailed {
		t.Errorf("AC1: with the bucket missing, /healthz = %d %s", status, body)
	}
	noneIn(t, "AC1: a 503 /healthz for a missing bucket", body, secrets...)
	bucket.RemoveBucket(false)

	bucket.stall.Store(true)
	stalled := returnsWithin(t, 5*time.Second, "AC1: /healthz on a stalled bucket", func() healthAnswer {
		status, h, body := e.healthz()
		return healthAnswer{status, h, body}
	})
	status, h, body = stalled.status, stalled.health, stalled.body
	if status != http.StatusServiceUnavailable || !slices.Equal(h.Failing, []string{server.StoreBlobs}) || h.Checks[server.StoreBlobs].Status != server.CheckTimeout {
		t.Errorf("AC1: with the bucket not answering in its timeout, /healthz = %d %s", status, body)
	}
	bucket.stall.Store(false)
	if status, _, body := e.healthz(); status != 200 {
		t.Errorf("AC1: with the bucket answering again, /healthz = %d %s", status, body)
	}

	status, d, body := e.diagnostics(token)
	if status != 200 {
		t.Fatalf("AC3: diagnostics %d %s", status, body)
	}
	head, err := e.srv.Ledger.ProbeHead()
	if err != nil {
		t.Fatal(err)
	}
	if d.Postgres.Status != server.CheckOK || d.Postgres.RoundTripSeconds <= 0 || d.Postgres.Pool == nil || d.Postgres.Pool.Max <= 0 || d.Postgres.Pool.Total < 1 {
		t.Errorf("AC3: Postgres %+v pool %+v", d.Postgres.Check, d.Postgres.Pool)
	}
	if d.Blobs.Status != server.CheckOK || d.Blobs.Store != hub.StoreTigris || d.Blobs.RoundTripSeconds <= 0 {
		t.Errorf("AC3: blob store %+v", d.Blobs)
	}
	if d.Ledger.Status != server.CheckOK || d.Ledger.Sequence != head.Seq || d.Ledger.Hash != head.Hash || head.Seq == 0 {
		t.Errorf("AC3: ledger head %+v, want %+v", d.Ledger, head)
	}
	noneIn(t, "AC3: diagnostics", body, secrets...)

	e.srv.Close()
	closed = true
	status, h, body = e.healthz()
	if status != http.StatusServiceUnavailable || !slices.Contains(h.Failing, server.StorePostgres) || h.Checks[server.StorePostgres].Status == server.CheckOK {
		t.Errorf("AC1: with Postgres not answering, /healthz = %d %s", status, body)
	}
	noneIn(t, "AC1: a 503 /healthz for Postgres", body, secrets...)
}

func TestAC2HealthzOnAVolumeNamesTheBuild(t *testing.T) {
	e := newEnv(t, volume(t), withBuild)
	status, h, body := e.healthz()
	if status != 200 || h.Status != "ok" || h.Version != healthVersion || h.Commit != healthCommit || h.Commands != hub.CommandSet {
		t.Fatalf("AC2: /healthz = %d %s", status, body)
	}
	if h.Checks[server.StorePostgres].Status != server.CheckUnused || h.Checks[server.StoreBlobs].Status != server.CheckUnused {
		t.Errorf("AC1: a volume ledger reports %+v", h.Checks)
	}
	if resp, _ := e.get(server.HealthzPath, nil); resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("AC2: /healthz headers %v", resp.Header)
	}
}

func TestAC2HealthzNamesTheCommitAndCommandSetInItsHeaders(t *testing.T) {
	e := newEnv(t, volume(t), withBuild)
	resp, _ := e.get(server.HealthzPath, nil)
	if got := resp.Header.Get(server.CommitHeader); got != healthCommit {
		t.Fatalf("AC2: /healthz names commit %q in %s, not %s", got, server.CommitHeader, healthCommit)
	}
	if got := resp.Header.Get(server.CommandsHeader); got != strconv.Itoa(hub.CommandSet) {
		t.Fatalf("AC2: /healthz names command set %q in %s, not %d", got, server.CommandsHeader, hub.CommandSet)
	}
}

func TestAC3DiagnosticsForAPersonAndAnAgent(t *testing.T) {
	data := volume(t)
	f, err := factory.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := hub.AddToken(f, "bob", "worker")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, data, func(c *server.Config) { withBuild(c); c.TokenFiles = true })
	person, _ := e.accessToken(bob)
	// A token file is exchanged for a signed token before it reaches /v1.
	agent = e.exchangeTokenFile(agent)
	for range 3 {
		if _, err := e.client(person).Snapshot(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	head, err := f.Head()
	if err != nil {
		t.Fatal(err)
	}
	for who, token := range map[string]string{"person": person, "agent": agent} {
		status, d, body := e.diagnostics(token)
		if status != 200 {
			t.Fatalf("AC3: diagnostics for the %s: %d %s", who, status, body)
		}
		if d.Version != healthVersion || d.Commit != healthCommit || d.Commands != hub.CommandSet || d.Machine != healthMachine {
			t.Errorf("AC3: %s: build %+v", who, d)
		}
		if d.Uptime.ProcessSeconds <= 0 || (runtime.GOOS == "linux" && d.Uptime.MachineSeconds <= 0) {
			t.Errorf("AC3: %s: uptime %+v", who, d.Uptime)
		}
		if d.Postgres.Status != server.CheckUnused || d.Blobs.Status != server.CheckUnused {
			t.Errorf("AC3: %s: a volume ledger reports Postgres %+v and blobs %+v", who, d.Postgres, d.Blobs)
		}
		for _, span := range []string{"last_5m", "last_60m"} {
			i := slices.IndexFunc(d.Requests[span], func(r metrics.RouteWindow) bool { return r.Route == "GET /v1/snapshot" })
			if i < 0 {
				t.Errorf("AC3: %s: no GET /v1/snapshot over %s: %+v", who, span, d.Requests)
				continue
			}
			if r := d.Requests[span][i]; r.Requests < 3 || r.PerSecond <= 0 || r.MeanSeconds <= 0 || r.P95Seconds <= 0 || r.MaxSeconds < r.MeanSeconds {
				t.Errorf("AC3: %s: %s %+v", who, span, r)
			}
		}
		if d.Ledger.Status != server.CheckOK || d.Ledger.Sequence != head.Seq || d.Ledger.Hash != head.Hash {
			t.Errorf("AC3: %s: ledger head %+v, want %+v", who, d.Ledger, head)
		}
		noneIn(t, "AC3: diagnostics", body, person, agent, clientSecret, e.data)
	}
}

func TestAC3DiagnosticsMCPTool(t *testing.T) {
	e, _ := readEnv(t)
	v := e.ok(e.readToken(bob.Subject, readFactory), "get_diagnostics", nil)
	for _, field := range []string{"version", "commands", "uptime", "postgres", "blobs", "requests", "ledger"} {
		if _, ok := v[field]; !ok {
			t.Errorf("AC3: get_diagnostics has no %s: %v", field, v)
		}
	}
	requests, _ := v["requests"].(map[string]any)
	if _, ok := requests["last_5m"]; !ok {
		t.Errorf("AC3: get_diagnostics requests %v", v["requests"])
	}
	if _, ok := requests["last_60m"]; !ok {
		t.Errorf("AC3: get_diagnostics requests %v", v["requests"])
	}
	if ledger, _ := v["ledger"].(map[string]any); ledger["status"] != server.CheckOK || ledger["hash"] == "" {
		t.Errorf("AC3: get_diagnostics ledger %v", v["ledger"])
	}
	guide := e.ok(e.readToken(bob.Subject, readFactory), "get_guide", nil)["guide"].(string)
	if !strings.Contains(guide, "- get_diagnostics") {
		t.Error("AC3: the guide does not describe get_diagnostics")
	}
}

func TestAC1HealthzIgnoresACallerThatHangsUp(t *testing.T) {
	bucket := &stallingBucket{Fake: s3fake.New()}
	e := newEnv(t, emptyVolume(t), withDatabase(pgtest.Schema(t), withBuild, func(c *server.Config) {
		c.BlobBucket, c.BlobEndpoint, c.BlobClient = bucketName, bucketEndpoint, bucket
	}))
	bucket.stall.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.ts.URL+server.HealthzPath, nil)
	if resp, err := e.ts.Client().Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("AC1: the hung-up /healthz answered %s", resp.Status)
	}
	for deadline := time.Now().Add(5 * time.Second); bucket.released.Load() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("AC1: the hung-up /healthz never released its bucket read")
		}
	}
	bucket.stall.Store(false)
	if status, _, body := e.healthz(); status != 200 {
		t.Errorf("AC1: with the bucket answering, /healthz = %d %s", status, body)
	}
	if strings.Contains(e.logs.String(), "healthz:") {
		t.Errorf("AC1: a caller hanging up is logged as a failing dependency:\n%s", e.logs.String())
	}
	bucket.stall.Store(true)
	if status, h, body := e.healthz(); status != http.StatusServiceUnavailable || h.Checks[server.StoreBlobs].Status != server.CheckTimeout {
		t.Errorf("AC1: with the bucket stalled, /healthz = %d %s", status, body)
	}
	if !strings.Contains(e.logs.String(), "healthz: unavailable: blobs timeout") {
		t.Errorf("AC1: the stalled bucket is not logged once a caller waits for it:\n%s", e.logs.String())
	}
}

func TestAC3DiagnosticsReadsNoHeadPastItsTimeout(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	var reads atomic.Int32
	head := func() (factory.Head, error) {
		reads.Add(1)
		<-stuck
		return factory.Head{}, errors.New("released")
	}
	d := returnsWithin(t, 2*time.Second, "AC3: diagnostics on a stalled head read", func() server.Diagnostics {
		return server.Diagnose(nil, 100*time.Millisecond, head)(t.Context())
	})
	if d.Ledger.Status == server.CheckOK || reads.Load() != 1 {
		t.Errorf("AC3: a stalled head read answered %+v", d.Ledger)
	}

	db, err := ledgerpg.Open(t.Context(), pgtest.Schema(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	reads.Store(0)
	d = returnsWithin(t, 2*time.Second, "AC3: diagnostics with Postgres not answering", func() server.Diagnostics {
		return server.Diagnose(db, 100*time.Millisecond, head)(t.Context())
	})
	if reads.Load() != 0 || d.Ledger.Status == server.CheckOK || d.Postgres.Status == server.CheckOK {
		t.Errorf("AC3: with Postgres not answering, diagnostics read the head %d times and answered %+v %+v", reads.Load(), d.Postgres.Check, d.Ledger)
	}
}

func TestAC4DiagnosticsRefusesALeaseCredentialAndAnUnboundAccount(t *testing.T) {
	l := newLeaseEnv(t)
	epoch := l.claim(l.driver, l.x, "claude")
	cred := l.mint("claude", l.x, epoch)
	unbound, err := l.srv.Store.IssueToken(auth.AccountKey(namespace, alice.Subject), auth.KindPerson, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for who, token := range map[string]string{"a lease credential": cred, "an unbound account": unbound} {
		if status, _, body := l.diagnostics(token); status != http.StatusForbidden || strings.Contains(body, "requests") || strings.Contains(body, "ledger") {
			t.Errorf("AC4: diagnostics for %s = %d %s", who, status, body)
		}
	}
	if status, _, body := l.diagnostics(l.person); status != 200 {
		t.Errorf("AC3: diagnostics for the owner = %d %s", status, body)
	}
	req, _ := http.NewRequest("GET", l.ts.URL+server.DiagnosticsPath, nil)
	req.Header.Add("Authorization", "Bearer "+l.person)
	req.Header.Add("Authorization", "Bearer "+l.person)
	if resp := l.do(req); resp.StatusCode != http.StatusUnauthorized {
		resp.Body.Close()
		t.Errorf("AC4: diagnostics with two Authorization headers = %s", resp.Status)
	} else {
		resp.Body.Close()
	}
}

func TestAC4DiagnosticsRefusesTheUnauthenticated(t *testing.T) {
	e := newEnv(t, volume(t), nil)
	for _, token := range []string{"", "garbage", strings.Repeat("a", 64)} {
		status, _, body := e.diagnostics(token)
		if status != http.StatusUnauthorized || strings.Contains(body, "requests") || strings.Contains(body, "ledger") {
			t.Errorf("AC4: diagnostics with %q = %d %s", token, status, body)
		}
	}
	resp, body := e.get(server.DiagnosticsPath, map[string]string{"Authorization": "Basic Ym9iOmJvYg=="})
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("AC4: diagnostics with basic auth = %s %s", resp.Status, body)
	}
}

type healthAnswer struct {
	status int
	health server.Healthz
	body   string
}

func returnsWithin[T any](t *testing.T, bound time.Duration, what string, call func() T) T {
	t.Helper()
	answer := make(chan T, 1)
	go func() { answer <- call() }()
	select {
	case v := <-answer:
		return v
	case <-time.After(bound):
		t.Fatalf("%s did not answer within %s", what, bound)
	}
	var zero T
	return zero
}
