package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/server"
)

const deployed = "c0ffee1234567890c0ffee1234567890c0ffee12"

type machine struct {
	answers []func(id string) (int, server.Healthz)
	calls   int
}

type fleet struct {
	mu       sync.Mutex
	machines map[string]*machine
}

func (f *fleet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	id := r.Header.Get(InstanceHeader)
	m, ok := f.machines[id]
	if !ok || r.URL.Path != server.HealthzPath {
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	answer := m.answers[min(m.calls, len(m.answers)-1)]
	m.calls++
	f.mu.Unlock()
	status, h := answer(id)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(h)
}

func healthy(commit string) func(string) (int, server.Healthz) {
	return func(id string) (int, server.Healthz) {
		return 200, server.Healthz{Status: "ok", Commit: commit, Machine: id, Commands: 5}
	}
}

func failingOn(dependency, status string) func(string) (int, server.Healthz) {
	return func(id string) (int, server.Healthz) {
		return 503, server.Healthz{Status: "unavailable", Commit: deployed, Machine: id, Failing: []string{dependency},
			Checks: map[string]server.Check{dependency: {Status: status}}}
	}
}

func serve(t *testing.T, machines map[string]*machine) *httptest.Server {
	ts := httptest.NewServer(&fleet{machines: machines})
	t.Cleanup(ts.Close)
	return ts
}

func check(t *testing.T, url string, machines string) (int, string, string) {
	var out, errs bytes.Buffer
	code := run(context.Background(), []string{"-url", url, "-commit", deployed, "-machines", machines, "-timeout", "400ms", "-interval", "20ms"},
		&out, &errs, &http.Client{Timeout: time.Second})
	return code, out.String(), errs.String()
}

func TestAC5WaitsUntilEveryMachineNamesTheDeployedCommit(t *testing.T) {
	old := "0123456789abcdef0123456789abcdef01234567"
	ts := serve(t, map[string]*machine{
		"m1": {answers: []func(string) (int, server.Healthz){healthy(old), healthy(old), failingOn(server.StorePostgres, server.CheckTimeout), healthy(deployed)}},
		"m2": {answers: []func(string) (int, server.Healthz){healthy(deployed)}},
	})
	code, out, errs := check(t, ts.URL, "m1,m2")
	if code != 0 {
		t.Fatalf("AC5: exit %d\n%s%s", code, out, errs)
	}
	for _, want := range []string{
		"machine m1: waiting: /healthz names commit \"" + old + "\", not " + deployed,
		"machine m1: waiting: /healthz answered 503, failing postgres (timeout)",
		"machine m1: /healthz 200, commit " + deployed,
		"machine m2: /healthz 200, commit " + deployed,
		"commit " + deployed + " is healthy on every machine (m1, m2)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC5: no %q in\n%s", want, out)
		}
	}
}

func TestAC5FailsNamingTheMachineAndTheFailingDependency(t *testing.T) {
	ts := serve(t, map[string]*machine{
		"m1": {answers: []func(string) (int, server.Healthz){healthy(deployed)}},
		"m2": {answers: []func(string) (int, server.Healthz){failingOn(server.StoreBlobs, server.CheckFailed)}},
	})
	code, out, errs := check(t, ts.URL, "m1,m2")
	if code != 1 || !strings.Contains(errs, "machine m2: /healthz answered 503, failing blobs (unreachable)") || strings.Contains(errs, "machine m1") {
		t.Errorf("AC5: exit %d\n%s%s", code, out, errs)
	}
}

func TestAC5FailsNamingAMachineOnAnotherCommitOrNotAnswering(t *testing.T) {
	ts := serve(t, map[string]*machine{
		"m1": {answers: []func(string) (int, server.Healthz){healthy("0123456789abcdef0123456789abcdef01234567")}},
		"m2": {answers: []func(string) (int, server.Healthz){func(string) (int, server.Healthz) {
			return 200, server.Healthz{Status: "ok", Commit: deployed, Machine: "m9"}
		}}},
	})
	code, _, errs := check(t, ts.URL, "m1,m2,m3")
	for _, want := range []string{
		"machine m1: /healthz names commit \"0123456789abcdef0123456789abcdef01234567\", not " + deployed,
		"machine m2: the answer came from machine m9",
		"machine m3: /healthz answered 404",
	} {
		if code != 1 || !strings.Contains(errs, want) {
			t.Errorf("AC5: exit %d, no %q in\n%s", code, want, errs)
		}
	}
}

func TestAC5RefusesAnIncompleteRun(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"-url", "https://satelle.example", "-commit", deployed},
		{"-url", "https://satelle.example", "-machines", "m1"},
		{"-url", "https://satelle.example", "-commit", "c0f", "-machines", "m1"},
		{"-commit", deployed, "-machines", "m1"},
	} {
		var out, errs bytes.Buffer
		if code := run(context.Background(), args, &out, &errs, http.DefaultClient); code != 2 {
			t.Errorf("AC5: %v exits %d: %s", args, code, errs.String())
		}
	}
}
