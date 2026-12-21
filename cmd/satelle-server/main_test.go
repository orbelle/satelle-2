package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// AC3: satelle-server serve refuses to start while no owner is bound and
// either owner setting is empty. The flags are those of satelle hub serve.
func TestServeRefusesWithoutOwnerSettings(t *testing.T) {
	data := t.TempDir()
	if _, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{
		"SATELLE_SERVER_BASE_URL":           "https://hub.example",
		"SATELLE_SERVER_OIDC_ISSUER":        "https://issuer.example",
		"SATELLE_SERVER_OIDC_CLIENT_ID":     "client",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET": "secret",
		"SATELLE_SERVER_OIDC_NAMESPACE":     "ns",
		"SATELLE_SERVER_OWNER_EMAIL":        "bob@example.com",
		"SATELLE_SERVER_OWNER_PRINCIPAL":    "bob",
	}
	for _, empty := range []string{"SATELLE_SERVER_OWNER_EMAIL", "SATELLE_SERVER_OWNER_PRINCIPAL"} {
		getenv := func(k string) string {
			if k == empty {
				return ""
			}
			return settings[k]
		}
		var stderr bytes.Buffer
		err := run(context.Background(), []string{"serve", "--addr", "127.0.0.1:0", "--tls-cert", "c", "--tls-key", "k", "--data", data, "--token-files"}, environOf(settings), getenv, &stderr, &stderr)
		if err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_OWNER_EMAIL and SATELLE_SERVER_OWNER_PRINCIPAL") {
			t.Errorf("AC3: started with %s empty: %v", empty, err)
		}
	}
	var out bytes.Buffer
	for _, args := range [][]string{
		{"serve", "--data", data}, // neither TLS nor a proxy
		{"serve", "--behind-proxy", "--tls-cert", "c", "--tls-key", "k"}, // both
		{"serve", "--tls-cert", "c"},                                     // half a TLS pair
		{"serve", "extra"},
		{},
	} {
		if err := run(context.Background(), args, nil, func(string) string { return "" }, &out, &out); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	if err := run(context.Background(), []string{"version"}, nil, nil, &out, &out); err != nil || !strings.HasPrefix(out.String(), "satelle-server version ") {
		t.Errorf("version: %v %q", err, out.String())
	}
}

// AC1: on an empty volume satelle-server never asks for SATELLE_SEED_TOKEN and
// gets as far as serving (here it stops loading the missing certificate);
// with either owner setting empty it refuses to start on the empty volume.
func TestServeEmptyVolume(t *testing.T) {
	settings := map[string]string{
		"SATELLE_SERVER_BASE_URL":           "https://hub.example",
		"SATELLE_SERVER_OIDC_ISSUER":        "https://issuer.example",
		"SATELLE_SERVER_OIDC_CLIENT_ID":     "client",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET": "secret",
		"SATELLE_SERVER_OIDC_NAMESPACE":     "ns",
		"SATELLE_SERVER_OWNER_EMAIL":        "bob@example.com",
		"SATELLE_SERVER_OWNER_PRINCIPAL":    "bob",
		"SATELLE_SEED_TOKEN":                strings.Repeat("d", 64),
	}
	args := func(data string) []string {
		return []string{"serve", "--addr", "127.0.0.1:0", "--tls-cert", "missing-cert", "--tls-key", "missing-key", "--data", data}
	}
	var read []string
	getenv := func(k string) string {
		read = append(read, k)
		return settings[k]
	}
	var stderr bytes.Buffer
	data := t.TempDir()
	err := run(context.Background(), args(data), environOf(settings), getenv, &stderr, &stderr)
	if err == nil || !strings.Contains(err.Error(), "missing-cert") {
		t.Fatalf("AC1: serve on an empty volume stopped before serving: %v\n%s", err, stderr.String())
	}
	if slices.Contains(read, "SATELLE_SEED_TOKEN") {
		t.Error("AC1: satelle-server read SATELLE_SEED_TOKEN")
	}
	if !strings.Contains(stderr.String(), "empty volume awaiting its owner") {
		t.Errorf("AC1: no awaiting-owner log line:\n%s", stderr.String())
	}
	for _, empty := range []string{"SATELLE_SERVER_OWNER_EMAIL", "SATELLE_SERVER_OWNER_PRINCIPAL"} {
		getenv := func(k string) string {
			if k == empty {
				return ""
			}
			return settings[k]
		}
		err := run(context.Background(), args(t.TempDir()), environOf(settings), getenv, &stderr, &stderr)
		if err == nil || !strings.Contains(err.Error(), "an empty volume awaits its owner") {
			t.Errorf("AC1: started on an empty volume with %s empty: %v", empty, err)
		}
	}
}

