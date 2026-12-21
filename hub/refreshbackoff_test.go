package hub

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// Fable's re-review N3 (sto_3491dfaf): a failed proactive refresh is not
// tried again by any process of the host for RefreshBackoff while the token
// is still valid, so a slow or failing token endpoint does not cost every
// command RefreshTimeout; after the back-off it is tried again.
func TestReviewN3FailedRefreshBacksOffAcrossClients(t *testing.T) {
	h, srv := newBearerHub(t)
	setRefreshTimeout(t, 200*time.Millisecond)
	old := halfLifeToken(t)
	var tries atomic.Int32
	failing := func(context.Context, string) (string, error) {
		tries.Add(1)
		return "", errors.New("token endpoint: 503 Service Unavailable")
	}
	// Each command is its own client, as each satelle process is.
	for i := range 3 {
		c := &Client{url: srv.URL, http: srv.Client(), token: old, refresh: failing}
		if _, err := c.Events(t.Context(), 0, 0); err != nil {
			t.Fatalf("N3: command %d: %v", i, err)
		}
	}
	if n := tries.Load(); n != 1 {
		t.Errorf("N3: %d refresh attempts over three commands within the back-off, want 1", n)
	}
	if seen := h.seen(); len(seen) != 3 || seen[2] != old {
		t.Errorf("N3: the commands sent %d requests, the last with the old token %t", len(seen), len(seen) > 0 && seen[len(seen)-1] == old)
	}
	// Past the back-off the refresh is tried again, and a success is kept.
	oldBackoff := RefreshBackoff
	RefreshBackoff = 0
	t.Cleanup(func() { RefreshBackoff = oldBackoff })
	c := &Client{url: srv.URL, http: srv.Client(), token: old, refresh: func(context.Context, string) (string, error) {
		tries.Add(1)
		return "fresh", nil
	}}
	if _, err := c.Events(t.Context(), 0, 0); err != nil {
		t.Fatal(err)
	}
	if n := tries.Load(); n != 2 || c.bearer() != "fresh" {
		t.Errorf("N3: after the back-off %d attempts and token %q, want 2 and the fresh token", n, c.bearer())
	}
}
