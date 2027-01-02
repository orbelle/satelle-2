package query

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	TroubleRoom       = "room"
	TroubleStandstill = "standstill"
	TroublePool       = "pool"

	ofLack    = "lacks-"
	ofAway    = "away-"
	ofLimit   = "limit-"
	ofFailing = "fails-"
	ofStep    = "step-"
	ofMessage = "message-"
	ofQueue   = "queue-"
	ofParked  = "parked-"
	ofFull    = "full-"
	ofMemory  = "memory-"
	ofStill   = "still-"
	ofAwaited = "awaits-"
	ofCircle  = "circle-"
	ofLate    = "late-"
	ofBrief   = "brief-"
)

type Nowhere struct {
	Why   string
	Needs []string
}

func LackOf(t engine.Trouble) (need string, is bool) { return strings.CutPrefix(t.Key, ofLack) }

func LackKey(need string) string { return ofLack + need }

func IsOfStep(t engine.Trouble) bool { return strings.HasPrefix(t.Key, ofStep) }

type equipped struct {
	Has   []string
	Lacks map[string]string
}

func equipmentOf(h cloud.Host) equipped {
	said := h.Offer.Said()
	return equipped{said.Has, said.Lacks}
}

func (e equipped) knows(need string) bool {
	return slices.Contains(e.Has, need) || e.Lacks[need] != ""
}

func refusals(why string) (landlock, others bool) {
	for line := range strings.Lines(why) {
		if strings.HasPrefix(line, "landlock_") || strings.HasPrefix(line, "prctl(PR_SET_NO_NEW_PRIVS)") {
			landlock = true
		} else {
			others = true
		}
	}
	return landlock, others
}

func (f Finder) workSecrets(h cloud.Host) []string {
	var can CanRun
	can.Roles, can.Unknown = f.Applied.CanRun(h.Machine, h.CanRun())
	return secretsOf(f.Applied, can, h.Prime)
}

func (f Finder) runsSecret(h cloud.Host) (is, sure bool) {
	if !h.TakesAny() {
		return false, true
	}
	e, unsaid := equipmentOf(h), false
	for _, name := range f.workSecrets(h) {
		if slices.Contains(e.Has, cloud.OfSecret+name) {
			return true, true
		}
		unsaid = unsaid || !e.knows(cloud.OfSecret+name)
	}
	return unsaid, !unsaid || len(f.Hosts) == 1
}

func (f Finder) grounds(h cloud.Host, need string) (is, sure bool) {
	if name, secret := strings.CutPrefix(need, cloud.OfSecret); secret {
		return slices.Contains(f.workSecrets(h), name), true
	}
	if need != cloud.KeptApart {
		return true, true
	}
	e := equipmentOf(h)
	if !e.knows(need) {
		return true, false
	}
	landlock, others := refusals(e.Lacks[need])
	if others || !landlock {
		return others, true
	}
	return f.runsSecret(h)
}

func (f Finder) opened(on []Machine) string {
	var beside, scripts, agents []Machine
	for _, m := range on {
		landlock, others := refusals(equipmentOf(m.Host).Lacks[cloud.KeptApart])
		if is, sure := f.runsSecret(m.Host); landlock && is && sure {
			beside = append(beside, m)
		}
		switch {
		case landlock && others:
			agents = append(agents, m)
		case others:
			scripts = append(scripts, m)
		}
	}
	says := "No work stops"
	for _, part := range []struct {
		on   []Machine
		says string
	}{
		{beside, "an agent can read the environment of a script, a step or a gate with a secret that runs beside it"},
		{scripts, "a script can read satelle serve"},
		{agents, "an agent can read satelle serve"},
	} {
		if len(part.on) != 0 {
			says += "; on " + shortsOf(part.on) + " " + part.says
		}
	}
	return says
}

