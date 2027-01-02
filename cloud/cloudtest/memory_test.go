package cloudtest_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const roles = `{"Set":{"Roles":{"admin":["manage","change","contribute","see"],"developer":["see","change"],"helper":["contribute"],"guest":["see"],"user":["ask"]},"People":{"ann":["admin"]}}}`

type side struct {
	hub    string
	tokens []string
	leases []int64
}

func (s *side) lease(n int) int64 {
	if n > len(s.leases) {
		return 1 << 40
	}
	return s.leases[n-1]
}

func (s *side) numbers(leases []cloud.Lease) {
	for i, l := range leases {
		if !slices.Contains(s.leases, l.ID) {
			s.leases = append(s.leases, l.ID)
		}
		leases[i].ID = int64(slices.Index(s.leases, l.ID) + 1)
	}
}

type call func(s *side, by client.SignIn) (any, error)

type both struct {
	*testing.T
	at    time.Time
	owner string
	real  *side
	held  *side
	mem   *cloudtest.Memory
}

func plain(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for key := range v {
			v[key] = plain(v[key])
		}
	case []any:
		for i := range v {
			v[i] = plain(v[i])
		}
	case string:
		if at, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return at.UTC().String()
		}
	}
	return v
}

func (b *both) says(s *side, who int, do call) (answer any, n cloud.Naming, fault string) {
	b.Helper()
	got, err := do(s, client.SignIn{Server: s.hub, Hub: s.hub, Token: s.tokens[who-1]})
	if err != nil {
		if client.Status(err) == 0 {
			b.Fatal(err)
		}
		return nil, n, fmt.Sprint(client.Status(err), " ", strings.ReplaceAll(err.Error(), strings.TrimPrefix(s.hub, "http://"), "HUB"))
	}
	if named, is := got.(cloud.Naming); is {
		s.numbers(named.Leases)
		n, got = named, named
	}
	text, err := json.Marshal(got)
	if err == nil {
		err = json.Unmarshal(text, &answer)
	}
	if err != nil {
		b.Fatal(err)
	}
	return plain(answer), n, fault
}

func (b *both) same(what string, who int, want string, do call) cloud.Naming {
	b.Helper()
	first, n, refused := b.says(b.real, who, do)
	other, _, fault := b.says(b.held, who, do)
	if refused != fault || !reflect.DeepEqual(first, other) {
		b.Errorf("%s: the server with Postgres answers %v %s\nand the one in memory %v %s", what, first, refused, other, fault)
	}
	got := refused
	if got == "" {
		got = map[bool]string{true: "leads", false: "follows"}[n.Prime]
		if n.Yield {
			got = "yields"
		}
	}
	if want != "" && !strings.Contains(got, want) {
		b.Errorf("%s: machine %d is told %q and not %q", what, who, got, want)
	}
	return n
}

func (b *both) changes(what string, by func(m *cloudtest.Memory), sql ...string) {
	b.Helper()
	cloudtest.Exec(b, b.owner, append(append([]string{"BEGIN", "ALTER TABLE cloud.primes DISABLE TRIGGER one_prime"}, sql...), "ALTER TABLE cloud.primes ENABLE TRIGGER one_prime", "COMMIT")...)
	by(b.mem)
	b.hosts(what, 1, "")
}

func (b *both) passes(d time.Duration) {
	b.Helper()
	b.at = b.at.Add(d)
	cloudtest.Exec(b, b.owner, "UPDATE stopped.clock SET at = at + interval '"+fmt.Sprint(d.Milliseconds())+" milliseconds'")
}

func (b *both) beats(what string, who int, want string, beat cloud.Beat) cloud.Naming {
	b.Helper()
	return b.same(what, who, want, func(s *side, by client.SignIn) (any, error) {
		given := beat
		given.Holds, given.Ends = slices.Clone(beat.Holds), nil
		for i, l := range given.Holds {
			given.Holds[i].ID = s.lease(int(l.ID))
		}
		for _, n := range beat.Ends {
			given.Ends = append(given.Ends, s.lease(int(n)))
		}
		return by.Beat(b.Context(), "trial", given)
	})
}

