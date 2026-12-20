package integration

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/server/web"
)

func TestAC2AC8AJoinedDriverReportsItsBuildAndAgentsAtMostOnceAMinute(t *testing.T) {
	t.Parallel()
	j := newJoinedHub(t)
	a := j.leased(j.machine(t, "machine-a"))
	a.d.Build.Kind = "release"
	a.d.Tick = time.Millisecond
	a.d.Installed = func([]string) bool { return false }

	a.sweep(t, t.Context())
	l := j.state(t).DriverLease
	if l == nil || l.Report == nil || l.Report.Build != "release" || len(l.Report.Agents) == 0 {
		t.Fatalf("AC2: the first sweep did not report the build and agents: %+v", l)
	}
	first := l.Report.At
	for _, ag := range l.Report.Agents {
		if ag.Agent == "" || ag.Availability == "" {
			t.Fatalf("AC2: a reported agent lacks its availability: %+v", l.Report.Agents)
		}
	}
	renewed, reports := map[int64]bool{}, map[int64]bool{first: true}
	observe := func() (events int) {
		s := j.state(t)
		renewed[s.LastRenewal(factory.DriverLeaseSubject, s.DriverLease.Epoch)] = true
		reports[s.DriverLease.Report.At] = true
		for _, e := range s.Events {
			if e.Operation == factory.OpDriverRenew {
				events++
			}
		}
		return events
	}
	for range 3 {
		time.Sleep(5 * time.Millisecond)
		j.skew.Add(int64(10 * time.Second))
		a.sweep(t, t.Context())
		observe()
	}
	if events := observe(); len(renewed) < 3 || events != 0 || len(reports) != 1 || j.state(t).DriverLease.Report.At != first {
		t.Fatalf("AC2: within a minute the driver renewed %d times with %d driver.renew events and %d reports (report at %d, first %d)",
			len(renewed), events, len(reports), j.state(t).DriverLease.Report.At, first)
	}
	j.skew.Add(int64(time.Minute))
	time.Sleep(5 * time.Millisecond)
	a.sweep(t, t.Context())
	observe()
	l = j.state(t).DriverLease
	if len(reports) != 2 || l.Report.At <= first {
		t.Fatalf("AC2: a minute later the driver did not report again: %d reports, at %d", len(reports), l.Report.At)
	}

	var status frame.Frame
	if err := json.Unmarshal([]byte(j.x.c.expect(0, j.x.repo, "status", "--json")), &status); err != nil {
		t.Fatal(err)
	}
	p := status.Primary
	if p == nil || p.Build != "release" || p.Version != l.Version || p.Commit != l.Commit ||
		p.Reported != time.UnixMilli(l.Report.At).UTC().Format(time.RFC3339) || !reflect.DeepEqual(p.Agents, frame.AgentsReported(l.Report.Agents)) {
		t.Fatalf("AC2: status --json does not carry the report: %+v", p)
	}
	now := j.now()
	rec := httptest.NewRecorder()
	web.Factory(rec, 200, web.FactoryOf("f", frame.Build(j.state(t), frame.Settings{Now: now}), now))
	body := rec.Body.String()
	wants := []string{"version</dt><dd>" + p.Version, "build</dt><dd>release", p.Reported + " (", "yes, primary on machine-a",
		"as the driver reported them"}
	if p.Commit != "" {
		wants = append(wants, "commit</dt><dd>"+p.Commit[:min(12, len(p.Commit))])
	}
	for _, ag := range p.Agents {
		wants = append(wants, `<td class="name">`+ag.Agent+`</td><td class="name tone-`+web.StateTone(ag.State)+`">`)
	}
	for _, s := range status.Stories {
		if s.State != "done" && s.State != "cancelled" && s.Inbox == "" {
			wants = append(wants, s.ID)
		}
	}
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("AC8: the factory page lacks %q from status --json:\n%s", want, body)
		}
	}
	if strings.Contains(body, "No driver is reporting") {
		t.Errorf("AC2: the page says no driver reports:\n%s", body)
	}
}
