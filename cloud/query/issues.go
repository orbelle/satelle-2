package query

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	Harmless = iota
	Slows
	Stops
)

const (
	nobody = engine.ForNobody
	silent = "the machine or its serve is off, or it does not reach the server"
)

type Machine struct {
	cloud.Host
	Called string
	Short  string
	Remote *engine.RemoteRun
}

type Agent struct {
	cloud.Agent
	On []cloud.Agent
}

type Issue struct {
	Key     string
	Name    string
	Trouble string
	Level   int
	For     string
	Follows string
	Reason  string
	Since   time.Time
	Until   time.Time
	On      []Machine
	Item    string
	Agent   *Agent
	Waits   []string
	After   engine.Duration
	Acted   bool
}

type Finder struct {
	Applied engine.Applied
	State   engine.State
	Hosts   []cloud.Host
	Full    *engine.Full
	Stalls  []engine.Stall
	At      time.Time
	Acted   func(item, queue string) bool
}

func Machines(hosts []cloud.Host, state engine.State) (all []Machine) {
	shown, shorts := map[string]bool{}, cloud.Shorts(hosts)
	for _, h := range hosts {
		r := state.Remotes[h.Remote()]
		if r != nil && !r.Ended.IsZero() {
			continue
		}
		if r != nil {
			shown[r.ID] = true
		}
		all = append(all, Machine{Host: h, Called: cloud.NameOf(hosts, h.ID), Short: shorts[h.ID], Remote: r})
	}
	for _, r := range state.OpenRemotes() {
		if !shown[r.ID] && r.Joined.IsZero() {
			all = append(all, Machine{Called: r.ID, Short: r.ID, Remote: r})
		}
	}
	return all
}

func Agents(hosts []cloud.Host, now time.Time) (all []Agent) {
	var from cloud.Host
	for _, h := range hosts {
		if h.Agents != nil && (from.Agents == nil || h.Prime || !from.Prime && h.Seen.After(from.Seen)) {
			from = h
		}
	}
	for _, a := range from.Agents {
		shown := Agent{Agent: a}
		for _, h := range hosts {
			shown.On = append(shown.On, StateOf(h, a, now))
		}
		all = append(all, shown)
	}
	return all
}

func StateOf(h cloud.Host, a cloud.Agent, now time.Time) cloud.Agent {
	i := slices.IndexFunc(h.Agents, func(n cloud.Agent) bool { return n.Name == a.Name })
	if i < 0 {
		return cloud.Agent{State: cloud.Unchecked}
	}
	n := h.Agents[i]
	if h.Gone || n.Program != a.Program || n.Model != a.Model || n.State == cloud.AtLimit && !n.Until.After(now) ||
		n.State != cloud.AtLimit && n.Effort != "" && a.Effort != "" && n.Effort != a.Effort {
		return cloud.Agent{State: cloud.Unchecked, Checked: n.Checked}
	}
	return n
}

func Able(all []Machine) []Machine {
	return slices.DeleteFunc(slices.Clone(all), func(m Machine) bool { return !m.Serves || m.Gone || m.TakesNone() || m.Cannot() != "" })
}

func GoneOf(hosts []cloud.Host) (gone []string) {
	for _, h := range hosts {
		if h.Gone {
			gone = append(gone, h.Worker())
		}
	}
	return gone
}

func LeftOf(hosts []cloud.Host, state engine.State) (left []string) {
	if len(hosts) == 0 {
		return nil
	}
	for _, t := range state.Schedules {
		for worker := range t.Runs {
			if _, numbered := cloud.Recorded(worker); numbered && !slices.ContainsFunc(hosts, func(h cloud.Host) bool { return h.Worker() == worker }) {
				left = with(left, worker)
			}
		}
	}
	return left
}

func Late(s engine.Stall) int64 { return s.Late().Add(time.Second - 1).Unix() }

func (m Machine) FullBy() string {
	_, most, limit, ok := m.Takes()
	switch {
	case !ok:
		return "with all its places"
	case limit != "":
		return "by its " + limit
	case most == 1:
		return "with its one place"
	}
	return fmt.Sprintf("with all its %d places", most)
}

func (f Finder) Issues() (found []Issue) {
	all := Machines(f.Hosts, f.State)
	works := Able(all)
	for _, m := range all {
		found = append(found, OfMachine(m, works)...)
	}
	crew := Agents(f.Hosts, f.At)
	for _, a := range crew {
		found = append(found, f.OfAgent(a, crew, works)...)
	}
	found = append(found, shortOfRoom(f.Hosts, all)...)
	if prime, led := cloud.PrimeOf(f.Hosts); led {
		for _, id := range prime.Nowhere() {
			if it := f.State.Items[id]; it != nil && !it.Ended {
				found = append(found, f.ofStep(it, prime.Waits()[id]))
			}
		}
	}
	found = append(append(found, f.fullBacklog()...), f.stalls()...)
	for _, id := range f.State.Order {
		found = append(found, f.ofMessages(f.State.Items[id])...)
	}
	slices.SortStableFunc(found, func(a, b Issue) int { return cmp.Or(b.Level-a.Level, strings.Compare(a.Name, b.Name)) })
	return found
}