func (f Finder) poolLacks(all, works []Machine, open []engine.Trouble) (whys []string, is bool) {
	need, unsaid := cloud.OfSecret+f.Pool, false
	for _, m := range works {
		if e := equipmentOf(m.Host); m.TakesAny() {
			if slices.Contains(e.Has, need) {
				return nil, false
			}
			unsaid = unsaid || !e.knows(need)
		}
	}
	if unsaid {
		return nil, slices.ContainsFunc(open, func(o engine.Trouble) bool { return o.Key == LackKey(need) })
	}
	for _, m := range all {
		if why := equipmentOf(m.Host).Lacks[need]; m.counts() && why != "" {
			whys = append(whys, m.Short+": "+why)
		}
	}
	return whys, len(whys) != 0
}

func recorded(h cloud.Host) string {
	if h.ID == 0 {
		return h.Machine
	}
	return h.Name()
}

func agentKey(kind string, a cloud.Agent) string {
	return kind + a.Name + " " + a.Program + " " + a.Model
}

func (f Finder) Troubles(open []engine.Trouble, nowhere map[string]Nowhere, due []engine.Action) (found []engine.Trouble) {
	all := Machines(f.Hosts)
	works := Able(all)
	waits := map[string][]string{}
	var everything []string
	for _, a := range due {
		if a.Item == "" || !a.Works() {
			continue
		}
		everything = with(everything, a.Item)
		if a.Agent != "" {
			waits[a.Agent] = with(waits[a.Agent], a.Item)
		}
	}
	for item, n := range nowhere {
		for _, need := range n.Needs {
			if name, is := strings.CutPrefix(need, cloud.OfAgent); is {
				waits[name] = with(waits[name], item)
			}
		}
	}
	add := func(t engine.Trouble, stops bool, i Issue) {
		t.Kind, t.For, t.Follows, t.Reason, t.Until = engine.KindLimit, i.For, i.Follows, i.Reason, i.Until
		if t.Since.IsZero() {
			t.Since = i.Since
		}
		if t.Title == "" {
			t.Title = i.Name + ": " + i.Trouble
		}
		if stops && len(t.Items) != 0 {
			t.Kind = engine.KindBlocker
		}
		if t.For != engine.ForNobody {
			t.For = engine.ForOrchestrator
		}
		for _, m := range i.On {
			t.Machines = with(t.Machines, recorded(m.Host))
		}
		found = append(found, t)
	}

	for _, m := range all {
		for _, i := range OfMachine(m, works) {
			if i.away() {
				t := engine.Trouble{Key: fmt.Sprintf("%s%d", ofAway, m.ID)}
				if i.Level == Stops {
					t.Items = everything
				}
				add(t, i.Level == Stops, i)
			}
		}
		if l := m.Load(); l != nil {
			if i, is := outOfSpace(*l); is {
				i.Name, i.On = m.Short, []Machine{m}
				add(engine.Trouble{Key: fmt.Sprintf("%s%d", ofMemory, m.ID)}, false, i)
			}
		}
	}
	for _, m := range all {
		for _, r := range m.Offer.Said().Roleless {
			add(engine.Trouble{Key: fmt.Sprintf("%s%d %s", ofBrief, m.ID, r.Program)}, false, roleless(m, r))
		}
	}
	f.lacking(all, works, open, nowhere, add)
	crew := Agents(f.Hosts, f.At)
	for _, a := range crew {
		for _, i := range f.OfAgent(a, crew, works) {
			t := engine.Trouble{Key: agentKey(ofFailing, a.Agent)}
			if i.limits() {
				t.Key = agentKey(ofLimit, a.Agent)
			}
			if i.Level == Stops {
				t.Items = waits[a.Name]
			}
			t.Machines = f.kept(open, t.Key)
			add(t, i.Level == Stops, i)
		}
	}
	for _, i := range shortOfRoom(f.Hosts, all) {
		add(engine.Trouble{Key: TroubleRoom, Title: "short of room"}, false, i)
	}
	f.unplaced(open, nowhere, add)
	for _, i := range f.fullBacklog() {
		add(engine.Trouble{Key: ofFull + f.Full.Step, Items: sorted(i.Waits)}, false, i)
	}
	f.standing(add)
	for _, id := range f.State.Order {
		it := f.State.Items[id]
		for _, m := range it.Messages {
			for _, i := range f.ofMessage(it, m) {
				add(engine.Trouble{Key: fmt.Sprintf("%s%d", ofMessage, m.ID), Items: []string{id}}, false, i)
			}
		}
	}
	return found
}

