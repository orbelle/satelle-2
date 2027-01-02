package engine

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

type lines []string

func (l *lines) add(format string, args ...any) { *l = append(*l, fmt.Sprintf(format, args...)) }

type checker struct {
	set           *Set
	faults, notes lines
	listed        map[string]bool
}

func Check(s *Set) (notes []string, err error) {
	c := &checker{set: s, listed: map[string]bool{}}
	for _, name := range slices.Sorted(maps.Keys(s.Workflows)) {
		c.workflow(name, s.Workflows[name])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Gates)) {
		c.gate(name, s.Gates[name])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Principles)) {
		c.principle(name, s.Principles[name])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Queues)) {
		c.queue(name, s.Queues[name])
	}
	for _, name := range slices.Sorted(maps.Keys(s.Schedules)) {
		c.schedule(name, s.Schedules[name])
	}
	c.rules()
	c.roles()
	c.requests()
	c.criteria()
	c.canRun()
	c.leaves()
	if len(c.faults) != 0 {
		return c.notes, errors.New(strings.Join(c.faults, "\n"))
	}
	return c.notes, nil
}

func (c *checker) workflow(name string, w Workflow) {
	at := "workflow " + name
	if start, ok := w.Steps[w.Start]; !ok || start.End || start.Park {
		c.faults.add("%s starts at %q, which is not a step to work at", at, w.Start)
	}
	c.targets(w, at, w.Stuck)
	for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
		c.step(at+", step "+step, w, step, w.Steps[step])
		c.branches(at+", step "+step, name, w.Steps[step])
		c.answers(at+", step "+step, name, w, step, w.Steps[step])
	}
	for i, r := range w.Routes {
		c.route(fmt.Sprintf("%s, route %d", at, i+1), name, w, r)
	}
	if s, ok := w.Steps[w.Waits]; w.Waits != "" && (!ok || s.End || s.Park) {
		c.faults.add("%s: waits names %q, which is not a step to work at", at, w.Waits)
	}
	c.message(at, name, w)
	if len(c.faults) == 0 {
		c.place(at, w)
		c.look(at, name, w)
		c.rooms(at, w)
	}
	if len(c.faults) == 0 {
		c.judge(at, w)
	}
}

func (c *checker) place(at string, w Workflow) {
	place := w.Place()
	if place == w.Start {
		return
	}
	if !w.reach(w.Start, "")[place] {
		c.faults.add("%s: its stories wait at %s, and nothing leads there from %s", at, place, w.Start)
	}
	after := w.reach(place, w.Start)
	for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
		if w.Before(step) && after[step] {
			c.faults.add("%s: step %s can be reached from %s without going through %s, where its stories wait, and from %s too", at, step, w.Start, place, place)
		}
	}
}

func (c *checker) message(at, name string, w Workflow) {
	if w.Message == "" {
		return
	}
	if !w.has(w.Message) {
		c.faults.add("%s: message names %q, which is not a step to work at", at, w.Message)
	}
	if c.queued(name) {
		c.faults.add("%s: it has message, and a queue starts this workflow: only a story goes on when a message comes in", at)
	}
	if c.scheduled(name) {
		c.faults.add("%s: it has message, and a schedule starts this workflow: only a story goes on when a message comes in", at)
	}
}

func (c *checker) scheduled(name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(c.set.Schedules)), func(s Schedule) bool { return s.Workflow == name })
}

func (c *checker) queued(name string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(c.set.Queues)), func(q Queue) bool { return q.Workflow == name })
}

func (c *checker) look(at, name string, w Workflow) {
	l := w.Look
	if l == nil {
		return
	}
	at += ", look"
	g, ok := c.set.Gates[l.Gate]
	if g.Apart {
		c.faults.add("%s: gate %s has apart = true, and a waiting story is looked at by this gate alone", at, l.Gate)
	}
	if !ok || g.Command == "" && (g.Review == "" || len(g.Agents) != 1) {
		c.faults.add("%s: gate is %q, which is neither a command nor a cold reader with one agent", at, l.Gate)
	}
	if g.Criteria {
		c.faults.add("%s: gate %s has criteria, and a waiting story is not judged by them", at, l.Gate)
	}
	if slices.Contains(w.gates(), l.Gate) {
		c.faults.add("%s: gate %s is also one of a step or a route, and the look needs one of its own", at, l.Gate)
	}
	if l.After < 0 || l.Finished < 0 || l.After == 0 && l.Finished == 0 {
		c.faults.add("%s: it needs a time or a number of finished stories, above 0", at)
	}
	if c.queued(name) {
		c.faults.add("%s: a queue starts this workflow, and only stories are looked at", at)
	}
	stays := false
	for _, word := range slices.Sorted(maps.Keys(l.To)) {
		to := l.To[word]
		s, ok := w.Steps[to]
		stays = stays || to == w.Place()
		if word == "" || !ok || to != w.Place() && !w.Before(to) && !s.End && !s.Park {
			c.faults.add("%s: answer %q leads to %q, which is not %s, a step before it, a parked step or an end", at, word, to, w.Place())
		}
	}
	if !stays {
		c.faults.add("%s: no answer leads to %s, where a story stays", at, w.Place())
	}
}