// AC2, AC4: serve reads SATELLE_SERVER_DATABASE_URL and takes
// --import-auth-files, which needs it; an unreachable database is a
// startup error naming the variable, never a fallback to the files.
func TestServeDatabaseSettings(t *testing.T) {
	data := t.TempDir()
	if _, err := factory.InitOwned(data, "test", factory.Owner{Name: "bob"}); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{
		"SATELLE_SERVER_BASE_URL":           "https://hub.example",
		"SATELLE_SERVER_OIDC_ISSUER":        "https://issuer.example",
		"SATELLE_SERVER_OIDC_CLIENT_ID":     "client",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET": "secret",
		"SATELLE_SERVER_OIDC_NAMESPACE":     "ns",
		"SATELLE_SERVER_OWNER_EMAIL":        "bob@example.com",
		"SATELLE_SERVER_OWNER_PRINCIPAL":    "bob",
	}
	args := []string{"serve", "--addr", "127.0.0.1:0", "--behind-proxy", "--data", data, "--import-auth-files"}
	var stderr bytes.Buffer
	err := run(context.Background(), args, environOf(settings), func(k string) string { return settings[k] }, &stderr, &stderr)
	if err == nil || !strings.Contains(err.Error(), "--import-auth-files") || !strings.Contains(err.Error(), "SATELLE_SERVER_DATABASE_URL") {
		t.Fatalf("AC4: --import-auth-files without a database: %v", err)
	}
	settings["SATELLE_SERVER_DATABASE_URL"] = "postgres://satelle:hunter2-secret@127.0.0.1:1/satelle?connect_timeout=2"
	err = run(context.Background(), args, environOf(settings), func(k string) string { return settings[k] }, &stderr, &stderr)
	if err == nil || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_DATABASE_URL: cannot connect to Postgres") {
		t.Fatalf("AC2: an unreachable database: %v", err)
	}
	if strings.Contains(err.Error()+stderr.String(), "hunter2-secret") {
		t.Fatalf("AC6: the password leaked: %v\n%s", err, stderr.String())
	}
}

func environOf(settings map[string]string) []string {
	var environ []string
	for k, v := range settings {
		environ = append(environ, k+"="+v)
	}
	slices.Sort(environ)
	return environ
}

func serverSettings() map[string]string {
	return map[string]string{
		"SATELLE_SERVER_BASE_URL":           "https://hub.example",
		"SATELLE_SERVER_OIDC_ISSUER":        "https://issuer.example",
		"SATELLE_SERVER_OIDC_CLIENT_ID":     "client",
		"SATELLE_SERVER_OIDC_CLIENT_SECRET": "secret",
		"SATELLE_SERVER_OIDC_NAMESPACE":     "ns",
		"SATELLE_SERVER_OWNER_EMAIL":        "bob@example.com",
		"SATELLE_SERVER_OWNER_PRINCIPAL":    "bob",
	}
}

func TestAC1VersionAndUsageNameSatelleServer(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"version"}, nil, nil, &out, &out); err != nil || out.String() != versionLine(Version, commit())+"\n" {
		t.Errorf("AC1: version printed %q (%v)", out.String(), err)
	}
	for _, args := range [][]string{{}, {"help"}, {"serve", "extra"}} {
		err := run(context.Background(), args, nil, func(string) string { return "" }, &out, &out)
		if err == nil {
			t.Fatalf("AC1: %q gave no usage", args)
		}
		usage := err.Error()
		if !strings.HasPrefix(usage, "usage: satelle-server serve ") || !strings.Contains(usage, "| satelle-server version") {
			t.Errorf("AC1: usage does not name satelle-server:\n%s", usage)
		}
		for name := range serverSettings() {
			if !strings.Contains(usage, name) {
				t.Errorf("AC1: usage does not list %s:\n%s", name, usage)
			}
		}
		if strings.Contains(usage, "SATELLE_DEV_") || strings.Contains(usage, "satelle-dev") {
			t.Errorf("AC1: usage still names satelle-dev:\n%s", usage)
		}
	}
}

