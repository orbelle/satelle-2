package driver

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC1TheNextSessionsContextShowsWhyTheStoryWasOfferedAgain(t *testing.T) {
	pol := &policy.Policy{}
	pol.Workflows = map[string]kernel.Flow{"delivery": {Stations: map[string]kernel.Station{"code": {Task: "code", Worktree: true}}}}
	it := &factory.Item{ID: "sto_12345678", Kind: "story", Workflow: "delivery", Member: "self", Station: "code", Fields: map[string]string{"title": "Retried"}}
	retried := func(why string, hosts ...string) string {
		r := factory.Retried{Station: "code", Person: "orc", Why: why}
		for _, h := range hosts {
			r.Cleared = append(r.Cleared, factory.Cannot{Station: "code", Host: h, Reason: "no Fly token on " + h})
		}
		data, _ := json.Marshal(r)
		return string(data)
	}
	s := &factory.State{Items: map[string]*factory.Item{it.ID: it}, Events: []factory.Event{
		{Sequence: 1, At: "2026-12-20T09:00:00Z", Actor: "orc", Operation: factory.OpRetry, Subject: it.ID, Station: "code", Evidence: retried("an earlier visit")},
		{Sequence: 2, Operation: factory.OpReturn, Subject: it.ID, Station: "code"},
		{Sequence: 3, Operation: factory.OpCannot, Subject: it.ID, Station: "code", Epoch: 1},
		{Sequence: 4, Operation: factory.OpCannot, Subject: it.ID, Station: "code", Epoch: 2},
		{Sequence: 5, At: "2026-12-21T09:00:00Z", Actor: "orc", Operation: factory.OpRetry, Subject: it.ID, Station: "code",
			Evidence: retried("sto_4353e5a5 put the Fly token in the environment", "nuc", "laptop")},
	}}
	b := BriefFor(pol, s, t.TempDir(), nil, it, pol.Workflows["delivery"].Stations["code"], "/wt/x", 3)
	if len(b.Retries) != 1 {
		t.Fatalf("AC1: the brief carries %+v", b.Retries)
	}
	out := b.Prompt()
	for _, want := range []string{"## Offered again after hosts returned it", "2026-12-21T09:00:00Z by orc: sto_4353e5a5 put the Fly token in the environment",
		"host nuc: no Fly token on nuc; host laptop: no Fly token on laptop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("AC1: the context lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "an earlier visit") {
		t.Fatalf("AC1: the context carries a retry from an earlier visit to the station:\n%s", out)
	}
	it.Station = "review"
	if strings.Contains(BriefFor(pol, s, t.TempDir(), nil, it, kernel.Station{}, "/wt/x", 3).Prompt(), "Offered again") {
		t.Fatal("AC1: a retry at code is shown at another station")
	}
}
