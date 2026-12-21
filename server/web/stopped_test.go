package web

import (
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func stoppedPage(t *testing.T, spell *factory.StoppedSpell) string {
	t.Helper()
	x := dashLedger(t)
	if spell != nil {
		report := *x.state.DriverLease.Report
		report.Stopped = spell
		x.state.DriverLease.Report = &report
	}
	return renderFactory(t, FactoryOf("home", frame.Build(x.state, frame.Settings{Now: x.now}), x.now))
}

func hubSilentSpell() *factory.StoppedSpell {
	return &factory.StoppedSpell{Since: "2026-12-18T09:02:00Z", Reason: "no hub command has succeeded for 2m0s (failing since 2026-12-18T09:00:00Z)",
		Causes:   []string{factory.StoppedHubSilent},
		Stopped:  factory.StoppedWork{Sessions: 2, Reviews: 1, Trains: 3},
		Evidence: factory.StoppedEvidence{LastHubOK: "2026-12-18T09:00:00Z", HubFailingSince: "2026-12-18T09:00:00Z", StoppedSessions: []string{"sto_aaaa1111", "sto_bbbb2222"}}}
}

func notice(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<details class="factory-stopped"`)
	if start < 0 {
		t.Fatalf("the page has no stopped notice:\n%s", body)
	}
	end := strings.Index(body[start:], "</details>")
	return body[start : start+end]
}

func TestAC1AStoppedFactoryShowsOneQuietLineNamingTheStateAndSince(t *testing.T) {
	n := notice(t, stoppedPage(t, hubSilentSpell()))
	summary := n[strings.Index(n, "<summary>"):strings.Index(n, "</summary>")]
	if !strings.Contains(summary, "Stopped since 09:02Z, hub not answering") {
		t.Fatalf("AC1: the notice line is not the state and since: %s", summary)
	}
	if !strings.Contains(summary, `<span class="status-dot" aria-hidden="true"></span>`) {
		t.Fatalf("AC1: the notice has no status dot: %s", summary)
	}
	for _, loud := range []string{"FACTORY STOPPED", `role="alert"`} {
		if strings.Contains(n, loud) {
			t.Fatalf("AC1: the notice still carries %q: %s", loud, n)
		}
	}
}

func TestAC2OpeningTheNoticeShowsTheFullDetailTheDriverReported(t *testing.T) {
	n := notice(t, stoppedPage(t, hubSilentSpell()))
	for _, want := range []string{
		"<dt>stopped since</dt><dd>2026-12-18T09:02:00Z</dd>",
		"<dt>failing since</dt><dd>2026-12-18T09:00:00Z</dd>",
		"<dt>reason</dt><dd>no hub command has succeeded for 2m0s (failing since 2026-12-18T09:00:00Z)</dd>",
		"<dt>stopped at lease expiry</dt><dd>sto_aaaa1111, sto_bbbb2222</dd>",
		"<dt>sessions stopped</dt><dd>2</dd>",
		"<dt>reviews stopped</dt><dd>1</dd>",
		"<dt>trains stopped</dt><dd>3</dd>",
		"<dt>last hub success</dt><dd>2026-12-18T09:00:00Z</dd>",
	} {
		if !strings.Contains(n, want) {
			t.Errorf("AC2: the notice detail lacks %s:\n%s", want, n)
		}
	}
}

func TestAC3TheHubRowReadsNotAnsweringWhileTheFactoryIsStoppedForASilentHub(t *testing.T) {
	body := stoppedPage(t, hubSilentSpell())
	header := body[strings.Index(body, `<dl class="fields" id="header">`):]
	header = header[:strings.Index(header, "</dl>")]
	if !strings.Contains(header, "<dt>hub</dt><dd>not answering since 2026-12-18T09:00:00Z</dd>") {
		t.Fatalf("AC3: the hub row does not read not answering:\n%s", header)
	}
	if strings.Contains(header, "<dt>hub</dt><dd>ok</dd>") {
		t.Fatalf("AC3: the hub row reads ok while the hub is silent:\n%s", header)
	}
}

func TestAC4AFactoryThatIsNotStoppedShowsNoNotice(t *testing.T) {
	body := stoppedPage(t, nil)
	if strings.Contains(body, "factory-stopped") || strings.Contains(body, "Stopped since") {
		t.Fatalf("AC4: a moving factory shows the stopped notice:\n%s", body)
	}
	if !strings.Contains(body, "<dt>hub</dt><dd>ok</dd>") {
		t.Fatalf("AC4: a moving factory's hub row is not ok")
	}
}
