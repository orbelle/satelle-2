package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/internal/browsertest"
)

type health struct {
	Name, Version, Commit, Machine string
	Database                       bool
	Schema                         int
}

type copyStands struct {
	Name, Version, Commit string
	Started, Heard        time.Time
	Silent, Database      bool
	DatabaseMS            *float64 `json:"database_ms"`
	Errors                []struct{}
}

type servicesDo struct {
	Copies []copyStands
	Hub    struct {
		Answers *bool
		MS      *float64
	}
}

func TestTheAdminReadsHowEachServiceDoesAndSeesWhichOneIsGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	check := cloudtest.NewCheck(t)
	w.check = &check
	w.serveThePages()
	server, hub := w.services[0], w.services[1]
	said := map[*service]health{}
	for _, s := range w.services {
		answer, err := http.Get(s.URL + "/healthz")
		if err != nil {
			t.Fatal(err)
		}
		var h health
		err = json.NewDecoder(answer.Body).Decode(&h)
		answer.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		said[s] = h
	}
	at := w.browser.Click(w.browser.Open(w.server+"/settings"), "How the services do").URL.String()
	of := func(s *service) string {
		t.Helper()
		body := w.browser.Open(at).Body
		_, part, _ := strings.Cut(body, "<h2>"+s.name+" ")
		part, _, _ = strings.Cut(part, "</section>")
		return part
	}
	for _, s := range w.services {
		line := regexp.MustCompile(`(?m)\d{4}-\d\d-\d\d \d\d:\d\d:\d\d UTC ` + s.name + ` \S+ ` + regexp.QuoteMeta(s.at) + `: requests listening on ` + regexp.QuoteMeta(s.at) + `$`)
		w.await("the page has a line and the figures of "+s.name, func() bool {
			part := of(s)
			return line.MatchString(part) && strings.Contains(part, "satelle_requests_total{service=&#34;"+s.name+"&#34;")
		})
		part, h := of(s), said[s]
		or := func(text, instead string) string {
			if text == "" {
				return instead
			}
			return text
		}
		for name, want := range map[string]string{"Name": h.Name, "Version": h.Version, "Commit": or(h.Commit, "not known"), "Machine": or(h.Machine, "not named"), "Database": "yes", "Schema": fmt.Sprint(h.Schema)} {
			if !h.Database || !strings.Contains(part, "<dt>"+name+"</dt><dd>"+want+"</dd>") {
				t.Errorf("/healthz of %s says %+v, and the page has no %s %s:\n%s", s.name, h, name, want, part)
			}
		}
		if !strings.Contains(part, "It answers") {
			t.Errorf("%s runs, and the page says:\n%s", s.name, part)
		}
		if limited := strings.Contains(part, "the memory limit of Go is "); limited != (s == server) {
			t.Errorf("the log of %s names a memory limit: %t\n%s", s.name, limited, part)
		}
	}

	m := w.machine("laptop", w.newer)
	m.makeFactory("trial", nil)
	m.works()
	checks := browsertest.New(t, nil)
	check.SignIn(t, checks, w.server)
	stand := func() (said servicesDo, body string, copies map[string]copyStands) {
		t.Helper()
		page := checks.Open(w.server + "/v1/services?factory=trial")
		if err := json.Unmarshal([]byte(page.Body), &said); err != nil || page.Status != http.StatusOK {
			t.Fatalf("the check is answered %d %v\n%s", page.Status, err, page.Body)
		}
		copies = map[string]copyStands{}
		for _, c := range said.Copies {
			copies[c.Name] = c
		}
		return said, page.Body, copies
	}
	now, body, copies := stand()
	if now.Hub.Answers == nil || !*now.Hub.Answers || now.Hub.MS == nil || *now.Hub.MS <= 0 {
		t.Errorf("the hub runs, and the call says\n%s", body)
	}
	for _, s := range w.services {
		if c := copies[s.name]; c.Silent || !c.Database || c.DatabaseMS == nil || c.Version != said[s].Version || c.Commit != said[s].Commit || c.Started.IsZero() || c.Heard.Before(c.Started) || c.Errors == nil {
			t.Errorf("%s runs, and the call says\n%s", s.name, body)
		}
	}
	if out := m.ok("services"); !strings.Contains(out, "satelle-server "+said[server].Version) || !strings.Contains(out, "satelle-hub "+said[hub].Version) || !strings.Contains(out, "satelle-hub answers in ") {
		t.Errorf("both services run, and satelle services prints\n%s", out)
	}
	var told servicesDo
	m.reads(&told, "services")
	if len(told.Copies) != 2 || told.Hub.Answers == nil || !*told.Hub.Answers || told.Hub.MS == nil {
		t.Errorf("both services run, and satelle services --json gives %+v", told)
	}
	for _, s := range w.services {
		h := said[s]
		if !slices.ContainsFunc(told.Copies, func(c copyStands) bool {
			return c.Name == s.name && !c.Silent && c.Database && c.Version == h.Version && c.Commit == h.Commit
		}) {
			t.Errorf("/healthz says %+v, and satelle services --json %+v", h, told.Copies)
		}
	}

	hub.kill()
	cloudtest.Exec(t, w.db.Owner, "UPDATE cloud.copies SET heard = heard - interval '61 seconds' WHERE name = 'satelle-hub'")
	now, body, copies = stand()
	if now.Hub.Answers == nil || *now.Hub.Answers || now.Hub.MS != nil || !copies["satelle-hub"].Silent || copies["satelle-server"].Silent {
		t.Errorf("the hub is gone, and the call says\n%s", body)
	}
	out, err := m.satelle("services")
	var ended *exec.ExitError
	if !errors.As(err, &ended) || ended.ExitCode() != 3 || !strings.Contains(out, "satelle-server "+said[server].Version) || !strings.Contains(out, "satelle: no copy of satelle-hub is heard; satelle-hub does not answer") {
		t.Errorf("the hub is gone, and satelle services ends with %v and prints\n%s", err, out)
	}
	conn := cloudtest.Connect(t, w.db.Owner)
	defer conn.Close(context.Background())
	var heard time.Time
	if err := conn.QueryRow(t.Context(), "SELECT heard FROM cloud.copies WHERE name = 'satelle-hub'").Scan(&heard); err != nil {
		t.Fatal(err)
	}
	if part := of(hub); !strings.Contains(part, "It does not answer, last heard at "+heard.UTC().Format("2006-01-02 15:04:05 UTC")) || !strings.Contains(part, "requests listening on "+hub.at) {
		t.Errorf("the hub is gone since %s, and the page says:\n%s", heard, part)
	}
	if part := of(server); !strings.Contains(part, "It answers") || !strings.Contains(part, "requests listening on "+server.at) {
		t.Errorf("the server runs on, and the page says:\n%s", part)
	}
}
