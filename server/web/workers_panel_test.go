package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/frame"
)

func workersPage(t *testing.T, ws []frame.Worker) string {
	t.Helper()
	rec := httptest.NewRecorder()
	f := frame.Frame{Factory: "home", Connections: ws}
	Factory(rec, 200, FactoryOf("home", f, time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)))
	body := rec.Body.String()
	i := strings.Index(body, `id="workers"`)
	if i < 0 {
		t.Fatalf("the page has no Workers panel:\n%s", body)
	}
	return body[i : i+strings.Index(body[i:], "</section>")]
}

var panelWorkers = []frame.Worker{
	{Host: "nuc", Version: "2.2.150", Reported: "2026-12-20T08:59:40Z", Age: "20s", Running: 2, MaxParallel: 3, Lease: true,
		Colour: frame.WorkerGreen, Connection: frame.WorkerReporting},
	{Host: "late", Version: "2.2.149", Reported: "2026-12-20T08:57:00Z", Age: "3m", Running: 0, MaxParallel: 1,
		Colour: frame.WorkerYellow, Connection: frame.WorkerAttention, Why: "no report within two report intervals (2m): last report 3m ago"},
	{Host: "gone", Reported: "2026-12-20T08:48:00Z", Age: "12m", MaxParallel: 2,
		Colour: frame.WorkerRed, Connection: frame.WorkerNotReporting, Why: "no report within the driver lease of 5m: last report 12m ago"},
}

func TestAC1TheFactoryPageHasAWorkersPanelListingEachHost(t *testing.T) {
	panel := workersPage(t, panelWorkers)
	for _, want := range []string{"<h2>Workers", "<th>Host</th>", "<th>Connection</th>", "Last report", "<th>Version</th>", "Sessions", "Driver lease",
		`<td class="name">nuc</td>`, `<time datetime="2026-12-20T08:59:40Z" title="2026-12-20T08:59:40Z">20s ago</time>`, `<td class="name">2.2.150</td>`,
		`<td class="num">2 of 3</td>`, `<td class="name">yes, primary</td>`, `<td class="name">late</td>`, `<td class="num">0 of 1</td>`, `<td class="name">no</td>`} {
		if !strings.Contains(panel, want) {
			t.Errorf("AC1: the Workers panel lacks %q:\n%s", want, panel)
		}
	}
	if empty := workersPage(t, nil); !strings.Contains(empty, "No host has joined this hub and reported.") {
		t.Errorf("AC1: an empty Workers panel reads:\n%s", empty)
	}
}

func TestAC2AC3AC4EachWorkerIsColouredGreenYellowOrRedWithItsReason(t *testing.T) {
	panel := workersPage(t, panelWorkers)
	for _, want := range []string{`<td class="name tone-running">green: reporting</td>`,
		`<td class="name tone-waiting">yellow: reporting, needs attention</td>`, "no report within two report intervals (2m): last report 3m ago",
		`<td class="name tone-held">red: not reporting</td>`, "no report within the driver lease of 5m: last report 12m ago"} {
		if !strings.Contains(panel, want) {
			t.Errorf("AC2 AC3 AC4: the Workers panel lacks %q:\n%s", want, panel)
		}
	}
}

func TestAC5EachWorkerColourIsAlsoStatedInWords(t *testing.T) {
	panel := workersPage(t, panelWorkers)
	for _, w := range panelWorkers {
		if !strings.Contains(panel, ">"+w.Words()+"<") || !strings.HasPrefix(w.Words(), w.Colour+": ") {
			t.Errorf("AC5: %s's colour %s is not stated in words:\n%s", w.Host, w.Colour, panel)
		}
	}
}
