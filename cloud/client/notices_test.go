package client

import (
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func TestAConnectionForNoticesLastsWhileTheServerWritesAndIsGivenUpWhenSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNetwork()
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != cloud.NoticesPath || r.URL.Query().Get("factory") != "one" || r.Header.Get("Authorization") != "Bearer token" {
				t.Errorf("the connection is asked for as %s %v", r.URL, r.Header)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for text := "data: {}\n\n"; ; text = ":\n\n" {
				io.WriteString(w, text)
				http.NewResponseController(w).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(20 * time.Second):
				}
			}
		})}
		served := make(chan struct{})
		go func() {
			defer close(served)
			server.Serve(n)
		}()
		before, through := web.Transport, &http.Transport{DialContext: n.dial}
		web.Transport = through
		defer func() {
			web.Transport = before
			through.CloseIdleConnections()
			for _, l := range n.dialled() {
				l.Close()
			}
			server.Close()
			<-served
		}()
		opened, told, ended := 0, 0, make(chan error, 1)
		go func() {
			s := SignIn{Server: "http://example.com", Hub: "http://example.com", Token: "token"}
			ended <- s.Listen(t.Context(), "one", func() { opened++ }, func() { told++ })
		}()
		select {
		case err := <-ended:
			t.Fatalf("the connection ended while the server wrote: %v", err)
		case <-time.After(10 * time.Minute):
		}
		synctest.Wait()
		if opened != 1 || told != 1 {
			t.Errorf("it was opened %d times and told %d notices", opened, told)
		}
		n.dialled()[0].cut()
		select {
		case err := <-ended:
			if err == nil {
				t.Error("the silence is not said")
			}
		case <-time.After(46 * time.Second):
			t.Fatal("the machine still listens to a connection that is silent")
		}
	})
}