func (c *checker) rooms(at string, w Workflow) {
	isRoom := func(name string) bool { return c.set.Gates[name].Room != 0 }
	last := func(at string, groups [][]string) bool {
		n := 0
		for _, name := range slices.Concat(groups...) {
			if isRoom(name) {
				n++
			}
		}
		if n != 0 && (n != 1 || len(groups[len(groups)-1]) != 1 || !isRoom(groups[len(groups)-1][0])) {
			c.faults.add("%s: a gate with room stands alone and last in gates", at)
			return false
		}
		return n != 0
	}
	for _, name := range slices.Sorted(maps.Keys(w.Steps)) {
		s, here := w.Steps[name], at+", step "+name
		if slices.ContainsFunc(s.Needs, isRoom) {
			c.faults.add("%s: needs names a gate with room, and only gates can", here)
		}
		if !last(here, s.Gates) {
			continue
		}
		if !w.Before(name) || s.Pass != w.Place() {
			c.faults.add("%s: it has a gate with room, and is not a step that leads by its pass to the one that waits names", here)
		}
		if s.Limit != 0 || s.Queue != "" {
			c.faults.add("%s: it has a gate with room, for which a story waits without end, and so it has no limit and no queue", here)
		}
	}
	for i, r := range w.Routes {
		here := fmt.Sprintf("%s, route %d", at, i+1)
		if last(here, r.Gates) && (r.To != w.Place() || slices.ContainsFunc(r.From, func(from string) bool { return !w.Before(from) })) {
			c.faults.add("%s: it has a gate with room, and does not lead from named steps before the one that waits names to that one", here)
		}
	}
	if w.Look != nil && isRoom(w.Look.Gate) {
		c.faults.add("%s, look: gate %s has room, and a story that is looked at is let in already", at, w.Look.Gate)
	}
}

func (c *checker) targets(w Workflow, at string, names ...string) {
	for _, to := range names {
		if _, ok := w.Steps[to]; to != "" && !ok {
			c.faults.add("%s names step %q, which does not exist", at, to)
		}
	}
}

func (c *checker) step(at string, w Workflow, name string, s Step) {
	if name == "" || name == Any || strings.HasPrefix(name, "@") {
		c.faults.add("%s: a step cannot have that name", at)
	}
	c.targets(w, at, s.Pass, s.Fail, s.Stuck)
	if s.Hold != nil {
		c.targets(w, at, s.Hold.To)
		if s.Hold.Rounds < 1 || s.Hold.To == "" {
			c.faults.add("%s: hold needs both rounds, of at least 1, and to", at)
		}
	}
	doers := count(s.Agent, s.Command, s.Person)
	if doers > 1 {
		c.faults.add("%s: it names more than one of agent, command and person", at)
	}
	if s.Command == "" && len(s.Secrets) != 0 {
		c.faults.add("%s: it lists secrets, and only a command gets them", at)
	}
	if s.Command == "" && s.Memory != nil {
		c.faults.add("%s: it has memory, and only a step with command runs a script", at)
	}
	if s.Memory != nil && s.Memory.most == 0 {
		c.faults.add("%s: its memory is a table, and it is a whole number above 0 with M, G or T, such as \"8G\"", at)
	}
	if s.Criteria && s.Agent == "" {
		c.faults.add("%s: it has criteria, and only an agent judges them", at)
	}
	if s.Prime && s.Agent == "" && s.Command == "" {
		c.faults.add("%s: it has prime, and only the work of an agent or a command is given to a machine", at)
	}
	if s.PrimeOffers != nil && !s.Prime {
		c.faults.add("%s: it has prime_offers, and only a step with prime = true waits for what the prime offers", at)
	}
	for _, word := range s.PrimeOffers {
		if c.set.Offers == nil || c.set.Offers.Scripts[word] == "" {
			c.faults.add("%s: prime_offers names %q, and offers.scripts names no script for it", at, word)
		}
	}
	if s.NoPlace && s.Agent == "" && s.Command == "" {
		c.faults.add("%s: it has no_place, and only a step with an agent or a command can go without a place", at)
	}
	if s.OnlyReads && s.Command == "" {
		c.faults.add("%s: it has only_reads, and only of a command is that said: an agent without writes only reads", at)
	}
	if s.OnlyReads && len(s.Writes) != 0 {
		c.faults.add("%s: it has only_reads and writes, and a command that only reads leaves no commit", at)
	}
	c.orchestrates(at, s)
	if s.Trials < 0 {
		c.faults.add("%s: trials is %d, and it is the most trials of one commit, at least 1", at, s.Trials)
	}
	if s.Trials != 0 && (s.Command == "" || !s.Prime) {
		c.faults.add("%s: it has trials, and only a command with prime = true raises them", at)
	}
	if s.Trials != 0 && c.set.Trial == nil {
		c.faults.add("%s: it has trials, and without the table trial each of them is refused", at)
	}
	idle := s.End || s.Park
	if s.End && s.Park || idle && (doers+count(s.Queue, s.Pass, s.Fail)+len(s.Gates)+len(s.Needs) != 0 || s.Hold != nil) {
		c.faults.add("%s: it is an end or parked, so the rest of what it asks for would never run", at)
	}
	if !slices.Contains([]string{"", ForPerson, ForOrchestrator, ForHold}, s.For) {
		c.faults.add("%s: for is %q, not person, orchestrator or hold", at, s.For)
	}
	if s.For != "" && !s.Park {
		c.faults.add("%s: it has for, and only a parked step says for whom its items wait", at)
	}
	if s.IssueAfter != 0 && s.End {
		c.faults.add("%s: it has issue_after, and nothing waits at an end", at)
	}
	if !reflect.DeepEqual(s.When, When{}) && s.Pass == "" {
		c.faults.add("%s: when can skip it, and it has no pass to skip to", at)
	}
	if !slices.Contains([]string{"", "pass", "fail", "queue"}, s.Carried) {
		c.faults.add("%s: carried is %q, not pass, fail or queue", at, s.Carried)
	}
	c.words(at, "step", s.Person, "satelle status shows only that the work of the step asks", s.Question, s.Yes, s.No)
	c.principles(at, s.Principles, s.Agent != "")
	c.addsTags(at, s.AddsTags, s.Agent != "")
	c.gates(at, append(s.Gates, s.Needs, s.BeforePush))
	c.beforePush(at, s)
	c.raises(at, s)
	c.stories(at, w, s)
	if s.AgentWait != 0 && s.Agent == "" && !slices.ContainsFunc(slices.Concat(append(s.Gates, s.Needs)...), func(name string) bool {
		g, ok := c.set.Gates[name]
		return !ok || len(g.Agents) != 0
	}) {
		c.faults.add("%s: it has agent_wait, and neither its work nor its gates have an agent to wait for", at)
	}
	if _, ok := c.set.Queues[s.Queue]; s.Queue != "" && !ok {
		c.faults.add("%s: queue %q does not exist", at, s.Queue)
	}
}

