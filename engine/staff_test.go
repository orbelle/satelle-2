package engine

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/staff"
)

func TestAMemberActsByTheSmallerRightFromTheMomentTheLedgerSaysSo(t *testing.T) {
	t.Parallel()
	set := staffed("one")
	set.People["di"] = []string{"keeper"}
	w := newWorld(t, set)
	di := func() Actor {
		applied, _ := w.fold()
		by, _ := applied.Person("di")
		return by
	}
	w.must(w.book.Create("before", Created{}, di()))
	w.must(w.book.Member(staff.Joined, staff.Membership{Who: "di", Role: "user", Maker: "ann"}, di()))
	w.must(w.book.Create("as-user", Created{}, di()))
	if got := roleOf(t, w.store); got != "user" {
		t.Errorf("a member raises as %q", got)
	}
	w.refused(w.book.Move("before", "yard", "", "", di()), "this needs the right change, and di has it by none of their roles (user)")
	w.must(w.book.Member(staff.Changed, staff.Membership{Who: "di", Role: "only-change", Was: "user"}, w.person("ann")))
	w.must(w.book.Move("before", "yard", "", "", di()))
	w.must(w.book.Member(staff.Left, staff.Membership{Who: "di", Was: "only-change"}, w.person("ann")))
	w.refused(w.book.Create("late", Created{}, di()), "di has no role")
}

func TestASettingThatLeavesNoMemberToManageIsNotApplied(t *testing.T) {
	t.Parallel()
	w := newWorld(t, staffed("one"))
	ann := w.person("ann")
	w.must(w.book.Member(staff.Joined, staff.Membership{Who: "di", Role: "user", Maker: "ann"}, ann))
	w.must(w.book.Member(staff.Changed, staff.Membership{Who: "ann", Role: "keeper"}, ann))
	apply := func(change func(*Set)) error {
		set := staffed("two")
		change(set)
		if err := w.book.MayBring(set, Brought{}, ann); err != nil {
			return err
		}
		_, err := w.book.Apply(set, ann)
		return err
	}
	w.refused(apply(func(s *Set) { s.Roles = nil }), "has members, and each has a role that the settings describe")
	w.refused(apply(func(s *Set) {
		s.Roles["boss"] = s.Roles["keeper"]
		s.Roles["keeper"], s.People["both"] = []string{RightSee}, []string{"boss"}
	}), "no member of the factory has the right manage")
	w.must(apply(func(s *Set) { s.People["ann"] = []string{"user"} }))
}

func TestARequestThatFindsNoRoomIsRefusedAsOneAndSaysForWhomAClientRaised(t *testing.T) {
	t.Parallel()
	set := staffed("one")
	w := newWorld(t, set)
	w.must(w.book.Create("asked", Created{For: "somebody"}, Client("Claude for cy", "cy")))
	if got := w.item("asked").Raised; got.For != "cy" || got.By != "Claude for cy" {
		t.Errorf("the story was raised by %q for %q", got.By, got.For)
	}
	var plain Refusal
	if err := error(Crowded{"no new story is taken: 3"}); !errors.As(err, &plain) || !strings.Contains(plain.Error(), "no new story") {
		t.Error("a refusal for lack of room does not count as a refusal")
	}
}

func TestAFactoryOfItsMakerAndServicesGivesUpItsRolesAndTheServicesOnlyAsk(t *testing.T) {
	t.Parallel()
	w := newWorld(t, staffed("one"))
	ann := w.person("ann")
	w.must(w.book.Member(staff.Joined, staff.Membership{Who: "monitor", Role: "keeper", Maker: "ann", Service: true}, ann))
	w.must(w.book.Member(staff.Changed, staff.Membership{Who: "ann", Role: "keeper", Maker: "ann"}, ann))
	w.must(w.book.Member(staff.Joined, staff.Membership{Who: "di", Role: "user"}, ann))
	bare := func(source string) *Set {
		set := staffed(source)
		set.Roles = nil
		return set
	}
	const members = "has members, and each has a role that the settings describe"
	w.refused(w.book.MayBring(bare("two"), Brought{}, ann), members)
	_, err := w.book.Apply(bare("two"), ann)
	w.refused(err, members)
	w.must(w.book.Member(staff.Left, staff.Membership{Who: "di", Was: "user"}, ann))
	w.must(w.book.MayBring(bare("two"), Brought{}, ann))
	kept, err := w.book.Keep()
	w.must(err)
	shelf := &inMemory{items: map[string]KeptItem{}, sets: map[string][]byte{}}
	shelf.puts(kept)
	restored, err := Restore(w.store, shelf, 0, "host-1", w.now)
	w.must(err)
	w.must(restored.MayBring(bare("two"), Brought{}, ann))
	_, err = w.book.Apply(bare("two"), ann)
	w.must(err)

	ann = w.person("ann")
	for _, id := range []string{"plain", "asked", "told"} {
		w.must(w.book.Create(id, Created{}, ann))
	}
	w.must(w.book.Move("asked", "yard", "", "", ann))
	w.must(w.book.Do(w.due(KindPerson, "asked")[0], satelle, ""))
	_, err = w.book.Ask("told", *toDecide(), ann)
	w.must(err)
	monitor := w.person("monitor")
	b, store := w.copy()
	_, _, err = b.Request("new", Created{Title: "The disk is full"}, monitor)
	w.must(err)
	if got := roleOf(t, store); got != "" {
		t.Errorf("a factory that describes no role names %q", got)
	}
	applied, _ := w.fold()
	w.refused(applied.May(monitor, RightSee), "this needs the right see, and monitor is a service")
	w.must(applied.May(monitor, RightFollow))
	for _, act := range []struct {
		name, right string
		do          func(b *Book, by Actor) error
	}{
		{"revise", RightChange, func(b *Book, by Actor) error { return b.Revise("plain", Revision{ID: "r"}, by) }},
		{"move", RightChange, func(b *Book, by Actor) error { return b.Move("plain", "yard", "", "", by) }},
		{"hold", RightChange, func(b *Book, by Actor) error { return b.Pause("plain", "", time.Time{}, "why", by) }},
		{"answer a gate", RightChange, func(b *Book, by Actor) error {
			for _, open := range w.item("asked").Open {
				return b.Finish(open.Answer(Passed, ""), by)
			}
			return nil
		}},
		{"answer an action", RightAnswer, func(b *Book, by Actor) error { return b.Reply(w.called("told").ID, "1", "", by) }},
		{"let a request in", RightManage, func(b *Book, by Actor) error {
			_, _, err := b.LetIn("new", Created{Title: "t"}, by)
			return err
		}},
		{"apply", RightManage, func(b *Book, by Actor) error {
			_, err := b.Apply(bare("three"), by)
			return err
		}},
	} {
		b, store := w.copy()
		w.refused(act.do(b, monitor), "this needs the right "+act.right+", and monitor is a service")
		if len(store.events) != len(w.store.events) {
			t.Errorf("%s was refused, and is in the ledger", act.name)
		}
		if err := act.do(b, w.person("both")); err != nil || len(store.events) != len(w.store.events)+1 {
			t.Errorf("%s by one of the people adds %d events: %v", act.name, len(store.events)-len(w.store.events), err)
		}
	}
}