func (b *both) sends(what string, who int, want string, term uint64, events []ledger.Event) {
	b.Helper()
	b.same(what, who, want, func(_ *side, by client.SignIn) (any, error) { return by.Send(b.Context(), "trial", term, events) })
}

func (b *both) hosts(what string, who int, want string) {
	b.Helper()
	b.same(what, who, want, func(_ *side, by client.SignIn) (any, error) { return by.Hosts(b.Context(), "trial") })
}

func (b *both) signsIn(held *store.Server, account store.Account, machine, as string) {
	b.Helper()
	code := store.Secret()
	err := held.Ask(b.Context(), code, code[:8], machine, as)
	if err == nil {
		_, err = held.Decide(b.Context(), code[:8], account.ID, true)
	}
	token := ""
	if err == nil {
		token, _, err = held.Redeem(b.Context(), code, "")
	}
	if err != nil {
		b.Fatal(err)
	}
	b.real.tokens = append(b.real.tokens, token)
	b.held.tokens = append(b.held.tokens, b.mem.SignIn("ann", machine, as))
}

func newBoth(t *testing.T) *both {
	t.Helper()
	s := cloudtest.On(t, cloudtest.Migrated(t))
	b := &both{T: t, at: time.Now().Truncate(time.Microsecond), owner: s.Owner, real: &side{}, held: &side{}, mem: cloudtest.NewMemory("ann")}
	cloudtest.Exec(t, s.Owner, "CREATE SCHEMA stopped", "CREATE TABLE stopped.clock (at timestamptz)", "INSERT INTO stopped.clock VALUES ('"+b.at.Format(time.RFC3339Nano)+"')",
		"GRANT USAGE ON SCHEMA stopped TO PUBLIC", "GRANT SELECT ON stopped.clock TO PUBLIC",
		"CREATE FUNCTION stopped.clock_timestamp() RETURNS timestamptz LANGUAGE sql STABLE AS 'SELECT at FROM stopped.clock'",
		"DO $do$ BEGIN EXECUTE format('ALTER DATABASE %I SET search_path = stopped, pg_catalog', current_database()); END $do$")
	held := s.Open(t, cloudtest.Ann, log.New(io.Discard, "", 0))
	t.Cleanup(held.Close)
	account := cloudtest.AccountOf(t, held, cloudtest.Ann)
	b.mem.Now = func() time.Time { return b.at }
	for _, m := range [][2]string{{"nut", cloud.ByPerson}, {"attic", cloud.ByPerson}, {"shed", cloud.ByDevice}, {"late", cloud.ByPerson}} {
		b.signsIn(held, account, m[0], m[1])
	}
	memory := httptest.NewServer(b.mem.Handler())
	t.Cleanup(memory.Close)
	b.real.hub, b.held.hub = s.StartHub().URL, memory.URL
	return b
}

func (b *both) joins(what string, who int, want string, first ledger.Event, does string) {
	b.Helper()
	b.same(what, who, want, func(_ *side, by client.SignIn) (any, error) { return by.Join(b.Context(), "trial", first, does) })
}

func (b *both) join(events []ledger.Event) {
	b.Helper()
	for who := range 3 {
		b.joins("a machine joins", who+1, "", events[0], "")
	}
}

func (b *both) names(what string, who int, want string, term uint64, host int64) {
	b.Helper()
	b.same(what, who, want, func(_ *side, by client.SignIn) (any, error) {
		return by.Lead(b.Context(), "trial", cloud.Lead{Term: term, Host: host})
	})
}

func applied() []ledger.Event {
	return ledger.Append(nil, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "ann", ActorKind: ledger.KindPerson, Host: "nut", Operation: staff.Applied, Subject: "", Evidence: roles})
}

func more(events []ledger.Event, n int, evidence string) []ledger.Event {
	events = slices.Clone(events)
	for range n {
		events = ledger.Append(events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "satelle", ActorKind: ledger.KindSatelle, Host: "nut", Operation: "noted", Subject: "sto_1", Evidence: evidence})
	}
	return events
}

