package engine

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	RightAsk    = staff.Ask
	RightFollow = staff.Follow
	RightSee    = staff.See
	RightChange = staff.Change
	RightAnswer = staff.Answer
	RightManage = staff.Manage
)

var rights = staff.Rights()

func (a Applied) May(by Actor, right string) error {
	_, err := a.role(by, right)
	return err
}

func (a Applied) MayReply(by Actor, c *OpenCall) error {
	return a.May(by, a.toAnswer(by, c.orchestrators()))
}

func (a Applied) MayTakeBack(by Actor, g GivenAnswer) error {
	return a.MayReply(by, g.call)
}

func (a Applied) toAnswer(by Actor, orchestrators bool) string {
	if orchestrators && a.May(by, RightAnswer) != nil {
		return RightChange
	}
	return RightAnswer
}

func (a Applied) role(by Actor, right string) (string, error) {
	set := a.set(a.Current)
	if right == "" || by.Kind == ledger.KindSatelle || len(set.Roles) == 0 {
		return "", nil
	}
	name := by.Name
	if by.Kind == ledger.KindAgent {
		switch {
		case right == RightAnswer || right == RightManage:
			return "", refuse("this needs the right %s, which only a person has, and %s is an agent", right, by.Name)
		case by.For != "":
			name = by.For
		case slices.Contains(by.Roles, Orchestrator):
			return Orchestrator, nil
		default:
			return "", refuse("this needs the right %s, and %s has no role", right, by.Name)
		}
	}
	crew := a.madeBy(by.Maker).staff()
	if crew.May(name, right) {
		return crew.By(name, right), nil
	}
	who := name
	if name != by.Name {
		who = by.Name + " acts for " + name + ", who"
	}
	return "", refuse("this needs the right %s, and %s %s", right, who, crew.Lacks(name, right))
}

func withField(evidence []byte, name string, value any) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(evidence, &fields); err != nil {
		return nil, err
	}
	field, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	fields[name] = field
	return json.Marshal(fields)
}

func (c *checker) roles() {
	described := c.set.Roles
	if len(described) == 0 {
		return
	}
	for _, role := range slices.Sorted(maps.Keys(described)) {
		if role == Orchestrator {
			c.faults.add("roles.%s: the program fixes what the orchestrator may do, and a role has another name", role)
		}
		for _, right := range described[role] {
			if !slices.Contains(rights, right) {
				c.faults.add("roles.%s: %q is not a right: the rights are %s", role, right, strings.Join(rights, ", "))
			}
		}
	}
	managed := false
	for _, name := range slices.Sorted(maps.Keys(c.set.People)) {
		for _, role := range c.set.People[name] {
			has, ok := described[role]
			if !ok {
				c.faults.add("people.%s: role %q is not described under roles", name, role)
			}
			managed = managed || staff.Gives(has, RightManage)
		}
	}
	if !managed {
		c.faults.add("people: nobody has a role with the right %s, so nobody could change the settings of this factory", RightManage)
	}
}
