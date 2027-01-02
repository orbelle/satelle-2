package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (s stage) joined(t *testing.T, account int64, as string) store.Machine {
	t.Helper()
	var token string
	if as == cloud.ByKey {
		token = s.withKey(t, s.key(t, account, store.Secret(), "trial"), "")
	} else {
		token = s.signIn(t, account, "", as)
	}
	who, err := s.hub.Who(t.Context(), token)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	return who
}

func (s stage) beat(t *testing.T, who store.Machine, leaves bool) cloud.Naming {
	t.Helper()
	n, err := s.hub.Beat(t.Context(), who, "trial", cloud.Beat{Leaves: leaves})
	must(t, err)
	return n
}

func (s stage) lapse(t *testing.T) {
	t.Helper()
	cloudtest.Exec(t, s.Owner, "UPDATE cloud.primes SET until = clock_timestamp() - interval '1 minute'", "UPDATE cloud.hosts SET serves = clock_timestamp()")
}

func TestAC2AHostOfAPersonOrAKeyComesBeforeADeviceAndOneThatHandedBackComesLast(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ first, offer string }{{"person", ""}, {"key", ""}, {"person", `{"can_run":["orchestrator","tester"]}`}, {"key", `{"can_run":["orchestrator","tester"]}`}, {"person", `{"can_run":["lead","tester"]}`}, {"key", `{"can_run":["lead"]}`}} {
		first := c.first
		s := open(t)
		beat := func(who store.Machine, leaves bool) cloud.Naming {
			t.Helper()
			return s.with(t, who, cloud.Beat{Leaves: leaves, Offer: offertest.Of(c.offer)})
		}
		account, _ := s.ann(t)
		device, better := s.joined(t, account, "device"), s.joined(t, account, first)
		n := beat(device, false)
		if !n.Prime || n.Yield || n.Milliseconds != store.Lease.Milliseconds() || len(n.Hosts) != 2 || n.Hosts[0].ForWork || n.Hosts[1].ForWork {
			t.Fatalf("AC2: a device that serves alone: %+v", n)
		}
		if other := beat(better, false); other.Prime || other.Term != n.Term || !other.Hosts[0].Prime || !other.Hosts[1].This {
			t.Fatalf("AC2: two are prime: %+v", other)
		}
		if again := beat(device, false); !again.Prime || !again.Yield || again.Milliseconds >= n.Milliseconds {
			t.Errorf("AC2: a device beside a host of a %s is not asked to hand over: %+v", first, again)
		}
		beat(device, true)
		if beat(device, false).Prime {
			t.Errorf("AC2: a device is named while a host of a %s serves", first)
		}
		after := beat(better, false)
		if !after.Prime || after.Term <= n.Term {
			t.Fatalf("AC2: the host of a %s: %+v after %+v", first, after, n)
		}
		hosts, err := s.hub.HandBack(t.Context(), better, "trial")
		if err != nil || !hosts[1].HandedBack {
			t.Fatalf("AC2: %+v %v", hosts, err)
		}
		if !beat(better, false).Yield {
			t.Error("AC2: the role was handed back and stays")
		}
		beat(better, true)
		if !beat(device, false).Prime || beat(better, false).Prime {
			t.Error("AC2: a host that handed back is chosen while another can be")
		}
		s.lapse(t)
		if !beat(better, false).Prime {
			t.Error("AC2: a host that handed back is not chosen when no other can be")
		}
	}
}

var onlyTests = offertest.Of(`{"can_run":["tester"]}`)

func TestAMachineStartedWithoutOrchestratorLeadsOnlyWhileNoOtherCan(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	others := map[string]store.Machine{}
	for _, as := range []string{cloud.ByPerson, cloud.ByKey, cloud.ByDevice} {
		others[as] = s.joined(t, account, as)
	}
	others["key for work"] = s.box(t, account)
	boxes := map[string]store.Machine{cloud.ByPerson: s.joined(t, account, cloud.ByPerson), cloud.ByDevice: s.joined(t, account, cloud.ByDevice), "key for work": s.box(t, account)}
	hands := func(t *testing.T, who store.Machine, back bool) {
		t.Helper()
		must(t, s.does(t, who, ""))
		if back {
			_, err := s.hub.HandBack(t.Context(), who, "trial")
			must(t, err)
		}
	}
	for signed, box := range boxes {
		asks := func(t *testing.T, leaves bool) cloud.Naming {
			t.Helper()
			return s.with(t, box, cloud.Beat{Offer: onlyTests, Leaves: leaves})
		}
		for as, other := range others {
			for _, handed := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
				t.Run(fmt.Sprintf("box by %s handed back %t, other by %s handed back %t", signed, handed[0], as, handed[1]), func(t *testing.T) {
					hands(t, box, handed[0])
					hands(t, other, handed[1])
					first := asks(t, false)
					if !first.Prime || first.Yield {
						t.Fatalf("alone it is told %+v", first)
					}
					if n := s.beat(t, other, false); n.Prime {
						t.Fatalf("two are prime: %+v", n)
					}
					if n := asks(t, false); !n.Prime || !n.Yield {
						t.Errorf("beside a machine that can lead it is told %+v", n)
					}
					asks(t, true)
					if n := asks(t, false); n.Prime {
						t.Errorf("it is named while another can lead: %+v", n)
					}
					next := s.beat(t, other, false)
					if !next.Prime || next.Yield || next.Term <= first.Term {
						t.Errorf("the machine that can lead is told %+v after %+v", next, first)
					}
					if n := asks(t, false); n.Prime {
						t.Errorf("two are prime: %+v", n)
					}
					s.stays(t, "beside one started without orchestrator", other, next.Term)
					s.beat(t, other, true)
					if n := asks(t, false); !n.Prime || n.Yield {
						t.Errorf("when the other has left it is told %+v", n)
					}
					asks(t, true)
				})
			}
		}
	}
	works := others[cloud.ByPerson]
	must(t, s.does(t, works, staff.Work))
	s.beat(t, works, false)
	for range 2 {
		if n := s.with(t, boxes["key for work"], cloud.Beat{Offer: onlyTests}); !n.Prime || n.Yield {
			t.Errorf("beside a machine that only works it is told %+v", n)
		}
	}
}

