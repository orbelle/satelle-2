package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type checker struct {
	set    *Set
	faults []string
	notes  []string
}

func Check(s *Set) (notes []string, err error) {
	c := &checker{set: s}
	for _, name := range slices.Sorted(maps.Keys(s.Workflows)) {
		c.workflow(name, s.Workflows[name])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Gates)) {
		c.gate(name, s.Gates[name])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Queues)) {
		c.queue(name, s.Queues[name])
	}
	c.rules()
	if len(c.faults) != 0 {
		return c.notes, errors.New(strings.Join(c.faults, "\n"))
	}
	return c.notes, nil
}

func (c *checker) fault(format string, args ...any) {
	c.faults = append(c.faults, fmt.Sprintf(format, args...))
}

func (c *checker) note(format string, args ...any) {
	c.notes = append(c.notes, fmt.Sprintf(format, args...))
}

func (c *checker) workflow(name string, w Workflow) {
	at := "workflow " + name
	switch start, ok := w.Steps[w.Start]; {
	case !ok:
		c.fault("%s starts at %q, which is not one of its steps", at, w.Start)
	case start.End || start.Park:
		c.fault("%s starts at %s, where no work is done", at, w.Start)
	}
	c.target(w, at, "stuck", w.Stuck)
	for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
		c.step(at+", step "+step, w, step, w.Steps[step])
	}
	for i, r := range w.Routes {
		c.route(fmt.Sprintf("%s, route %d", at, i+1), w, r)
	}
	if len(c.faults) == 0 {
		c.judge(at, w)
	}
}

func (c *checker) target(w Workflow, at, key, to string) {
	if _, ok := w.Steps[to]; to != "" && !ok {
		c.fault("%s: %s names %q, which is not one of its steps", at, key, to)
	}
}

func (c *checker) step(at string, w Workflow, name string, s Step) {
	if name == "" || name == Any || strings.HasPrefix(name, "@") {
		c.fault("%s: a step cannot have that name", at)
	}
	c.target(w, at, "pass", s.Pass)
	c.target(w, at, "fail", s.Fail)
	c.target(w, at, "stuck", s.Stuck)
	if s.Hold != nil {
		c.target(w, at, "hold", s.Hold.To)
		if s.Hold.Rounds < 1 || s.Hold.To == "" {
			c.fault("%s: hold needs both rounds, of at least 1, and to", at)
		}
	}
	doers := 0
	for _, d := range []string{s.Agent, s.Command, s.Person} {
		if d != "" {
			doers++
		}
	}
	if doers > 1 {
		c.fault("%s: it names more than one of agent, command and person", at)
	}
	if s.End && s.Park {
		c.fault("%s: it is both end and park", at)
	}
	if s.End || s.Park {
		if doers != 0 || len(s.Gates) != 0 || len(s.Needs) != 0 || s.Queue != "" || s.Pass != "" || s.Fail != "" || s.Hold != nil {
			c.fault("%s: it is an end or parked, so what it asks for would never run", at)
		}
	}
	if s.When.set() && s.Pass == "" {
		c.fault("%s: when can skip it, and it has no pass to skip to", at)
	}
	switch s.Carried {
	case "", carriedPass, carriedFail, carriedQueue:
	default:
		c.fault("%s: carried is %q, not pass, fail or queue", at, s.Carried)
	}
	if s.Carried != "" && !s.End {
		c.fault("%s: carried is only for an end", at)
	}
	c.gates(at, "needs", s.Needs)
	for _, group := range s.Gates {
		c.gates(at, "gates", group)
	}
	if _, ok := c.set.Queues[s.Queue]; s.Queue != "" && !ok {
		c.fault("%s: queue %q does not exist", at, s.Queue)
	}
}

func (w When) set() bool { return w.Category != "" || w.Tag != "" || len(w.Paths) != 0 }

func (c *checker) gates(at, key string, names []string) {
	for _, g := range names {
		if _, ok := c.set.Gates[g]; !ok {
			c.fault("%s: %s names gate %q, which does not exist", at, key, g)
		}
	}
}

func (c *checker) route(at string, w Workflow, r Route) {
	if len(r.From) == 0 {
		c.fault("%s: it has no from", at)
	}
	for _, from := range r.From {
		s, ok := w.Steps[from]
		switch {
		case from != Any && !ok:
			c.fault("%s: from names %q, which is not one of its steps", at, from)
		case s.End:
			c.fault("%s: from names %s, and nothing leaves an end", at, from)
		case r.To == Prior && !s.Park:
			c.fault("%s: %s is only for a route from a parked step, and %s is not one", at, Prior, from)
		}
	}
	if r.To == "" {
		c.fault("%s: it has no to", at)
	}
	if r.To != Prior {
		c.target(w, at, "to", r.To)
	}
	for _, group := range r.Gates {
		c.gates(at, "gates", group)
	}
}