func (f Finder) title(id string) string {
	if it := f.State.Items[id]; it != nil && it.Title != "" {
		return it.Title
	}
	return id
}

func (f Finder) ofStep(it *engine.Item, why string) Issue {
	return Issue{Key: "issue-step-" + it.ID, Name: f.title(it.ID), Trouble: "cannot be done", Level: Stops, For: engine.ForOrchestrator, Acted: f.Acted(it.ID, ""),
		Follows: f.title(it.ID) + " waits at " + it.Step, Reason: why, Item: it.ID}
}

func (f Finder) ofMessages(it *engine.Item) (found []Issue) {
	for _, m := range it.Messages {
		found = append(found, f.ofMessage(it, m)...)
	}
	return found
}

func (f Finder) ofMessage(it *engine.Item, m engine.Message) []Issue {
	if m.State != engine.MessageWaits || m.Reason == "" {
		return nil
	}
	who := nobody
	if staff.NeedsPerson(m.Reason) {
		who = engine.ForPerson
	}
	return []Issue{{Key: fmt.Sprintf("issue-message-%d", m.ID), Name: f.title(it.ID), Trouble: "not sent", Level: Slows, For: who, Acted: f.Acted(it.ID, ""),
		Follows: "A message to whoever asked for " + f.title(it.ID) + " waits", Reason: m.Reason, Since: m.Stood, Item: it.ID}}
}

func (i Issue) away() bool { return strings.HasPrefix(i.Key, "issue-away-") }

func (i Issue) limits() bool { return strings.HasPrefix(i.Key, "issue-limit-") }

func (m Machine) quiet() bool {
	return m.Stopped() || m.TakesNone() || m.Remote != nil && !m.Remote.Ending.IsZero() && !m.Remote.Failed
}

func (m Machine) counts() bool { return !m.quiet() && !m.Gone && m.Cannot() == "" && m.Serves }

func OfMachine(m Machine, works []Machine) []Issue {
	if m.ID == 0 || m.quiet() {
		return nil
	}
	i := Issue{Key: fmt.Sprintf("issue-away-%d", m.ID), Name: m.Short, For: engine.ForOrchestrator, Level: Stops, Follows: "No machine takes work", On: []Machine{m}}
	if len(works) != 0 {
		i.Level, i.Follows = Slows, "Takes no work, it goes on at "+shortsOf(works)
	}
	lacks := m.Lacks()
	switch {
	case m.Gone:
		i.For, i.Trouble, i.Reason, i.Since = engine.ForPerson, "no answer", silent, m.Seen
	case m.Cannot() != "":
		i.Trouble, i.Reason = "cannot work", m.Cannot()
	case !m.Serves:
		i.Trouble, i.Reason = "not serving", "its serve does not run"
	case len(lacks) != 0:
		i.lacks(lacks, works)
		i.Key = fmt.Sprintf("issue-lacks-%d", m.ID)
	default:
		return nil
	}
	return []Issue{i}
}

func (i *Issue) lacks(lacks []cloud.Lack, works []Machine) {
	var names, nowhere []string
	for _, l := range lacks {
		names = append(names, l.What)
		if !slices.ContainsFunc(works, func(o Machine) bool {
			return !slices.ContainsFunc(o.Lacks(), func(other cloud.Lack) bool { return other.What == l.What })
		}) {
			nowhere = append(nowhere, l.What)
		}
	}
	them := "it"
	if len(lacks) > 1 {
		them = "them"
	}
	level, follows := Slows, "other machines have "+them
	if len(nowhere) != 0 {
		if len(nowhere) != len(names) {
			them = strings.Join(nowhere, ", ")
		}
		level, follows = Stops, "no other machine has "+them
	}
	if slices.ContainsFunc(lacks, cloud.Lack.SignIn) {
		i.For = engine.ForPerson
	}
	i.Trouble, i.Level, i.Follows, i.Reason = "lacks something", level, "Has not got "+strings.Join(names, ", ")+", "+follows, lacks[0].Why
}

func shortOfRoom(hosts []cloud.Host, all []Machine) []Issue {
	prime, ok := cloud.PrimeOf(hosts)
	room := prime.Room()
	if !ok || room == nil {
		return nil
	}
	wait := "1 item waits for a place, since "
	if room.Items != 1 {
		wait = fmt.Sprintf("%d items wait for a place, the first since ", room.Items)
	}
	i := Issue{Key: "issue-room", Name: "room", Trouble: "short of room", Level: Slows, For: nobody, Since: room.Since, Follows: wait + utc(room.Since)}
	var by []string
	for _, m := range all {
		if m.ID != 0 && slices.Contains(room.Full, m.ID) {
			i.On = append(i.On, m)
			by = append(by, m.Short+" "+m.FullBy())
		}
	}
	if len(by) != 0 {
		i.Reason = "Full: " + strings.Join(by, ", ")
	}
	return []Issue{i}
}

func utc(at time.Time) string { return at.UTC().Format("2 Jan 15:04") + " UTC" }