func TestAC2TwoCopiesOfTheHubNeverNameTwo(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	copied, err := store.OpenHub(t.Context(), s.Hub, nil)
	must(t, err)
	t.Cleanup(copied.Close)
	var hosts []store.Machine
	for range 6 {
		hosts = append(hosts, s.joined(t, account, "device"))
	}
	last := uint64(0)
	for round := range 8 {
		var all sync.WaitGroup
		var mu sync.Mutex
		var terms []uint64
		for i, who := range hosts {
			hub := []*store.Hub{s.hub, copied}[i%2]
			offer := []offertest.Received{{}, shortNow}[(round+i/2)%2]
			all.Go(func() {
				n, err := hub.Beat(t.Context(), who, "trial", cloud.Beat{Offer: offer})
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					t.Error(err)
				} else if n.Prime {
					terms = append(terms, n.Term)
				}
			})
		}
		all.Wait()
		if len(terms) != 1 || terms[0] <= last {
			t.Fatalf("AC2: the primes named at once have the numbers %v, after %d", terms, last)
		}
		last = terms[0]
		s.lapse(t)
	}
}

func TestAC3TheDatabaseTakesEventsOnlyFromThePrimeUnderItsNumber(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	one, two := s.joined(t, account, "person"), s.joined(t, account, "person")
	events := cloudtest.Ledger(5, "{}")
	add := func(who store.Machine, term uint64, from, to int) error {
		_, err := s.hub.Add(t.Context(), who, "trial", term, events[from:to])
		return err
	}
	first := s.beat(t, one, false).Term
	must(t, add(one, first, 1, 2))
	for name, err := range map[string]error{"another host": add(two, first, 2, 3), "a number that nobody was given": add(one, first+1, 2, 3), "a host with no number": add(two, 0, 2, 3)} {
		if !errors.Is(err, store.ErrNotPrime) {
			t.Errorf("AC3: %s: %v", name, err)
		}
	}
	s.lapse(t)
	if err := add(one, first, 2, 3); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("AC3: after its time: %v", err)
	}
	again := s.beat(t, one, false)
	if !again.Prime || again.Term <= first {
		t.Fatalf("AC3: a host that is named again after its time has number %d after %d", again.Term, first)
	}
	if err := add(one, first, 2, 3); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("AC3: the number of the naming before, from the same host: %v", err)
	}
	if renewed := s.beat(t, one, false); renewed.Term != again.Term {
		t.Errorf("AC2: a renewal within the time changes the number from %d to %d", again.Term, renewed.Term)
	}
	s.lapse(t)
	_, err := connect(t, s.Hub).Exec(t.Context(), "UPDATE cloud.primes SET until = clock_timestamp() + interval '1 minute'")
	var late *pgconn.PgError
	if !errors.As(err, &late) || late.Code != "SP001" {
		t.Errorf("AC3: the database takes a renewal after the time without a new number: %v", err)
	}
	second := s.beat(t, two, false).Term
	if second <= first {
		t.Fatalf("AC3: the number went from %d to %d", first, second)
	}
	if err := add(one, first, 2, 3); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("AC3: an earlier number: %v", err)
	}
	must(t, add(two, second, 2, 3))

	hub := connect(t, s.Hub)
	insert := "INSERT INTO cloud.events (factory, sequence, hash, event, term, host) SELECT id, 9, '', '', %d, %d FROM cloud.factories"
	for name, statement := range map[string]string{
		"an earlier number": fmt.Sprintf(insert, first, one.Host), "another host": fmt.Sprintf(insert, second, one.Host), "no number": "INSERT INTO cloud.events (factory, sequence, hash, event) SELECT id, 9, '', '' FROM cloud.factories",
		"a second prime":        fmt.Sprintf("UPDATE cloud.primes SET host = %d, term = term + 1", one.Host),
		"a number that falls":   "UPDATE cloud.primes SET term = term - 1",
		"a name with no number": fmt.Sprintf("UPDATE cloud.primes SET host = %d", one.Host),
	} {
		_, err := hub.Exec(t.Context(), statement)
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != "SP001" {
			t.Errorf("AC3: the database takes %s from the role of the hub: %v", name, err)
		}
	}
}

