package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func hubSettings() map[string]string {
	return map[string]string{"SATELLE_SERVER_BASE_URL": "https://server.example"}
}

func environOf(settings map[string]string) []string {
	var out []string
	for k, v := range settings {
		out = append(out, k+"="+v)
	}
	return out
}

func TestAC1VersionAndUsageNameSatelleHub(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, nil, nil, &out, &out); err != nil || !strings.HasPrefix(out.String(), "satelle-hub version ") {
		t.Errorf("AC1: satelle-hub version: %v %q", err, out.String())
	}
	err := run(context.Background(), nil, nil, nil, &out, &out)
	if err == nil {
		t.Fatal("AC1: satelle-hub with no command ran")
	}
	for _, want := range []string{"usage: satelle-hub serve", "/v1", "/healthz", "/v1/info", "SATELLE_SERVER_BASE_URL", "SATELLE_SERVER_DATABASE_URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("AC1: usage lacks %q:\n%s", want, err)
		}
	}
	for _, sign := range []string{"OIDC", "OWNER", "--import-auth-files", "MCP"} {
		if strings.Contains(err.Error(), sign) {
			t.Errorf("AC1: satelle-hub's usage names %s, which belongs to satelle-server:\n%s", sign, err)
		}
	}
}

func TestAC3VersionLineNamesTheCommit(t *testing.T) {
	if got := versionLine("2.2.7", "abc1234"); got != "satelle-hub version 2.2.7 commit abc1234" {
		t.Errorf("AC3: %q", got)
	}
	if got := versionLine("2.2.0-dev", ""); got != "satelle-hub version 2.2.0-dev" {
		t.Errorf("AC3: %q", got)
	}
}

func TestAC1ServeNeedsNoSignInSettings(t *testing.T) {
	data := t.TempDir()
	if _, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	settings := hubSettings()
	var stderr bytes.Buffer
	args := []string{"serve", "--addr", "127.0.0.1:0", "--tls-cert", "missing-cert", "--tls-key", "missing-key", "--data", data}
	err := run(context.Background(), args, environOf(settings), func(k string) string { return settings[k] }, &stderr, &stderr)
	if err == nil || !strings.Contains(err.Error(), "missing-cert") {
		t.Fatalf("AC1: satelle-hub stopped before serving with only SATELLE_SERVER_BASE_URL set: %v\n%s", err, stderr.String())
	}
	err = run(context.Background(), args, environOf(settings), func(string) string { return "" }, &stderr, &stderr)
	if err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_BASE_URL") {
		t.Errorf("AC1: satelle-hub started without satelle-server's origin: %v", err)
	}
	retired := map[string]string{"SATELLE_DEV_BASE_URL": "https://server.example"}
	err = run(context.Background(), args, environOf(retired), func(k string) string { return settings[k] }, &stderr, &stderr)
	if err == nil || !strings.Contains(err.Error(), "SATELLE_DEV_BASE_URL is retired") {
		t.Errorf("AC1: satelle-hub accepted a retired setting: %v", err)
	}
	for _, args := range [][]string{
		{"serve", "--data", data},
		{"serve", "--behind-proxy", "--tls-cert", "c", "--tls-key", "k"},
		{"serve", "--import-auth-files", "--behind-proxy"},
		{"serve", "extra"},
	} {
		if err := run(context.Background(), args, nil, func(string) string { return "" }, &stderr, &stderr); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
