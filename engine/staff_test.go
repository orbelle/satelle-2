package engine

import (
	"errors"
	"strings"
	"testing"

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