func TestAC2ASignInThatIsReplacedStaysTheSameHostAndOneThatIsRevokedIsNoHost(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	token := s.token(t, account, "")
	who, err := s.hub.Who(t.Context(), token)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	other := s.joined(t, account, "person")
	s.beat(t, who, false)
	token = s.token(t, account, token)
	if again, err := s.hub.Who(t.Context(), token); err != nil || again != who || !s.beat(t, who, false).Prime {
		t.Fatalf("a new sign-in is another host: %+v %v", again, err)
	}
	keyed := s.withKey(t, s.key(t, account, "ci", "trial"), token)
	limited, err := s.hub.Who(t.Context(), keyed)
	must(t, err)
	if n := s.beat(t, limited, false); limited.Host != who.Host || limited.Only != "trial" || !n.Prime || n.Hosts[0].Signed != cloud.ByKey {
		t.Errorf("a sign-in with a key in place of a person's is another host, or keeps how it signed in: %+v %+v", limited, n)
	}
	token = s.token(t, account, keyed)
	if again, err := s.hub.Who(t.Context(), token); err != nil || again != who {
		t.Errorf("a person's sign-in in place of one with a key: %+v %v", again, err)
	}
	must(t, s.server.RevokeKey(t.Context(), account, "ci"))
	if n := s.beat(t, who, false); !n.Prime || n.Hosts[0].Signed != cloud.ByPerson {
		t.Errorf("a person's sign-in ends with the key that it replaced: %+v", n)
	}
	must(t, s.server.Revoke(t.Context(), token))
	if n := s.beat(t, other, false); !n.Prime || len(n.Hosts) != 1 {
		t.Errorf("a host whose sign-in is revoked still counts: %+v", n)
	}
}

func TestAC3AHostKeepsItsVersionItsAgentsAndWhoSignedItIn(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	who := s.joined(t, account, "person")
	at := time.Date(2026, 12, 22, 1, 2, 3, 0, time.UTC)
	for name, agents := range map[string][]cloud.Agent{"not told": nil, "none": {}, "one": {{Name: "scribe", Program: "quill", Model: "goose", Fallback: "clerk",
		State: cloud.AtLimit, Reason: "enough", Until: at.Add(time.Hour), Checked: at}}} {
		n, err := s.hub.Beat(t.Context(), who, "trial", cloud.Beat{Version: "v2.4.0", Agents: agents})
		must(t, err)
		hosts, err := s.server.Hosts(t.Context(), account, "trial")
		must(t, err)
		if len(hosts) != 1 || hosts[0].Principal != "ann" || hosts[0].Gone {
			t.Fatalf("AC3: %+v", hosts)
		}
		for _, h := range []cloud.Host{n.Hosts[0], hosts[0]} {
			if h.Principal != "ann" || h.Version != "v2.4.0" || (h.Agents == nil) != (agents == nil) || !slices.Equal(h.Agents, agents) {
				t.Errorf("AC3: %s: %+v", name, h)
			}
		}
	}
}

func TestAC6AHostThatIsNotSeenForOneLeaseIsGone(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	one, two := s.joined(t, account, "person"), s.joined(t, account, "person")
	s.beat(t, two, true)
	if n := s.beat(t, one, false); n.Hosts[0].Gone || n.Hosts[1].Gone {
		t.Errorf("AC6: a host that was seen just now is gone: %+v", n.Hosts)
	}
	cloudtest.Exec(t, s.Owner, fmt.Sprintf("UPDATE cloud.hosts SET seen = clock_timestamp() - interval '%d seconds' WHERE host = %d", int(store.Lease.Seconds())+1, two.Host))
	if n := s.beat(t, one, false); n.Hosts[0].Gone || !n.Hosts[1].Gone {
		t.Errorf("AC6: %+v", n.Hosts)
	}
}

func TestAC7MigrateTakesADatabaseOfTheReleaseBefore(t *testing.T) {
	t.Parallel()
	d := cloudtest.Before(t)
	events := cloudtest.Ledger(4, "{}")
	cloudtest.Hold(t, d.Owner, 1, events[:2])
	server := d.Open(t, cloudtest.Ann, silent)
	t.Cleanup(server.Close)
	if at, err := server.Known(t.Context()); err != nil || at != 50 {
		t.Fatalf("AC7: %d %v", at, err)
	}
	cloudtest.Hold(t, d.Hub, 1, events[2:3])
	hub, err := store.OpenHub(t.Context(), d.Hub, nil)
	must(t, err)
	t.Cleanup(hub.Close)
	who, err := hub.Who(t.Context(), "the token of v2.3.4")
	must(t, err)
	if head, err := hub.Add(t.Context(), who, "trial", 0, events[3:]); err != nil || head.Sequence != 4 {
		t.Errorf("AC7: the host that joined before sends without a number: %+v %v", head, err)
	}
	_, err = connect(t, d.Hub).Exec(t.Context(), "INSERT INTO cloud.events (factory, sequence, hash, event) VALUES (1, 5, '', '')")
	var refused *pgconn.PgError
	if !errors.As(err, &refused) || refused.Code != "SP001" {
		t.Errorf("AC7: the hub of the release before adds an event after a host was named: %v", err)
	}
	if got, err := server.Events(t.Context(), 1, "trial", 0); err != nil || !slices.Equal(got, events) {
		t.Errorf("AC7: %+v %v", got, err)
	}
	hosts, err := server.Hosts(t.Context(), 1, "trial")
	if err != nil || len(hosts) != 1 || hosts[0].Signed != cloud.ByPerson || hosts[0].Machine != "nut" || !hosts[0].Prime {
		t.Errorf("AC7: %+v %v", hosts, err)
	}
	if n := count(t, connect(t, d.Owner), "SELECT count(*) FROM cloud.hosts WHERE seen > clock_timestamp() - interval '1 minute'"); n != 1 {
		t.Errorf("AC7: %d hosts were seen just now", n)
	}
}

