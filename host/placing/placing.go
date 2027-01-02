package placing

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

type Refusing int

const (
	Perhaps Refusing = iota
	Crowded
	Never
	Wanting
	Sending
	AtNumber
)

type Rule string

const (
	Lacks      Rule = "the applied commit is there"
	Overran    Rule = "what ran over its limit is known"
	Drains     Rule = "no other machine still works on it"
	Replaced   Rule = "the applied files are read"
	Words      Rule = "its words are offered"
	Limit      Rule = "its agent is below its limit"
	Settings   Rule = "the settings are read"
	UnknownRun Rule = "the server knows the task"
	Pace       Rule = "the factory has room for it"
	Files      Rule = "its files are shared"

	SecondTry     Rule = "the machine of the first try has it once more"
	Rests         Rule = "the machine takes something new"
	Role          Rule = "the machine has the role"
	PrimeOnly     Rule = "the lead alone does it"
	KeptAway      Rule = "the machine did not lack for it before"
	Duty          Rule = "the machine may do it"
	Bound         Rule = "the task is of the machine"
	Cannot        Rule = "the machine can work"
	Serves        Rule = "the machine serves"
	Program       Rule = "the program reads the applied files"
	OfferUnread   Rule = "the offer is read"
	Check         Rule = "the machine check passed"
	AppliesOnLead Rule = "the lead applies commits"
	LooksOnLead   Rule = "the lead looks at what waits"
	Unsaid        Rule = "the machine says what it can do"
	Ends          Rule = "the machine goes on with its program"
	NoRepository  Rule = "files without a repository stay"
	WithoutAgents Rule = "the machine checks its agents"
	Agent         Rule = "the machine has the agent"
	Needs         Rule = "the machine has what it needs"
	Leaves        Rule = "the machine does not leave it to others"
	PassedOver    Rule = "the machine did not give it back just now"
	Turn          Rule = "it has its turn"
	Unsent        Rule = "its commits are at the remote"
	KeptBack      Rule = "the machine is not held back"
	Room          Rule = "the machine has room"
)

var (
	ofWork    = []Rule{Lacks, Overran, Drains, Replaced, Words, Limit, Settings, UnknownRun, Pace, Files}
	ofMachine = []Rule{Rests, Role, PrimeOnly, KeptAway, Duty, Bound, Cannot, Serves, Program, OfferUnread, Check, AppliesOnLead, LooksOnLead, Unsaid, Ends,
		NoRepository, WithoutAgents, Agent, Needs, Leaves, PassedOver, Turn, Unsent, KeptBack, Room}

	onlyWorks = []Rule{Limit, Settings, UnknownRun, Pace, Room}

	means = map[Rule]Refusing{Rests: Never, Role: Never, KeptAway: Wanting, Duty: Wanting, Bound: Never, NoRepository: Never, WithoutAgents: Wanting, Turn: AtNumber, KeptBack: Crowded}
)

const (
	NoCheck   = "its satelle does not know the machine check: run satelle update on it"
	OnlyPrime = "only the lead does this step"
)

type Answer struct {
	Why   string
	Is    Refusing
	Agent string
}

type Work struct {
	Action     engine.Action
	Repository string
	Unread     string
	Applies    bool
	ByRole     bool
	Several    bool
	Hosts      []cloud.Host
	Workers    []string
	Knows      func(Rule, engine.Action) Answer
}

type Needed struct {
	There  []string
	Said   []string
	Unread string
}

type Machine struct {
	Host    cloud.Host
	Offer   offers.Offer
	Said    bool
	Worker  string
	Name    string
	Server  bool
	Used    int
	Has     bool
	Further bool
	First   bool
	Ended   bool
	Knows   func(Rule, engine.Action) Answer
	Needs   func(engine.Action) Needed
	Missing func() []string
}

type Decision struct {
	Who     string
	Why     string
	Full    []string
	Missing []string
	Turn    bool
	Nowhere bool
}

func (w Work) looks() bool { return w.Action.Kind == engine.KindCheck }

func Of(w Work, rules ...Rule) Answer {
	for _, r := range rules {
		if w.looks() && slices.Contains(onlyWorks, r) || !w.looks() && r == Drains {
			continue
		}
		got := w.Knows(r, w.Action)
		if got.Why != "" {
			return got
		}
		w.Action.Agent = cmp.Or(got.Agent, w.Action.Agent)
	}
	return Answer{Agent: w.Action.Agent}
}

func Author(w Work) Answer { return Of(w, ofWork[:slices.Index(ofWork, Settings)]...) }