func (c *checker) beforePush(at string, s Step) {
	if len(s.BeforePush) != 0 && s.Agent == "" && s.Command == "" {
		c.faults.add("%s: it has before_push, and only the work of an agent or a command makes a commit", at)
	}
	for _, name := range s.BeforePush {
		if g, ok := c.set.Gates[name]; ok && (g.Command == "" || g.Room != 0 || g.Apart || g.Heavy) {
			c.faults.add("%s: before_push names gate %s, and only a gate with command, and without room, apart and heavy, is judged before the push", at, name)
		}
	}
}

func (s *Set) leads(workflow string) bool {
	return s.Rules.Default == workflow || slices.ContainsFunc(s.Rules.Rule, func(r Rule) bool { return r.Workflow == workflow })
}

func (c *checker) raises(at string, s Step) {
	r := s.Raises
	if r == nil {
		return
	}
	if s.Agent == "" && s.Command == "" {
		c.faults.add("%s: it has raises, and only an agent or a command gives stories", at)
	}
	if len(s.Gates) != 0 {
		c.faults.add("%s: it has raises and gates, and its stories would be there before a gate judged them", at)
	}
	if len(r.Workflows) == 0 || r.Most < 1 {
		c.faults.add("%s: raises needs workflows, and a most of at least 1", at)
	}
	for _, name := range r.Workflows {
		if _, ok := c.set.Workflows[name]; !ok {
			c.faults.add("%s: raises names workflow %q, which does not exist", at, name)
		} else if !c.set.leads(name) {
			c.faults.add("%s: raises names workflow %s, and neither the default nor a rule of workflows leads a story there", at, name)
		}
	}
}

func (c *checker) stories(at string, w Workflow, s Step) {
	a := s.Stories
	if a == nil {
		return
	}
	c.targets(w, at, a.Cancelled)
	if len(a.Done) == 0 || a.Cancelled == "" || s.Pass == "" {
		c.faults.add("%s: stories needs both of its keys, and the step a pass", at)
	}
	if s.works() || s.Raises != nil || s.Queue != "" || len(s.Gates)+len(s.Needs) != 0 || s.Fail != "" || s.Hold != nil || s.End || s.Park {
		c.faults.add("%s: it has stories, and a step that waits for them has no agent, command, person, raises, queue, gates, needs, fail or hold, and is no end and not parked", at)
	}
	for _, name := range a.Done {
		if !slices.ContainsFunc(slices.Collect(maps.Values(c.set.Workflows)), func(w Workflow) bool { return w.Steps[name].End }) {
			c.faults.add("%s: stories names %q, which is not an end of any workflow", at, name)
		}
	}
	if !slices.ContainsFunc(slices.Collect(maps.Values(w.Steps)), func(s Step) bool { return s.Raises != nil }) {
		c.faults.add("%s: it has stories, and no step of the workflow has raises", at)
	}
}

func (c *checker) branches(at, workflow string, s Step) {
	if len(s.Branches) == 0 {
		return
	}
	if s.Agent == "" {
		c.faults.add("%s: it has branches, and only an agent chooses one", at)
	}
	if len(s.Writes) != 0 {
		c.faults.add("%s: it has branches and writes, and the branch of a story is chosen before anything is written", at)
	}
	if c.queued(workflow) {
		c.faults.add("%s: it has branches, and a queue starts this workflow: a task has the branch of the stories that it carries", at)
	}
	if a := c.set.Applies; a != nil && a.Workflow == workflow {
		c.faults.add("%s: it has branches, and this workflow applies commits of the factory, which are only those on the branch of its repository", at)
	}
	for _, pattern := range s.Branches {
		if !branchPattern(pattern) {
			c.faults.add("%s: branches holds %q, which matches no name that a branch can have", at, pattern)
		}
	}
}

func count(values ...string) int {
	return len(slices.DeleteFunc(values, func(v string) bool { return v == "" }))
}

func (c *checker) gates(at string, groups [][]string) {
	for _, g := range slices.Concat(groups...) {
		if _, ok := c.set.Gates[g]; !ok {
			c.faults.add("%s names gate %q, which does not exist", at, g)
		}
	}
}