func TestAC2AHostWithAKeyForWorkRecordsNoActOfAPersonButOneSentInTheBrowser(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	who, err := d.hub.Who(t.Context(), d.withKey(t, d.keyOf(t, d.ann.ID, "remotes", "trial", true), ""))
	must(t, err)
	_, err = d.hub.Join(t.Context(), who, "trial", d.events[0], "")
	must(t, err)
	event := func(kind, actor, act string) ledger.Event {
		return ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: actor, ActorKind: kind, Session: act, Operation: "noted", Evidence: "{}"}
	}
	add := func(term uint64, more ...ledger.Event) error {
		all := slices.Clone(d.events)
		for _, e := range more {
			all = ledger.Append(all, e)
		}
		_, err := d.hub.Add(t.Context(), who, "trial", term, all[len(d.events):])
		if err == nil {
			d.events = all
		}
		return err
	}
	own := event(ledger.KindSatelle, "satelle", "")
	if n := d.beat(t, who, false); n.Prime {
		t.Fatalf("AC2: it is prime beside a host of a person: %+v", n)
	}
	if err := add(d.term, own); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("AC2: it records while another is prime: %v", err)
	}
	d.beat(t, d.prime, true)
	term := d.beat(t, who, false).Term
	if n := d.beat(t, d.prime, false); n.Prime {
		t.Fatalf("AC2: two are prime: %+v", n)
	}
	if !d.beat(t, who, false).Yield {
		t.Error("AC2: it does not yield to a host of a person")
	}
	d.beat(t, d.prime, true)
	must(t, add(term, own))
	d.send("act_a", "act_b", "act_c")
	person := func(actor, act string) ledger.Event { return event(ledger.KindPerson, actor, act) }
	refused := func(name string, more ...ledger.Event) {
		t.Helper()
		if err := add(term, more...); !errors.Is(err, store.ErrPerson) {
			t.Errorf("AC2: %s: %v", name, err)
		}
	}
	refused("an act that was not handed out", person("ann", "act_a"))
	if given := d.with(t, who, cloud.Beat{Term: term, Acts: true}).Acts; len(given) != 3 {
		t.Fatalf("AC2: it is given %+v", given)
	}
	refused("an event of a person with no act", own, person("ann", ""))
	refused("an act that nobody sent", person("ann", "act_x"))
	refused("an act of another person", person("eve", "act_a"))
	refused("one act used twice at once", person("ann", "act_a"), person("ann", "act_a"))
	must(t, add(term, person("ann", "act_a"), own, person("ann", "act_b")))
	refused("an act that is used", person("ann", "act_a"))
	if d.act("act_a").Event != 3 || d.act("act_b").Event != 5 || d.act("act_c").Event != 0 {
		t.Errorf("AC2: the acts are %+v %+v %+v", d.act("act_a"), d.act("act_b"), d.act("act_c"))
	}
}

func (s stage) enters(t *testing.T, token string) store.Machine {
	t.Helper()
	who, err := s.hub.Who(t.Context(), token)
	must(t, err)
	_, err = s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], "")
	must(t, err)
	return who
}

func (s stage) unseen(t *testing.T, d time.Duration, machines ...store.Machine) {
	t.Helper()
	for _, who := range machines {
		cloudtest.Exec(t, s.Owner, fmt.Sprintf("UPDATE cloud.hosts SET seen = clock_timestamp() - interval '%d seconds', serves = clock_timestamp() - interval '%d seconds' WHERE host = %d", int(d.Seconds()), int(d.Seconds()), who.Host))
	}
}

func idsOf(hosts []cloud.Host) (ids []int64) {
	for _, h := range hosts {
		ids = append(ids, h.ID)
	}
	return ids
}

func TestAMachineThatAPersonSignedInStaysInTheListHoweverLongItIsOff(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime := s.joined(t, account, cloud.ByPerson)
	off := []store.Machine{s.joined(t, account, cloud.ByPerson), s.joined(t, account, cloud.ByKey), s.joined(t, account, cloud.ByDevice), s.joined(t, account, cloud.ByDevice)}
	s.with(t, off[3], cloud.Beat{Offer: offertest.Of(`{"places":1,"remote":"rem_old"}`)})
	s.unseen(t, 400*24*time.Hour, off...)
	want := []int64{prime.Host}
	for _, who := range off {
		want = append(want, who.Host)
	}
	if got := idsOf(s.beat(t, prime, false).Hosts); !slices.Equal(got, want) {
		t.Errorf("after 400 days %v are listed, and not %v", got, want)
	}
}

func TestAMachineWithAKeyForWorkLeavesTheListWhenItIsNotSeenForTenMinutes(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	_, prime := s.serves(t, account, "trial")
	box := s.enters(t, s.withKey(t, s.keyOf(t, account, "remotes", "trial", true), ""))
	guest := s.enters(t, s.withKey(t, s.keyOf(t, account, "guests", "trial", true), ""))
	lists := func(when string, want ...int64) {
		t.Helper()
		asked, err := s.hub.Hosts(t.Context(), prime, "trial")
		must(t, err)
		shown, err := s.server.Hosts(t.Context(), account, "trial")
		must(t, err)
		for where, hosts := range map[string][]cloud.Host{"the prime": s.beat(t, prime, false).Hosts, "a machine that asks": asked, "the web": shown} {
			if got := idsOf(hosts); !slices.Equal(got, want) {
				t.Errorf("%s: %s lists %v, and not %v", when, where, got, want)
			}
		}
	}
	s.unseen(t, 9*time.Minute, box, guest)
	lists("after 9 minutes", prime.Host, box.Host, guest.Host)
	s.unseen(t, 11*time.Minute, box, guest)
	lists("after 11 minutes", prime.Host)
	own, err := s.hub.Hosts(t.Context(), box, "trial")
	must(t, err)
	if got := idsOf(own); !slices.Equal(got, []int64{prime.Host, box.Host}) || thisIn(t, own).ID != box.Host {
		t.Errorf("a machine that asks while it has left lists %v", got)
	}
}