func Says(w Work, m Machine, rules ...Rule) Answer {
	a := w.Action
	for i, r := range rules {
		got := w.at(m, r, a)
		if got.Why == "" {
			a.Agent = cmp.Or(got.Agent, a.Agent)
			continue
		}
		if got.Is == Perhaps && slices.Contains(rules[i+1:], Leaves) {
			if left := w.at(m, Leaves, a); left.Why != "" {
				return left
			}
		}
		got.Agent = a.Agent
		return got
	}
	return Answer{Agent: a.Agent}
}

func without(rules ...Rule) []Rule {
	return slices.DeleteFunc(slices.Clone(ofMachine), func(r Rule) bool { return slices.Contains(rules, r) })
}

func At(w Work, m Machine) Answer { return Says(w, m, without(Rests, Role, Leaves)...) }

func Withheld(c *cloud.Check) (why string, is Refusing, parts []string) {
	if c == nil {
		return "", Perhaps, nil
	}
	if c.State != cloud.CheckFailed {
		return c.Says(), Perhaps, nil
	}
	for _, p := range c.Lacks() {
		parts = append(parts, p.Name)
	}
	return c.Says(), Wanting, parts
}

func (w Work) at(m Machine, r Rule, a engine.Action) Answer {
	h, other := m.Host, !m.Host.This
	never := func(holds bool, why string) Answer {
		if !holds {
			return Answer{}
		}
		return Answer{Why: why, Is: Never}
	}
	switch r {
	case PrimeOnly:
		return never(other && a.Prime, OnlyPrime)
	case Cannot:
		return never(other, h.Cannot())
	case Serves:
		switch {
		case h.This || h.Serves:
			return Answer{}
		case m.Offer.Full != "":
			return Answer{Why: m.Offer.Full}
		case h.Making():
			return never(true, "it makes its state")
		}
		return never(true, "its serve does not run")
	case Program:
		return never(true, h.Compared(w.Hosts).Unread)
	case OfferUnread:
		if unsure := h.Offer.Unsure(); other && len(unsure) != 0 {
			return Answer{Why: "what it offers cannot be read: " + unsure[0].Error()}
		}
		return Answer{}
	case Check:
		if m.Offer.Check == nil && m.Said {
			return Answer{Why: NoCheck}
		}
		why, is, _ := Withheld(m.Offer.Check)
		return Answer{Why: why, Is: is}
	case AppliesOnLead:
		return never(other && w.Applies, "what applies commits of the factory runs on the lead")
	case LooksOnLead:
		return never(other && a.Look != nil && !w.ByRole, "a waiting story is looked at on the lead")
	case Unsaid:
		if h.This || m.Said {
			return Answer{}
		}
		why := "it does not say what it can do"
		if h.Runs() == nil {
			why += ", nor which satelle it runs, and " + cloud.PrimeRuns(w.Hosts)
		}
		return Answer{Why: why}
	case Ends:
		if other && m.Offer.Ends {
			return Answer{Why: "it starts nothing new until it has changed its program"}
		}
		return Answer{}
	case NoRepository:
		switch {
		case other && w.Repository == "" && !w.ByRole:
			return never(true, "the files of an item with no repository stay on the lead")
		case other && w.ByRole && !m.Offer.Sessions:
			return never(true, "its satelle does not take such a session yet, and has to be updated")
		case w.Repository != "" || a.Kind == query.OfTalk:
			return Answer{}
		}
	case WithoutAgents, Agent:
		if a.Agent == "" {
			return Answer{}
		}
	case Needs:
		return m.needs(a)
	case PassedOver:
		if w.looks() && !w.Several {
			return Answer{}
		}
		if why := m.Knows(r, a).Why; why != "" {
			return Answer{Why: "it is passed over for now: " + why}
		}
		return Answer{}
	case Unsent:
		if h.This {
			return Answer{}
		}
		got := m.Knows(r, a)
		if w.Action = a; got.Why != "" && got.Is == Sending && Says(w, m, KeptBack, Room).Why != "" {
			got.Is = Perhaps
		}
		return got
	case Room:
		if w.looks() {
			return Answer{}
		}
	}
	got := m.Knows(r, a)
	if is, fixed := means[r]; fixed {
		got.Is = is
	}
	return got
}

