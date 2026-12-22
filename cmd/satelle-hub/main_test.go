package main

import (
	"io"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestAC1AC3TheHubTakesTwoSettingsAndStartsBeforeItsDatabaseIsReady(t *testing.T) {
	d := cloudtest.Empty(t)
	s := &service.Service{Report: service.NewReport("satelle-hub"), Log: log.New(io.Discard, "", 0)}
	named := regexp.MustCompile(`SATELLE_\w+`).FindAllString(usage, -1)
	if slices.Sort(named); !slices.Equal(slices.Compact(named), []string{"SATELLE_HUB_BASE_URL", "SATELLE_HUB_DATABASE_URL"}) || strings.Contains(usage, "migrate") {
		t.Errorf("AC1: the usage names %v", named)
	}
	t.Setenv("SATELLE_HUB_BASE_URL", "")
	t.Setenv("SATELLE_HUB_DATABASE_URL", "")
	if _, err := open(t.Context(), s); err == nil || err.Error() != "SATELLE_HUB_BASE_URL is not set" {
		t.Errorf("AC1: with nothing set: %v", err)
	}
	t.Setenv("SATELLE_HUB_BASE_URL", "https://hub.example")
	if _, err := open(t.Context(), s); err == nil || err.Error() != "SATELLE_HUB_DATABASE_URL is not set" {
		t.Errorf("AC1: with no database: %v", err)
	}
	t.Setenv("SATELLE_HUB_DATABASE_URL", "nothing")
	if _, err := open(t.Context(), s); err == nil {
		t.Error("AC1: the hub took what is not an address")
	}
	for _, address := range []string{d.Hub, d.Server} {
		t.Setenv("SATELLE_HUB_DATABASE_URL", address)
		work, err := open(t.Context(), s)
		if err != nil {
			t.Fatalf("AC3: before the database is ready: %v", err)
		}
		defer work.Close()
		if _, err := work.Known(t.Context()); err == nil {
			t.Error("AC3: the hub says that a database with no schema is ready")
		}
		defer func() {
			if _, err := work.Known(t.Context()); err != nil {
				t.Errorf("AC3: once the server has started: %v", err)
			}
		}()
	}
	d.Open(t, cloudtest.Ann, s.Log).Close()
}
