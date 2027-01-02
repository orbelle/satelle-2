package store_test

import (
	"slices"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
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
	_, _, err = d.server.Post(t.Context(), monitor, 0, func([]cloud.Act, bool) (cloud.Act, error) {
		return cloud.Act{ID: "act_question", What: cloud.ActAlert, About: "sto_2", Alert: &cloud.Alert{Kind: cloud.KindQuestion, Mark: "lamp", Fresh: "sto_2"}, Story: &cloud.Story{Title: "Which lamp?", Text: "The one in the hall?"}}, nil
	})
	must(t, err)
	asked := func(b cloud.Beat) bool {
		return slices.ContainsFunc(d.with(t, d.prime, b).Acts, func(a cloud.Act) bool { return a.ID == "act_question" })
	}
	b := cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true}
	if asked(b) {
		t.Error("a prime that does not know questions is given one")
	}
	if b.Questions = true; !asked(b) {
		t.Error("a prime that knows questions is given none")
	}
}

func TestAReaderWaitsForAPrimeThatKnowsIt(t *testing.T) {
	t.Parallel()
	d := manned(t)
	_, err := d.server.AddReader(t.Context(), d.ann.ID, "trial", "looker")
	must(t, err)
	b := cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true}
	if given := d.with(t, d.prime, b).Acts; len(given) != 0 {
		t.Errorf("a prime that does not know readers is given %+v", given)
	}
	b.Readers = true
	if given := d.with(t, d.prime, b).Acts; len(given) != 1 || given[0].To != staff.Joined || given[0].About != "looker" || !given[0].Reader || !given[0].Service {
		t.Errorf("a prime that knows readers is given %+v", given)
	}
}

func TestAFactoryWithoutRolesTakesServicesAndInvitesNobody(t *testing.T) {
	t.Parallel()
	d := manned(t)
	adds := func(name, role string) (string, error) {
		return d.server.AddService(t.Context(), d.ann.ID, "trial", name, role)
	}
	registers := func(name, role string) error {
		return d.server.Register(t.Context(), d.ann.ID, "trial", addressOf(name), name, role)
	}
	_, err := adds("monitor", "")
	says(t, err, "describe no role")
	says(t, registers("letters", ""), "describe no role")
	must(t, d.server.SwitchMail(t.Context(), d.ann.ID, "trial", true))
	must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "ann", "admin"))
	open := d.invite("bo", "user")

	d.describes(nil, table{"ann": {"admin"}})
	key, err := adds("monitor", "")
	must(t, err)
	monitor, err := d.server.Service(t.Context(), key)
	must(t, err)
	if len(monitor.Access) != 1 || !slices.Equal(monitor.Access[0].Rights, []string{staff.Ask, staff.Follow}) {
		t.Errorf("a service without a role has the access %+v", monitor.Access)
	}
	must(t, registers("letters", ""))
	d.with(t, d.prime, cloud.Beat{Term: d.term, Acts: true, Clients: true, Members: true, Services: true, Mail: true})
	m := d.arrives(store.Mail{Sender: addressOf("letters"), Subject: "The lamp"})
	if a := d.raises("sto_1"); a.What != cloud.ActMail || a.To != cloud.MailAsks || a.By != "letters" || a.Story.Title != m.Subject {
		t.Errorf("the mail of a service without a role is given as %+v", a)
	}
	_, err = adds("sensor", "user")
	says(t, err, "describe no role")
	says(t, registers("sensor", "user"), "describe no role")
	_, err = d.server.Invite(t.Context(), d.ann.ID, "trial", addressOf("cy"), "cy", "user", false)
	says(t, err, "describe no role")

	_, err = d.server.AddReader(t.Context(), d.ann.ID, "trial", "monitor")
	says(t, err, "Another member has or had the name monitor")
	key, err = d.server.AddReader(t.Context(), d.ann.ID, "trial", "looker")
	must(t, err)
	secret, factory, err := d.server.Read(t.Context(), key)
	must(t, err)
	looker, err := d.server.Reading(t.Context(), secret)
	must(t, err)
	if factory != "trial" || len(looker.Access) != 1 || looker.Owner || !slices.Equal(looker.Access[0].Rights, []string{staff.Follow, staff.See}) {
		t.Errorf("the key of a reader opens %q as %+v", factory, looker)
	}

	bo, _ := d.signedIn("bo")
	_, err = d.server.Accept(t.Context(), bo.ID, open)
	says(t, err, "describe no role any more")
	crew, err := d.server.Members(t.Context(), d.ann.ID, "trial")
	must(t, err)
	if len(crew.People) != 4 || len(crew.Invitations) != 1 {
		t.Fatalf("the members are %+v, and the open invitations %+v", crew.People, crew.Invitations)
	}
	for _, p := range crew.People {
		if p.Role != "" || p.Service == slices.Contains(p.Rights, staff.Manage) {
			t.Errorf("%s is listed as %+v", p.Name, p)
		}
	}
	must(t, d.server.Withdraw(t.Context(), d.ann.ID, "trial", crew.Invitations[0].ID))
}
