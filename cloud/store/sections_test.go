package store_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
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
	account, session := s.ann(t)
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
	before, stood := sectionsOf(t, conn, 1), s.access(t, session).Stand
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
		stand := s.access(t, session).Stand
		if stand.Event < stood.Event || uint64(event) > stand.Event || (stand.Versions > stood.Versions) != (len(rises) != 0) {
			t.Errorf("after %s a sign-in stands at %+v, and stood at %+v", what, stand, stood)
		}
		before, stood = now, stand
	}
	all := []string{"active", "agents", "epics", "flows", "inbox", "machines", "members", "menu", "needs", "performance", "settings", "status", "stories", "tasks", "waits", one, two}

	events = tags(t, events, 1, "red")
	_, err = s.hub.Add(t.Context(), who, "trial", 0, events[len(events)-1:])
	must(t, err)
	is("an event about a story", int64(len(events)), []string{"stories", "active", one}, []string{"members", "settings", two})

	beat(who)
	beat(leaves)
	renewed := stood
	is("calls that only renew their leases", 0, nil, all)
	if stood.Seen == renewed.Seen || stood.Machines != renewed.Machines {
		t.Errorf("after calls that only renew their leases a sign-in stands at %+v, and stood at %+v", stood, renewed)
	}
	for _, silent := range []time.Duration{store.Lease + time.Second, 11 * time.Minute} {
		heard := stood
		cloudtest.Exec(t, s.Owner, fmt.Sprintf("UPDATE cloud.hosts SET seen = clock_timestamp() - interval '%d seconds' WHERE host = %d", int(silent.Seconds()), leaves.Host))
		if is("a silence of "+silent.String(), 0, nil, all); silent == store.Lease+time.Second && stood.Machines == heard.Machines {
			t.Errorf("after a silence of %s a sign-in stands at %+v, and stood at %+v", silent, stood, heard)
		}
	}
	beat(leaves)
	beat(who)
	is("calls after a silence", 0, []string{"machines"}, []string{"members", "epics", one, two})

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

	cloudtest.Exec(t, s.Owner, "UPDATE cloud.live_items SET tale = NULL")
	must(t, s.server.Fill(t.Context(), store.Unfilled{Factory: 1, Filled: true}, func() {}))
	is("what the release before did not write is filled", 0, all, nil)
}
