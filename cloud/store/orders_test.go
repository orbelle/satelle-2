package store_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

func (d *desk) order(who store.Machine, id string) cloud.Answer {
	d.t.Helper()
	a, err := d.hub.Order(d.t.Context(), who, "trial", cloud.Order{ID: id, What: cloud.ActChange, About: "of " + id, Story: &cloud.Story{Title: "one"}})
	must(d.t, err)
	if a.ID != id {
		d.t.Errorf("the answer to %s is %+v", id, a)
	}
	return a
}

func (d *desk) ordered(answers ...cloud.Answer) (ids []string) {
	d.t.Helper()
	for _, o := range d.with(d.t, d.prime, cloud.Beat{Term: d.term, Answers: answers}).Orders {
		if o.What != cloud.ActChange || o.About != "of "+o.ID || o.Story == nil || o.Story.Title != "one" {
			d.t.Errorf("the order is %+v", o)
		}
		ids = append(ids, o.ID)
	}
	return ids
}

func TestAC2AnOrderIsHandedOnlyToThePrimeUnderItsNumber(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.order(other, "run_b")
	d.order(other, "run_a")
	forged := []cloud.Answer{{ID: "run_b", Story: "sto_forged"}}
	for name, n := range map[string]cloud.Naming{
		"a host that is not prime": d.with(t, other, cloud.Beat{Term: d.term, Answers: forged}),
		"an earlier number":        d.with(t, d.prime, cloud.Beat{Term: d.term - 1, Answers: forged}),
	} {
		if len(n.Orders) != 0 {
			t.Errorf("AC2: %s is given %+v", name, n.Orders)
		}
	}
	if a := d.order(other, "run_b"); a.Story != "" {
		t.Errorf("AC2: an answer that is not of the prime is taken: %+v", a)
	}
	for range 2 {
		if got := d.ordered(); !slices.Equal(got, []string{"run_b", "run_a"}) {
			t.Errorf("AC2: the prime is given %v", got)
		}
	}
}

