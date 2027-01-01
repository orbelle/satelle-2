package staff_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/staff"
)

func crew() staff.Staff {
	return staff.Staff{
		Roles: map[string][]string{"admin": staff.Rights(), "developer": {staff.Ask, staff.Follow, staff.See, staff.Change}, "user": {staff.Ask, staff.Follow}},
		Out:   map[string]bool{},
	}
}

func TestTheSmallerRightHoldsWhereTheSettingsAndTheMembershipDiffer(t *testing.T) {
	t.Parallel()
	s := crew()
	developer := []string{staff.Ask, staff.Follow, staff.See, staff.Contribute, staff.Change}
	s.People = map[string][]string{"ann": {"admin"}, "bo": {"developer"}, "cy": {"admin"}, "di": {"user"}, "ed": {"developer"}, "flo": {"developer", "user"}}
	s.Members = []staff.Member{{Name: "ann"}, {Name: "cy", Role: "user"}, {Name: "di", Role: "developer"}, {Name: "gus", Role: "developer"}, {Name: "flo", Role: "user"}}
	s.Out["ed"] = true
	for name, c := range map[string]struct {
		rights, roles []string
	}{
		"ann": {staff.Rights(), []string{"admin"}},
		"bo":  {developer, []string{"developer"}},
		"cy":  {s.Roles["user"], nil},
		"di":  {s.Roles["user"], nil},
		"ed":  {nil, nil},
		"flo": {s.Roles["user"], []string{"user"}},
		"gus": {developer, []string{"developer"}},
		"who": {nil, nil},
	} {
		if got := s.Rights(name); !slices.Equal(got, c.rights) {
			t.Errorf("%s has the rights %v, and not %v", name, got, c.rights)
		}
		if got := s.RolesOf(name); !slices.Equal(got, c.roles) {
			t.Errorf("%s is %v for a route, and not %v", name, got, c.roles)
		}
	}
}

func TestTheLastMemberWhoManagesKeepsThatRight(t *testing.T) {
	t.Parallel()
	s := crew()
	s.People = map[string][]string{"ann": {"user"}, "bo": {"admin"}}
	s.Members = []staff.Member{{Name: "ann"}}
	if !s.Managed() || !s.May("ann", staff.Manage) || s.May("ann", staff.Change) {
		t.Errorf("the only member has the rights %v", s.Rights("ann"))
	}
	s.Members = append(s.Members, staff.Member{Name: "bo", Role: "admin"})
	if s.May("ann", staff.Manage) || !s.May("bo", staff.Manage) {
		t.Error("the smaller right does not hold although another member manages")
	}
	s.Members = []staff.Member{{Name: "ann", Role: "admin"}, {Name: "cy", Role: "admin"}}
	if s.May("ann", staff.Manage) || !s.May("cy", staff.Manage) {
		t.Error("the member whom the settings do not lessen does not manage")
	}
	s.Members = []staff.Member{{Name: "cy", Role: "user"}}
	if s.Managed() {
		t.Error("a factory without a member who may manage counts as managed")
	}
}

func TestARoleWithTheSixEarlierRightsLacksNone(t *testing.T) {
	t.Parallel()
	s := crew()
	s.Roles["earlier"] = []string{"ask", "follow", "see", "change", "answer", "manage"}
	s.People = map[string][]string{"ann": {"earlier"}, "bo": {"admin"}}
	s.Members = []staff.Member{{Name: "ann", Role: "earlier"}, {Name: "bo", Role: "developer"}}
	if got := s.Rights("ann"); !slices.Equal(got, staff.Rights()) {
		t.Errorf("whoever has the six earlier rights has %v, and not all of %v", got, staff.Rights())
	}
	want := []string{"people.bo says admin, and bo is a member as developer: only what both give holds, which is ask, follow, see, change"}
	if got := s.Lessened(); !slices.Equal(got, want) {
		t.Errorf("the notes are %q, and not %q", got, want)
	}
}

func TestAServiceOnlyAsksAndFollowsWhateverItsRole(t *testing.T) {
	t.Parallel()
	s := crew()
	s.Members = []staff.Member{{Name: "ann", Role: "admin"}, {Name: "monitor", Role: "admin", Service: true}}
	if got := s.Rights("monitor"); !slices.Equal(got, []string{staff.Ask, staff.Follow}) {
		t.Errorf("a service with the role admin has the rights %v", got)
	}
	s.Members[0].Role = "user"
	if s.Managed() || s.May("monitor", staff.Manage) {
		t.Error("a factory in which only a service has a role with manage counts as managed")
	}
}

func TestAReaderOnlySeesWhateverTheSettingsSay(t *testing.T) {
	t.Parallel()
	roles := crew().Roles
	for name, s := range map[string]staff.Staff{
		"with roles":              {Roles: roles},
		"without roles":           {},
		"named under people":      {Roles: roles, People: map[string][]string{"looker": {"admin"}}},
		"named and without roles": {People: map[string][]string{"looker": {"admin"}}},
	} {
		s.Members = []staff.Member{{Name: "looker", Service: true, Reader: true}}
		if got := s.Rights("looker"); !slices.Equal(got, []string{staff.Follow, staff.See}) || s.Managed() {
			t.Errorf("%s a reader has the rights %v, and managed is %t", name, got, s.Managed())
		}
		if got := s.Lacks("looker", staff.Change); !strings.Contains(got, "is a reader") {
			t.Errorf("%s a reader is refused because it %s", name, got)
		}
	}
}

func TestAServiceAsksAndFollowsAndNothingElseWhereNoRoleIsDescribed(t *testing.T) {
	t.Parallel()
	posts := []string{staff.Ask, staff.Follow}
	s := staff.Staff{Out: map[string]bool{"gone": true}, Maker: "ann",
		Members: []staff.Member{{Name: "ann", Role: "admin"}, {Name: "bo", Role: "admin"}, {Name: "monitor", Role: "admin", Service: true}, {Name: "sensor", Service: true}}}
	for name, want := range map[string][]string{"ann": staff.Rights(), "bo": nil, "monitor": posts, "sensor": posts, "gone": nil} {
		if got := s.Rights(name); !slices.Equal(got, want) {
			t.Errorf("without roles %s has the rights %v, and not %v", name, got, want)
		}
	}
	if !s.Named("monitor") || !s.Named("sensor") || !s.Managed() {
		t.Errorf("without roles the factory knows %v, and managed is %t", s.Names(), s.Managed())
	}
	if notes := s.Lessened(); len(notes) != 1 || !strings.HasPrefix(notes[0], "bo is a member as admin") {
		t.Errorf("without roles the notes are %q", notes)
	}
	s.Roles = crew().Roles
	if got := s.Rights("sensor"); !slices.Equal(got, posts) || s.RoleOf(s.Members[3]) != "" || len(s.RolesOf("sensor")) != 0 || s.By("sensor", staff.Ask) != "" {
		t.Errorf("once roles are described a service without one has the rights %v and the roles %q", got, s.RolesOf("sensor"))
	}
}