func (c *checker) route(at, name string, w Workflow, r Route) {
	if len(r.From) == 0 || r.To == "" {
		c.faults.add("%s: it needs both from and to", at)
	}
	for _, from := range r.From {
		s, ok := w.Steps[from]
		switch {
		case from != Any && !ok:
			c.faults.add("%s: from names %q, which is not one of its steps", at, from)
		case s.End && !c.back(name, w, r):
			c.faults.add("%s: from names %s, and nothing leaves an end but a route with no gates to a step to work at, in a workflow that no queue starts", at, from)
		case r.To == Prior && !s.Park:
			c.faults.add("%s: %s is only for a route from a parked step, and %s is not one", at, Prior, from)
		}
	}
	if r.To != Prior {
		c.targets(w, at, r.To)
	}
	c.gates(at, r.Gates)
}

func (c *checker) back(name string, w Workflow, r Route) bool {
	to, ok := w.Steps[r.To]
	return ok && !to.End && !to.Park && len(r.Gates) == 0 && !c.queued(name)
}

func (c *checker) gate(name string, g Gate) {
	at := "gate " + name
	if name == ReviewGate {
		c.faults.add("%s: that name is taken by the kernel, for actions that are reviewed", at)
	}
	if count(g.Command, g.Review, g.Person, g.Ask) != 1 || (g.Ask == "") != (g.Answer == "") || (g.Review == "") != (len(g.Agents) == 0) {
		c.faults.add("%s: it must be one of a command, a cold reader with its agents, a person, or an ask with its answer", at)
	}
	if g.Command == "" && g.Ask == "" && len(g.Secrets) != 0 {
		c.faults.add("%s: it lists secrets, and only a command gets them", at)
	}
	if g.Command == "" && g.Ask == "" && g.Memory != nil {
		c.faults.add("%s: it has memory, and only a gate with command or ask runs a script", at)
	}
	if g.Memory != nil && g.Memory.most == 0 {
		c.faults.add("%s: its memory is a table, and it is a whole number above 0 with M, G or T, such as \"8G\"", at)
	}
	if g.Ask == "" && g.Every != 0 {
		c.faults.add("%s: it has every, and only a gate with an ask and its answer looks again", at)
	}
	if g.AgentWait != 0 && len(g.Agents) == 0 {
		c.faults.add("%s: it has agent_wait, and it has no agents to wait for", at)
	}
	if g.Criteria && g.Review == "" {
		c.faults.add("%s: it has criteria, and only a cold reader judges them", at)
	}
	if g.Satelle && g.Review == "" {
		c.faults.add("%s: it has satelle, and only a cold reader runs its commands", at)
	}
	if g.NoTools && g.Review == "" {
		c.faults.add("%s: it has no_tools, and only a cold reader can go without tools", at)
	}
	if g.NoTools && g.Satelle {
		c.faults.add("%s: it has no_tools and satelle, and a reader without tools runs no command", at)
	}
	if g.Criteria && g.Room != 0 {
		c.faults.add("%s: it has criteria and room, and what judges the room does not judge the story", at)
	}
	if g.Room != 0 && g.Command == "" && (g.Review == "" || len(g.Agents) != 1) {
		c.faults.add("%s: it has room, and is neither a command nor a cold reader with one agent", at)
	}
	if !slices.Contains([]string{"all", "any", "majority"}, g.Combine) && (g.Combine != "" || len(g.Agents) > 1) {
		c.faults.add("%s: it does not say how its agents combine: all, any or majority", at)
	}
	if g.CarryPaths && len(g.When.Paths) == 0 {
		c.faults.add("%s: it has carry_paths and no when.paths, so there are no files to compare", at)
	}
	if g.CarryPaths && g.Person == "" {
		c.faults.add("%s: it has carry_paths, and no person answers it", at)
	}
	switch {
	case !g.Orchestrator:
	case g.Person == "":
		c.faults.add("%s: it has orchestrator, and no person answers it", at)
	case count(g.Question, g.Yes, g.No) == 0:
		c.faults.add("%s: it has orchestrator and no question, yes and no, so there is no action that the orchestrator could answer or pass on", at)
	}
	c.words(at, "gate", g.Person, "satelle status shows the text of the change instead", g.Question, g.Yes, g.No)
	c.principles(at, g.Principles, g.Review != "")
	c.addsTags(at, g.AddsTags, g.Review != "")
	if g.Apart && g.Person != "" {
		c.faults.add("%s: it has apart = true, and a person is no machine", at)
	}
	if g.Heavy && g.Command == "" {
		c.faults.add("%s: it has heavy = true, and only a gate with command is counted as heavy", at)
	}
	if g.NoPlace && g.Command == "" && g.Review == "" {
		c.faults.add("%s: it has no_place, and only a gate with a command or a cold reader can go without a place", at)
	}
	if g.OnlyReads && g.Command == "" && g.Ask == "" {
		c.faults.add("%s: it has only_reads, and only of a gate with a command or an ask is that said: every other gate only reads", at)
	}
	if g.NoPlace && g.Apart {
		c.faults.add("%s: it has no_place and apart, and a gate that needs no place is not marked to run apart", at)
	}
	c.evidence(at, name, g)
}

