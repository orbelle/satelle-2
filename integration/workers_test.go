package integration

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/server/web"
)

func workersPanel(t *testing.T, j *joinedHub, now time.Time) string {
	t.Helper()
	rec := httptest.NewRecorder()
	web.Factory(rec, 200, web.FactoryOf("f", frame.Build(j.state(t), frame.Settings{Now: now}), now))
	body := rec.Body.String()
	i := strings.Index(body, `id="workers"`)
	if i < 0 {
		t.Fatalf("the factory page has no Workers panel:\n%s", body)
	}
	return body[i : i+strings.Index(body[i:], "</section>")]
}

func TestAC1AC2AC3AC4TheFactoryPageListsEachJoinedHostAsAWorker(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a := j.leased(j.machine(t, "machine-a"))
	b := j.leased(j.machine(t, "machine-b"))
	for _, m := range []*machine{a, b} {
		m.d.Installed = func([]string) bool { return false }
		m.sweep(t, t.Context())
	}
	l := j.state(t).DriverLease
	if l == nil || l.Host != "machine-a" {
		t.Fatalf("machine-a does not hold the driver lease: %+v", l)
	}
	if r := j.state(t).Drivers["machine-b"]; r == nil || r.Version != "2.0.0-machine-b" {
		t.Fatalf("AC1: machine-b's report carries no version: %+v", r)
	}
	panel := workersPanel(t, j, j.now())
	for _, want := range []string{`<td class="name">machine-a</td><td class="name tone-running">green: reporting</td>`,
		`<td class="name">2.0.0-machine-a</td>`, `<td class="name">yes, primary</td>`,
		`<td class="name">machine-b</td><td class="name tone-waiting">yellow: reporting, needs attention</td>`,
		"runs 2.0.0-machine-b, the primary on machine-a runs 2.0.0-machine-a"} {
		if !strings.Contains(panel, want) {
			t.Errorf("AC1 AC2 AC3: the Workers panel lacks %q:\n%s", want, panel)
		}
	}
	later := workersPanel(t, j, j.now().Add(6*time.Minute))
	for _, host := range []string{"machine-a", "machine-b"} {
		if !strings.Contains(later, `<td class="name">`+host+`</td><td class="name tone-held">red: not reporting</td>`) {
			t.Errorf("AC4: %s is not red six minutes on:\n%s", host, later)
		}
	}
	if !strings.Contains(later, "no report within the driver lease of 5m: last report 6m ago") {
		t.Errorf("AC4: the red worker does not name its report's age:\n%s", later)
	}
}
