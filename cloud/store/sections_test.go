package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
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
	beat := func(who store.Machine) {
		t.Helper()
		_, err := s.hub.Beat(t.Context(), who, "trial", cloud.Beat{})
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
	all := []string{"active", "agents", "epics", "flows", "inbox", "machines", "members", "menu", "needs", "performance", "settings", "status", "stories", "tasks", "waits", one, two}

	events = tags(t, events, 1, "red")
	_, err = s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
	must(t, err)
	is("an event about a story", int64(len(events)), []string{"stories", "active", one}, []string{"members", "settings", two})

	beat(who)
	beat(leaves)
	is("calls that only renew their leases", 0, nil, all)

	state := func() string {
		return strings.Join(column(t, conn, "SELECT to_jsonb(l)::text FROM cloud.live l WHERE $1 <> ''", "x"), "")
	}
	held := state()
	if n := s.with(t, who, cloud.Beat{Sessions: []json.RawMessage{recorded(t, "one", 1)}}); len(n.Sessions) != 1 || !n.Sessions[0].Kept {
		t.Errorf("the record is answered %+v", n.Sessions)
	}
	is("a call with a record of a session", 0, nil, all)
	if now := state(); now != held {
		t.Errorf("a record of a session changes the state from\n%s\nto\n%s", held, now)
	}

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
