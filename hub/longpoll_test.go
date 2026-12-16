package hub

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

// AC10 (SQLite story): a long poll on the local hub wakes when a command
// moves the head, whichever store holds the ledger; a SQLite ledger is
// polled by its head row.
func TestLongPollWakesOnACommit(t *testing.T) {
	stores(t, func(t *testing.T, owned func(*testing.T, string) *factory.Factory) {
		f := owned(t, "owner")
		token, err := AddToken(f, "owner", "owner")
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(&Server{Factory: f})
		defer srv.Close()
		client, err := NewClient(srv.URL, token)
		if err != nil {
			t.Fatal(err)
		}
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(400 * time.Millisecond)
			_ = f.AddPrincipal("owner", "ada", kernel.Principal{Roles: []string{"developer"}})
		}()
		start := time.Now()
		rep, err := client.Events(t.Context(), s.Sequence, 10)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Position.Head.Seq != s.Sequence+1 || time.Since(start) > 5*time.Second {
			t.Fatalf("woke at %+v after %v", rep.Position.Head, time.Since(start))
		}
	})
}
