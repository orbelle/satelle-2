package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// Review S6 (sto_3491dfaf): a client refreshes a signed token past half
// its life with a deadline of its own (RefreshTimeout), detached from the
// command's context, and goes on with the old token, still valid, when the
// refresh fails.

// bearerHub answers every request as a hub would and records the bearer
// of each.
type bearerHub struct {
	mu      sync.Mutex
	bearers []string
}

func (b *bearerHub) seen() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.bearers...)
}

func newBearerHub(t *testing.T) (*bearerHub, *httptest.Server) {
	t.Helper()
	// A failed refresh is recorded beside hubs.toml (N3): never the real one.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := &bearerHub{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.bearers = append(h.bearers, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		h.mu.Unlock()
		_ = json.NewEncoder(w).Encode(Reply{Protocol: Protocol, Principal: "worker"})
	}))
	t.Cleanup(srv.Close)
	return h, srv
}

// halfLifeToken is a signed device token issued six minutes ago: past
// half its ten-minute life, still valid.
func halfLifeToken(t *testing.T) string {
	t.Helper()
	s, err := hubtoken.Generate("k1")
	if err != nil {
		t.Fatal(err)
	}
	s.Issuer = "https://web.example.test"
	c := hubtoken.Claims{Factory: "fac_a", Kind: hubtoken.KindDevice, Grant: "grt_0123456789abcdef", Host: "nuc"}
	c.Subject = "worker"
	token, _, err := s.SignAt(c, hubtoken.Audience("fac_a"), time.Now().Add(-6*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !hubtoken.PastHalf(token, time.Now()) {
		t.Fatal("the token is not past half its life")
	}
	return token
}

func setRefreshTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := RefreshTimeout
	RefreshTimeout = d
	t.Cleanup(func() { RefreshTimeout = old })
}

// S6: the refresh's context is not the command's: its deadline is
// RefreshTimeout's, not the command's shorter one, and the command's
// caller giving up mid-refresh does not cancel it; the fresh token is kept
// and used from the next command on.
func TestReviewS6RefreshOutlivesTheCommandsContext(t *testing.T) {
	h, srv := newBearerHub(t)
	setRefreshTimeout(t, time.Minute)
	old := halfLifeToken(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmdDeadline, _ := ctx.Deadline()
	var refreshes atomic.Int32
	var rDeadline time.Time
	var rErr error
	c := &Client{url: srv.URL, http: srv.Client(), token: old, refresh: func(rctx context.Context, failed string) (string, error) {
		refreshes.Add(1)
		rDeadline, _ = rctx.Deadline()
		if failed != old {
			return "", errors.New("refreshed a token other than the one past half its life")
		}
		cancel() // the command's caller gives up while the refresh is in flight
		select {
		case <-rctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
		rErr = rctx.Err()
		return "fresh", rErr
	}}
	_, _ = c.Events(ctx, 0, 0) // the command itself ends with its context
	if refreshes.Load() != 1 {
		t.Fatalf("S6: %d refreshes, want 1", refreshes.Load())
	}
	if rErr != nil {
		t.Errorf("S6: the refresh was cancelled with the command's context: %v", rErr)
	}
	if !rDeadline.After(cmdDeadline) {
		t.Errorf("S6: the refresh's deadline %v is the command's (%v), not RefreshTimeout's", rDeadline, cmdDeadline)
	}
	if c.bearer() != "fresh" {
		t.Errorf("S6: the client kept %q, want the refreshed token", c.bearer())
	}
	if _, err := c.Events(t.Context(), 0, 0); err != nil {
		t.Fatalf("S6: the next command: %v", err)
	}
	seen := h.seen()
	if len(seen) == 0 || seen[len(seen)-1] != "fresh" || refreshes.Load() != 1 {
		t.Errorf("S6: the next command sent %q after %d refreshes, want the fresh token and no other refresh", seen, refreshes.Load())
	}
}

// S6: a token endpoint slower than RefreshTimeout costs the command no
// more than RefreshTimeout, and one that fails costs it nothing: either
// way the command goes on with the old token, still valid.
func TestReviewS6FailedRefreshGoesOnWithTheOldToken(t *testing.T) {
	h, srv := newBearerHub(t)
	setRefreshTimeout(t, 200*time.Millisecond)
	old := halfLifeToken(t)
	for name, refresh := range map[string]func(context.Context, string) (string, error){
		"slow": func(ctx context.Context, _ string) (string, error) {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Minute):
				return "too-late", nil
			}
		},
		"failing": func(context.Context, string) (string, error) {
			return "", errors.New("token endpoint: 500 Internal Server Error")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := &Client{url: srv.URL, http: srv.Client(), token: old, refresh: refresh}
			if _, err := c.Events(t.Context(), 0, 0); err != nil {
				t.Fatalf("S6: the command with a %s refresh: %v", name, err)
			}
			seen := h.seen()
			if len(seen) == 0 || seen[len(seen)-1] != old {
				t.Error("S6: the command did not go on with the old token")
			}
			// A slow refresh that outlived RefreshTimeout would have
			// answered too-late after a minute: the command did not wait.
			if c.bearer() != old {
				t.Errorf("S6: the client holds %q after a failed refresh, want its old token", c.bearer())
			}
		})
	}
}