func (f Finder) fullBacklog() []Issue {
	if f.Full == nil || len(f.Full.Waits) == 0 {
		return nil
	}
	wait := "1 story waits"
	if n := len(f.Full.Waits); n != 1 {
		wait = fmt.Sprintf("%d stories wait", n)
	}
	return []Issue{{Key: "issue-full", Name: f.Full.Step, Trouble: "full", Level: Slows, For: engine.ForOrchestrator, Reason: f.Full.Reason, Waits: f.Full.Waits,
		Follows: wait + " to get in at " + f.Full.Step + ", and room comes when one there starts or ends"}}
}

func (f Finder) stalls() (found []Issue) {
	for _, s := range f.Stalls {
		if Late(s) > f.At.Unix() {
			continue
		}
		waits := slices.DeleteFunc(slices.Clone(s.Waits), func(id string) bool { return f.Acted(id, "") })
		i := Issue{Trouble: "nothing moves", Level: Slows, For: s.For, Since: s.Since, After: s.After, Acted: len(waits) == 0 || s.Queue != "" && f.Acted("", s.Queue)}
		if s.For == engine.ForHold {
			i.For = nobody
		}
		if i.Waits = waits; len(waits) == 0 {
			i.Waits = s.Waits
		}
		at := "in queue " + s.Queue
		if i.Key, i.Name = "issue-queue-"+s.Queue, s.Queue; s.Queue == "" {
			at = "at " + s.Step + " of " + s.Workflow
			i.Key, i.Name = "issue-parked-"+s.Workflow+"-"+s.Step, s.Step
		}
		wait, hold := "1 waits ", "it holds "
		if n := len(i.Waits); n != 1 {
			wait, hold = fmt.Sprintf("%d wait ", n), "they hold "
		}
		others := "no others back"
		switch {
		case s.Holds == 1:
			others = "1 other back"
		case s.Holds > 1:
			others = fmt.Sprintf("%d others back", s.Holds)
		}
		i.Follows = wait + at + ", none has moved on since " + utc(s.Since) + ", and " + hold + others
		found = append(found, i)
	}
	return found
}

func (f Finder) OfAgent(a Agent, crew []Agent, works []Machine) (found []Issue) {
	in := func(name, is string) (on []Machine) {
		i := slices.IndexFunc(crew, func(a Agent) bool { return a.Name == name })
		for _, m := range works {
			if i >= 0 && StateOf(m.Host, crew[i].Agent, f.At).State == is {
				on = append(on, m)
			}
		}
		return on
	}
	limited := in(a.Name, cloud.AtLimit)
	replaced := len(limited) != 0 && a.Fallback != "" && len(in(a.Fallback, cloud.Working)) != 0
	spared := slices.ContainsFunc(works, func(m Machine) bool {
		var states []cloud.Agent
		for _, c := range crew {
			at := StateOf(m.Host, c.Agent, f.At)
			at.Name, at.Fallback = c.Name, c.Fallback
			states = append(states, at)
		}
		return cloud.StandIn(states, a.Name) != ""
	})
	takesAny := func(m Machine) bool { return m.TakesAny() }
	free := replaced && (!slices.ContainsFunc(limited, takesAny) || slices.ContainsFunc(in(a.Fallback, cloud.Working), takesAny))
	idle := !gives(f.Applied, a.Name)
	level, follows := Slows, ""
	switch at := in(a.Name, cloud.Working); {
	case len(at) != 0:
		follows = a.Name + " still works at " + shortsOf(at)
	case replaced || spared:
		follows = a.Name + ": the fallback " + a.Fallback + " takes over"
	case idle:
		follows = a.Name + ": no work waits for it"
	default:
		level, follows = Stops, a.Name+": no other agent can do its work now"
	}
	add := func(kind, who, trouble string, on []Machine, harmless bool) {
		if len(on) == 0 {
			return
		}
		i := Issue{Key: "issue-" + kind + "-" + a.Name, Name: a.Name, Trouble: trouble, Level: level, For: who, Follows: follows, On: on, Agent: &a}
		if harmless {
			i.Level = Harmless
		}
		for _, m := range on {
			at := StateOf(m.Host, a.Agent, f.At)
			i.Reason = cmp.Or(i.Reason, at.Reason)
			if kind == "limit" && at.Until.After(i.Until) {
				i.Until = at.Until
			}
		}
		found = append(found, i)
	}
	add("limit", nobody, "at its limit", limited, free || idle)
	add("fails", engine.ForPerson, "unreachable", in(a.Name, cloud.Failing), idle)
	return found
}

func gives(applied engine.Applied, name string) bool {
	set := applied.Sets[applied.Current]
	if set == nil {
		return false
	}
	for _, w := range set.Workflows {
		for _, s := range w.Steps {
			if s.Agent == name {
				return true
			}
		}
	}
	for _, g := range set.Gates {
		if slices.Contains(g.Agents, name) {
			return true
		}
	}
	return slices.ContainsFunc(engine.CallKinds, func(kind string) bool { r := set.Actions.Of(kind); return r != nil && r.Agent == name })
}

func shortsOf(all []Machine) string {
	var names []string
	for _, m := range all {
		names = append(names, m.Short)
	}
	return strings.Join(names, ", ")
}