func TestTheServerInMemoryAnswersEachCallAsTheOneWithPostgres(t *testing.T) {
	t.Parallel()
	offers := func(text string) cloud.Beat { return cloud.Beat{Offer: offertest.Of(text), Version: "v1"} }
	none, leaves := cloud.Beat{}, cloud.Beat{Leaves: true}
	grace := func(d time.Duration) cloud.Beat {
		most := d.Milliseconds()
		return cloud.Beat{Grace: &most}
	}
	for name, do := range map[string]func(b *both){
		"who leads": func(b *both) {
			ledger := applied()
			b.hosts("before any machine joined", 1, "404")
			b.joins("a duty that is none", 1, "400", ledger[0], "sing")
			b.joins("an event that is not the first", 1, "409", more(ledger, 1, "{}")[1], "")
			b.join(ledger)
			b.joins("another ledger", 2, "another factory has joined", more(nil, 1, "{}")[0], "")
			b.beats("a device alone", 3, "leads", offers(`{"items":1}`))
			b.beats("a machine of a person beside it", 1, "follows", none)
			b.beats("the device beside a better one", 3, "yields", none)
			b.beats("the device leaves", 3, "follows", leaves)
			b.beats("the better one", 1, "leads", none)
			b.beats("the next", 2, "follows", none)
			b.passes(5 * time.Second)
			b.beats("the lead again", 1, "leads", none)
			b.passes(19 * time.Second)
			b.beats("before the lead has run out", 2, "follows", none)
			b.passes(time.Second)
			b.beats("when it has run out", 2, "follows", none)
			b.beats("the lead that is heard again", 1, "leads", none)
			b.passes(59 * time.Second)
			b.beats("before the lead was not heard for a minute", 2, "follows", none)
			b.passes(time.Second)
			b.beats("when it was not heard for a minute", 2, "leads", none)
			b.beats("the one before", 1, "follows", none)
			b.hosts("after the lead moved", 1, "")
			b.passes(time.Minute)
			b.beats("one that lost the lead by silence", 1, "leads", none)
			b.beats("one that led and was silent", 2, "follows", none)
			b.beats("beside the one that was silent", 1, "leads", none)
			b.passes(6 * time.Minute)
			b.hosts("after all were silent", 2, "")
		},
		"one that lost the lead by silence": func(b *both) {
			b.join(applied())
			b.beats("the first", 1, "leads", none)
			b.passes(time.Minute)
			for _, c := range []struct{ when, want string }{{"soon after", "follows"}, {"long after", "leads"}} {
				b.beats("the second", 2, "leads", none)
				b.beats("the device", 3, "follows", none)
				b.beats("the second leaves", 2, "follows", leaves)
				b.beats("the one that was silent, "+c.when, 1, c.want, none)
				b.passes(5 * time.Minute)
			}
		},
		"the lead is handed on": func(b *both) {
			b.join(applied())
			b.beats("the first", 1, "leads", none)
			b.beats("the second", 2, "follows", none)
			b.beats("the device", 3, "follows", offers(`{"can_run":["tester"]}`))
			back := func(_ *side, by client.SignIn) (any, error) { return by.HandBack(b.Context(), "trial") }
			b.same("the first hands it back", 1, "", back)
			b.beats("the first after that", 1, "yields", none)
			b.beats("the second while the first has it", 2, "follows", none)
			b.beats("the first leaves", 1, "follows", leaves)
			n := b.beats("the second then", 2, "leads", none)
			b.names("a machine that is not there", 2, "not in this factory", n.Term, 99)
			b.names("one that handed it back", 2, "handed the role back", n.Term, 1)
			b.names("one without the role", 2, "was started with the roles", n.Term, 3)
			b.names("under an old number", 2, "412", n.Term-1, 1)
			b.names("by another machine", 1, "412", n.Term, 1)
			b.joins("the first joins as lead", 1, "", applied()[0], staff.Lead)
			b.names("one that does not serve", 2, "does not serve now", n.Term, 1)
			b.beats("the first serves", 1, "follows", none)
			b.names("the first", 2, "", n.Term, 1)
			b.beats("beside the one that was named", 2, "yields", none)
			b.beats("the second leaves", 2, "follows", leaves)
			b.beats("the one that was named", 1, "leads", none)
			b.joins("it is joined for work", 1, "", applied()[0], staff.Work)
			b.beats("once it is for work", 1, "yields", cloud.Beat{Duties: true})
			b.beats("a machine that has not joined", 4, "follows", none)
		},
		"after an outage": func(b *both) {
			b.join(applied())
			n := b.beats("the first", 1, "leads", none)
			b.beats("the second", 2, "follows", none)
			b.beats("work is given", 1, "leads", cloud.Beat{Term: n.Term, Gives: []cloud.Lease{{Event: 1, Host: 2}}})
			b.passes(30 * time.Second)
			b.beats("another asks first within the grace", 2, "follows", grace(time.Minute))
			b.beats("the one before within the grace", 1, "leads", grace(time.Minute))
			b.beats("the leases are kept", 2, "follows", none)
			b.passes(40 * time.Second)
			b.beats("another asks first again", 2, "follows", grace(5*time.Second))
			b.passes(6 * time.Second)
			b.beats("when the grace is over", 2, "follows", grace(5*time.Second))
			b.passes(15 * time.Second)
			b.beats("when the minute is over too", 2, "leads", none)
			b.beats("the one before after it", 1, "follows", grace(5*time.Second))
		},
		"a machine that is held back": func(b *both) {
			all := applied()
			b.join(all)
			short := offers(`{"load":{"short":{"measure":"free memory","why":"free memory is 9%","since":"2027-01-01T08:05:45Z"}}}`)
			takes := func(what string, who int, term uint64, most string) {
				b.Helper()
				all = ledger.Append(slices.Clone(all), ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: "satelle", ActorKind: ledger.KindSatelle, Host: "nut", Operation: engine.OpRunningSet,
					Evidence: `{"Changes":[{"Key":"max_stories","Machine":"attic","To":"` + most + `"}],"Reason":"because"}`})
				b.sends(what, who, "", term, all[len(all)-1:])
			}
			b.beats("the first", 1, "leads", none)
			b.beats("the first, short with no other", 1, "leads", short)
			b.beats("the second", 2, "follows", none)
			b.beats("the first beside one that can lead", 1, "yields", short)
			b.passes(30 * time.Second)
			b.beats("the second after a gap of the first", 2, "follows", none)
			b.beats("the first after its gap", 1, "yields", short)
			b.beats("the first gives it away", 1, "follows", cloud.Beat{Leaves: true, Offer: short.Offer})
			n := b.beats("the second then", 2, "leads", none)
			b.beats("the first, no longer short", 1, "follows", none)
			b.beats("the second beside it", 2, "leads", none)
			takes("the second is to take nothing", 2, n.Term, "0")
			b.beats("the second that takes nothing", 2, "yields", none)
			b.names("the second is named all the same", 2, "", n.Term, 2)
			b.beats("the second that was named", 2, "leads", none)
			takes("the second takes work again", 2, n.Term, "")
			b.beats("the second that takes work", 2, "leads", none)
			takes("the second is to take nothing anew", 2, n.Term, "0")
			b.beats("the second that is held back anew", 2, "yields", none)
			b.beats("the first is short too", 1, "follows", short)
			b.beats("the second when all are held back", 2, "leads", none)
			b.beats("the first can lead", 1, "follows", none)
			b.beats("the second beside one that can", 2, "yields", none)
			b.beats("the second gives it away", 2, "follows", leaves)
			n = b.beats("the first leads again", 1, "leads", none)
			takes("the second is no longer held back", 1, n.Term, "")
			b.beats("the second, soon after", 2, "follows", none)
			b.beats("the first beside it", 1, "leads", none)
			b.passes(6 * time.Minute)
			b.beats("the second, long after", 2, "leads", none)
		},
		"a role that changes": func(b *both) {
			first := applied()
			b.join(first)
			b.beats("the first", 1, "leads", none)
			b.sends("an event is sent", 1, "", 2, more(first, 1, "{}")[1:])
			cloudtest.Exec(b, b.owner,
				"INSERT INTO cloud.members (factory, account, name, role) SELECT id, account, 'ann', 'admin' FROM cloud.factories",
				"INSERT INTO cloud.accounts (namespace, subject, email, principal) SELECT namespace, 'sub-bo', 'bo@example.com', 'bo' FROM cloud.accounts LIMIT 1",
				"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, 'bo', 'admin' FROM cloud.factories f, cloud.accounts a WHERE a.principal = 'bo'",
				"UPDATE cloud.credentials SET account = (SELECT id FROM cloud.accounts WHERE principal = 'bo') WHERE id = 1")
			b.mem.Gives(1, "bo", "admin")
			b.beats("the lead of another person", 1, "leads", none)
			b.beats("the second", 2, "follows", none)
			for _, role := range []string{"developer", "helper", "guest", "user"} {
				cloudtest.Exec(b, b.owner, "UPDATE cloud.members SET role = '"+role+"' WHERE name = 'bo'")
				b.mem.Role("bo", role)
				b.sends("an event of a "+role, 1, map[bool]string{true: "404", false: "412"}[role == "user"], 2, more(first, 2, "{}")[2:])
				b.beats("a machine of a "+role, 1, map[bool]string{true: "404", false: "follows"}[role == "user"], cloud.Beat{Duties: true})
				n := b.beats("the lead beside a "+role, 2, "leads", cloud.Beat{Duties: true})
				b.beats("work for a "+role, 2, "leads", cloud.Beat{Term: n.Term, Duties: true, Gives: []cloud.Lease{{Event: 1, Turn: len(role), Host: 1}}})
			}
			cloudtest.Exec(b, b.owner, "UPDATE cloud.members SET role = 'admin' WHERE name = 'bo'", "UPDATE cloud.hosts SET does = 'watch' WHERE host = 1")
			b.mem.Role("bo", "admin")
			b.mem.Does(1, staff.Watch)
			b.beats("one that watches", 1, "follows", none)
			b.same("an order of it", 1, "403", func(_ *side, by client.SignIn) (any, error) {
				return by.Order(b.Context(), "trial", cloud.Order{ID: "one"})
			})
			b.same("a command of it", 1, "403", func(_ *side, by client.SignIn) (any, error) {
				return by.Command(b.Context(), "trial", cloud.Command{ID: "one", Act: "note"})
			})
			b.hosts("the list", 2, "")
		},
		"leases": func(b *both) {
			b.join(applied())
			n := b.beats("the first", 1, "leads", none)
			b.beats("the second", 2, "follows", none)
			gives := func(events ...uint64) cloud.Beat {
				beat := cloud.Beat{Term: n.Term}
				for _, e := range events {
					beat.Gives = append(beat.Gives, cloud.Lease{Event: e, Host: 2})
				}
				return beat
			}
			if given := b.beats("two are given", 1, "leads", gives(1, 2)); len(given.Leases) != 2 || given.Leases[0].Milliseconds != store.Lease.Milliseconds() {
				b.Errorf("the lead gave %+v", given.Leases)
			}
			b.beats("one is given twice", 1, "leads", gives(2, 3))
			b.beats("one is given to nobody", 1, "leads", cloud.Beat{Term: n.Term, Gives: []cloud.Lease{{Event: 9, Host: 99}}})
			b.beats("one is given without the lead", 2, "follows", gives(4))
			b.beats("one is given under an old number", 1, "leads", cloud.Beat{Term: n.Term - 1, Gives: []cloud.Lease{{Event: 5, Host: 2}}})
			b.beats("one is given to a machine that does not serve", 1, "leads", cloud.Beat{Term: n.Term, Gives: []cloud.Lease{{Event: 6, Host: 3}}})
			b.passes(8 * time.Second)
			b.beats("one is renewed and one has its result", 2, "follows", cloud.Beat{Holds: []cloud.Lease{{ID: 1}, {ID: 2, Result: "done"}}})
			b.beats("the first result stays", 2, "follows", cloud.Beat{Holds: []cloud.Lease{{ID: 2, Result: "other"}}})
			b.beats("one of another machine is not renewed", 1, "leads", cloud.Beat{Term: n.Term, Holds: []cloud.Lease{{ID: 3, Result: "mine"}}})
			b.beats("one is ended by another", 2, "follows", cloud.Beat{Term: n.Term, Ends: []int64{1}})
			b.beats("one is ended by the lead", 1, "leads", cloud.Beat{Term: n.Term, Ends: []int64{2}})
			b.passes(13 * time.Second)
			b.beats("what was not renewed has run out", 1, "leads", cloud.Beat{Term: n.Term})
			b.beats("the other machine leaves with one in hand", 2, "follows", cloud.Beat{Leaves: true, Holds: []cloud.Lease{{ID: 1}}})
			b.beats("and then", 1, "leads", cloud.Beat{Term: n.Term})
			b.passes(time.Minute)
			b.beats("the next lead finds them", 2, "leads", none)
		},
		"events": func(b *both) {
			all := more(applied(), 4, "{}")
			b.join(all)
			n := b.beats("the first", 1, "leads", none)
			b.sends("from the lead", 1, "", n.Term, all[1:3])
			b.sends("twice", 1, "", n.Term, all[1:3])
			b.sends("some of them twice", 1, "", n.Term, all[2:4])
			b.sends("with a gap", 1, "is next", n.Term, more(all, 1, "{}")[5:])
			b.sends("with another hash", 1, "409", n.Term, append(slices.Clone(all[:3]), more(all[:3], 1, `{"a":1}`)[3]))
			b.sends("that go on from another", 1, "another hash", n.Term, more(append(slices.Clone(all[:3]), more(all[:3], 1, `{"a":1}`)[3]), 1, "{}")[4:])
			b.sends("none", 1, "409", n.Term, nil)
			b.sends("from another machine", 2, "412", n.Term, all[4:])
			b.sends("under an old number", 1, "412", n.Term-1, all[4:])
			b.sends("without a number from another", 2, "412", 0, all[4:])
			b.sends("without a number from the lead", 1, "", 0, all[4:])
			b.same("they are read", 2, "", func(_ *side, by client.SignIn) (any, error) { return by.Events(b.Context(), "trial", 2) })
			b.same("the newest is read", 2, "", func(_ *side, by client.SignIn) (any, error) { return by.Head(b.Context(), "trial") })
			b.passes(time.Minute)
			b.sends("after the lead has run out", 1, "412", n.Term, more(all, 1, "{}")[5:])
			b.sends("without a number after it has run out", 2, "", 0, more(all, 1, "{}")[5:])
		},
		"machines with a key for work only": func(b *both) {
			all := more(applied(), 1, "{}")
			b.join(all)
			n := b.beats("the first", 1, "leads", none)
			b.sends("an event is added", 1, "", n.Term, all[1:])
			for who, offer := range []string{2: `{"items":1}`, 3: `{"session":"2027-01-01T08:05:45Z"}`} {
				if who > 1 {
					b.beats("a machine for work", who, "follows", offers(offer))
					b.changes("its key is for work", func(m *cloudtest.Memory) { m.OnlyWorks(int64(who), "barn") },
						"UPDATE cloud.credentials SET factory = 'trial', machine = 'barn', signed = '"+cloud.ByDevice+"' WHERE id = "+fmt.Sprint(who))
				}
			}
			b.same("it gives a command", 2, "gives no command", func(_ *side, by client.SignIn) (any, error) {
				return by.Command(b.Context(), "trial", cloud.Command{ID: "1", Act: "note", Args: []string{"x"}, By: "ann", Kind: ledger.KindPerson})
			})
			b.beats("work is given", 1, "leads", cloud.Beat{Term: n.Term, Gives: []cloud.Lease{{Event: 1, Host: 2}}})
			b.passes(10 * time.Minute)
			b.hosts("before they have left the list", 1, "")
			b.passes(time.Second)
			b.hosts("when they have left the list", 1, "")
			b.hosts("as one that left sees it", 2, "")
			n = b.beats("the first while one of them has work", 1, "leads", none)
			n = b.beats("as the lead", 1, "leads", cloud.Beat{Term: n.Term})
			b.beats("once the work has ended", 1, "leads", cloud.Beat{Term: n.Term, Ends: []int64{1}})
			b.beats("after that", 1, "leads", cloud.Beat{Term: n.Term})
			order := func(_ *side, by client.SignIn) (any, error) {
				return by.Order(b.Context(), "trial", cloud.Order{ID: "2", What: cloud.OrderTrouble, About: "sto_1"})
			}
			b.same("one that left gives an order", 2, "", order)
			b.beats("the first with that order", 1, "leads", cloud.Beat{Term: n.Term})
			b.beats("one is heard with a later session", 1, "leads", cloud.Beat{Term: n.Term, Offer: offertest.Of(`{"session":"2027-01-01T09:05:45Z"}`)})
			b.beats("one comes back", 3, "follows", offers(`{"items":1}`))
			b.hosts("when one is back", 1, "")
		},
		"what a test changes by hand": func(b *both) {
			b.join(applied())
			n := b.beats("the first", 1, "leads", none)
			b.beats("the second", 2, "follows", offers(`{"items":1}`))
			changes := b.changes
			changes("another name", func(m *cloudtest.Memory) { m.Renamed(2, "barn", cloud.ByDevice) }, "UPDATE cloud.credentials SET machine = 'barn', signed = '"+cloud.ByDevice+"' WHERE id = 2")
			changes("another offer", func(m *cloudtest.Memory) { m.Offers(2, `{"items":3}`) }, `UPDATE cloud.hosts SET offer = '{"items":3}' WHERE host = 2`)
			changes("seen later", func(m *cloudtest.Memory) { m.Seen(2, b.at.Add(time.Hour)) }, "UPDATE cloud.hosts SET seen = clock_timestamp() + interval '1 hour' WHERE host = 2")
			changes("serves no more", func(m *cloudtest.Memory) { m.Serves(2, b.at) }, "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
			b.beats("the second again", 2, "follows", none)
			changes("work that was given", func(m *cloudtest.Memory) { m.Lends(2, 1, 5, b.at.Add(time.Hour), "done") },
				"INSERT INTO cloud.leases (factory, event, turn, host, until, result) SELECT factory, 1, 5, 2, clock_timestamp() + interval '1 hour', 'done' FROM cloud.primes")
			b.beats("the first with that work", 1, "leads", cloud.Beat{Term: n.Term})
			changes("the work ends", func(m *cloudtest.Memory) { m.LeasesEnd(2) }, "UPDATE cloud.leases SET until = clock_timestamp() WHERE host = 2", "UPDATE cloud.hosts SET serves = clock_timestamp() WHERE host = 2")
			b.beats("the first once it has ended", 1, "leads", cloud.Beat{Term: n.Term})
			by := "interval '30 seconds'"
			changes("time passes", func(m *cloudtest.Memory) { m.Passes(30 * time.Second) }, "UPDATE cloud.primes SET until = until - "+by,
				"UPDATE cloud.hosts SET seen = seen - "+by+", serves = serves - "+by+", grace = grace - "+by, "UPDATE cloud.leases SET until = until - "+by)
			b.beats("the second within the grace", 2, "follows", grace(time.Minute))
			changes("a longer grace", func(m *cloudtest.Memory) { m.Spares(1, time.Hour) }, "UPDATE cloud.hosts SET grace = grace + interval '1 hour' WHERE host = 1")
			b.passes(10 * time.Minute)
			b.beats("the second within the longer grace", 2, "follows", none)
			b.beats("the first within the longer grace", 1, "leads", none)
			changes("another is to lead", func(m *cloudtest.Memory) { m.LeadEndsBut(2) }, "UPDATE cloud.primes SET until = least(until, clock_timestamp() - interval '1 minute') WHERE host <> 2")
			b.beats("the second then", 2, "", none)
			changes("an event is altered", func(m *cloudtest.Memory) { m.Alters(1, "altered") }, `UPDATE cloud.events SET event = replace(event, '"`+staff.Applied+`"', '"altered"') WHERE sequence = 1`)
			b.same("the altered event is read", 1, "", func(_ *side, by client.SignIn) (any, error) { return by.Events(b.Context(), "trial", 0) })
			changes("a key is revoked", func(m *cloudtest.Memory) { m.Revoked(2) }, "DELETE FROM cloud.credentials WHERE id = 2")
			b.beats("the machine without its key", 2, "401", none)
			b.beats("the one that is left", 1, "leads", none)
		},
		"orders and commands": func(b *both) {
			b.join(applied())
			orders := func(what string, want, id string) {
				b.Helper()
				b.same(what, 2, want, func(_ *side, by client.SignIn) (any, error) {
					return by.Order(b.Context(), "trial", cloud.Order{ID: id, What: cloud.OrderTrouble, About: "sto_1"})
				})
			}
			commands := func(what string, who int, want, id string) {
				b.Helper()
				b.same(what, who, want, func(_ *side, by client.SignIn) (any, error) {
					return by.Command(b.Context(), "trial", cloud.Command{ID: id, Act: "note", Args: []string{"x"}, By: "ann", Kind: ledger.KindPerson})
				})
			}
			reads := func(what string, who int, want, id string) {
				b.Helper()
				b.same(what, who, want, func(_ *side, by client.SignIn) (any, error) { return by.Commanded(b.Context(), "trial", id) })
			}
			withdraws := func(what, want, id string) {
				b.Helper()
				b.same(what, 2, want, func(_ *side, by client.SignIn) (any, error) { return by.Withdraw(b.Context(), "trial", id) })
			}
			commands("a command without a lead", 2, "no machine leads now", "early")
			n := b.beats("the first", 1, "leads", none)
			commands("a command for a lead that takes none", 2, "needs a newer satelle", "early")
			leads := func(what string, answers ...cloud.Answer) {
				b.Helper()
				b.beats(what, 1, "leads", cloud.Beat{Term: n.Term, Commands: true, Answers: answers})
			}
			leads("the lead takes commands")
			orders("an order", "", "one")
			orders("the same order", "", "one")
			commands("a command", 2, "", "two")
			commands("a command with the ID of an order", 2, "used for something else", "one")
			orders("an order with the ID of a command", "used for something else", "two")
			reads("before it is handed out", 2, "", "two")
			b.beats("another machine gets neither", 2, "follows", cloud.Beat{Term: n.Term, Commands: true})
			leads("both are handed out")
			reads("after it is handed out", 2, "", "two")
			reads("by another machine", 1, "404", "two")
			leads("both are answered", cloud.Answer{ID: "one", Story: "sto_1"}, cloud.Answer{ID: "two", Out: []byte("out"), Exit: new(int)})
			orders("the answer to the order", "", "one")
			reads("the answer to the command", 2, "", "two")
			commands("a command that is withdrawn", 2, "", "three")
			withdraws("before it is handed out", "", "three")
			commands("the same command again", 2, "was withdrawn", "three")
			leads("nothing is handed out")
			commands("one that is withdrawn late", 2, "", "four")
			leads("it is handed out")
			withdraws("after it is handed out", "", "four")
			orders("an order nobody waits for", "", "five")
			b.passes(19 * time.Second)
			leads("it is there for a while")
			b.passes(2 * time.Second)
			leads("and then not")
			reads("a command that ran out", 2, "404", "two")
			withdraws("one that ran out", "404", "four")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			do(newBoth(t))
		})
	}
}

