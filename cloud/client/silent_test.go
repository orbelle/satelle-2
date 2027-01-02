package client

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

type line struct {
	net.Conn
	silent, closed chan struct{}
	cut, end       func()
}

func newLine(c net.Conn) *line {
	l := &line{Conn: c, silent: make(chan struct{}), closed: make(chan struct{})}
	l.cut = sync.OnceFunc(func() { close(l.silent) })
	l.end = sync.OnceFunc(func() { close(l.closed) })
	return l
}

func (l *line) dead() bool {
	select {
	case <-l.silent:
		return true
	default:
		return false
	}
}

func (l *line) Write(p []byte) (int, error) {
	if l.dead() {
		return len(p), nil
	}
	return l.Conn.Write(p)
}

func (l *line) Read(p []byte) (int, error) {
	n, err := l.Conn.Read(p)
	if l.dead() {
		<-l.closed
		return 0, net.ErrClosed
	}
	return n, err
}

func (l *line) Close() error {
	l.end()
	return l.Conn.Close()
}

type network struct {
	calls chan net.Conn
	done  chan struct{}
	close func()

	mu    sync.Mutex
	lines []*line
}

func newNetwork() *network {
	n := &network{calls: make(chan net.Conn), done: make(chan struct{})}
	n.close = sync.OnceFunc(func() { close(n.done) })
	return n
}

func (n *network) Accept() (net.Conn, error) {
	select {
	case c := <-n.calls:
		return c, nil
	case <-n.done:
		return nil, net.ErrClosed
	}
}

func (n *network) Close() error {
	n.close()
	return nil
}

func (n *network) Addr() net.Addr { return &net.TCPAddr{} }

func (n *network) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	near, far := net.Pipe()
	select {
	case n.calls <- far:
	case <-n.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	l := newLine(near)
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lines = append(n.lines, l)
	return l, nil
}

func (n *network) dialled() []*line {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]*line(nil), n.lines...)
}

func TestARequestIsAnsweredAfterItsConnectionWentSilent(t *testing.T) {
	const address, slow = "https://example.com", "slow"
	trusted := httptest.NewTLSServer(nil)
	trusted.Close()
	roots := x509.NewCertPool()
	roots.AddCert(trusted.Certificate())
	key := base64.StdEncoding.EncodeToString(make([]byte, ed25519.SeedSize))
	s := SignIn{Server: address, Hub: address, Token: "token"}
	requests := []struct {
		name string
		send func(context.Context) error
	}{
		{"Join", func(ctx context.Context) error { _, err := s.Join(ctx, "one", ledger.Event{}, ""); return err }},
		{"Head", func(ctx context.Context) error { _, err := s.Head(ctx, "one"); return err }},
		{"Send", func(ctx context.Context) error { _, err := s.Send(ctx, "one", 1, nil); return err }},
		{"Events", func(ctx context.Context) error { _, err := s.Events(ctx, "one", 0); return err }},
		{"Beat", func(ctx context.Context) error { _, err := s.Beat(ctx, "one", cloud.Beat{}); return err }},
		{"Hosts", func(ctx context.Context) error { _, err := s.Hosts(ctx, "one"); return err }},
		{"HandBack", func(ctx context.Context) error { _, err := s.HandBack(ctx, "one"); return err }},
		{"Order", func(ctx context.Context) error { _, err := s.Order(ctx, "one", cloud.Order{}); return err }},
		{"Query", func(ctx context.Context) error { _, err := s.Query(ctx, "one", json.RawMessage("{}")); return err }},
		{"LoginWithKey", func(ctx context.Context) error { _, err := LoginWithKey(ctx, address, key); return err }},
	}
	for _, version := range []int{2, 1} {
		for _, request := range requests {
			t.Run(fmt.Sprintf("HTTP%d/%s", version, request.name), func(t *testing.T) {
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				synctest.Test(t, func(t *testing.T) {
					n := newNetwork()
					var speaks http.Protocols
					speaks.SetHTTP1(version == 1)
					speaks.SetHTTP2(version == 2)
					server := &http.Server{
						Protocols: &speaks,
						TLSConfig: &tls.Config{Certificates: trusted.TLS.Certificates},
						ErrorLog:  log.New(io.Discard, "", 0),
						Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							if r.ProtoMajor != version {
								t.Errorf("the request came over %s", r.Proto)
							}
							if r.URL.Query().Get("factory") == slow {
								time.Sleep(55 * time.Second)
							}
							if r.URL.Query().Get("factory") == "never" {
								time.Sleep(2 * time.Minute)
							}
							var answer any
							if r.URL.Path == cloud.KeyTokenPath {
								answer = cloud.Credential{Token: "token", Hub: address}
							}
							json.NewEncoder(w).Encode(answer)
						}),
					}
					served := make(chan struct{})
					go func() {
						defer close(served)
						server.ServeTLS(n, "", "")
					}()

					before := web.Transport
					base, _ := before.(*http.Transport)
					if base == nil {
						base = http.DefaultTransport.(*http.Transport)
					}
					through := base.Clone()
					through.DialContext = n.dial
					through.Proxy = nil
					through.TLSClientConfig = &tls.Config{RootCAs: roots}
					web.Transport = through
					var asked sync.WaitGroup
					defer func() {
						asked.Wait()
						web.Transport = before
						through.CloseIdleConnections()
						for _, l := range n.dialled() {
							l.Close()
						}
						server.Close()
						<-served
					}()

					if _, err := s.Head(t.Context(), "one"); err != nil {
						t.Fatal(err)
					}
					if _, err := s.Head(t.Context(), slow); err != nil {
						t.Fatalf("an answer that takes 55 seconds is not taken: %v", err)
					}
					first := n.dialled()
					if len(first) != 1 {
						t.Fatalf("%d connections were made before the first went silent", len(first))
					}
					first[0].cut()
					for range 12 {
						if version == 2 {
							asked.Go(func() {
								ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
								defer cancel()
								s.Head(ctx, "one")
							})
						}
						time.Sleep(5 * time.Second)
					}
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					if err := request.send(ctx); err != nil {
						t.Errorf("60 seconds after the connection went silent: %v", err)
					}
					longer, end := context.WithTimeout(t.Context(), 70*time.Second)
					defer end()
					if _, err := s.Query(longer, "never", json.RawMessage("{}")); err == nil || longer.Err() != nil {
						t.Errorf("a question that is never answered ends with %v, and later than after its minute: %v", err, longer.Err())
					}
					time.Sleep(2 * time.Minute)
				})
			})
		}
	}
}
