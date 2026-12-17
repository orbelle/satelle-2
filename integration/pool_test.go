package integration

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/pool"
)

func TestPoolRemoteAuthorityTransport(t *testing.T) {
	t.Parallel()
	cfg := factory.DefaultConfig("pool-remote", testutil.TempDir(t))
	cfg.LeaseSeconds = 1
	if cfg.Policies == nil {
		cfg.Policies = map[string]factory.Policy{}
	}
	cfg.Policies["code-review"] = factory.Policy{
		Mode:         "approval",
		ReviewerRole: "reviewer",
		Version:      "v1",
	}
	f, err := factory.Create(testutil.TempDir(t), cfg, factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(pool.NewHandler(f,
		pool.WithCredentials(map[string]string{
			"worker":   "worker-token",
			"worker2":  "worker2-token",
			"reviewer": "reviewer-token",
		}),
	))
	defer server.Close()

	worker := mustPoolClient(t, server.URL, "worker", "worker-token")
	worker2 := mustPoolClient(t, server.URL, "worker2", "worker2-token")
	reviewer := mustPoolClient(t, server.URL, "reviewer", "reviewer-token")

	if _, err := pool.NewClient("http://192.0.2.10:27652", pool.WithClientCredentials("worker", "worker-token")); !errors.Is(err, pool.ErrUnsafeEndpoint) {
		t.Fatalf("plain remote HTTP was not rejected: %v", err)
	}
	if _, err := worker.Do("worker2", factory.Command{Op: "claim", ID: "story-a"}); !errors.Is(err, pool.ErrActorMismatch) {
		t.Fatalf("actor mismatch was not rejected: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+"/v1/command", strings.NewReader(`{"Op":"claim","Actor":"worker2"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("worker", "worker-token")
	resp, err := (&http.Client{Timeout: poolClientTimeout}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("actor in command body was not rejected: %s", resp.Status)
	}
	unknown := mustPoolClient(t, server.URL, "intruder", "intruder-token")
	if _, err := unknown.Snapshot(); err == nil {
		t.Fatal("snapshot with unknown actor succeeded")
	}
	bad := mustPoolClient(t, server.URL, "worker", "wrong-token")
	if _, err := bad.Snapshot(); err == nil {
		t.Fatal("snapshot with bad credentials succeeded")
	}

	for _, id := range []string{"story-a", "story-b"} {
		if _, err := worker.Do("worker", factory.Command{
			Op:     "submit",
			ID:     id,
			Fields: map[string]string{"intent": "change " + id},
		}); err != nil {
			t.Fatalf("submit %s: %v", id, err)
		}
	}
	claimedA, err := worker.Do("worker", factory.Command{Op: "claim", ID: "story-a"})
	if err != nil {
		t.Fatalf("claim story-a: %v", err)
	}
	if claimedA.Item == nil || claimedA.Item.Lease == nil {
		t.Fatalf("claim story-a returned no lease: %#v", claimedA.Item)
	}
	if _, err := worker2.Do("worker2", factory.Command{Op: "claim", ID: "story-a"}); !errors.Is(err, factory.ErrIdle) {
		t.Fatalf("competing claim was not rejected: %v", err)
	}
	if _, err := worker2.Do("worker2", factory.Command{Op: "claim", ID: "story-b"}); err != nil {
		t.Fatalf("independent story-b claim failed: %v", err)
	}

	// Poll the claim until worker's one second lease on story-a expires: it
	// is refused as idle while the lease holds.
	var reclaimedA factory.Result
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		reclaimedA, err = worker2.Do("worker2", factory.Command{Op: "claim", ID: "story-a"})
		if err == nil {
			break
		}
		if !errors.Is(err, factory.ErrIdle) || time.Now().After(deadline) {
			t.Fatalf("claim after expiry: %v", err)
		}
	}
	if reclaimedA.Item.Lease.Epoch == claimedA.Item.Lease.Epoch {
		t.Fatalf("expected new epoch after expiry, still have %d", reclaimedA.Item.Lease.Epoch)
	}
	if _, err := worker.Do("worker", factory.Command{Op: "advance", ID: "story-a", Epoch: claimedA.Item.Lease.Epoch, Station: claimedA.Item.Station}); err == nil {
		t.Fatalf("stale epoch was not rejected: %v", err)
	}

	request, err := worker.Do("worker", factory.Command{
		Op:       "resolve",
		ID:       "change-1",
		Policy:   "code-review",
		Evidence: "candidate revision r1",
		Fields: map[string]string{
			"subject":   "change-1",
			"revision":  "r1",
			"performer": "worker",
		},
	})
	if err != nil {
		t.Fatalf("open approval: %v", err)
	}
	if _, err := worker.Do("worker", factory.Command{
		Op:     "answer",
		ID:     request.ID,
		Policy: "code-review",
		Answer: "approved",
		Fields: map[string]string{
			"subject":   "change-1",
			"revision":  "r1",
			"performer": "worker",
		},
	}); err == nil {
		t.Fatal("performer approval succeeded")
	}
	if _, err := reviewer.Do("reviewer", factory.Command{
		Op:     "answer",
		ID:     request.ID,
		Policy: "code-review",
		Answer: "approved",
		Fields: map[string]string{
			"subject":   "change-1",
			"revision":  "r1",
			"performer": "worker",
		},
	}); err != nil {
		t.Fatalf("reviewer approval failed: %v", err)
	}
	state, err := reviewer.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if got := state.Requests[request.ID].AnsweredBy; got != "reviewer" {
		t.Fatalf("shared snapshot did not report approval, got %q", got)
	}
	if len(state.Events) < 5 {
		t.Fatalf("shared snapshot did not report expected events: %#v", state.Events)
	}
}

// poolClientTimeout only catches a hung request. Lease expiry in this test is
// driven by the server's clock (LeaseSeconds), not by the client, and a short
// client timeout fails the test spuriously when the full suite runs under
// -race on a loaded host.
const poolClientTimeout = 30 * time.Second

func mustPoolClient(t *testing.T, endpoint, actor, token string) *pool.Client {
	t.Helper()
	client, err := pool.NewClient(endpoint,
		pool.WithClientCredentials(actor, token),
		pool.WithHTTPClient(&http.Client{
			Timeout: poolClientTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return client
}
