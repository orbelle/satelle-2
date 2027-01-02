package engine

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	RightAsk        = staff.Ask
	RightFollow     = staff.Follow
	RightSee        = staff.See
	RightContribute = staff.Contribute
	RightChange     = staff.Change
	RightAnswer     = staff.Answer
	RightManage     = staff.Manage
)

var rights = staff.Rights()

func (a Applied) May(by Actor, right string) error {
	_, err := a.role(by, right)
	return err
}

func (a Applied) MaySet(by Actor) error {
	_, err := a.sets(by)
	return err
}

func (a Applied) MayMoveRole(by Actor) error {
	_, err := a.orOrchestrator(by, RightManage)
	return err
}

func (a Applied) sets(by Actor) (string, error) { return a.orOrchestrator(by, RightAnswer) }

func (a Applied) orOrchestrator(by Actor, right string) (string, error) {
	if by.Kind == ledger.KindAgent && by.For == "" && slices.Contains(by.Roles, Orchestrator) {
		return Orchestrator, a.May(by, RightChange)
	}
	return a.role(by, right)
}

func (a Applied) MayWork(by Actor, it *Item) error {
	_, err := a.works(by, it)
	return err
}

func (a Applied) MayAdd(by Actor, it *Item) error {
	_, err := a.adds(by, it)
	return err
}

func (a Applied) works(by Actor, it *Item) (string, error) {
	return a.within(by, it, RightContribute)
}

func (a Applied) adds(by Actor, it *Item) (string, error) {
	return a.within(by, it, RightFollow)
}

func (a Applied) within(by Actor, it *Item, right string) (string, error) {
	role, lacks := a.own(by, it, right)
	if lacks == nil || it == nil || it.IsTask() || it.Contributes(by.person()) || a.May(by, RightContribute) != nil {
		return role, lacks
	}
	if err := a.MayLead(by, it); err != nil {
		return "", err
	}
	return "", refuse("%v; the right %s holds only for the stories that they contribute to, and %s can add them to %s", lacks, RightContribute, strings.Join(a.adders(it, by.Maker), " or "), it.ID)
}

func (a Applied) own(by Actor, it *Item, right string) (string, error) {
	role, lacks := a.role(by, RightChange)
	if lacks != nil && it != nil && it.Contributes(by.person()) && !a.Service(by.person()) {
		if own, err := a.role(by, right); err == nil {
			return own, nil
		}
	}
	return role, lacks
}

func (a Applied) adders(it *Item, maker string) (names []string) {
	for _, name := range append(it.Contributors(), a.madeBy(maker).staff().Names()...) {
		by, named := a.PersonOf(name, maker)
		if !named || slices.Contains(names, name) {
			continue
		}
		if _, err := a.own(by, it, RightFollow); err == nil {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return []string{"the " + Orchestrator}
	}
	return names
}

func (a Applied) MayReply(by Actor, it *Item, c *OpenCall) error {
	return cmp.Or(a.May(by, a.toAnswer(by, c.orchestrators())), a.MayLead(by, it))
}

func (a Applied) MayTakeBack(by Actor, it *Item, g GivenAnswer) error {
	return a.MayReply(by, it, g.call)
}

func (a Applied) MayLead(by Actor, it *Item) error {
	if it.Process {
		return refuse("%s is a request about the process: somebody with the right %s takes it up or declines it, and nothing else happens to it", it.ID, RightManage)
	}
	return a.mayStart(by, it.Workflow)
}

func (a Applied) MayRaise(by Actor, c Created) error {
	return a.mayStart(by, cmp.Or(c.Workflow, a.set(a.Current).Choose(c.Category, c.Tags, c.Repository)))
}

func (a Applied) mayStart(by Actor, workflow string) error {
	rule := a.set(a.Current).Applies
	if rule == nil || !rule.Manage || workflow != rule.Workflow || a.leads(by) {
		return nil
	}
	return refuse("stories of workflow %s are for those with the right %s, and %s is not one of them: ask for the change with satelle request --process \"TEXT\", or with the act request and process = true",
		workflow, RightManage, by.Name)
}

func (a Applied) leads(by Actor) bool {
	if by.Kind == ledger.KindPerson {
		return a.May(by, RightManage) == nil
	}
	rule := a.set(a.Current).Applies
	return rule != nil && rule.Orchestrator && (by.Kind == ledger.KindSatelle || by.For == "" && by.is(Orchestrator) && a.May(by, RightChange) == nil)
}

func (a Applied) mayRecord(by Actor, it *Item, n entry) error {
	if !strings.HasPrefix(n.op, "engine.") || by.Kind == ledger.KindSatelle && n.op != OpCreated && n.op != OpTried && n.op != OpReworded {
		return nil
	}
	to := ""
	switch v := n.payload.(type) {
	case declining, lifting:
		return nil
	case Created:
		to = v.Workflow
	case triedEvent:
		to = v.Workflow
	}
	asks := (n.op == OpAsked || n.op == OpReleased || n.op == OpRecalled) && by.Kind == ledger.KindAgent && by.For == "" && by.is(Orchestrator)
	if it != nil && (it.Process || !asks) {
		if err := a.MayLead(by, it); err != nil {
			return err
		}
	}
	return a.mayStart(by, to)
}

func (a Applied) toAnswer(by Actor, orchestrators bool) string {
	if orchestrators && a.May(by, RightAnswer) != nil {
		return RightChange
	}
	return RightAnswer
}

func (a Applied) role(by Actor, right string) (string, error) {
	set := a.set(a.Current)
	if right == "" || by.Kind == ledger.KindSatelle || len(set.Roles) == 0 && !a.Service(by.person()) {
		return "", nil
	}
	name, session := by.account(), by.Kind == ledger.KindAgent && by.For == ""
	if by.Kind == ledger.KindAgent {
		switch {
		case right == RightAnswer || right == RightManage:
			return "", refuse("this needs the right %s, which only a person has, and %s is an agent", right, by.Name)
		case by.For != "":
			name = by.For
		case !slices.Contains(by.Roles, Orchestrator):
			return "", refuse("this needs the right %s, and %s has no role", right, by.Name)
		case by.SignedIn == "":
			return Orchestrator, nil
		}
	}
	crew := a.madeBy(by.Maker).staff()
	if may := crew.May(name, right); may && session {
		return Orchestrator, nil
	} else if may {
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
