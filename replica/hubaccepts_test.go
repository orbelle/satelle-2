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
			_, _ = fmt.Fprintf(w, `{"protocol":2,"commands":%d,"info":{"commands":[]}}`, commands)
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
	for name, body := range map[string]string{
		"with its command set":    `{"protocol":2,"commands":5,"error":"the hub is starting"}`,
		"without its command set": `{"protocol":2,"error":"cannot read the pending owner"}`,
		"with command set 0":      `{"protocol":2,"commands":0,"error":"the hub is starting"}`,
	} {
		t.Run(name, func(t *testing.T) { hubAnswering503(t, body) })
	}
}

func hubAnswering503(t *testing.T, body string) {
	h := newHostedHub(t)
	handler := hub.NewHandler(h.f)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == hub.InfoPath {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(body))
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(failing.Close)
	h.url = failing.URL
	nuc := h.host(t, "nuc")
	if err := nuc.HubAccepts(hub.OpApplyPending); !errors.Is(err, ErrHubUnreachable) {
		t.Fatalf("AC3: a hub answering 503 %s for %s: %v", body, hub.OpApplyPending, err)
	}
}
