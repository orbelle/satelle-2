package staff

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	Ask        = "ask"
	Follow     = "follow"
	See        = "see"
	Contribute = "contribute"
	Change     = "change"
	Answer     = "answer"
	Manage     = "manage"

	Orchestrator = "orchestrator"

	Applied = "engine.applied"

	Invited   = "member.invited"
	Withdrawn = "member.withdrawn"
	Joined    = "member.joined"
	Changed   = "member.changed"
	Left      = "member.left"
	Rekeyed   = "member.rekeyed"

	MessageWritten = "message.written"
	MessageGiven   = "message.given"
	MessageSent    = "message.sent"
)

var all = []string{Ask, Follow, See, Contribute, Change, Answer, Manage}

func Rights() []string { return slices.Clone(all) }

var givenBy = map[string][]string{Ask: {Contribute, Change}, Follow: {See, Contribute}, See: {Contribute}, Contribute: {Change}}

func Gives(has []string, right string) bool {
	return slices.Contains(has, right) || slices.ContainsFunc(givenBy[right], func(wider string) bool { return slices.Contains(has, wider) })
}

type Member struct {
	Name    string
	Role    string
	Service bool `json:",omitempty"`
	Reader  bool `json:",omitempty"`
}

type Staff struct {
	Roles   map[string][]string
	People  map[string][]string
	Members []Member
	Out     map[string]bool
	Maker   string
}

type Membership struct {
	Who     string
	Role    string `json:",omitempty"`
	Was     string `json:",omitempty"`
	Maker   string `json:",omitempty"`
	Service bool   `json:",omitempty"`
	Reader  bool   `json:",omitempty"`
}

func (s Staff) member(name string) (Member, bool) {
	i := slices.IndexFunc(s.Members, func(m Member) bool { return m.Name == name })
	if i < 0 {
		return Member{}, false
	}
	return s.Members[i], true
}

func (s Staff) onlyAsks(m Member) bool {
	_, named := s.People[m.Name]
	return m.Service && (len(s.Roles) == 0 || m.Role == "" && !named)
}

func (s Staff) RoleOf(m Member) string {
	if m.Role != "" || m.Service {
		return m.Role
	}
	for _, role := range append(slices.Clone(s.People[m.Name]), s.Described()...) {
		if Gives(s.Roles[role], Manage) {
			return role
		}
	}
	return ""
}

func (s Staff) Described() []string {
	return slices.Sorted(maps.Keys(s.Roles))
}

func (s Staff) Named(name string) bool {
	m, member := s.member(name)
	_, named := s.People[name]
	return member && (len(s.Roles) != 0 || m.Service) || named && !s.Out[name]
}

func (s Staff) Names() []string {
	names := slices.Collect(maps.Keys(s.People))
	for _, m := range s.Members {
		names = append(names, m.Name)
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(name string) bool { return !s.Named(name) })
}

func (s Staff) RolesOf(name string) []string {
	m, member := s.member(name)
	people, named := s.People[name]
	switch {
	case !member && s.Out[name]:
		return nil
	case !member || m.Role == "" && (named || m.Service) || len(s.Roles) == 0:
		return slices.Clone(people)
	case named && !slices.Contains(people, m.Role):
		return nil
	}
	return []string{s.RoleOf(m)}
}

func (s Staff) judged(name string) []string {
	if m, member := s.member(name); member && m.Role != "" {
		return []string{m.Role}
	}
	return s.RolesOf(name)
}

func (s Staff) common(name, right string) bool {
	has := func(roles []string) bool {
		return slices.ContainsFunc(roles, func(role string) bool { return Gives(s.Roles[role], right) })
	}
	people, named := s.People[name]
	m, member := s.member(name)
	if m.Service && right != Ask && right != Follow {
		return false
	}
	return has(s.judged(name)) && (!member || !named || m.Role == "" || has(people))
}

func (s Staff) keeper() string {
	if slices.ContainsFunc(s.Members, func(m Member) bool { return s.common(m.Name, Manage) }) {
		return ""
	}
	for _, m := range s.Members {
		if !m.Service && Gives(s.Roles[s.RoleOf(m)], Manage) {
			return m.Name
		}
	}
	return ""
}

func (s Staff) Managed() bool {
	return slices.ContainsFunc(s.Members, func(m Member) bool { return s.May(m.Name, Manage) })
}

func (s Staff) May(name, right string) bool {
	m, _ := s.member(name)
	switch {
	case m.Reader:
		return Gives([]string{See}, right)
	case s.onlyAsks(m):
		return right == Ask || right == Follow
	case len(s.Roles) == 0:
		return !s.Out[name] && (m.Role == "" || name == s.Maker)
	}
	return s.common(name, right) || right == Manage && name != "" && s.keeper() == name
}

func (s Staff) Rights(name string) (has []string) {
	for _, right := range all {
		if s.May(name, right) {
			has = append(has, right)
		}
	}
	return has
}

func (s Staff) By(name, right string) string {
	if len(s.Roles) == 0 {
		return ""
	}
	for _, role := range s.judged(name) {
		if Gives(s.Roles[role], right) {
			return role
		}
	}
	m, _ := s.member(name)
	return s.RoleOf(m)
}

func (s Staff) Lacks(name, right string) string {
	roles := s.judged(name)
	m, _ := s.member(name)
	switch {
	case m.Reader:
		return "is a reader, which only sees the factory and changes nothing"
	case s.onlyAsks(m):
		return "is a service, which may only raise requests and read what became of its own"
	case len(roles) == 0:
		return "has no role"
	case slices.ContainsFunc(roles, func(role string) bool { return Gives(s.Roles[role], right) }):
		return fmt.Sprintf("is a member as %s, and the settings do not give it to them", roles[0])
	}
	return fmt.Sprintf("has it by none of their roles (%s)", strings.Join(roles, ", "))
}

func (s Staff) Lessened() (notes []string) {
	for _, m := range s.Members {
		if m.Role == "" || len(s.Roles) == 0 && (m.Service || m.Name == s.Maker) {
			continue
		}
		if _, ok := s.Roles[m.Role]; !ok {
			notes = append(notes, fmt.Sprintf("%s is a member as %s, and roles describes no such role, so they have no right", m.Name, m.Role))
			continue
		}
		people, named := s.People[m.Name]
		if !named || len(people) == 1 && people[0] == m.Role {
			continue
		}
		has := s.Rights(m.Name)
		if slices.Contains(has, Change) {
			has = slices.DeleteFunc(has, func(right string) bool { return right == Contribute })
		}
		said := "no right"
		if len(has) != 0 {
			said = strings.Join(has, ", ")
		}
		notes = append(notes, fmt.Sprintf("people.%s says %s, and %s is a member as %s: only what both give holds, which is %s", m.Name, cmp.Or(strings.Join(people, ", "), "no role"), m.Name, m.Role, said))
	}
	for _, name := range slices.Sorted(maps.Keys(s.Out)) {
		if people, named := s.People[name]; named && len(people) != 0 {
			notes = append(notes, fmt.Sprintf("people.%s says %s, and %s was taken out of the members: they have no right until they join again", name, strings.Join(people, ", "), name))
		}
	}
	return notes
}
