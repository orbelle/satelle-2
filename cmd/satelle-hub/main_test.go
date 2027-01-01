package main

import (
	"io"
	"log"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blobtest"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/internal/pgtest"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestTheHubWorksWithoutFilesUntilItsSettingsAreThere(t *testing.T) {
	d := cloudtest.Empty(t)
	server := d.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	defer server.Close()
	token := cloudtest.Token(t, server, cloudtest.AccountOf(t, server, cloudtest.Ann))
	held := blobtest.New(t)
	settings := map[string]string{"SATELLE_HUB_ATTACHMENTS_BUCKET": held.Bucket, "SATELLE_HUB_ATTACHMENTS_ENDPOINT": held.Endpoint,
		"SATELLE_HUB_ATTACHMENTS_ACCESS_KEY_ID": held.KeyID, "SATELLE_HUB_ATTACHMENTS_SECRET_ACCESS_KEY": held.Secret}
	t.Setenv("SATELLE_HUB_BASE_URL", "https://hub.example")
	t.Setenv("SATELLE_HUB_DATABASE_URL", d.Hub)
	works := func(files bool, missing string) {
		t.Helper()
		var logged cloudtest.Log
		work, err := open(t.Context(), &service.Service{Report: service.NewReport("satelle-hub"), Log: log.New(&logged, "", 0)})
		if err != nil {
			t.Fatal(err)
		}
		defer work.Close()
		hub := httptest.NewServer(work.Handler)
		defer hub.Close()
		machine := client.SignIn{Server: "https://server.example", Hub: hub.URL, Token: token}
		if _, err := machine.Join(t.Context(), "trial", cloudtest.Ledger(1, "{}")[0], ""); err != nil {
			t.Fatal(err)
		}
		named, err := machine.Beat(t.Context(), "trial", cloud.Beat{AnswerAttachments: true})
		if err != nil || !named.Prime {
			t.Errorf("without %q the machine is not prime: %+v %v", missing, named, err)
		}
		hosts, err := machine.Hosts(t.Context(), "trial")
		if err != nil || len(hosts) != 1 || hosts[0].Attachments != files {
			t.Errorf("without %q the machine is listed as %+v: %v", missing, hosts, err)
		}
		_, err = machine.Attachment(t.Context(), "trial", ledger.Attachment{SHA256: strings.Repeat("0a", 32)})
		if knows := err != nil && strings.Contains(err.Error(), "holds no such content"); knows != files {
			t.Errorf("without %q the hub answers for a file with %v", missing, err)
		}
		want := ""
		if missing != "" {
			want = "machines get no files from this hub: not set is " + missing + "\n"
		}
		if said := logged.String(); !strings.Contains(said, want) || strings.Contains(said, "files") != (want != "") || strings.Contains(said, held.Secret) {
			t.Errorf("without %q the log says %q", missing, said)
		}
	}
	for name := range settings {
		t.Setenv(name, "")
	}
	works(false, "")
	for name, value := range settings {
		os.Setenv(name, value)
	}
	for name, value := range settings {
		os.Setenv(name, "")
		works(false, name)
		os.Setenv(name, value)
	}
	works(true, "")
}

func TestAC1AC3TheHubNeedsTwoSettingsAndStartsBeforeItsDatabaseIsReady(t *testing.T) {
	limit := debug.SetMemoryLimit(-1)
	d := cloudtest.Empty(t)
	s := &service.Service{Report: service.NewReport("satelle-hub"), Log: log.New(io.Discard, "", 0)}
	named := regexp.MustCompile(`SATELLE_\w+`).FindAllString(usage, -1)
	if slices.Sort(named); !slices.Equal(slices.Compact(named), []string{"SATELLE_HUB_ATTACHMENTS_ACCESS_KEY_ID", "SATELLE_HUB_ATTACHMENTS_BUCKET", "SATELLE_HUB_ATTACHMENTS_ENDPOINT",
		"SATELLE_HUB_ATTACHMENTS_SECRET_ACCESS_KEY", "SATELLE_HUB_BASE_URL", "SATELLE_HUB_DATABASE_URL"}) || strings.Contains(usage, "migrate") {
		t.Errorf("AC1: the usage names %v", named)
	}
	t.Setenv("SATELLE_HUB_BASE_URL", "")
	t.Setenv("SATELLE_HUB_DATABASE_URL", "")
	if _, err := open(t.Context(), s); err == nil || err.Error() != "SATELLE_HUB_BASE_URL is not set" {
		t.Errorf("AC1: with nothing set: %v", err)
	}
	var logged cloudtest.Log
	err := service.Program{Name: cloud.HubName, Open: open}.Run(t.Context(), []string{"serve", "--addr", "127.0.0.1:0"}, io.Discard, &logged)
	if err == nil || err.Error() != "SATELLE_HUB_BASE_URL is not set" || strings.Contains(logged.String(), "memory limit") {
		t.Errorf("the program of the hub with nothing set ends with %v, and its log says %q", err, logged.String())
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
	if now := debug.SetMemoryLimit(-1); now != limit {
		t.Errorf("the hub changed the memory limit of Go from %d to %d", limit, now)
	}
	d.Open(t, cloudtest.Ann, s.Log).Close()
}
