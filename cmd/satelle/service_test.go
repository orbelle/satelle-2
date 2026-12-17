package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AC10: golden files cover the unit text install writes.
func TestServiceUnitGolden(t *testing.T) {
	for _, c := range []struct {
		golden string
		spec   serviceSpec
	}{
		{"acme.service", serviceSpec{Name: "acme", Checkout: "/srv/factories/acme", Bin: "/opt/satelle/bin/satelle", EnvFile: "/home/owner/.config/satelle/service/acme.env"}},
		// Specifiers, variable expansion and spaces are escaped.
		{"escaped.service", serviceSpec{Name: "my.factory_2", Checkout: "/srv/my factory/100%", Bin: `/opt/sa$telle "x"/satelle`, EnvFile: "/home/owner/.config/satelle/service/my.factory_2.env"}},
		{"guarded.service", serviceSpec{Name: "acme", Checkout: "/srv/factories/acme", Bin: "/opt/satelle/bin/satelle", EnvFile: "/home/owner/.config/satelle/service/acme.env", Guard: "/opt/satelle/bin/satelle-upgrade-guard"}},
	} {
		got := renderUnit(c.spec)
		path := filepath.Join("testdata", "service", c.golden)
		if os.Getenv("SATELLE_UPDATE_GOLDEN") != "" {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s:\n--- got\n%s\n--- want\n%s", c.golden, got, want)
		}
		u := parseUnit(path, got)
		if u.Checkout != c.spec.Checkout || u.Bin != c.spec.Bin || u.EnvFile != c.spec.EnvFile || u.ExecArg != "serve" {
			t.Errorf("%s reads back as %+v, want %+v", c.golden, u, c.spec)
		}
	}
}

// AC1: the unit holds the settings the story names.
func TestServiceUnitSettings(t *testing.T) {
	got := renderUnit(serviceSpec{Name: "acme", Checkout: "/c", Bin: "/b/satelle", EnvFile: "/e"})
	for _, want := range []string{"WorkingDirectory=/c\n", "ExecStart=/b/satelle serve\n", "Restart=always\n", "RestartSec=5\n", "KillMode=process\n", "TimeoutStopSec=60\n", "WantedBy=default.target\n", "EnvironmentFile=/e\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("unit lacks %q", want)
		}
	}
}

// AC2: a name that cannot name a unit is refused, naming the characters.
func TestServiceNameValidation(t *testing.T) {
	for _, ok := range []string{"acme", "satelle-2-factory", "a.b_c"} {
		if err := validServiceName(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "my factory", "a@b", "a/b", "a:b", `a\b`, "é"} {
		err := validServiceName(bad)
		if err == nil || !strings.Contains(err.Error(), serviceNameChars) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// AC4: env values are written as systemd's EnvironmentFile reads them.
func TestServiceEnvQuoting(t *testing.T) {
	env := map[string]string{"PATH": "/usr/bin:/bin", "TOKEN": `a b"$c\` + "`"}
	got, err := renderEnv([]string{"PATH", "TOKEN"}, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if want := "PATH=/usr/bin:/bin\nTOKEN=\"a b\\\"\\$c\\\\\\`\"\n"; got != want {
		t.Fatalf("env file %q, want %q", got, want)
	}
	if _, err := renderEnv([]string{"MISSING"}, func(string) (string, bool) { return "", false }); err == nil || !strings.Contains(err.Error(), "MISSING") {
		t.Fatalf("unset variable: %v", err)
	}
}