func (c *checker) words(at, kind, person, without string, texts ...string) {
	switch given := count(texts...); {
	case given == 0 && person != "":
		c.notes.add("%s: it asks %s and has no question, yes and no: %s", at, person, without)
		return
	case given == 0:
		return
	case person == "":
		c.faults.add("%s: it has question, yes or no, and only a %s with a person asks in words", at, kind)
	case given != len(texts):
		c.faults.add("%s: question, yes and no are given together or not at all", at)
	}
	for i, key := range []string{"question", "yes", "no"} {
		if texts[i] != "" && (strings.TrimSpace(texts[i]) == "" || severalLines(texts[i])) {
			c.faults.add("%s: %s is not one line of text", at, key)
		}
		for _, hole := range holes.FindAllString(texts[i], -1) {
			if !slices.Contains([]string{holeItem, holeTitle, holeFiles}, hole) {
				c.faults.add("%s: %s holds %s, and only %s, %s and %s are filled in", at, key, hole, holeItem, holeTitle, holeFiles)
			}
		}
	}
}

func (c *checker) principles(at string, names []string, reads bool) {
	if len(names) != 0 && !reads {
		c.faults.add("%s: it lists principles, and only an agent is given them", at)
	}
	for _, name := range names {
		c.listed[name] = true
		if _, ok := c.set.Principles[name]; !ok {
			c.faults.add("%s names principle %q, which does not exist", at, name)
		}
	}
}

func (c *checker) addsTags(at string, tags []string, answers bool) {
	if len(tags) != 0 && !answers {
		c.faults.add("%s: it has adds_tags, and only an agent names tags in its answer", at)
	}
	for _, tag := range tags {
		if !isTag(tag) {
			c.faults.add("%s: adds_tags holds %q, and a tag is one word", at, tag)
		} else if names := c.set.fixes(tag); names != "" {
			c.faults.add("%s: adds_tags holds %q, and %s names it, so no agent may add it", at, tag, names)
		}
	}
}

func (c *checker) principle(name string, p Principle) {
	if strings.TrimSpace(p.Text) == "" {
		c.faults.add("principle %s: it has no text", name)
	}
	if !c.listed[name] {
		c.notes.add("principle %s: no step or gate lists it", name)
	}
}

func (c *checker) evidence(at, name string, g Gate) {
	if g.Evidence != nil && g.Review == "" {
		c.faults.add("%s: it has evidence, and only a cold reader is given results", at)
	}
	for _, entry := range g.Evidence {
		kind, of, _ := strings.Cut(entry, ".")
		if kind != "steps" && kind != "gates" || of == "" {
			c.faults.add("%s: evidence holds %q, which is not steps.NAME or gates.NAME", at, entry)
			continue
		}
		for _, flow := range slices.Sorted(maps.Keys(c.set.Workflows)) {
			w := c.set.Workflows[flow]
			gates := w.gates()
			if w.Look != nil {
				gates = append(gates, w.Look.Gate)
			}
			if !slices.Contains(gates, name) {
				continue
			}
			_, has := w.Steps[of]
			if kind == "gates" {
				has = slices.Contains(gates, of)
			}
			if !has {
				c.faults.add("%s: evidence names %s, which workflow %s does not have", at, entry, flow)
			}
		}
	}
}

func (c *checker) queue(name string, q Queue) {
	at := "queue " + name
	if !slices.Contains([]string{"auto", "orchestrator", "person"}, q.Start) {
		c.faults.add("%s: start is %q, not auto, orchestrator or person", at, q.Start)
	}
	if q.Start != "auto" && len(q.By) != 0 {
		c.faults.add("%s: it has by, and only a queue with start = auto is started on demand", at)
	}
	if min(q.Min, q.Max, q.AtOnce) < 0 || q.Max != 0 && q.Min > q.Max {
		c.faults.add("%s: with its min, max and at_once it would never start", at)
	}
	w, ok := c.set.Workflows[q.Workflow]
	if !ok {
		c.faults.add("%s: workflow %q does not exist", at, q.Workflow)
		return
	}
	for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
		if s := w.Steps[step]; s.End && s.Carried == "" {
			c.faults.add("workflow %s, step %s: queue %s starts this workflow, and this end does not say what becomes of the items carried", q.Workflow, step, name)
		}
	}
}

func (c *checker) schedule(name string, s Schedule) {
	at := "schedule " + name
	if name == "" {
		c.faults.add("%s: it has no name", at)
	}
	if (s.Every == 0) == (s.At == "") {
		c.faults.add("%s: it needs either every, which is above 0, or at", at)
	}
	if s.At == "" && s.Zone != "" {
		c.faults.add("%s: it has zone, and only a time of day has one", at)
	}
	if s.At != "" {
		if _, err := time.Parse(timeOfDay, s.At); err != nil || len(s.At) != len(timeOfDay) {
			c.faults.add("%s: at is %q, which is not a time of day such as 03:30", at, s.At)
		}
		if _, err := time.LoadLocation(s.Zone); err != nil || s.Zone == "" || s.Zone == "Local" {
			c.faults.add("%s: zone is %q, which is not a time zone such as Europe/Berlin", at, s.Zone)
		}
	}
	if s.On != OnFactory && s.On != OnMachine {
		c.faults.add("%s: on is %q, not factory or machine", at, s.On)
	}
	if s.WhenWaiting && s.On == OnMachine {
		c.faults.add("%s: it has when_waiting, and what waits for the orchestrator waits for the factory and not for one machine", at)
	}
	if known := c.set.Repositories; s.Repository == "" || len(known) != 0 && !slices.Contains(known, s.Repository) {
		c.faults.add("%s: repository is %q, which is not one of this factory", at, s.Repository)
	}
	w, ok := c.set.Workflows[s.Workflow]
	if !ok {
		c.faults.add("%s: workflow %q does not exist", at, s.Workflow)
		return
	}
	if a := c.set.Applies; a != nil && a.Workflow == s.Workflow {
		c.faults.add("%s: workflow %s applies commits of the factory, and only a story does that", at, s.Workflow)
	}
	if s.WhenWaiting && !w.Steps[w.Start].Orchestrates {
		c.faults.add("%s: it has when_waiting, and workflow %s does not start at a step with orchestrates, so its agent could begin on nothing", at, s.Workflow)
	}
	if w.Waits != "" || w.Look != nil {
		c.faults.add("%s: workflow %s has waits or look, and only stories wait and are looked at", at, s.Workflow)
	}
	for _, name := range slices.Sorted(maps.Keys(w.Steps)) {
		switch step := w.Steps[name]; {
		case step.Queue != "" || len(step.Branches) != 0:
			c.faults.add("%s: workflow %s, step %s: it has queue or branches, and only a story has those", at, s.Workflow, name)
		case step.Prime && s.On == OnMachine:
			c.faults.add("%s: workflow %s, step %s: it has prime, and the task of a machine stays on that machine", at, s.Workflow, name)
		}
	}
}