func TestAMachineThatLeftIsListedAndGetsWorkAgainWhenItIsSeen(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime := s.joined(t, account, cloud.ByPerson)
	term := s.beat(t, prime, false).Term
	token := s.withKey(t, s.keyOf(t, account, "remotes", "trial", true), "")
	box := s.enters(t, token)
	s.beat(t, box, false)
	gives := func(event uint64) cloud.Naming {
		t.Helper()
		return s.with(t, prime, cloud.Beat{Term: term, Gives: []cloud.Lease{{Event: event, Host: box.Host}}})
	}
	s.unseen(t, 11*time.Minute, box)
	if n := gives(1); len(n.Leases) != 0 || len(n.Hosts) != 1 {
		t.Fatalf("while it has left it is given %+v, and %v are listed", n.Leases, idsOf(n.Hosts))
	}
	again, err := s.hub.Who(t.Context(), token)
	must(t, err)
	s.beat(t, again, false)
	n := gives(2)
	if got := idsOf(n.Hosts); again.Host != box.Host || !slices.Equal(got, []int64{prime.Host, box.Host}) {
		t.Errorf("machine %d is seen again as %d, and %v are listed", box.Host, again.Host, got)
	}
	if len(n.Leases) != 1 || n.Leases[0].Host != box.Host || n.Leases[0].Milliseconds <= 0 {
		t.Errorf("seen again it is given %+v", n.Leases)
	}
}

func TestAMachineThatLeftIsStillToldOfWhileItAloneKnowsWhenASessionWasLastHeard(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime := s.joined(t, account, cloud.ByPerson)
	s.beat(t, prime, false)
	key := s.keyOf(t, account, "remotes", "trial", true)
	early, late := s.enters(t, s.withKey(t, key, "")), s.enters(t, s.withKey(t, key, ""))
	hears := func(who store.Machine, at string) cloud.Naming {
		t.Helper()
		return s.with(t, who, cloud.Beat{Offer: offertest.Of(`{"session":"2026-12-25T` + at + `Z"}`)})
	}
	hears(early, "10:00:00")
	hears(late, "10:00:00.5")
	s.unseen(t, 11*time.Minute, early, late)
	for when, n := range map[string]cloud.Naming{"nothing": s.beat(t, prime, false), "an earlier time": hears(prime, "09:00:00")} {
		if !slices.Equal(idsOf(n.Hosts), []int64{prime.Host}) || !slices.Equal(idsOf(n.Left), []int64{late.Host}) {
			t.Errorf("a prime that knows %s is told of %v, and of %v that left", when, idsOf(n.Hosts), idsOf(n.Left))
		}
	}
	if n := hears(prime, "10:00:00.5"); len(n.Left) != 0 {
		t.Errorf("a prime that knows the time is told of %v that left", idsOf(n.Left))
	}
}

func TestAC3AHostForWorkRecordsNoActOfAClientThatNobodySent(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	who, err := d.hub.Who(t.Context(), d.withKey(t, d.keyOf(t, d.ann.ID, "remotes", "trial", true), ""))
	must(t, err)
	_, err = d.hub.Join(t.Context(), who, "trial", d.events[0], "")
	must(t, err)
	d.beat(t, d.prime, true)
	term := d.beat(t, who, false).Term
	client := d.letIn()
	d.send("act_ann")
	must(t, d.sendFor(client, cloud.Act{ID: "act_claude", What: cloud.ActMove, About: "sto_1", To: "there", For: 7}, false))
	must(t, d.sendFor(client, cloud.Act{ID: "act_only", What: cloud.ActAnswer, About: "sto_1", For: 7, Answer: cloud.Yes}, true))
	on := cloud.Web
	add := func(kind, actor, act string) error {
		all := ledger.Append(slices.Clone(d.events), ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: actor, ActorKind: kind, Session: act, Host: on, Operation: "noted", Evidence: "{}"})
		_, err := d.hub.Add(t.Context(), who, "trial", term, all[len(d.events):])
		if err == nil {
			d.events = all
		}
		return err
	}
	refused := func(name, kind, actor, act string) {
		t.Helper()
		if err := add(kind, actor, act); !errors.Is(err, store.ErrPerson) {
			t.Errorf("AC3: %s: %v", name, err)
		}
	}
	refused("an act that was not handed out", ledger.KindAgent, "Trial for ann", "act_claude")
	if given := d.with(t, who, cloud.Beat{Term: term, Acts: true, Clients: true}).Acts; len(given) != 2 {
		t.Fatalf("AC3: it is given %+v", given)
	}
	refused("an act that nobody sent", ledger.KindAgent, "Trial for ann", "act_x")
	refused("an act on the web with no number", ledger.KindAgent, "Trial for ann", "")
	refused("what waits for the person", ledger.KindAgent, "Trial for ann", "act_only")
	refused("another client", ledger.KindAgent, "Other for ann", "act_claude")
	refused("the act of a client as the person's", ledger.KindPerson, "ann", "act_claude")
	refused("the act of a client as a person's of its name", ledger.KindPerson, "Trial for ann", "act_claude")
	refused("the act of the person as a client's", ledger.KindAgent, "ann", "act_ann")
	must(t, add(ledger.KindAgent, "Trial for ann", "act_claude"))
	must(t, add(ledger.KindPerson, "ann", "act_ann"))
	refused("an act that is used", ledger.KindAgent, "Trial for ann", "act_claude")
	if d.act("act_claude").Event == 0 {
		t.Error("AC5: the act of a client is not settled by its event")
	}
	on = "nut"
	refused("an act of a client that nobody sent, from another place", ledger.KindAgent, "Trial for ann", "act_00000000000000000000000000000001")
	if err := add(ledger.KindAgent, "claude", "0b0e7a52-6c1f-4c54-9d5e-3f1f5c0f2a11"); err != nil {
		t.Errorf("AC4: what a session of an agent raised in an outage is refused: %v", err)
	}
}

