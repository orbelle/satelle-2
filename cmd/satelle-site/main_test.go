package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestServeAnswersEveryPage is AC1: satelle-site serve listens on its own
// net/http listener and answers /, /product, /docs, /docs/<topic> and
// GET /healthz with 200, then stops cleanly when its context ends.
func TestServeAnswersEveryPage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	getenv := func(k string) string {
		if k == "SATELLE_SITE_SERVER_URL" {
			return "http://127.0.0.1:27652/"
		}
		return ""
	}
	ready := make(chan string, 1)
	done := make(chan error, 1)
	var stderr bytes.Buffer
	go func() {
		done <- run(ctx, []string{"serve", "--addr", "127.0.0.1:0"}, getenv, io.Discard, &stderr, ready)
	}()
	var addr string
	select {
	case addr = <-ready:
	case err := <-done:
		t.Fatalf("AC1: serve stopped: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("AC1: serve did not listen")
	}
	for _, p := range []string{"/", "/product", "/docs", "/docs/start", "/docs/commands", "/healthz"} {
		resp, err := http.Get("http://" + addr + p)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("AC1: GET %s = %d", p, resp.StatusCode)
		}
		if p == "/" && !strings.Contains(string(body), `href="http://127.0.0.1:27652/sign-in"`) {
			t.Errorf("AC2: the trailing / was not stripped from the server's origin:\n%s", body)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("AC1: serve after shutdown: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("AC1: serve did not stop")
	}
}

// TestServeRefusesABadServerURL is AC2: a missing SATELLE_SITE_SERVER_URL,
// or one with userinfo, a path, a query or a fragment (or plain HTTP to a
// host that is not a loopback IP), stops satelle-site before it listens,
// naming the setting.
func TestServeRefusesABadServerURL(t *testing.T) {
	for name, raw := range map[string]string{
		"missing":   "",
		"userinfo":  "https://user:pw@app.satelle.dev",
		"path":      "https://app.satelle.dev/v1",
		"query":     "https://app.satelle.dev?next=/",
		"fragment":  "https://app.satelle.dev#x",
		"plainhttp": "http://app.satelle.dev",
	} {
		getenv := func(k string) string {
			if k == "SATELLE_SITE_SERVER_URL" {
				return raw
			}
			return ""
		}
		ready := make(chan string, 1)
		err := run(context.Background(), []string{"serve", "--addr", "127.0.0.1:0"}, getenv, io.Discard, io.Discard, ready)
		if err == nil || !strings.Contains(err.Error(), "SATELLE_SITE_SERVER_URL") {
			t.Errorf("AC2: %s: started or did not name the setting: %v", name, err)
		}
		if len(ready) != 0 {
			t.Errorf("AC2: %s: listened before refusing", name)
		}
	}
}

// TestVersionAndUsage is AC9: satelle-site prints its own version stamp
// (main.Version, from satelle-site.version), and refuses unknown commands.
func TestVersionAndUsage(t *testing.T) {
	old, oldCommit := Version, Commit
	Version, Commit = "1.2.3", "abc123"
	defer func() { Version, Commit = old, oldCommit }()
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, func(string) string { return "" }, &out, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "satelle-site 1.2.3 commit abc123\n" {
		t.Errorf("AC9: version printed %q", got)
	}
	for _, args := range [][]string{{}, {"nope"}, {"serve", "extra"}, {"serve", "--bogus"}} {
		if err := run(context.Background(), args, func(string) string { return "https://app.satelle.dev" }, io.Discard, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
