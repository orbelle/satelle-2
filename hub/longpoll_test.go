package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC10LongPollWakesOnACommit(t *testing.T) {
	stores(t, func(t *testing.T, owned func(*testing.T, string) *factory.Factory) {
		f := owned(t, "owner")
		token, err := AddToken(f, "owner", "owner")
		if err != nil {
			t.Fatal(err)
		}
		hub := &Server{Factory: f}
		arrived := make(chan struct{})
		var once sync.Once
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/events" {
				once.Do(func() { close(arrived) })
			}
			hub.ServeHTTP(w, r)
		}))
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
			<-arrived
			time.Sleep(50 * time.Millisecond)
			_ = f.AddPrincipal("owner", "ada", kernel.Principal{Roles: []string{"developer"}})
		}()
		woken, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		rep, err := client.Events(woken, s.Sequence, 30)
		if err != nil {
			t.Fatalf("the poll was not woken by the commit: %v", err)
		}
		if rep.Position.Head.Seq != s.Sequence+1 {
			t.Fatalf("woke at %+v", rep.Position.Head)
		}
	})
}