func TestAC4AnAnswerIsGivenOnceAndAnOrderNobodyWaitsForIsNotHandedOut(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.order(other, "run_a")
	if got := d.ordered(cloud.Answer{ID: "run_a", Story: "sto_1"}, cloud.Answer{ID: "run_none", Story: "sto_2"}); len(got) != 0 {
		t.Errorf("AC4: an order that is answered is handed out: %v", got)
	}
	d.ordered(cloud.Answer{ID: "run_a", Story: "sto_later"})
	if a := d.order(other, "run_a"); a.Story != "sto_1" {
		t.Errorf("AC4: the answer is %+v", a)
	}
	if a := d.order(other, "run_a"); a.Story != "" {
		t.Errorf("AC4: the answer is given twice: %+v", a)
	}
	if got := d.ordered(); !slices.Equal(got, []string{"run_a"}) {
		t.Errorf("AC4: after a lost answer the prime is given %v", got)
	}
	late := func() { cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp()") }
	late()
	if got := d.ordered(); len(got) != 0 {
		t.Errorf("AC4: an order that nobody waits for is handed out: %v", got)
	}
	d.order(other, "run_a")
	d.ordered(cloud.Answer{ID: "run_a", Refused: "an old reason"})
	late()
	if a := d.order(other, "run_a"); a.Refused != "" {
		t.Errorf("AC4: a later run is given an old refusal: %+v", a)
	}
	if got := d.ordered(); !slices.Equal(got, []string{"run_a"}) {
		t.Errorf("AC4: the later run is not handed out: %v", got)
	}
}

func (d *desk) command(who store.Machine, id string) error {
	d.t.Helper()
	_, err := d.hub.Command(d.t.Context(), who, "trial", cloud.Command{ID: id, Act: "apply", By: "ann", Kind: ledger.KindPerson})
	return err
}

func (d *desk) commanded(who store.Machine, id string) cloud.Answer {
	d.t.Helper()
	a, err := d.hub.Commanded(d.t.Context(), who, "trial", id)
	must(d.t, err)
	return a
}

func (d *desk) withdraws(who store.Machine, id string) cloud.Answer {
	d.t.Helper()
	a, err := d.hub.Withdraw(d.t.Context(), who, "trial", id)
	must(d.t, err)
	return a
}

func (d *desk) commands(answers ...cloud.Answer) (ids []string) {
	d.t.Helper()
	n := d.with(d.t, d.prime, cloud.Beat{Term: d.term, Commands: true, Answers: answers})
	if !n.Prime || len(n.Orders) != 0 {
		d.t.Errorf("the beat of the prime is answered %+v", n)
	}
	for _, c := range n.Commands {
		ids = append(ids, c.ID)
	}
	return ids
}

func (d *desk) unknown(who store.Machine, id string) {
	d.t.Helper()
	_, asked := d.hub.Commanded(d.t.Context(), who, "trial", id)
	_, withdrawn := d.hub.Withdraw(d.t.Context(), who, "trial", id)
	says(d.t, asked, "this machine has no command with this ID")
	says(d.t, withdrawn, "this machine has no command with this ID")
}

func TestACommandReachesThePrimeUnchangedWithTheMachineAndTheNameOfItsSignIn(t *testing.T) {
	t.Parallel()
	d := manned(t)
	bo, _ := d.joins("bo", "admin")
	of := map[string]store.Machine{"ann": d.joined(t, d.ann.ID, cloud.ByPerson), "bo": d.joined(t, bo.ID, cloud.ByPerson)}
	commit := strings.Repeat("0123456789", 4)
	var want []cloud.Command
	d.commands()
	for i, c := range []cloud.Command{
		{Act: "apply", Args: []string{"--first", "it's \"new\"\nand <odd> \x00", ""}, Commit: commit, Terminal: true, By: "ann", Kind: ledger.KindPerson},
		{Act: "apply", Args: []string{"--repair", "a  reason", "--story", "sto_1"}, Commit: commit, By: "bo", Kind: ledger.KindPerson, Session: "s1"},
		{Act: "story new", Args: []string{"--commit"}, Text: []byte("# One\r\n\x00\xff\xfe\n"), Commit: commit, By: "bo", Kind: ledger.KindPerson, Terminal: true},
		{Act: "status", By: "claude", Kind: ledger.KindAgent, Session: "7f3a"},
	} {
		account := []string{"ann", "bo"}[i%2]
		c.ID, c.Host, c.Account = fmt.Sprintf("cmd_%d", 9-i), d.prime.Host, "eve"
		a, err := d.hub.Command(t.Context(), of[account], "trial", c)
		must(t, err)
		if !reflect.DeepEqual(a, cloud.Answer{ID: c.ID}) {
			t.Errorf("a command that was just given is answered %+v", a)
		}
		c.Host, c.Account = of[account].Host, account
		want = append(want, c)
	}
	forged := []cloud.Answer{{ID: want[0].ID, Refused: "forged"}}
	for name, n := range map[string]cloud.Naming{
		"a machine that is not prime": d.with(t, of["bo"], cloud.Beat{Term: d.term, Commands: true, Answers: forged}),
		"an earlier number":           d.with(t, d.prime, cloud.Beat{Term: d.term - 1, Commands: true, Answers: forged}),
	} {
		if len(n.Commands) != 0 {
			t.Errorf("%s is given %+v", name, n.Commands)
		}
	}
	for range 2 {
		if got := d.with(t, d.prime, cloud.Beat{Term: d.term, Commands: true}).Commands; !reflect.DeepEqual(got, want) {
			t.Errorf("the prime is given\n%+v\nand not\n%+v", got, want)
		}
	}
}

func TestACommandOfAMachineForWorkOrOneThatWatchesIsRefused(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.commands()
	works := d.enters(t, d.withKey(t, d.keyOf(t, d.ann.ID, "remotes", "trial", true), ""))
	watches := d.joined(t, d.ann.ID, cloud.ByPerson)
	must(t, d.does(t, watches, staff.Watch))
	says(t, d.command(works, "cmd_a"), "signed in with a key for work, and gives no command")
	says(t, d.command(watches, "cmd_b"), "only watches the factory, and gives no command")
	if got := d.commands(); len(got) != 0 {
		t.Errorf("the prime is given %v", got)
	}
}

func TestACommandThatNobodyCanCarryOutIsRefusedAtOnceAndNotKept(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	says(t, d.command(other, "cmd_a"), "the orchestrator does not carry out commands of other machines")
	d.commands()
	must(t, d.command(other, "cmd_kept"))
	d.commands()
	d.lapse(t)
	says(t, d.command(other, "cmd_b"), "no machine is the orchestrator now")
	d.unknown(other, "cmd_a")
	d.unknown(other, "cmd_b")
	if a := d.commanded(other, "cmd_kept"); !a.Handed {
		t.Errorf("once the prime is silent, the command that it was given is %+v", a)
	}
	d.term = d.beat(t, d.prime, false).Term
	if got := d.commands(cloud.Answer{ID: "cmd_kept", Exit: new(int)}); len(got) != 0 {
		t.Errorf("a prime that comes later is given %v", got)
	}
	if a := d.commanded(other, "cmd_kept"); a.Exit == nil {
		t.Errorf("the answer of the prime that came back is %+v", a)
	}
}

func TestTheAnswerToACommandIsReadAgainOnlyByTheMachineThatAskedUntilItRunsOut(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other, third := d.joined(t, d.ann.ID, cloud.ByPerson), d.joined(t, d.ann.ID, cloud.ByPerson)
	d.commands()
	done, failed := 0, 3
	given := []cloud.Answer{
		{ID: "cmd_a", Out: []byte("done\n\x00\xff"), Err: []byte("\xfe a warning\n"), Exit: &done},
		{ID: "cmd_b", Err: []byte("it failed\n"), Exit: &failed},
		{ID: "cmd_c", Refused: "there is no \x00 here"},
	}
	for _, a := range given {
		must(t, d.command(other, a.ID))
	}
	d.commands()
	if got := d.commands(given...); len(got) != 0 {
		t.Errorf("commands that are answered are handed out: %v", got)
	}
	d.commands(cloud.Answer{ID: "cmd_a", Refused: "later"})
	given[2].Refused = "there is no \uFFFD here"
	for _, want := range given {
		want.Handed = true
		for range 2 {
			if got := d.commanded(other, want.ID); !reflect.DeepEqual(got, want) {
				t.Errorf("the answer is %+v, and not %+v", got, want)
			}
		}
		d.unknown(third, want.ID)
		says(t, d.command(third, want.ID), "this ID was used for something else")
		_, err := d.hub.Order(t.Context(), other, "trial", cloud.Order{ID: want.ID, What: "status"})
		says(t, err, "this ID was used for something else")
	}
	soon := "SELECT count(*) FROM cloud.orders WHERE until < clock_timestamp() + interval '10 seconds'"
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp() + interval '9 seconds'")
	d.commanded(other, "cmd_a")
	if n := count(t, connect(t, d.Owner), soon); n != 3 {
		t.Errorf("reading an answer keeps it longer: %d of 3 run out", n)
	}
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp()")
	d.unknown(other, "cmd_a")
}

func TestAWithdrawnCommandIsHandedToNoMachineAndSaysWhetherItWas(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other, third := d.joined(t, d.ann.ID, cloud.ByPerson), d.joined(t, d.ann.ID, cloud.ByPerson)
	d.commands()
	must(t, d.command(other, "cmd_early"))
	d.unknown(third, "cmd_early")
	for range 2 {
		if a := d.withdraws(other, "cmd_early"); a.Handed {
			t.Errorf("a command that no prime was given is withdrawn with %+v", a)
		}
	}
	d.lapse(t)
	says(t, d.command(other, "cmd_early"), "this command was withdrawn")
	d.commanded(other, "cmd_early")
	d.term = d.beat(t, d.prime, false).Term
	if got := d.commands(); len(got) != 0 {
		t.Errorf("a prime is given the withdrawn %v", got)
	}
	says(t, d.command(other, "cmd_early"), "this command was withdrawn")
	must(t, d.command(other, "cmd_late"))
	if got := d.commands(); !slices.Equal(got, []string{"cmd_late"}) {
		t.Errorf("the prime is given %v", got)
	}
	for range 2 {
		if a := d.withdraws(other, "cmd_late"); !a.Handed || a.Exit != nil {
			t.Errorf("a command that the prime was given is withdrawn with %+v", a)
		}
	}
	if got := d.commands(); len(got) != 0 {
		t.Errorf("the prime is given the withdrawn %v", got)
	}
	d.commands(cloud.Answer{ID: "cmd_late", Exit: new(int)})
	if a := d.commanded(other, "cmd_late"); a.Exit == nil || !a.Handed {
		t.Errorf("the answer to a command that was withdrawn too late is %+v", a)
	}
}

func TestACommandThatNobodyAsksForAnyMoreIsNotHandedOut(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	d.commands()
	must(t, d.command(other, "cmd_a"))
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp() + interval '9 seconds'")
	d.commanded(other, "cmd_a")
	if n := count(t, connect(t, d.Owner), "SELECT count(*) FROM cloud.orders WHERE until > clock_timestamp() + interval '10 seconds'"); n != 1 {
		t.Error("asking for a command does not keep it")
	}
	if got := d.commands(); !slices.Equal(got, []string{"cmd_a"}) {
		t.Errorf("the prime is given %v", got)
	}
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp()")
	for range 2 {
		if got := d.commands(); len(got) != 0 {
			t.Errorf("a command that nobody asks for is handed out: %v", got)
		}
		d.unknown(other, "cmd_a")
	}
}

func TestAPrimeForWorkRecordsWhatAPersonCommandedAndNothingElseInTheirName(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	works := d.enters(t, d.withKey(t, d.keyOf(t, d.ann.ID, "remotes", "trial", true), ""))
	d.beat(t, d.prime, true)
	term := d.with(t, works, cloud.Beat{Commands: true}).Term
	add := func(kind, actor string, sessions ...string) error {
		all := slices.Clone(d.events)
		for _, id := range sessions {
			all = ledger.Append(all, ledger.Event{At: "2026-12-22T01:02:03.5Z", Actor: actor, ActorKind: kind, Session: id, Host: "nut", Operation: "noted", Evidence: "{}"})
		}
		_, err := d.hub.Add(t.Context(), works, "trial", term, all[len(d.events):])
		if err == nil {
			d.events = all
		}
		return err
	}
	refused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, store.ErrPerson) {
			t.Errorf("%s: %v", name, err)
		}
	}
	must(t, d.command(other, "cmd_a"))
	refused("a command that was not handed out", add(ledger.KindPerson, "ann", "cmd_a"))
	if got := d.with(t, works, cloud.Beat{Term: term, Commands: true}).Commands; len(got) != 1 {
		t.Fatalf("it is given %+v", got)
	}
	refused("a command that nobody gave", add(ledger.KindPerson, "ann", "cmd_x"))
	refused("the command of another person", add(ledger.KindPerson, "eve", "cmd_a"))
	must(t, add(ledger.KindPerson, "ann", "cmd_a", "cmd_a"))
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.orders SET until = clock_timestamp() - interval '1 day'")
	d.unknown(other, "cmd_a")
	if err := add(ledger.KindPerson, "ann", "cmd_a"); err != nil {
		t.Errorf("what was carried out while the server was away is refused: %v", err)
	}
}