func (m Machine) needs(a engine.Action) Answer {
	n := m.Needs(a)
	if n.Unread != "" {
		return Answer{Why: n.Unread}
	}
	lacked := slices.DeleteFunc(slices.Clone(n.There), func(need string) bool { return m.Offer.Lacks[need] == "" })
	for _, needs := range [][]string{lacked, n.Said} {
		if why, surely := query.HasNot(m.Offer.Has, m.Offer.Lacks, needs); surely {
			return Answer{Why: why, Is: Wanting}
		} else if why != "" {
			return Answer{Why: why}
		}
	}
	return Answer{}
}

func Decide(w Work, known func() []Machine) (d Decision, asked *Decision) {
	for _, r := range ofWork {
		if r == Pace && !w.looks() && w.Action.Heavy {
			if machines := known(); slices.ContainsFunc(machines, func(m Machine) bool { return w.at(m, Turn, w.Action).Why != "" }) {
				d = Seat(w, machines)
				if asked = &d; d.Turn {
					return d, asked
				}
			}
		}
		got := Of(w, r)
		if got.Why == "" {
			w.Action.Agent = got.Agent
			continue
		}
		d := Decision{Why: got.Why}
		if r == Pace {
			d.Full = w.Workers
		}
		return d, asked
	}
	if asked == nil {
		d = Seat(w, known())
		asked = &d
	}
	return d, asked
}

func (w Work) second(machines []Machine) (first Machine, keeps bool) {
	s := w.Action.Second
	if s == nil || !s.Overran || len(machines) < 2 {
		return first, false
	}
	i := slices.IndexFunc(machines, func(m Machine) bool { return m.First && (m.Host.This || m.Host.Serves) })
	if i < 0 {
		return first, false
	}
	first = machines[i]
	is := Says(w, first, ofMachine[:slices.Index(ofMachine, Leaves)]...).Is
	barred := is == Never || is == Wanting || Says(w, first, KeptBack).Why != ""
	return first, !barred || !first.Ended
}

func keptFor(first, m Machine) string {
	if first.Worker == m.Worker {
		return ""
	}
	return "the time of its first try ran out on " + first.Name + ", and it is tried once more there"
}

func Seat(w Work, machines []Machine) (d Decision) {
	if w.Unread != "" {
		return Decision{Why: w.Unread}
	}
	a, look := w.Action, w.looks()
	var whys []string
	most, whoLevel, awaits := 0, 0, 0
	mayYet, lacks, sends := false, false, false
	first, keeps := w.second(machines)
	refuses := func(m Machine, why string) {
		if w.Several {
			why = m.Name + ": " + why
		}
		whys = append(whys, why)
	}
	for _, m := range machines {
		if keeps {
			if why := keptFor(first, m); why != "" {
				mayYet = true
				refuses(m, why)
				continue
			}
		}
		got := Says(w, m, ofMachine...)
		own := 0
		if a.Agent != "" && got.Agent == a.Agent {
			own = 4
		}
		if s := a.Second; s != nil && s.Unstarted && !m.First {
			own += 8
		}
		level := own
		if !look && m.Server {
			level++
		}
		if a.Apart && !m.Further {
			level += 2
		}
		if got.Why != "" {
			refuses(m, got.Why)
			switch got.Is {
			case Wanting:
				lacks = true
				d.Missing = append(d.Missing, m.Missing()...)
			case Crowded:
				d.Full = append(d.Full, m.Worker)
			case AtNumber:
				d.Turn = true
			case Sending:
				sends = true
				if m.Further {
					level = own
				}
				awaits = max(awaits, level)
			}
			mayYet = mayYet || got.Is != Never && got.Is != Wanting
			continue
		}
		rank := 2 * (m.Offer.Items - m.Used)
		if m.Host.This {
			rank++
		}
		if m.Has && !m.Further || look && m.Host.This {
			rank = math.MaxInt
		}
		if d.Who == "" || level > whoLevel || level == whoLevel && rank > most {
			d.Who, most, whoLevel = m.Worker, rank, level
		}
	}
	if d.Who != "" && awaits <= whoLevel {
		return Decision{Who: d.Who}
	}
	d.Why, d.Nowhere, d.Turn = strings.Join(whys, "; "), lacks && !mayYet, d.Turn && d.Who == "" && !sends
	if d.Nowhere {
		d.Why = query.Nobody + d.Why
	}
	if sends {
		d.Full = nil
	}
	d.Who = ""
	return d
}

func Open(w Work, machines []Machine) (open []Machine) {
	first, keeps := w.second(machines)
	for _, m := range machines {
		if (!keeps || keptFor(first, m) == "") && Says(w, m, without(PassedOver, Unsent)...).Why == "" {
			open = append(open, m)
		}
	}
	return open
}