func (c *checker) requests() {
	r := c.set.Requests
	if r == nil {
		return
	}
	if _, ok := c.set.Workflows[r.Workflow]; !ok {
		c.faults.add("requests: workflow %q does not exist", r.Workflow)
	}
	if c.queued(r.Workflow) {
		c.faults.add("requests: a queue starts workflow %s, and a request is no task", r.Workflow)
	}
	if c.scheduled(r.Workflow) {
		c.faults.add("requests: a schedule starts workflow %s, and a request is no task", r.Workflow)
	}
	if t := r.Talk; t != nil && (t.Agent == "" || t.Skill == "") {
		c.faults.add("requests: talk needs both an agent and a skill")
	}
	if t := r.Talk; t != nil && (t.Turns < 1 || t.Talks < 1) {
		c.faults.add("requests: talk needs turns, the words that one talk takes in a day, and talks, the talks that one person has in a day, each at least 1")
	}
	c.handedIn(r)
	if r.Taken == "" && r.Declined == "" {
		return
	}
	switch a := c.set.Applies; {
	case r.Taken == "" || r.Declined == "":
		c.faults.add("requests: taken and declined go together")
	case r.Taken == r.Declined:
		c.faults.add("requests: taken and declined both name step %s, and whoever asked could not tell them apart", r.Taken)
	case a == nil || !a.Manage:
		c.faults.add("requests: taken and declined are for requests about the process, which need manage = true beside the workflow that applies")
	}
	for _, name := range []string{r.Taken, r.Declined} {
		if name != "" && !c.set.Workflows[r.Workflow].Steps[name].End {
			c.faults.add("requests: %q is not an end of workflow %s", name, r.Workflow)
		}
	}
}

func (c *checker) criteria() {
	if c.set.Criteria == nil {
		return
	}
	match := c.set.Criteria.Match
	if of, err := regexp.Compile(match); err != nil {
		c.faults.add("criteria: match is %q, which is not a regular expression: %v", match, err)
	} else if of.NumSubexp() != 1 {
		c.faults.add("criteria: match is %q, and it needs exactly one group, which is the name of a criterion", match)
	}
	if c.set.Criteria.Check != nil {
		c.independent(c.set.Criteria.Check)
	}
}

func (c *checker) independent(check *Independent) {
	kind, name, _ := strings.Cut(check.By, ".")
	switch {
	case kind != "steps" && kind != "gates" || name == "":
		c.faults.add("criteria.check: by is %q, which is not steps.NAME or gates.NAME", check.By)
	case kind == "steps":
		if !slices.ContainsFunc(slices.Collect(maps.Values(c.set.Workflows)), func(w Workflow) bool { return w.Steps[name].Criteria }) {
			c.faults.add("criteria.check: by names step %q, and no workflow has such a step with criteria", name)
		}
	case !c.set.Gates[name].Criteria:
		c.faults.add("criteria.check: by names gate %q, and there is no such gate with criteria", name)
	case len(c.set.Gates[name].Agents) > 1:
		c.faults.add("criteria.check: by names gate %q, which has more than one agent, and the check gives one verdict on each criterion", name)
	}
	if of, err := regexp.Compile(check.Of); err != nil {
		c.faults.add("criteria.check: of is %q, which is not a regular expression: %v", check.Of, err)
	} else if check.Of != "" && of.NumSubexp() != 1 {
		c.faults.add("criteria.check: of is %q, and it needs exactly one group, which is the ID of the checked story", check.Of)
	}
	switch {
	case check.Bug == "":
	case !tagName(check.Bug):
		c.faults.add("criteria.check: bug is %q, and it needs a word without a colon or white space", check.Bug)
	case check.Bug == c.set.Depends.Tag:
		c.faults.add("criteria.check: bug is %q, which is the tag of depends", check.Bug)
	case c.set.Epics != nil && check.Bug == c.set.Epics.Tag:
		c.faults.add("criteria.check: bug is %q, which is the tag of epics", check.Bug)
	}
}

