package main

import (
	"bytes"
	"io"
	"log"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func opened(t *testing.T) error {
	t.Helper()
	work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-hub"), Log: log.New(io.Discard, "", 0)})
	if err == nil {
		work.Close()
	}
	return err
}

func TestAC1AC2TheHubTakesTwoSettingsAndMigrateMakesWhatItNeeds(t *testing.T) {
	d := cloudtest.Empty(t)
	named := regexp.MustCompile(`SATELLE_\w+`).FindAllString(usage, -1)
	if slices.Sort(named); !slices.Equal(slices.Compact(named), []string{"SATELLE_HUB_BASE_URL", "SATELLE_HUB_DATABASE_URL"}) {
		t.Errorf("AC1: the usage names %v", named)
	}
	t.Setenv("SATELLE_HUB_BASE_URL", "")
	t.Setenv("SATELLE_HUB_DATABASE_URL", "")
	if err := opened(t); err == nil || err.Error() != "SATELLE_HUB_BASE_URL is not set" {
		t.Errorf("AC1: with nothing set: %v", err)
	}
	t.Setenv("SATELLE_HUB_BASE_URL", "https://hub.example")
	if err := opened(t); err == nil || err.Error() != "SATELLE_HUB_DATABASE_URL is not set" {
		t.Errorf("AC1: with no database: %v", err)
	}
	t.Setenv("SATELLE_HUB_DATABASE_URL", d.Hub)
	if err := opened(t); err == nil || !strings.Contains(err.Error(), "run satelle-hub migrate") {
		t.Errorf("AC2: on a database with no schema: %v", err)
	}
	var out bytes.Buffer
	args := []string{"--server-role", d.ServerRole, "--hub-role", d.HubRole}
	if err := migrate(t.Context(), args, &out); err == nil {
		t.Error("AC2: the hub's own role made the schema")
	}
	t.Setenv("SATELLE_HUB_DATABASE_URL", d.Owner)
	for range 2 {
		if err := migrate(t.Context(), args, &out); err != nil || !strings.Contains(out.String(), "the schema cloud is at version") {
			t.Errorf("AC2: migrate: %v %s", err, out.String())
		}
	}
	if err := migrate(t.Context(), nil, &out); err == nil || !strings.HasPrefix(err.Error(), "usage: ") {
		t.Errorf("AC2: migrate with no roles: %v", err)
	}
	out.Reset()
	if err := schema(t.Context(), nil, &out); err != nil || out.String() != strconv.Itoa(len(store.Schema))+"\n" {
		t.Errorf("AC3 of the schema: schema says %q, %v", out.String(), err)
	}
	if err := schema(t.Context(), []string{"more"}, &out); err == nil || !strings.HasPrefix(err.Error(), "usage: ") {
		t.Errorf("AC3 of the schema: schema with an argument: %v", err)
	}
	t.Setenv("SATELLE_HUB_DATABASE_URL", d.Hub)
	if err := opened(t); err != nil {
		t.Errorf("AC1: with both settings: %v", err)
	}
}