func roleless(m Machine, r offers.Roleless) Issue {
	const gives = "satelle brief, run in the session, gives it its role now"
	why, follows, reason := "for its brief did not end", "It works on without its role. "+gives, "its checkout is "+r.Checkout
	switch {
	case r.NoHook:
		why, follows = "for Satelle has no hook for that program", "It works on without its role, and Satelle has no hook to install for "+r.Program+". "+gives
	case r.Install != "":
		why, follows = "for its checkout has no hook", r.Install+", run in that checkout, puts the hook there, and "+gives
	}
	if r.Fault != "" {
		reason += ", and satelle brief failed: " + r.Fault
	} else if !r.NoHook && r.Install == "" {
		reason += ", and why satelle brief did not end is not known"
	}
	return Issue{Name: r.Program + " on " + m.Short, Trouble: "a session did not get its role, " + why, Follows: follows, Reason: reason, Since: r.Since, On: []Machine{m}}
}

func outOfSpace(l cloud.Load) (i Issue, is bool) {
	var troubles, whys, follows []string
	says := func(s cloud.Shortage, trouble string) {
		troubles, whys = append(troubles, trouble), append(whys, s.Why)
		if i.Since.IsZero() || s.Since.Before(i.Since) {
			i.Since = s.Since
		}
	}
	if l.Short != nil {
		says(*l.Short, "short of memory")
		follows = append(follows, "It starts no new step and no new gate until its memory has been within its limits for 1 minute")
	}
	room := l.OutOfRoom()
	for _, s := range room {
		says(s, "held back by "+s.Measure)
	}
	if len(room) != 0 {
		follows = append(follows, "It takes no further item until its swap and its memory disks have been within their limits for 1 minute, and items with a place there go on")
	}
	i.For, i.Trouble, i.Reason, i.Follows = engine.ForOrchestrator, strings.Join(troubles, " and "), strings.Join(whys, "; "), strings.Join(follows, ". ")
	return i, len(troubles) != 0
}

func (f Finder) standing(add func(engine.Trouble, bool, Issue)) {
	raise := func(key, title string, since time.Time, items ...engine.Still) {
		t := engine.Trouble{Key: key, Title: title, Since: since, Still: items}
		var says []string
		if next := engine.NextMoves(items); next != "" {
			says = append(says, next)
		}
		for _, s := range items {
			t.Items = with(t.Items, s.ID)
			line := s.ID + " is at " + s.Step + ": " + s.Says
			if s.Late {
				line += ", and it has come no nearer to its end since " + utc(s.Since)
			}
			says = append(says, line)
		}
		add(t, false, Issue{For: engine.ForOrchestrator, Follows: strings.Join(says, "; ")})
	}
	for _, s := range f.Progress.Stops {
		switch s.Kind {
		case engine.StopCircle:
			raise(ofCircle+s.ID, strings.Join(s.Circle, ", ")+": each waits for the other", time.Time{}, s.Items...)
		case engine.StopItem:
			raise(ofAwaited+s.ID, s.ID+": others wait for it, and it does not go on", time.Time{}, s.Items...)
		default:
			raise(ofStill+s.ID, s.ID+": nothing moves it", time.Time{}, s.Items...)
		}
	}
	for _, s := range f.Progress.Items {
		if s.Late && !s.Nothing {
			raise(ofLate+s.ID, s.ID+": no nearer to its end", s.Since, s)
		}
	}
}