func (c *checker) rules() {
	s := c.set
	if _, ok := s.Workflows[s.Rules.Default]; s.Rules.Default != "" && !ok {
		c.faults.add("workflows: default names workflow %q, which does not exist", s.Rules.Default)
	}
	for i, r := range s.Rules.Rule {
		if _, ok := s.Workflows[r.Workflow]; !ok {
			c.faults.add("workflows: rule %d names workflow %q, which does not exist", i+1, r.Workflow)
		}
	}
	marked := slices.ContainsFunc(s.Rules.Rule, func(r Rule) bool { return r.Urgent }) ||
		slices.ContainsFunc(slices.Collect(maps.Values(s.Workflows)), func(w Workflow) bool { return w.Urgent })
	if s.Rules.Urgent < 0 || marked && s.Rules.Urgent == 0 {
		c.faults.add("workflows: urgent is %d, and stories that are marked urgent need a number of at least 1", s.Rules.Urgent)
	}
	if s.Rules.Faults != nil && len(s.Rules.Faults) == 0 {
		c.faults.add("workflows: faults names no category")
	}
	for i, name := range s.Rules.Faults {
		if words := strings.Fields(name); len(words) != 1 || words[0] != name {
			c.faults.add("workflows: faults names %q, and a category is one word", name)
		}
		if slices.Contains(s.Rules.Faults[:i], name) {
			c.faults.add("workflows: faults names %q twice", name)
		}
	}
	if n := s.Depends.Passes; n != nil && *n < 1 {
		c.faults.add("depends: passes is %d, and the least is 1", *n)
	}
	steps, starts, ends, idle := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, w := range s.Workflows {
		starts[w.Start] = true
		for name, step := range w.Steps {
			steps[name], ends[name] = true, ends[name] || step.End
			idle[name] = idle[name] || step.End || step.Park
		}
	}
	if s.Rules.Help != nil && len(s.Rules.Help) == 0 {
		c.faults.add("workflows: help names no step")
	}
	for i, name := range s.Rules.Help {
		if !steps[name] || starts[name] || ends[name] {
			c.faults.add("workflows: help names %q, which is not a step on the way of any workflow", name)
		}
		if slices.Contains(s.Rules.Help[:i], name) {
			c.faults.add("workflows: help names %q twice", name)
		}
	}
	for _, name := range s.Depends.MetBy {
		if !ends[name] {
			c.faults.add("depends: met_by names %q, which is not an end of any workflow", name)
		}
	}
	if (s.Depends.Tag == "") != (len(s.Depends.MetBy) == 0) {
		c.faults.add("depends: tag and met_by go together")
	}
	if s.Epics != nil {
		c.epics(s.Epics)
	}
	if s.Offers != nil {
		c.offers(s.Offers)
	}
	if w := s.Waiting; w != nil && (w.Min < 1 || w.Max < w.Min || w.Last <= 0 || w.Window <= 0) {
		c.faults.add("waiting: it needs a min of at least 1, a max that is not below it, and a last and a window above 0")
	}
	if s.Inbox != nil {
		c.inbox(s.Inbox)
	}
	if s.Trial != nil {
		if len(s.Trial.Ends) == 0 {
			c.faults.add("trial: ends names no step")
		}
		for _, name := range s.Trial.Ends {
			if !steps[name] || idle[name] {
				c.faults.add("trial: ends names %q, which is not a step to work at in any workflow", name)
			}
		}
	}
	if s.Applies != nil {
		c.applies(s.Applies)
	}
	if s.Actions != nil {
		c.actions(s.Actions)
	}
	for _, g := range s.Groups {
		if g.AtOnce < 0 {
			c.faults.add("group %s: at_once is %d, which is below 0", g.Name, g.AtOnce)
		}
		for _, name := range g.Steps {
			if !steps[name] {
				c.faults.add("group %s names step %q, which does not exist", g.Name, name)
			}
		}
	}
}

func oneLine(text string) bool {
	return strings.TrimSpace(text) != "" && !strings.ContainsAny(text, "\r\n")
}

func tagName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool { return r == ':' || unicode.IsSpace(r) })
}

func (c *checker) epics(e *Epics) {
	if !tagName(e.Tag) {
		c.faults.add("epics: tag is %q, and it needs a word without a colon or white space", e.Tag)
	} else if e.Tag == c.set.Depends.Tag {
		c.faults.add("epics: tag is %q, which is the tag of depends", e.Tag)
	}
	for _, name := range slices.Sorted(maps.Keys(e.Titles)) {
		if slices.Contains(strings.Split(name, "/"), "") {
			c.faults.add("epics: titles names %q, which has an empty part", name)
		}
		if !oneLine(e.Titles[name]) {
			c.faults.add("epics: the title of %q is not one line of text", name)
		}
	}
}

func (c *checker) offers(o *Offers) {
	switch {
	case !tagName(o.Tag):
		c.faults.add("offers: tag is %q, and it needs a word without a colon or white space", o.Tag)
	case o.Tag == c.set.Depends.Tag:
		c.faults.add("offers: tag is %q, which is the tag of depends", o.Tag)
	case c.set.Epics != nil && o.Tag == c.set.Epics.Tag:
		c.faults.add("offers: tag is %q, which is the tag of epics", o.Tag)
	}
	for _, word := range slices.Sorted(maps.Keys(o.Scripts)) {
		if !tagName(word) {
			c.faults.add("offers: scripts names %q, and it needs a word without a colon or white space", word)
		}
		if o.Scripts[word] == "" {
			c.faults.add("offers: scripts.%s names no script", word)
		}
	}
}