func TestTheServerInMemoryTellsOfWorkAndOfItsResult(t *testing.T) {
	t.Parallel()
	b := newBoth(t)
	b.join(applied())
	n := b.beats("the first", 1, "leads", cloud.Beat{})
	b.beats("the second", 2, "follows", cloud.Beat{})
	for _, s := range []*side{b.real, b.held} {
		heard := make([]chan struct{}, 2)
		opened := make(chan struct{}, 2)
		for i := range heard {
			heard[i] = make(chan struct{}, 100)
			by := client.SignIn{Server: s.hub, Hub: s.hub, Token: s.tokens[i]}
			go by.Listen(t.Context(), "trial", func() { opened <- struct{}{} }, func() { heard[i] <- struct{}{} })
		}
		hears := func(what string, i int) {
			t.Helper()
			select {
			case <-heard[i]:
			case <-time.After(testutil.Patience):
				t.Fatalf("%s: %s is not told", s.hub, what)
			}
		}
		for i := range heard {
			<-opened
			hears("a machine that begins to listen", i)
		}
		beat := func(i int, beat cloud.Beat) cloud.Naming {
			t.Helper()
			got, err := client.SignIn{Server: s.hub, Hub: s.hub, Token: s.tokens[i]}.Beat(t.Context(), "trial", beat)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		given := beat(0, cloud.Beat{Term: n.Term, Gives: []cloud.Lease{{Event: 1, Host: 2}}})
		hears("the machine that work is given to", 1)
		beat(1, cloud.Beat{Holds: []cloud.Lease{{ID: given.Leases[0].ID, Result: "done"}}})
		hears("the lead of a result", 0)
	}
}