func (s stage) does(t *testing.T, who store.Machine, does string) error {
	t.Helper()
	_, err := s.hub.Join(t.Context(), who, "trial", cloudtest.Ledger(1, "{}")[0], does)
	return err
}

func thisIn(t *testing.T, hosts []cloud.Host) cloud.Host {
	t.Helper()
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This })
	if i < 0 {
		t.Fatalf("the machine that asks is not in %+v", hosts)
	}
	return hosts[i]
}

func TestOnlyWhatTheRightsAllowMayBeChosenForAMachine(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.describes(table{"admin": staff.Rights(), "helper": {"contribute"}, "user": roles["user"]}, table{"ann": {"admin"}})
	bo, _ := d.joins("bo", "helper")
	who := d.host(t, bo.ID)
	for does, status := range map[string]int{staff.Lead: http.StatusForbidden, staff.Work: http.StatusForbidden, "paint": http.StatusBadRequest} {
		var fault cloud.Fault
		if err := d.does(t, who, does); !errors.As(err, &fault) || fault.Status != status {
			t.Errorf("bo chooses %s: %v", does, err)
		} else if status == http.StatusForbidden && fault.Text != does+" needs the right "+staff.Needs(does)+", which bo has not got in this factory. This machine may do own, watch" {
			t.Errorf("the refusal of %s says %q", does, fault.Text)
		}
	}
	for _, does := range []string{staff.Own, staff.Watch} {
		must(t, d.does(t, who, does))
		must(t, d.does(t, who, ""))
		hosts, err := d.hub.Hosts(t.Context(), who, "trial")
		must(t, err)
		if h := thisIn(t, hosts); h.ID != who.Host || h.Does != does || h.Chose != "" || h.Manages || h.Principal != "bo" {
			t.Errorf("after bo chose %s and joined again the machine is %+v", does, h)
		}
	}
	if h := d.beat(t, d.prime, false).Hosts[0]; h.Does != staff.Lead || !h.Manages || !h.Prime {
		t.Errorf("a machine that chose nothing, as one that joined before, is %+v", h)
	}
}

func TestAPrimeWhosePersonLosesManageIsReplacedAtOnce(t *testing.T) {
	t.Parallel()
	d := manned(t)
	bo, _ := d.joins("bo", "admin")
	token := d.token(t, bo.ID, "")
	first, err := d.hub.Who(t.Context(), token)
	must(t, err)
	must(t, d.does(t, first, staff.Lead))
	d.beat(t, d.prime, true)
	was := d.beat(t, first, false)
	if !was.Prime {
		t.Fatalf("the machine of bo is not prime: %+v", was)
	}
	must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "bo", "developer"))
	next := ledger.Append(d.events, ledger.Event{At: "2026-12-22T01:02:03.5Z", Operation: "more", Evidence: "{}"})
	if _, err := d.hub.Add(t.Context(), first, "trial", was.Term, next[len(next)-1:]); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("an event of a prime without manage: %v", err)
	}
	if err := d.leads(t, first, was.Term, d.prime.Host); !errors.Is(err, store.ErrNotPrime) {
		t.Errorf("a machine named by a prime without manage: %v", err)
	}
	now := d.beat(t, d.prime, false)
	if !now.Prime || now.Term <= was.Term {
		t.Errorf("the other machine is not named at its next beat: %+v after %+v", now, was)
	}
	if late := d.beat(t, first, false); late.Prime || late.Yield {
		t.Errorf("the machine of bo still leads: %+v", late)
	} else if h := thisIn(t, late.Hosts); h.Does != staff.Work || h.Chose != staff.Lead || h.Manages {
		t.Errorf("it does not say what it does now, and what was chosen: %+v", h)
	}
	must(t, d.server.SetRole(t.Context(), d.ann.ID, "trial", "bo", "admin"))
	if h := thisIn(t, d.beat(t, first, false).Hosts); h.Does != staff.Lead || h.Chose != "" {
		t.Errorf("with its role back it does not do again what was chosen: %+v", h)
	}
}