func (c *checker) inbox(in *Inbox) {
	if in.Name != "" && !oneLine(in.Name) {
		c.faults.add("inbox: the name is not one line of text")
	}
	w, ok := c.set.Workflows[in.Workflow]
	if !ok {
		c.faults.add("inbox: workflow %q does not exist", in.Workflow)
		return
	}
	if r := c.set.Requests; r != nil && r.Workflow != in.Workflow {
		c.faults.add("inbox: workflow is %s, and requests come to workflow %s", in.Workflow, r.Workflow)
	}
	if _, ok := w.Steps[in.Class]; in.Class != "" && !ok {
		c.faults.add("inbox: class names step %q, which workflow %s does not have", in.Class, in.Workflow)
	}
	named, first, begins := map[string]bool{}, map[string]string{}, 0
	for _, s := range in.Status {
		at := fmt.Sprintf("inbox: status %q", s.Name)
		if s.Name == "" || len(s.Steps) == 0 {
			c.faults.add("%s needs both a name and steps", at)
		}
		if named[s.Name] {
			c.faults.add("%s is given twice", at)
		}
		named[s.Name] = true
		if s.New {
			begins++
		}
		for _, step := range s.Steps {
			if _, ok := w.Steps[step]; !ok {
				c.faults.add("%s names step %q, which workflow %s does not have", at, step, in.Workflow)
			} else if of, ok := first[step]; ok {
				c.faults.add("%s names step %s, which status %q names already", at, step, of)
			} else {
				first[step] = s.Name
			}
		}
	}
	for _, step := range slices.Sorted(maps.Keys(w.Steps)) {
		if _, ok := first[step]; !ok {
			c.faults.add("inbox: step %s of workflow %s is in no status", step, in.Workflow)
		}
	}
	if begins != 1 {
		c.faults.add("inbox: %d statuses have new = true, and exactly one does", begins)
	}
}

func (c *checker) actions(a *Actions) {
	if a.First != "" && !a.OrchestratorFirst() {
		c.faults.add("actions: first is %q, and only %q can be", a.First, ForOrchestrator)
	}
	if a.Dealt < 0 {
		c.faults.add("actions: dealt is %d, which is below 0", a.Dealt)
	}
	if a.AtOnce != nil && *a.AtOnce < 1 {
		c.faults.add("actions: at_once is %d, which is below 1", *a.AtOnce)
	}
	if a.AllowAtOnce != nil && *a.AllowAtOnce < 1 {
		c.faults.add("actions: allow_at_once is %d, which is below 1", *a.AllowAtOnce)
	}
	for _, kind := range CallKinds {
		if r := a.Of(kind); r != nil && (r.Agent == "" || r.Skill == "" || r.Refusals < 1) {
			c.faults.add("actions.%s: it needs an agent, a skill, and refusals of at least 1", kind)
		}
	}
}

func (c *checker) applies(a *Applies) {
	w, ok := c.set.Workflows[a.Workflow]
	switch {
	case !ok:
		c.faults.add("the workflow that applies commits of the factory is %q, which does not exist", a.Workflow)
	case !slices.ContainsFunc(slices.Collect(maps.Values(w.Steps)), func(s Step) bool { return s.Command != "" }):
		c.faults.add("workflow %s has no step with a command, and only such a step applies a commit of the factory", a.Workflow)
	case c.queued(a.Workflow):
		c.faults.add("a queue starts workflow %s, and only a story applies a commit of the factory", a.Workflow)
	case !c.set.leads(a.Workflow):
		c.faults.add("neither the default nor a rule of workflows leads a story to workflow %s, which applies commits of the factory", a.Workflow)
	}
	if len(a.By) == 0 {
		c.faults.add("nobody is named who applies a commit of the factory in person")
	}
	if !a.Manage {
		if a.Orchestrator {
			c.faults.add("the workflow that applies: orchestrator only says something beside manage = true")
		}
		return
	}
	if len(c.set.Roles) == 0 {
		c.faults.add("the workflow that applies: manage needs roles that are described, because everybody has every right without them")
	}
	switch r := c.set.Requests; {
	case r == nil || r.Taken == "" || r.Declined == "":
		c.faults.add("the workflow that applies: with manage nobody else could ask for a change, unless requests has workflow, taken and declined")
	case r.Workflow == a.Workflow:
		c.faults.add("the workflow that applies: with manage, requests may not come to workflow %s too, because a request would start a change", a.Workflow)
	}
}

func (c *checker) judge(at string, w Workflow) {
	seen := w.reach(w.Start, "")
	maps.Copy(seen, w.reach(w.Message, ""))
	if w.Look != nil {
		for _, to := range w.Look.To {
			maps.Copy(seen, w.reach(to, ""))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(w.Steps)) {
		if !seen[name] {
			c.notes.add("%s: nothing reaches step %s", at, name)
		}
		if end := unjudged(w, name, nil); w.Steps[name].Agent != "" && end != "" {
			c.notes.add("%s: the agent's work at step %s reaches %s with no gate", at, name, end)
		}
	}
}

func unjudged(w Workflow, name string, seen []string) string {
	s := w.Steps[name]
	switch {
	case s.End:
		return name
	case s.Pass == "" || s.Stories != nil || len(s.Gates)+len(s.Needs) != 0 || slices.Contains(seen, name):
		return ""
	}
	return unjudged(w, s.Pass, append(seen, name))
}
