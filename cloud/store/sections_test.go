package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type raised struct{ version, event int64 }

func sectionsOf(t *testing.T, conn *pgx.Conn, factory int64) map[string]raised {
	t.Helper()
	rows, err := conn.Query(t.Context(), "SELECT section, version, event FROM cloud.live_sections WHERE factory = $1", factory)
	must(t, err)
	all, name, r := map[string]raised{}, "", raised{}
	_, err = pgx.ForEachRow(rows, []any{&name, &r.version, &r.event}, func() error {
		all[name] = r
		return nil
	})
	must(t, err)
	return all
}

func TestASectionSaysThatItChangedByAnEventAndByAMachineThatGoes(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	ann := store.Account{ID: account, Principal: "ann"}
	who, token := s.host(t, account), s.token(t, account, "")
	leaves, err := s.hub.Who(t.Context(), token)
	must(t, err)
	events := ledgerOf(t, 3, 1)
	s.holds(t, s.hub, who, events)
	_, err = s.hub.Join(t.Context(), leaves, "trial", events[0], "")
	must(t, err)
	offer := `{"items":2,"load":{"at":"2026-12-01T10:00:00Z","measures":[{"name":"processor","value":0.3}],"number":1,"most":2,"why":"the load is low"}}`
	says := cloud.Beat{Offer: offertest.Of(offer)}
	beat := func(who store.Machine) {
		t.Helper()
		_, err := s.hub.Beat(t.Context(), who, "trial", says)
		must(t, err)
	}
	beat(who)
	beat(leaves)
	conn := connect(t, s.Owner)
	before := sectionsOf(t, conn, 1)
	one, two := store.SectionOf(named(1)), store.SectionOf(named(2))
	is := func(what string, event int64, rises, stays []string) {
		t.Helper()
		now := sectionsOf(t, conn, 1)
		for _, name := range rises {
			if of := event; now[name].version <= before[name].version || of != 0 && now[name].event != of || of == 0 && now[name].event != before[name].event {
				t.Errorf("after %s the section %s is %+v, and was %+v", what, name, now[name], before[name])
			}
		}
		for _, name := range stays {
			if now[name] != before[name] {
				t.Errorf("after %s the section %s, which it does not change, is %+v, and was %+v", what, name, now[name], before[name])
			}
		}
		before = now
	}
	all := []string{"active", "agents", "epics", "flows", "inbox", "load", "machines", "members", "menu", "needs", "performance", "settings", "status", "stories", "tasks", "values", "waits", one, two}

	events = tags(t, events, 1, "red")
	_, err = s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
	must(t, err)
	is("an event about a story", int64(len(events)), []string{"stories", "active", "menu", "values", one}, []string{"members", "settings", two})

	events = ledger.Append(events, ledger.Event{At: lifeFrom.Add(2 * time.Minute).Format(time.RFC3339Nano), Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: engine.OpMessageWritten, Subject: named(1), Evidence: `{"From":"ann","To":"bo","Way":"mail","Text":"a word"}`})
	_, err = s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
	must(t, err)
	is("a message about a story", int64(len(events)), []string{"stories", one}, []string{"menu", "values", "epics", "members", two})

	beat(who)
	before = sectionsOf(t, conn, 1)
	beat(who)
	beat(leaves)
	is("calls that only renew their leases", 0, nil, all)

	offer = strings.NewReplacer("10:00", "10:01", "0.3", "0.4", "low", "fair").Replace(offer)
	says.Offer = offertest.Of(offer)
	beat(who)
	is("a call with new figures of the load", 0, []string{"load"}, []string{"active", "agents", "machines", "menu", "needs", "status", "stories", one, two})
	says.Agents = []cloud.Agent{{Name: "scribe", Program: "quill", Model: "goose", State: cloud.Working, Checked: lifeFrom}}
	beat(who)
	before = sectionsOf(t, conn, 1)
	says.Agents[0].Checked = lifeFrom.Add(time.Minute)
	beat(who)
	is("a call with a new check of an agent", 0, []string{"agents", "load", "status"}, []string{"active", "machines", "menu", "needs", "stories", one, two})
	offer = strings.Replace(offer, `"number":1`, `"number":0`, 1)
	says.Offer = offertest.Of(offer)
	beat(who)
	is("a call of a machine that takes less", 0, []string{"active", "machines", "menu", "status"}, []string{"stories", one, two})
	beat(leaves)
	before = sectionsOf(t, conn, 1)

	must(t, s.server.Send(t.Context(), ann, "trial", cloud.Act{ID: "act_a", What: cloud.ActMove, About: named(2), To: "binned"}))
	is("an act that is sent", 0, []string{"active", "stories", two}, []string{"members", "machines", one})

	token = s.token(t, account, token)
	is("a machine that signs in again", 0, []string{"machines"}, []string{"stories", "epics", one, two})

	must(t, s.server.Revoke(t.Context(), token))
	is("a machine that signs out", 0, []string{"machines", "active", "menu"}, []string{"stories", "members", "epics", one, two})

	_, err = s.hub.HandBack(t.Context(), who, "trial")
	must(t, err)
	is("a machine that hands back", 0, []string{"machines"}, []string{"stories", "epics", one, two})

	must(t, s.server.Clear(t.Context(), account, "trial", 1))
	is("a member who clears a limit", 0, []string{"active", "needs"}, []string{"machines", "stories", one, two})

}
