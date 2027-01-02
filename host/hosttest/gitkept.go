package hosttest

import (
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) KeepsToken() {
	w.T.Helper()
	done := w.KeepsGitToken(nil, false, func(s string) { w.T.Error(s) })
	w.T.Cleanup(done)
	if w.Git == nil {
		w.T.Fatal("no token is kept here")
	}
}

func WaitsForToken(t *testing.T, limit time.Duration) {
	t.Helper()
	was := factory.TokenWait
	factory.TokenWait = limit
	t.Cleanup(func() { factory.TokenWait = was })
	t.Setenv(tokenWaits, limit.String())
}

func (g *Tokens) Filled(want string, asked int32) {
	g.t.Helper()
	said, err := g.Git("fill", "https", Forge, "")
	if err != nil || !strings.Contains(said, "password="+want+"\n") || g.Asked.Load() != asked {
		g.t.Errorf("git gets %q, %v, and not %s; the server was asked %d times and not %d", said, err, want, g.Asked.Load(), asked)
	}
}
