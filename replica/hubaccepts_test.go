package replica

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
)

func TestAC3TheDriverReadsWhetherTheHubAcceptsThePendingApply(t *testing.T) {
	h := newHostedHub(t)
	handler := hub.NewHandler(h.f)
	commands := 4
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == hub.InfoPath {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"protocol":3,"commands":%d,"info":{"commands":[]}}`, commands)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(old.Close)
	h.url = old.URL
	nuc := h.host(t, "nuc")
	err := nuc.HubAccepts(hub.OpApplyPending)
	if !errors.Is(err, hub.ErrHubUpgrade) || !strings.Contains(err.Error(), hub.OpApplyPending) || !strings.Contains(err.Error(), "command set 4") {
		t.Fatalf("AC2: a hub of command set 4 for %s: %v", hub.OpApplyPending, err)
	}
	commands = hub.CommandSet
	if err := nuc.HubAccepts(hub.OpApplyPending); err != nil {
		t.Fatalf("AC3: a hub of command set %d refuses %s: %v", hub.CommandSet, hub.OpApplyPending, err)
	}
}

func TestAC3AHubThatAnswersWithAnErrorIsUnreachableNotAccepting(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"503 with its command set", http.StatusServiceUnavailable, `{"protocol":3,"commands":5,"error":"the hub is starting"}`},
		{"503 without its command set", http.StatusServiceUnavailable, `{"protocol":3,"error":"cannot read the pending owner"}`},
		{"503 with command set 0", http.StatusServiceUnavailable, `{"protocol":3,"commands":0,"error":"the hub is starting"}`},
		{"502 without its command set", http.StatusBadGateway, `{"protocol":3,"error":"bad gateway"}`},
		{"504 without a body", http.StatusGatewayTimeout, ``},
		{"500 without its command set", http.StatusInternalServerError, `{"protocol":3,"error":"cannot read the ledger"}`},
		{"500 with command set 0", http.StatusInternalServerError, `{"protocol":3,"commands":0,"error":"cannot read the ledger"}`},
		{"401 without its command set", http.StatusUnauthorized, `{"protocol":3,"error":"sign in"}`},
		{"403 without its command set", http.StatusForbidden, `{"protocol":3,"error":"forbidden"}`},
		{"404 without a protocol", http.StatusNotFound, `404 page not found`},
		{"429 without its command set", http.StatusTooManyRequests, `{"protocol":3,"error":"slow down"}`},
		{"200 that does not describe itself", http.StatusOK, `{"protocol":3}`},
		{"200 with command set 0 that does not describe itself", http.StatusOK, `{"protocol":3,"commands":0}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { hubAnswering(t, c.status, c.body) })
	}
}

func TestAC2AHubOfAnOlderProtocolRefusesThePendingApply(t *testing.T) {
	err := hubInfo(t, http.StatusOK, `{"protocol":1,"info":{"commands":[]}}`)
	if !errors.Is(err, hub.ErrHubUpgrade) || errors.Is(err, ErrHubUnreachable) || !strings.Contains(err.Error(), hub.OpApplyPending) {
		t.Fatalf("AC2: a hub of protocol 1 for %s: %v", hub.OpApplyPending, err)
	}
}

func hubAnswering(t *testing.T, status int, body string) {
	err := hubInfo(t, status, body)
	if !errors.Is(err, ErrHubUnreachable) || errors.Is(err, hub.ErrHubUpgrade) {
		t.Fatalf("AC3: a hub answering %d %s for %s: %v", status, body, hub.OpApplyPending, err)
	}
}

func hubInfo(t *testing.T, status int, body string) error {
	h := newHostedHub(t)
	handler := hub.NewHandler(h.f)
	answering := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == hub.InfoPath {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(answering.Close)
	h.url = answering.URL
	nuc := h.host(t, "nuc")
	return nuc.HubAccepts(hub.OpApplyPending)
}
