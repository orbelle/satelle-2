package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/server"
)

func TestAC1AC2HealthzBehindTheProxyIsTheServersOwnCheck(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	settings := serverSettings()
	settings[server.MachineSetting] = "e784079b449483"
	getenv := func(k string) string { return settings[k] }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "--addr", addr, "--behind-proxy", "--data", t.TempDir()}, environOf(settings), getenv, io.Discard, io.Discard)
	}()
	defer func() {
		cancel()
		<-done
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + server.HealthzPath)
		if err == nil {
			var h server.Healthz
			decodeErr := json.NewDecoder(resp.Body).Decode(&h)
			resp.Body.Close()
			if resp.StatusCode != 200 || decodeErr != nil || h.Name != "satelle-server" || h.Commands != hub.CommandSet || h.Machine != "e784079b449483" || h.Version != Version {
				t.Fatalf("AC1, AC2: /healthz behind the proxy = %s %+v %v", resp.Status, h, decodeErr)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("AC1: satelle-server did not answer on %s: %v", addr, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