func TestAMachineForWorkOrdersAnAct(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	works := d.enters(t, d.withKey(t, d.keyOf(t, d.ann.ID, "remotes", "trial", true), ""))
	command := cloud.Command{ID: "cmd_a", Act: "hold", Args: []string{"sto_1", "it can wait"}, Text: []byte("one\x00"), By: "coder", Kind: ledger.KindAgent, Session: "7f3a"}
	asks := func() cloud.Answer {
		t.Helper()
		a, err := d.hub.Order(t.Context(), works, "trial", cloud.Order{ID: command.ID, What: cloud.OrderAct, About: "sto_2", Command: &command})
		must(t, err)
		return a
	}
	asks()
	got := d.with(t, d.prime, cloud.Beat{Term: d.term}).Orders
	if len(got) != 1 || got[0].What != cloud.OrderAct || got[0].About != "sto_2" || got[0].Host != works.Host || !reflect.DeepEqual(got[0].Command, &command) {
		t.Errorf("the prime is given %+v", got)
	}
	code := 0
	d.with(t, d.prime, cloud.Beat{Term: d.term, Answers: []cloud.Answer{{ID: command.ID, Out: []byte("held"), Exit: &code}}})
	if a := asks(); a.Exit == nil || *a.Exit != 0 || string(a.Out) != "held" {
		t.Errorf("the answer is %+v", a)
	}
}