func (f Finder) lacking(all, works []Machine, open []engine.Trouble, nowhere map[string]Nowhere, add func(engine.Trouble, bool, Issue)) {
	on, items, whys := map[string][]Machine{}, map[string][]string{}, map[string][]string{}
	var needs []string
	for _, m := range all {
		if !m.counts() {
			continue
		}
		for _, l := range m.Lacks() {
			if is, sure := f.grounds(m.Host, l.What); !is || !sure {
				continue
			}
			needs = with(needs, l.What)
			on[l.What] = append(on[l.What], m)
			whys[l.What] = append(whys[l.What], m.Short+": "+l.Why)
		}
	}
	if need := cloud.OfSecret + f.Pool; f.Pool != "" && len(on[need]) == 0 {
		if said, is := f.poolLacks(all, works, open); is {
			needs, whys[need] = with(needs, need), said
		}
	}
	for item, n := range nowhere {
		for _, need := range n.Needs {
			if !strings.HasPrefix(need, cloud.OfAgent) {
				needs = with(needs, need)
				items[need] = with(items[need], item)
			}
		}
	}
	for _, need := range needs {
		t := engine.Trouble{Key: LackKey(need), Items: items[need], Title: need + ": missing", Rests: strings.HasPrefix(need, cloud.OfWord)}
		t.Machines = f.kept(open, t.Key)
		i := Issue{For: engine.ForOrchestrator, On: on[need], Reason: strings.Join(whys[need], "; ")}
		if i.Reason == "" {
			at := slices.IndexFunc(open, func(o engine.Trouble) bool { return o.Key == t.Key })
			if at >= 0 && !t.Rests {
				i.Reason = open[at].Reason
			} else if len(items[need]) != 0 {
				i.Reason = nowhere[items[need][0]].Why
			}
		}
		secret := strings.HasPrefix(need, cloud.OfSecret)
		has := slices.DeleteFunc(slices.Clone(works), func(m Machine) bool {
			e := equipmentOf(m.Host)
			return e.Lacks[need] != "" || secret && !slices.Contains(e.Has, need)
		})
		switch {
		case need == cloud.KeptApart:
			i.Follows = f.opened(i.On)
		case len(t.Items) != 0:
			i.Follows = "No machine can do the work that needs it"
		case len(has) != 0:
			i.Follows = "The work that needs it goes on at " + shortsOf(has)
		default:
			i.Follows = "No machine has it, and no work waits for it now"
		}
		add(t, true, i)
	}
}

func (f Finder) unplaced(open []engine.Trouble, nowhere map[string]Nowhere, add func(engine.Trouble, bool, Issue)) {
	of := map[string][]string{}
	var whys []string
	for item, n := range nowhere {
		if len(n.Needs) == 0 {
			whys = with(whys, n.Why)
			of[n.Why] = with(of[n.Why], item)
		}
	}
	used := map[string]bool{}
	for _, why := range whys {
		items := of[why]
		key := ofStep + items[0]
		for _, o := range open {
			if IsOfStep(o) && !used[o.Key] && slices.ContainsFunc(o.Items, func(id string) bool { return slices.Contains(items, id) }) {
				key = o.Key
				break
			}
		}
		for used[key] {
			key += "+"
		}
		used[key] = true
		title := f.title(items[0])
		if len(items) > 1 {
			title = fmt.Sprintf("%d items", len(items))
		}
		add(engine.Trouble{Key: key, Items: items, Title: title + ": cannot be done"}, true,
			Issue{For: engine.ForOrchestrator, Follows: "The work waits, for no machine can do it", Reason: why})
	}
}

func (f Finder) kept(open []engine.Trouble, key string) (machines []string) {
	for _, t := range open {
		for _, name := range t.Machines {
			if t.Key == key && f.unsure(t, name) {
				machines = with(machines, name)
			}
		}
	}
	return machines
}

func (f Finder) Stays(t engine.Trouble) bool {
	return slices.ContainsFunc(t.Machines, func(name string) bool { return f.unsure(t, name) })
}

func (f Finder) unsure(t engine.Trouble, name string) bool {
	i := slices.IndexFunc(f.Hosts, func(h cloud.Host) bool { return recorded(h) == name })
	if i >= 0 && strings.HasPrefix(t.Key, ofBrief) {
		return f.Hosts[i].Gone || !f.Hosts[i].Serves || f.Hosts[i].Stopped()
	}
	if i < 0 || f.Hosts[i].Stopped() || f.Hosts[i].TakesNone() {
		return false
	}
	h := f.Hosts[i]
	away := h.Gone || !h.Serves || h.Cannot() != ""
	if need, is := LackOf(t); is {
		at := slices.IndexFunc(f.Hosts, func(h cloud.Host) bool { return h.This })
		if at < 0 || !equipmentOf(f.Hosts[at]).knows(need) {
			return false
		}
		is, sure := f.grounds(h, need)
		return is && (away || !sure || !equipmentOf(h).knows(need))
	}
	if !t.Until.IsZero() && !t.Until.After(f.At) {
		return false
	}
	return slices.ContainsFunc(Agents(f.Hosts, f.At), func(a Agent) bool {
		return (t.Key == agentKey(ofLimit, a.Agent) || t.Key == agentKey(ofFailing, a.Agent)) && (away || StateOf(h, a.Agent, f.At).State == cloud.Unchecked)
	})
}