func (c *checker) gate(name string, g Gate) {
	at := "gate " + name
	kinds := 0
	for _, k := range []string{g.Command, g.Review, g.Person, g.Ask + g.Answer} {
		if k != "" {
			kinds++
		}
	}
	if kinds != 1 {
		c.fault("%s: it must be one of a command, a cold reader, a person, or an ask with its answer", at)
	}
	if (g.Ask == "") != (g.Answer == "") {
		c.fault("%s: ask and answer go together", at)
	}
	if (g.Review != "") != (len(g.Agents) != 0) {
		c.fault("%s: a cold reader and its agents go together", at)
	}
	if g.Review == "" && (g.OtherFamily || g.Combine != "") {
		c.fault("%s: other_family and combine are only for agents", at)
	}
	switch g.Combine {
	case combineAll, combineAny, combineMajority:
	case "":
		if len(g.Agents) > 1 {
			c.fault("%s: it has several agents and does not say how they combine: all, any or majority", at)
		}
	default:
		c.fault("%s: combine is %q, not all, any or majority", at, g.Combine)
	}
}

func (c *checker) queue(name string, q Queue) {
	at := "queue " + name
	if q.Start == "" {
		c.fault("%s: it does not say how it starts", at)
	}
	if q.Min < 0 || q.Max < 0 || q.AtOnce < 0 {
		c.fault("%s: min, max and at_once cannot be less than nothing", at)
	}
	if q.Max != 0 && q.Min > q.Max {
		c.fault("%s: min is more than max, so it would never start", at)
	}
	w, ok := c.set.Workflows[q.Workflow]
	if !ok {
		c.fault("%s: workflow %q does not exist", at, q.Workflow)
		return
	}
	for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
		if s := w.Steps[step]; s.End && s.Carried == "" {
			c.fault("workflow %s, step %s: queue %s starts this workflow, and this end does not say what becomes of the items carried", q.Workflow, step, name)
		}
	}
}

func (c *checker) rules() {
	s := c.set
	if _, ok := s.Workflows[s.Rules.Default]; s.Rules.Default != "" && !ok {
		c.fault("workflows: default names workflow %q, which does not exist", s.Rules.Default)
	}
	for i, r := range s.Rules.Rule {
		if _, ok := s.Workflows[r.Workflow]; !ok {
			c.fault("workflows: rule %d names workflow %q, which does not exist", i+1, r.Workflow)
		}
	}
	any := func(ok func(Step) bool, name string) bool {
		for _, w := range s.Workflows {
			if step, found := w.Steps[name]; found && ok(step) {
				return true
			}
		}
		return false
	}
	for _, name := range s.Depends.MetBy {
		if !any(func(s Step) bool { return s.End }, name) {
			c.fault("depends: met_by names %q, which is not an end of any workflow", name)
		}
	}
	if (s.Depends.Tag == "") != (len(s.Depends.MetBy) == 0) {
		c.fault("depends: tag and met_by go together")
	}
	for _, g := range s.Groups {
		for _, name := range g.Steps {
			if !any(func(Step) bool { return true }, name) {
				c.fault("group %s names step %q, which does not exist", g.Name, name)
			}
		}
	}
}

func (c *checker) judge(at string, w Workflow) {
	seen := map[string]bool{}
	var reach func(string)
	reach = func(name string) {
		if name == "" || name == Prior || seen[name] {
			return
		}
		seen[name] = true
		s := w.Steps[name]
		next := []string{s.Pass, s.Fail}
		if s.Hold != nil {
			next = append(next, s.Hold.To)
		}
		if !s.End && !s.Park {
			next = append(next, w.Stuck, s.Stuck)
		}
		for _, r := range w.Routes {
			if w.covers(r, name) {
				next = append(next, r.To)
			}
		}
		for _, n := range next {
			reach(n)
		}
	}
	reach(w.Start)
	for _, name := range slices.Sorted(maps.Keys(w.Steps)) {
		s := w.Steps[name]
		if !seen[name] {
			c.note("%s: nothing reaches step %s", at, name)
		}
		if s.Agent != "" {
			if end := unjudged(w, name); end != "" {
				c.note("%s: the agent's work at step %s reaches %s with no gate", at, name, end)
			}
		}
		if !s.End && s.Pass == "" && !slices.ContainsFunc(w.Routes, func(r Route) bool { return w.covers(r, name) }) {
			c.note("%s: nothing leads on from step %s", at, name)
		}
	}
}

func unjudged(w Workflow, name string) string {
	for seen := map[string]bool{}; name != "" && !seen[name]; name = w.Steps[name].Pass {
		seen[name] = true
		s := w.Steps[name]
		if s.End {
			return name
		}
		if len(s.Gates) != 0 || len(s.Needs) != 0 {
			return ""
		}
	}
	return ""
}