func TestAMachineThatDoesNotLeadIsNeverPrime(t *testing.T) {
	t.Parallel()
	s := open(t)
	account, _ := s.ann(t)
	prime, other := s.joined(t, account, "person"), s.joined(t, account, "person")
	for _, does := range []string{staff.Work, staff.Own, staff.Watch} {
		must(t, s.does(t, other, does))
		if n := s.beat(t, other, false); n.Prime {
			t.Errorf("a machine that does %s is prime where nobody else serves", does)
		}
	}
	n := s.beat(t, prime, false)
	if !n.Prime || n.Yield {
		t.Fatalf("the machine that leads is not prime: %+v", n)
	}
	lent := func(event uint64, knows bool) (hosts, leases int) {
		n := s.with(t, prime, cloud.Beat{Term: n.Term, Duties: knows, Gives: []cloud.Lease{{Event: event, Host: other.Host}}})
		return len(n.Hosts), len(n.Leases)
	}
	for i, c := range []struct {
		does          string
		knows         bool
		hosts, leases int
	}{{staff.Watch, true, 2, 0}, {staff.Watch, false, 1, 0}, {staff.Own, false, 1, 0}, {staff.Own, true, 2, 1}, {staff.Work, false, 2, 2}} {
		must(t, s.does(t, other, c.does))
		if hosts, leases := lent(uint64(7+i), c.knows); hosts != c.hosts || leases != c.leases {
			t.Errorf("a prime that knows of it %t sees %d machines and has %d leases beside one that does %s", c.knows, hosts, leases, c.does)
		}
	}
	must(t, s.does(t, prime, staff.Work))
	if n := s.beat(t, prime, false); !n.Yield {
		t.Errorf("a prime that is to work only is not asked to hand over: %+v", n)
	}
	s.beat(t, prime, true)
	if s.beat(t, prime, false).Prime || s.beat(t, other, false).Prime {
		t.Error("a machine that does not lead is named when none does")
	}
}

func TestACallForThePrimeHoldsTheFactoryForAtMostThreeRoundTrips(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	worker, box, gone := d.joined(t, d.ann.ID, cloud.ByPerson), d.box(t, d.ann.ID), d.joined(t, d.ann.ID, cloud.ByPerson)
	for _, who := range []store.Machine{worker, box} {
		d.beat(t, who, false)
	}
	d.removes(gone)
	leads := func() {
		d.beat(t, worker, true)
		d.beat(t, box, true)
		d.term = d.beat(t, d.prime, false).Term
	}
	n := 0
	address, trips := cloudtest.Counted(t, d.Hub)
	for name, c := range map[string]struct {
		before func()
		who    store.Machine
		beat   func() cloud.Beat
		shows  func(n cloud.Naming, err error) bool
	}{
		"a call with records": {leads, worker, func() cloud.Beat { return cloud.Beat{Sessions: []json.RawMessage{recorded(t, "one", 1)}} }, func(n cloud.Naming, err error) bool {
			return err == nil && len(n.Sessions) == 1 && n.Sessions[0].Kept
		}},
		"a call that brings nothing": {leads, worker, func() cloud.Beat { return cloud.Beat{} }, func(n cloud.Naming, err error) bool { return err == nil && !n.Prime }},
		"a new prime": {func() { leads(); d.lapse(t) }, worker, func() cloud.Beat { return cloud.Beat{} }, func(n cloud.Naming, err error) bool {
			return err == nil && n.Prime && n.Term == d.term+1
		}},
		"a prime that brings everything": {func() {
			leads()
			n++
			d.beat(t, worker, false)
			d.with(t, d.prime, cloud.Beat{Term: d.term, Commands: true, Gives: []cloud.Lease{{Event: uint64(10 * n), Host: d.prime.Host}, {Event: uint64(10*n + 1), Host: worker.Host}}})
			d.send(fmt.Sprintf("act_%d", n))
			d.order(worker, fmt.Sprintf("run_%d", n))
			must(t, d.command(worker, fmt.Sprintf("cmd_%d", n)))
		}, d.prime, func() cloud.Beat {
			held := d.with(t, d.prime, cloud.Beat{Term: d.term, Commands: true}).Leases
			ms := minute.Milliseconds()
			return cloud.Beat{Term: d.term, Grace: &ms, Acts: true, Commands: true, Holds: []cloud.Lease{{ID: held[len(held)-2].ID, Result: "done"}}, Ends: []int64{held[len(held)-1].ID},
				Gives: []cloud.Lease{{Event: uint64(10*n + 2), Host: worker.Host}, {Event: uint64(10*n + 3), Host: worker.Host}}, Answers: []cloud.Answer{{ID: "run_0"}, {ID: "run_00"}}}
		}, func(n cloud.Naming, err error) bool {
			return err == nil && n.Prime && len(n.Leases) >= 3 && len(n.Acts) != 0 && len(n.Orders) != 0 && len(n.Commands) != 0
		}},
		"the end of a choice": {func() {
			leads()
			d.beat(t, box, false)
			must(t, d.leads(t, d.prime, d.term, box.Host))
			d.beat(t, box, true)
		}, d.prime, func() cloud.Beat { return cloud.Beat{Term: d.term} }, func(n cloud.Naming, err error) bool {
			return err == nil && n.Prime && !n.Yield && count(t, connect(t, d.Owner), "SELECT count(*) FROM cloud.hosts WHERE chosen") == 0
		}},
		"a machine that leaves":      {leads, d.prime, func() cloud.Beat { return cloud.Beat{Leaves: true} }, func(n cloud.Naming, err error) bool { return err == nil && !n.Prime }},
		"a machine that was removed": {leads, gone, func() cloud.Beat { return cloud.Beat{} }, func(_ cloud.Naming, err error) bool { return errors.Is(err, cloud.ErrRemoved) }},
	} {
		hub, err := store.OpenHub(t.Context(), address, nil)
		must(t, err)
		for _, connection := range []string{"a new", "a known"} {
			c.before()
			b := c.beat()
			trips.Take()
			n, err := hub.Beat(t.Context(), c.who, "trial", b)
			if !c.shows(n, err) {
				t.Errorf("%s over %s connection is told %+v %v", name, connection, n, err)
			}
			if held := trips.Take(); len(held) != 1 || held[0] > 3 && (len(b.Sessions) == 0 || connection == "a known") {
				t.Errorf("%s over %s connection holds the factory for %v round trips", name, connection, held)
			}
		}
		hub.Close()
	}
}