func Listed(applied engine.Applied, state engine.State, due []engine.Action, now time.Time, gone []string) []engine.Trouble {
	if len(state.Troubles) == 0 {
		return nil
	}
	return ListedIn(engine.Views(applied, state, due, now, gone), state)
}

func ListedIn(views []engine.View, state engine.State) []engine.Trouble {
	if len(state.Troubles) == 0 {
		return nil
	}
	acted := actedOn(views, state)
	return slices.DeleteFunc(slices.Clone(state.Troubles), func(t engine.Trouble) bool {
		if len(t.Raised) != 0 || t.Call != nil || t.Answered != nil || t.Done != nil {
			return false
		}
		return slices.ContainsFunc([]string{ofStep, ofMessage}, func(kind string) bool { return strings.HasPrefix(t.Key, kind) }) &&
			!slices.ContainsFunc(t.Items, func(id string) bool { return !acted[actedKey(id, "")] })
	})
}

func with(list []string, name string) []string {
	if i, is := slices.BinarySearch(list, name); !is {
		return slices.Insert(slices.Clone(list), i, name)
	}
	return list
}

func sorted(list []string) []string { return slices.Sorted(slices.Values(list)) }

type Reason struct {
	Machines []string
	Text     string
}

func shortNames(t engine.Trouble, hosts []cloud.Host) (names []string) {
	for _, machine := range t.Machines {
		names = append(names, cloud.Short(machine, hosts))
	}
	return names
}

func Reasons(t engine.Trouble, hosts []cloud.Host) (all []Reason) {
	names := shortNames(t, hosts)
	begins := func(text string) (name, rest string) {
		for _, n := range names {
			if after, is := strings.CutPrefix(text, n+": "); is && len(n) > len(name) {
				name, rest = n, after
			}
		}
		return name, rest
	}
	name, rest := begins(t.Reason)
	if name == "" {
		return []Reason{{Text: t.Reason}}
	}
	add := func(name, text string) {
		i := slices.IndexFunc(all, func(r Reason) bool { return r.Text == text })
		if i < 0 {
			all = append(all, Reason{Text: text})
			i = len(all) - 1
		}
		all[i].Machines = append(all[i].Machines, name)
	}
	const between = "; "
	for at := 0; at < len(rest); at++ {
		if !strings.HasPrefix(rest[at:], between) {
			continue
		}
		if next, after := begins(rest[at+len(between):]); next != "" {
			add(name, rest[:at])
			name, rest, at = next, after, -1
		}
	}
	add(name, rest)
	return all
}

func sentence(text string) string {
	if text = strings.TrimSpace(text); text == "" || strings.ContainsAny(text[len(text)-1:], ".!?") {
		return text
	}
	return text + "."
}

func minute(at time.Time) string { return at.UTC().Format("2006-01-02 15:04") + " UTC" }

func Says(t engine.Trouble, hosts []cloud.Host) (wrong, mends string) {
	wrong, mends = saysOf(t, hosts)
	itself := "It ends by itself"
	if !t.Until.IsZero() {
		itself += ", which is expected at " + minute(t.Until)
	}
	switch {
	case t.Whose() == engine.ForNobody && t.Closed() && !t.Done.Until.IsZero():
		mends = "It was answered that it still waits, and it comes back at " + minute(t.Done.Until) + " if it still does then."
	case t.PutOffOut() && !t.Asked():
		mends = fmt.Sprintf("It was put off %d times, so the operator moves it, ends it or answers it with %s.", len(t.PutOff), t.PutsOff())
	case t.Whose() == engine.ForNobody:
		mends = itself + ", and nothing is to be done."
	case t.Key == TroubleRoom, t.Key == TroubleStandstill, strings.HasPrefix(t.Key, ofLimit), strings.HasPrefix(t.Key, ofMemory):
		mends = itself + ", and the orchestrator sees whether more is needed."
	}
	return wrong, mends
}

