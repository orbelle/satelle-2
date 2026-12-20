package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server/web"
)

func TestAC2HealthzNamesTheCommitAndCommandSetOfTheMachine(t *testing.T) {
	commit := "2222222222222222222222222222222222222222"
	rec := httptest.NewRecorder()
	serveHealth(web.Build{Version: "2.2.191", Commit: commit})(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("AC2: /healthz answered %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(CommitHeader); got != commit {
		t.Fatalf("AC2: /healthz names commit %q, not %s", got, commit)
	}
	if got := rec.Header().Get(CommandsHeader); got != strconv.Itoa(hub.CommandSet) {
		t.Fatalf("AC2: /healthz names command set %q, not %d", got, hub.CommandSet)
	}
}
