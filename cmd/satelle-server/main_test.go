package main

import (
	"io"
	"log"
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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

func TestAC1TheServerTakesTheseSettingsAndNamesTheOneThatIsMissing(t *testing.T) {
	d := cloudtest.Empty(t)
	settings := map[string]string{
		"SATELLE_SERVER_BASE_URL": "https://server.example", "SATELLE_SERVER_HUB_URL": "https://hub.example", "SATELLE_SERVER_SITE_URL": "https://site.example",
		"SATELLE_SERVER_OIDC_ISSUER": "https://issuer.example", "SATELLE_SERVER_OIDC_CLIENT_ID": "id", "SATELLE_SERVER_OIDC_CLIENT_SECRET": "a-secret-value",
		"SATELLE_SERVER_OIDC_NAMESPACE": "ns", "SATELLE_SERVER_OWNER_EMAIL": "ann@example.com", "SATELLE_SERVER_OWNER_PRINCIPAL": "ann", "SATELLE_SERVER_DATABASE_URL": d.Server,
	}
	for name, value := range settings {
		t.Setenv(name, value)
	}
	if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), "SATELLE_SERVER_DATABASE_URL: ") || !strings.Contains(err.Error(), "run satelle-hub migrate") {
		t.Errorf("AC2: the server on a database with no schema: %v", err)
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
	for _, name := range []string{"SATELLE_SERVER_BASE_URL", "SATELLE_SERVER_HUB_URL", "SATELLE_SERVER_SITE_URL"} {
		os.Setenv(name, "http://server.example")
		if err := opened(t); err == nil || !strings.HasPrefix(err.Error(), name+": it must be https") {
			t.Errorf("AC1: %s with no TLS: %v", name, err)
		}
		os.Setenv(name, settings[name])
	}
	for _, address := range []string{"postgres://u:a-password-1@127.0.0.1:1/d", "postgres://u:a-password-1@127.0.0.1:port/d"} {
		os.Setenv("SATELLE_SERVER_DATABASE_URL", address)
		if err := opened(t); err == nil || strings.Contains(err.Error(), "a-password-1") {
			t.Errorf("AC8: a database that is not there: %v", err)
		}
	}
}