func saysOf(t engine.Trouble, hosts []cloud.Host) (wrong, mends string) {
	const decides = "The orchestrator decides what mends it."
	if t.Key == "" {
		mends = decides
		if i := slices.IndexFunc(t.Raised, func(r engine.Raising) bool { return r.Mends != "" }); i >= 0 {
			mends = "What would mend it: " + sentence(engine.Opening(t.Raised[i].Mends))
		}
		return sentence(engine.Opening(t.Title)), mends
	}
	kind, name, dashed := strings.Cut(t.Key, "-")
	if dashed {
		kind += "-"
	}
	about := t.Title
	if at := strings.LastIndex(about, ": "); at >= 0 {
		about = about[:at]
	}
	machines, on := shortNames(t, hosts), ""
	if len(machines) != 0 {
		on = " on " + strings.Join(machines, ", ")
	}
	cause := "its cause is put right"
	if t.Reason != "" {
		cause = "the reason below is put right"
	}
	switch kind {
	case ofLack:
		if word, is := strings.CutSuffix(name, cloud.OnPrime); is {
			return "The prime does not offer " + word + ".", "It is mended once the prime offers it."
		}
		switch len(machines) {
		case 0:
			return "No machine has " + name + ".", "It is mended once a machine has it."
		case 1:
			return name + " is missing" + on + ".", "It is mended once " + machines[0] + " has it."
		}
		return name + " is missing" + on + ".", "It is mended once each of these machines has it."
	case ofAway:
		switch {
		case strings.HasSuffix(t.Title, ": "+noAnswer):
			cause = "it is on and its serve runs and reaches the server"
		case strings.HasSuffix(t.Title, ": "+notServing):
			cause = "its serve runs"
		}
		return about + " takes no work.", "It is mended once " + cause + "."
	case ofFailing:
		return about + " cannot be reached" + on + ".", "It is mended once " + cause + " and the agent answers there again."
	case ofLimit:
		return about + " is at its limit" + on + ".", ""
	case ofMemory:
		return about + " is " + strings.TrimPrefix(t.Title, about+": ") + ".", ""
	case ofBrief:
		_, program, _ := strings.Cut(name, " ")
		return "A session of " + program + on + " did not get its role.", "It is mended once a session of " + program + " there has got the brief."
	case TroubleRoom:
		return "Items that are ready wait, for no machine has a free place.", ""
	case TroubleStandstill:
		return "Nothing is started, though work is ready and places are free.", ""
	case TroublePool:
		return "The machine that takes the place of another in the pool has not joined.", "It is mended once it has joined and passed its machine check."
	case ofStep:
		return "No machine can do the work that waits.", "It is mended once " + cause + " and a machine can do it."
	case ofFull:
		return "Stories wait to get in at " + name + ", which is full.", "It is mended once one there starts or ends."
	case ofQueue:
		return "Nothing moves in queue " + name + ".", "It is mended once something leaves it."
	case ofParked:
		return "Nothing moves at " + about + ".", "It is mended once something leaves it."
	case ofStill:
		return "Nothing moves " + name + ".", "It is mended once something moves it: a time, another item, a person or an agent."
	case ofAwaited:
		return "Items wait for " + name + ", which does not go on.", "It is mended once " + name + " goes on, or nothing waits for it."
	case ofCircle:
		return about + " wait for each other.", "It is mended once one of them does not wait for another any more."
	case ofLate:
		return name + " came no nearer to its end for longer than this factory allows.", "It is mended once it comes nearer to its end or is moved."
	case ofMessage:
		return "A message to whoever asked was not sent.", "It is mended once " + cause + "."
	}
	return sentence(engine.Opening(t.Title)), decides
}