func TestAC2ServeStartsOnServerSettingsAndRefusesRetiredOnes(t *testing.T) {
	args := func(data string) []string {
		return []string{"serve", "--addr", "127.0.0.1:0", "--tls-cert", "missing-cert", "--tls-key", "missing-key", "--data", data}
	}
	settings := serverSettings()
	var stderr bytes.Buffer
	err := run(context.Background(), args(t.TempDir()), environOf(settings), func(k string) string { return settings[k] }, &stderr, &stderr)
	if err == nil || !strings.Contains(err.Error(), "missing-cert") {
		t.Fatalf("AC2: serve on SATELLE_SERVER_* stopped before serving: %v\n%s", err, stderr.String())
	}

	retiredOnly := map[string]string{}
	for k, v := range settings {
		retiredOnly["SATELLE_DEV_"+strings.TrimPrefix(k, "SATELLE_SERVER_")] = v
	}
	alongside := serverSettings()
	alongside["SATELLE_DEV_OIDC_CLIENT_SECRET"] = "old-secret"
	unknown := serverSettings()
	unknown["SATELLE_DEV_ANYTHING"] = "x"
	for name, c := range map[string]struct {
		env  map[string]string
		want []string
	}{
		"alone":     {retiredOnly, []string{"SATELLE_DEV_BASE_URL is retired: set SATELLE_SERVER_BASE_URL instead", "SATELLE_DEV_OWNER_PRINCIPAL is retired: set SATELLE_SERVER_OWNER_PRINCIPAL instead"}},
		"alongside": {alongside, []string{"SATELLE_DEV_OIDC_CLIENT_SECRET is retired: set SATELLE_SERVER_OIDC_CLIENT_SECRET instead"}},
		"any":       {unknown, []string{"SATELLE_DEV_ANYTHING is retired: set SATELLE_SERVER_ANYTHING instead"}},
	} {
		stderr.Reset()
		env := c.env
		err := run(context.Background(), args(t.TempDir()), environOf(env), func(k string) string { return env[k] }, &stderr, &stderr)
		if err == nil {
			t.Fatalf("AC2 %s: started with a SATELLE_DEV_* variable set", name)
		}
		for _, want := range c.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("AC2 %s: error %q does not say %q", name, err, want)
			}
		}
		if strings.Contains(err.Error(), "missing-cert") || strings.Contains(stderr.String(), "awaiting its owner") {
			t.Errorf("AC2 %s: got past configuration with a retired setting: %v\n%s", name, err, stderr.String())
		}
		if strings.Contains(err.Error(), "old-secret") || strings.Contains(err.Error(), "=") {
			t.Errorf("AC2 %s: the error carries a setting's value: %v", name, err)
		}
	}
}

func TestHelpSaysStoriesAreRaisedFromTheTerminalOrMCPAC4(t *testing.T) {
	var out bytes.Buffer
	err := run(context.Background(), []string{"help"}, nil, func(string) string { return "" }, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "Stories are raised from the terminal (satelle story new, over /v1) or through MCP (create_story)") {
		t.Errorf("AC4: the help text does not say stories are raised from the terminal or through MCP: %v", err)
	}
}

func TestTheStampedCommitIsTheServersCommitAC1AC3(t *testing.T) {
	before := Commit
	t.Cleanup(func() { Commit = before })
	Commit = "d542f57c0ffee0123456789abcdef0123456789a"
	if got := commit(); got != Commit {
		t.Errorf("AC1: the server's commit is %q, not the stamped %q", got, Commit)
	}
}

func TestAC3VersionNamesTheCommitWhenOneWasGiven(t *testing.T) {
	const sha = "d542f57c0ffee0123456789abcdef0123456789a"
	for _, c := range []struct{ version, commit, want string }{
		{"2.2.0-dev", sha, "satelle-server version 2.2.0-dev commit " + sha},
		{"2.2.0-dev", "", "satelle-server version 2.2.0-dev"},
		{"2.2.107", sha, "satelle-server version 2.2.107 commit " + sha},
	} {
		if got := versionLine(c.version, c.commit); got != c.want {
			t.Errorf("AC3: version %q commit %q prints %q, want %q", c.version, c.commit, got, c.want)
		}
	}
}

func TestServeOpensMetricsOnlyOnAPrivateAddressAC2(t *testing.T) {
	settings := serverSettings()
	getenv := func(k string) string { return settings[k] }
	serve := func(metricsAddr string) (string, error) {
		var stderr bytes.Buffer
		err := run(context.Background(), []string{"serve", "--addr", "127.0.0.1:0", "--tls-cert", "missing-cert", "--tls-key", "missing-key",
			"--data", t.TempDir(), "--metrics-addr", metricsAddr}, environOf(settings), getenv, &stderr, &stderr)
		return stderr.String(), err
	}
	if out, err := serve("127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "missing-cert") || !strings.Contains(out, "metrics listening on 127.0.0.1:") {
		t.Errorf("AC2: a loopback metrics address: %v\n%s", err, out)
	}
	if out, err := serve("0.0.0.0:9091"); err == nil || !strings.Contains(err.Error(), "--metrics-addr") || strings.Contains(out, "metrics listening") {
		t.Errorf("AC2: a wildcard metrics address: %v\n%s", err, out)
	}
}

// ledger-rejoin takes its database from SATELLE_SERVER_DATABASE_URL and
// refuses without it; its work is tested in server/ledgerpg.
func TestLedgerRejoinNeedsTheDatabaseURL(t *testing.T) {
	var out bytes.Buffer
	err := run(context.Background(), []string{"ledger-rejoin"}, nil, func(string) string { return "" }, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "SATELLE_SERVER_DATABASE_URL") {
		t.Fatalf("ledger-rejoin without a database URL: %v", err)
	}
	if err := run(context.Background(), []string{"ledger-rejoin", "extra"}, nil, func(string) string { return "" }, &out, &out); err == nil || !strings.HasPrefix(err.Error(), "usage:") {
		t.Fatalf("ledger-rejoin with an argument: %v", err)
	}
}
