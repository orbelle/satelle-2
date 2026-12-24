package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func opened(t *testing.T) error {
	t.Helper()
	work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-server"), Log: log.New(io.Discard, "", 0)})
	if err == nil {
		work.Close()
	}
	return err
}

func configured(t *testing.T, d cloudtest.Database) map[string]string {
	t.Helper()
	settings := map[string]string{
		"SATELLE_SERVER_BASE_URL":    "https://server.example",
		"SATELLE_SERVER_OIDC_ISSUER": "https://issuer.example", "SATELLE_SERVER_OIDC_CLIENT_ID": "id", "SATELLE_SERVER_OIDC_CLIENT_SECRET": "a-secret-value",
		"SATELLE_SERVER_OIDC_NAMESPACE": "ns", "SATELLE_SERVER_OWNER_EMAIL": "ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL": "ann", "SATELLE_SERVER_DATABASE_URL": d.Server,
	}
	t.Setenv("SATELLE_SERVER_HUB_URL", "")
	for name, value := range settings {
		t.Setenv(name, value)
	}
	return settings
}

func TestAC1TheServerTakesTheseSettingsAndNamesTheOneThatIsMissing(t *testing.T) {
	d := cloudtest.Empty(t)
	if !strings.HasPrefix(usage, "usage: satelle-server serve ") {
		t.Errorf("AC1: the usage begins with %.40q", usage)
	}
	settings := configured(t, d)
	for _, name := range []string{"SATELLE_SERVER_HUB_URL", "SATELLE_SERVER_HUB_LOGIN", "SATELLE_SERVER_HUB_PASSWORD"} {
		t.Setenv(name, "")
		if !strings.Contains(usage, name+" ") {
			t.Errorf("AC2: the usage does not name %s", name)
		}
	}
	if err := opened(t); err != nil {
		t.Errorf("AC1: the server on an empty database: %v", err)
	}
	os.Setenv("SATELLE_SERVER_HUB_LOGIN", d.HubRole)
	if err := opened(t); err == nil || err.Error() != "SATELLE_SERVER_HUB_PASSWORD is not set" {
		t.Errorf("AC2: a login with no password: %v", err)
	}
	os.Setenv("SATELLE_SERVER_HUB_PASSWORD", "pässword")
	if err := opened(t); err == nil || strings.Contains(err.Error(), "pässword") || !strings.Contains(err.Error(), "printable ASCII") {
		t.Errorf("AC2: a password that cannot be sent: %v", err)
	}
	os.Setenv("SATELLE_SERVER_HUB_PASSWORD", cloudtest.Password)
	if err := opened(t); err != nil {
		t.Errorf("AC2: with the login of the hub: %v", err)
	}
	cloudtest.Exec(t, d.Hub, "SELECT * FROM cloud.version")
	if !strings.Contains(usage, "SATELLE_SERVER_KEPT_MB ") || !strings.Contains(usage, fmt.Sprintf(" %d when it is not set", pages.Kept>>20)) {
		t.Error("AC6: the usage does not name SATELLE_SERVER_KEPT_MB and its default")
	}
	for _, value := range []string{"0", "-1", "much", "64", ""} {
		t.Setenv("SATELLE_SERVER_KEPT_MB", value)
		if err := opened(t); (value == "64" || value == "") != (err == nil) || err != nil && !strings.HasPrefix(err.Error(), "SATELLE_SERVER_KEPT_MB is not a number of MB") {
			t.Errorf("AC6: %q MB: %v", value, err)
		}
	}
	for name, value := range settings {
		os.Setenv(name, "")
		if err := opened(t); err == nil || err.Error() != name+" is not set" {
			t.Errorf("AC1: without %s: %v", name, err)
		}
		os.Setenv(name, value)
		if !strings.Contains(usage, name+" ") {
			t.Errorf("AC1: the usage does not name %s", name)
		}
	}
	for _, name := range []string{"SATELLE_SERVER_BASE_URL", "SATELLE_SERVER_HUB_URL"} {
		os.Setenv(name, "http://server.example")
		if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), name+": it must be https") {
			t.Errorf("AC1: %s with no TLS: %v", name, err)
		}
		os.Setenv(name, settings[name])
	}
	for _, address := range []string{"postgres://u:a-password-1@127.0.0.1:1/d", "postgres://u:a-password-1@127.0.0.1:port/d"} {
		os.Setenv("SATELLE_SERVER_DATABASE_URL", address)
		if err := opened(t); err == nil || strings.Contains(err.Error(), "a-password-1") || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_DATABASE_URL: the check that the database can be reached failed") {
			t.Errorf("AC8: a database that is not there: %v", err)
		}
	}
}

func TestAServerThatStillHasTheSiteSettingStartsAC9(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	for _, value := range []string{"", "https://site.example", "http://site.example", "not an address"} {
		t.Setenv("SATELLE_SERVER_SITE_URL", value)
		if err := opened(t); err != nil {
			t.Errorf("AC9: with the setting %q: %v", value, err)
		}
	}
	if strings.Contains(usage, "SITE_URL") {
		t.Errorf("AC9: the usage names the setting:\n%s", usage)
	}
}

func TestTheServerTakesAllKeysOfSlackOrNone(t *testing.T) {
	configured(t, cloudtest.Empty(t))
	keys := []string{"SATELLE_SERVER_SLACK_CLIENT_ID", "SATELLE_SERVER_SLACK_CLIENT_SECRET", "SATELLE_SERVER_SLACK_SIGNING_SECRET"}
	t.Setenv("SATELLE_SERVER_SLACK_URL", "")
	for _, name := range keys {
		t.Setenv(name, "")
	}
	if err := opened(t); err != nil {
		t.Errorf("with none of them: %v", err)
	}
	for _, name := range keys {
		os.Setenv(name, "a-secret-value")
	}
	if err := opened(t); err != nil {
		t.Errorf("with all of them: %v", err)
	}
	for _, name := range keys {
		os.Setenv(name, "")
		if err := opened(t); err == nil || err.Error() != name+" is not set" {
			t.Errorf("without %s: %v", name, err)
		}
		os.Setenv(name, "a-secret-value")
		if !strings.Contains(usage, name+" ") {
			t.Errorf("the usage does not name %s", name)
		}
	}
	os.Setenv("SATELLE_SERVER_SLACK_URL", "http://slack.example")
	if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_SLACK_URL: it must be https") {
		t.Errorf("an address of Slack with no TLS: %v", err)
	}
}

func TestAC3SatelleServerTakesTheDatabaseURLOnlyFromItsEnvironment(t *testing.T) {
	program := filepath.Join(t.TempDir(), "satelle-server")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, flag := range []string{"--database-url", "--database", "--db"} {
		out, err := exec.Command(program, "serve", flag, "postgres://satelle:fixture-secret@127.0.0.1:1/satelle").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "usage") || strings.Contains(string(out), "fixture-secret") {
			t.Errorf("AC3: satelle-server serve %s: %v\n%s", flag, err, out)
		}
	}
}
