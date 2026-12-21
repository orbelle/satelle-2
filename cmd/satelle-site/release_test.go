package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/site"
)

func TestReleaseAC2AC5ServeHealthzNamesTheStampedVersionCommitAndMachine(t *testing.T) {
	old, oldCommit := Version, Commit
	Version, Commit = "2.2.7", "c0ffee1234567890c0ffee1234567890c0ffee12"
	defer func() { Version, Commit = old, oldCommit }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := map[string]string{site.ServerSetting: "https://app.satelle.dev", site.MachineSetting: "148e0d4a"}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "--addr", "127.0.0.1:0"}, func(k string) string { return env[k] }, io.Discard, io.Discard, ready)
	}()
	var addr string
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatalf("serve stopped: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not listen")
	}
	resp, err := http.Get("http://" + addr + site.HealthzPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got site.Healthz
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != 200 {
		t.Fatalf("AC2: /healthz = %d: %v", resp.StatusCode, err)
	}
	if got.Commit != Commit || got.Machine != "148e0d4a" {
		t.Errorf("AC2: /healthz names commit %q on machine %q, want %q on 148e0d4a", got.Commit, got.Machine, Commit)
	}
	if got.Version != "2.2.7" {
		t.Errorf("AC5: /healthz names version %q, not the release's 2.2.7", got.Version)
	}
	cancel()
	<-done
}
