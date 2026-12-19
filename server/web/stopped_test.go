package web

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func TestAC1TheFactoryPageFlashesAFactoryStoppedBannerWhileThePrimaryReportsAStop(t *testing.T) {
	x := dashLedger(t)
	quiet := renderFactory(t, FactoryOf("home", frame.Build(x.state, frame.Settings{Now: x.now}), x.now))
	if strings.Contains(quiet, "factory-stopped") || strings.Contains(quiet, "FACTORY STOPPED") {
		t.Fatal("AC1: a moving factory shows the stopped banner")
	}
	report := *x.state.DriverLease.Report
	report.Stopped = &factory.StoppedSpell{Since: "2026-12-18T09:02:00Z", Reason: "no hub command has succeeded for 2m0s",
		Causes: []string{factory.StoppedHubSilent}, Stopped: factory.StoppedWork{Sessions: 2, Reviews: 1}}
	x.state.DriverLease.Report = &report
	body := renderFactory(t, FactoryOf("home", frame.Build(x.state, frame.Settings{Now: x.now}), x.now))
	want := `<p class="factory-stopped" role="alert">FACTORY STOPPED since 2026-12-18T09:02:00Z: no hub command has succeeded for 2m0s; stopped: 2 sessions, 1 review, 0 trains</p>`
	if !strings.Contains(body, want) {
		t.Fatalf("AC1: the factory page lacks the banner %s:\n%s", want, body)
	}
}
