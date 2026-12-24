package store_test

import (
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

func TestAnAlertWaitsForAPrimeThatKnowsIt(t *testing.T) {
	t.Parallel()
	d := manned(t)
	key, err := d.server.AddService(t.Context(), d.ann.ID, "trial", "monitor", "user")
	must(t, err)
	monitor, err := d.server.Service(t.Context(), key)
	must(t, err)
	_, _, err = d.server.Post(t.Context(), monitor, 0, func([]cloud.Act, bool) (cloud.Act, error) {
		return cloud.Act{ID: "act_alert", What: cloud.ActAlert, About: "sto_1", Alert: &cloud.Alert{Kind: cloud.KindAlert, Fresh: "sto_1", Count: 1}, Story: &cloud.Story{Title: "The disk is full", Text: "95 %"}}, nil
	})
	must(t, err)
	if given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true}).Acts; len(given) != 0 {
		t.Errorf("a prime that does not know services is given %+v", given)
	}
	given := d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true}).Acts
	if len(given) != 2 || given[0].What != cloud.ActMember || given[0].To != staff.Joined || !given[0].Service || given[0].About != "monitor" ||
		given[1].ID != "act_alert" || given[1].By != "monitor" || given[1].About != "sto_1" || given[1].Alert == nil || given[1].Story.Text != "95 %" {
		t.Errorf("a prime that knows services is given %+v", given)
	}
}
