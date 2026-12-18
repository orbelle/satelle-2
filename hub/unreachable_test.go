package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

type faultHub struct {
	status  atomic.Int32
	message atomic.Value
	calls   atomic.Int32
	cut     atomic.Bool
}

func newFaultHub(t *testing.T) (*faultHub, *httptest.Server) {
	t.Helper()
	h := &faultHub{}
	h.message.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.calls.Add(1)
		if h.cut.Load() {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = conn.Close()
			}
			return
		}
		status := int(h.status.Load())
		if r.Header.Get("Authorization") == "Bearer fresh" && status == http.StatusUnauthorized {
			status = 200
		}
		rep := Reply{Protocol: Protocol, Principal: "driver"}
		if status != 200 {
			rep.Error = h.message.Load().(string)
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(rep)
	}))
	t.Cleanup(srv.Close)
	return h, srv
}

func TestAC5HubAnswersAreClassedAsRefreshedRevokedFencedOrUnreachable(t *testing.T) {
	h, srv := newFaultHub(t)
	var refreshes atomic.Int32
	c := &Client{url: srv.URL, http: srv.Client(), token: "stale", refresh: func(context.Context, string) (string, error) {
		refreshes.Add(1)
		return "fresh", nil
	}}

	h.status.Store(http.StatusUnauthorized)
	h.message.Store("unauthenticated")
	if _, err := c.Events(t.Context(), 0, 0); err != nil {
		t.Fatalf("AC5: a 401 was not refreshed and retried: %v", err)
	}
	if refreshes.Load() != 1 || h.calls.Load() != 2 {
		t.Fatalf("AC5: a 401 made %d refreshes and %d calls, want 1 and 2", refreshes.Load(), h.calls.Load())
	}
	c.token = "stale-again"
	h.calls.Store(0)
	c.refresh = func(context.Context, string) (string, error) { refreshes.Add(1); return "still-stale", nil }
	if _, err := c.Events(t.Context(), 0, 0); err == nil || h.calls.Load() != 2 || refreshes.Load() != 2 {
		t.Fatalf("AC5: a second 401 after the refresh was retried again: %v after %d calls", err, h.calls.Load())
	}

	h.status.Store(http.StatusForbidden)
	h.message.Store("unknown principal")
	_, err := c.Events(t.Context(), 0, 0)
	if !Revoked(err) || Unreachable(err) {
		t.Fatalf("AC5: a 403 is not classed as a revoked role or grant: %v", err)
	}

	h.status.Store(http.StatusConflict)
	h.message.Store(factory.ErrFenced.Error() + " (" + factory.ErrDriverFenced.Error() + "): the driver lease is at epoch 2")
	_, err = c.Command(t.Context(), Command{Op: factory.OpDriverRenew, Epoch: 1})
	if !factory.DriverFenced(err) || Revoked(err) || Unreachable(err) {
		t.Fatalf("AC5: a 409 fenced driver-lease answer is not classed as fenced: %v", err)
	}

	h.status.Store(http.StatusServiceUnavailable)
	h.message.Store(ErrAwaitingOwner.Error())
	_, err = c.Events(t.Context(), 0, 0)
	if !Unreachable(err) || !strings.Contains(err.Error(), "awaiting owner") {
		t.Fatalf("AC5: a 503 awaiting owner is not treated as unreachable: %v", err)
	}

	h.cut.Store(true)
	_, err = c.Events(t.Context(), 0, 0)
	if !Unreachable(err) || Revoked(err) {
		t.Fatalf("AC1: a hub that stops answering is not unreachable: %v", err)
	}
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("AC1: %v", err)
	}
}
