package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server"
)

type listeningWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	listening chan struct{}
	once      sync.Once
}

func (w *listeningWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if bytes.Contains(w.buf.Bytes(), []byte("hub listening on")) {
		w.once.Do(func() { close(w.listening) })
	}
	return len(p), nil
}

func TestAC1AC2HealthzBehindTheProxyIsTheServersOwnCheck(t *testing.T) {
	settings := statelessSettings(t)
	settings[server.MachineSetting] = "e784079b449483"
	getenv := func(k string) string { return settings[k] }
	addr := serveOnAFreePort(t, func(ctx context.Context, addr string, stderr *listeningWriter) error {
		return run(ctx, []string{"serve", "--addr", addr, "--behind-proxy"}, environOf(settings), getenv, stderr, stderr)
	})
	resp, err := http.Get("http://" + addr + server.HealthzPath)
	if err != nil {
		t.Fatalf("AC1: satelle-server did not answer on %s: %v", addr, err)
	}
	defer resp.Body.Close()
	var h server.Healthz
	decodeErr := json.NewDecoder(resp.Body).Decode(&h)
	if resp.StatusCode != 200 || decodeErr != nil || h.Name != "satelle-server" || h.Commands != hub.CommandSet || h.Machine != "e784079b449483" || h.Version != Version {
		t.Fatalf("AC1, AC2: /healthz behind the proxy = %s %+v %v", resp.Status, h, decodeErr)
	}
}

func serveOnAFreePort(t *testing.T, serve func(ctx context.Context, addr string, stderr *listeningWriter) error) string {
	t.Helper()
	for attempt := 1; ; attempt++ {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		stderr := &listeningWriter{listening: make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- serve(ctx, addr, stderr) }()
		select {
		case <-stderr.listening:
			t.Cleanup(func() {
				cancel()
				<-done
			})
			return addr
		case err := <-done:
			cancel()
			if attempt == 5 {
				t.Fatalf("satelle-server did not listen on a free port after %d attempts: %v", attempt, err)
			}
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatalf("satelle-server did not listen on %s within 10s", addr)
		}
	}
}