type readRows struct{ atomic.Int64 }

func (r *readRows) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (r *readRows) TraceQueryEnd(_ context.Context, _ *pgx.Conn, end pgx.TraceQueryEndData) {
	r.Add(end.CommandTag.RowsAffected())
}

func (r *readRows) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return ctx
}

func (r *readRows) TraceBatchQuery(_ context.Context, _ *pgx.Conn, one pgx.TraceBatchQueryData) {
	r.Add(one.CommandTag.RowsAffected())
}

func (r *readRows) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData) {}

func TestMachinesThatLeftAddNoRowsToACall(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	left := func(who store.Machine) {
		d.with(t, who, cloud.Beat{Offer: offertest.Of(`{"session":"2026-12-25T10:00:00Z"}`)})
		d.unseen(t, 11*time.Minute, who)
	}
	first := d.box(t, d.ann.ID)
	left(first)
	var rows readRows
	hub, err := store.OpenHub(t.Context(), d.Hub, &rows)
	must(t, err)
	t.Cleanup(hub.Close)
	calls := func() (cloud.Naming, int64) {
		t.Helper()
		before := rows.Load()
		n, err := hub.Beat(t.Context(), d.prime, "trial", cloud.Beat{Term: d.term})
		must(t, err)
		if !n.Others || len(n.Hosts) != 1 {
			t.Errorf("it is told of %v, and that others left: %t", idsOf(n.Hosts), n.Others)
		}
		return n, rows.Load() - before
	}
	n, one := calls()
	if !slices.Equal(idsOf(n.Left), []int64{first.Host}) {
		t.Errorf("of the machine that left it is told %v", idsOf(n.Left))
	}
	cloudtest.Exec(t, d.Owner, fmt.Sprintf(`WITH made AS (INSERT INTO cloud.credentials (hash, account, machine, signed, factory)
			SELECT sha256(i::text::bytea), account, machine, signed, factory FROM cloud.credentials, generate_series(1, 999) i WHERE id = %[1]d RETURNING id)
		INSERT INTO cloud.hosts (factory, host, seen, serves, offer) SELECT h.factory, made.id, h.seen, h.serves, '{"session":"2026-12-25T09:00:00Z"}' FROM made, cloud.hosts h WHERE h.host = %[1]d`, first.Host))
	n, thousand := calls()
	if !slices.Equal(idsOf(n.Left), []int64{first.Host}) {
		t.Errorf("of 1000 machines that left it is told %v", idsOf(n.Left))
	}
	if thousand > one+2 {
		t.Errorf("a call reads %d rows beside one machine that left, and %d beside 1000", one, thousand)
	}

	works, asks := d.box(t, d.ann.ID), d.box(t, d.ann.ID)
	d.beat(t, works, false)
	d.works(works, 7)
	d.order(asks, "run_a")
	d.unseen(t, 11*time.Minute, works, asks)
	if n, _ := calls(); !slices.Equal(idsOf(n.Left), []int64{first.Host, works.Host, asks.Host}) {
		t.Errorf("of those that hold work or an order it is told %v", idsOf(n.Left))
	}
}

func TestABeatAsksAsManyStatementsWhateverKindsAMachineNames(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	address, asked := cloudtest.Asks(t, d.Hub)
	hub, err := store.OpenHub(t.Context(), address, nil)
	must(t, err)
	defer hub.Close()
	beat := func(b cloud.Beat) cloud.Naming {
		t.Helper()
		n, err := hub.Beat(t.Context(), d.prime, "trial", b)
		must(t, err)
		return n
	}
	for name, b := range map[string]cloud.Beat{
		"no flag of a kind":         d.says([]string{"acts", "commands"}, nil),
		"every flag and no kind":    d.says(allFlags, nil),
		"every flag and every kind": d.says(allFlags, slices.Concat(ownKinds, otherKinds)),
	} {
		beat(b)
		id := "act " + name
		d.send(id)
		for _, c := range []struct {
			when       string
			statements int
		}{{"that hands an act out", 16}, {"with nothing new", 15}} {
			asked.Take()
			n := beat(b)
			if got := asked.Take().Statements; got != c.statements {
				t.Errorf("a beat %s with %s takes %d statements, and not %d", c.when, name, got, c.statements)
			}
			if !slices.ContainsFunc(n.Acts, func(a cloud.Act) bool { return a.ID == id }) {
				t.Errorf("a beat %s with %s is handed %+v", c.when, name, n.Acts)
			}
		}
		b.Sessions = nil
		for i := range 100 {
			b.Sessions = append(b.Sessions, recorded(t, fmt.Sprint("session ", i), 1))
		}
		for _, when := range []string{"new", "known"} {
			asked.Take()
			n := beat(b)
			if got := asked.Take().Statements; got <= 15 || got > 15+3 || len(n.Sessions) != 100 || !n.Sessions[99].Kept {
				t.Errorf("a beat with 100 %s records and %s takes %d statements, and answers %+v", when, name, got, n.Sessions)
			}
		}
	}
}
