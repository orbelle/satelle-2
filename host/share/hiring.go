package share

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	relisted = time.Minute
	fresh    = 10 * time.Second

	PoolFile     = "pool.json"
	poolCallFile = "pool-call.json"
)

func ReadList(text string, known []string) (l factory.PoolList, err error) {
	text = strings.TrimSpace(text)
	if err := json.Unmarshal([]byte(text[strings.LastIndex(text, "\n")+1:]), &l); err != nil {
		return l, fmt.Errorf("the last line of the output is not the JSON object of a list: %w", err)
	}
	if l.Roles == nil || l.Machines == nil || l.Used == nil {
		return l, errors.New("the list lacks roles, machines or used")
	}
	if l.Has(staff.Lead) && l.Has(staff.Orchestrator) {
		return l, errors.New("the list names role lead twice, as lead and as orchestrator")
	}
	known = staff.MachineRoles(known)
	for _, role := range slices.Sorted(maps.Keys(l.Roles)) {
		s := l.Roles[role]
		switch {
		case !slices.Contains(known, staff.MachineRole(role)):
			return l, fmt.Errorf("the list names role %q, which can_run.roles does not have", role)
		case s.Fewest == nil || s.Most == nil:
			return l, fmt.Errorf("the list does not say the fewest and the most of role %s", role)
		case *s.Fewest < 0 || *s.Fewest > *s.Most:
			return l, fmt.Errorf("the fewest of role %s is %d and the most %d: the fewest is at least 0 and not above the most", role, *s.Fewest, *s.Most)
		}
	}
	for i, m := range l.Machines {
		switch _, there := l.Roles[m.Role]; {
		case m.Name == "":
			return l, errors.New("the list has a machine without a name")
		case !there:
			return l, fmt.Errorf("machine %s has role %q, which the roles of the list do not have", m.Name, m.Role)
		}
		for _, o := range l.Machines[:i] {
			if o.Name == m.Name {
				return l, fmt.Errorf("the list names machine %s twice", m.Name)
			}
		}
	}
	return l, nil
}

type PoolRole = query.PoolRole

type Stands int

const (
	JoinedNow Stands = iota
	OnTheWay
	LostNow
)

type Hired struct {
	Name, Role, Worker string
	Stands             Stands
	Stays              bool
	Since              time.Time
	Heard              bool
	Due                string
	Turn               bool
}

type Need struct {
	Roles []string
	Fits  []string
}

func Reckon(l factory.PoolList, all []Hired, needs []Need, idle time.Duration, now time.Time) (rows []PoolRole, due *engine.PoolCall) {
	over := func(m Hired) bool {
		return m.Stands != LostNow && !m.Stays && !m.Since.IsZero() && now.Sub(m.Since) >= idle
	}
	at := map[string]*PoolRole{}
	for _, role := range slices.Sorted(maps.Keys(l.Roles)) {
		at[role] = &PoolRole{Role: role, Fewest: *l.Roles[role].Fewest, Most: *l.Roles[role].Most}
	}
	for _, m := range all {
		at[m.Role].There++
		if m.Stands == OnTheWay {
			at[m.Role].Coming++
		}
	}
	covers, more := map[string]bool{}, map[string]int{}
	for _, n := range needs {
		i := slices.IndexFunc(all, func(m Hired) bool {
			return !covers[m.Name] && slices.Contains(n.Roles, m.Role) && (m.Stands == OnTheWay && !over(m) || m.Stands == JoinedNow && slices.Contains(n.Fits, m.Name))
		})
		if i < 0 {
			i = slices.IndexFunc(all, func(m Hired) bool {
				return m.Turn && !m.Since.IsZero() && !covers[m.Name] && slices.Contains(n.Roles, m.Role)
			})
		}
		if i >= 0 {
			covers[all[i].Name] = true
			at[all[i].Role].Waiting++
			continue
		}
		role := n.Roles[0]
		if i := slices.IndexFunc(n.Roles, func(role string) bool { return at[role].There+more[role] < at[role].Most }); i >= 0 {
			role = n.Roles[i]
			more[role]++
		}
		at[role].Waiting++
	}
	var start, Replace, stop *engine.PoolCall
	for _, role := range slices.Sorted(maps.Keys(at)) {
		row := at[role]
		spare := slices.DeleteFunc(slices.Clone(all), func(m Hired) bool { return m.Role != role || covers[m.Name] || !over(m) })
		slices.SortStableFunc(spare, func(a, b Hired) int {
			if (a.Due == "") != (b.Due == "") {
				return cmp.Compare(b.Due, a.Due)
			}
			return cmp.Or(cmp.Compare(b.Stands, a.Stands), a.Since.Compare(b.Since))
		})
		spare = spare[:min(len(spare), max(0, row.There-row.Fewest))]
		row.Wanted = min(max(row.There+more[role]-len(spare), row.Fewest), row.Most)
		rows = append(rows, *row)
		if start == nil && row.Wanted > row.There {
			can := staff.MachineRole(role)
			start = &engine.PoolCall{Act: engine.PoolStart, Role: role, Reason: fmt.Sprintf("%d of at least %d machines that can run %s are there", row.There, row.Fewest, can)}
			if n := more[role]; n == 1 {
				start.Reason = "1 item waits for a machine that can run " + can
			} else if n != 0 {
				start.Reason = fmt.Sprintf("%d items wait for a machine that can run %s", n, can)
			}
		}
		if i := slices.IndexFunc(all, func(m Hired) bool {
			return m.Role == role && m.Turn && m.Heard && !m.Since.IsZero() && (covers[m.Name] || row.There <= row.Fewest)
		}); i >= 0 {
			Replace = &engine.PoolCall{Act: engine.PoolReplace, Role: role, Machine: all[i].Name, Worker: all[i].Worker, Reason: all[i].Due}
		}
		if stop == nil && len(spare) != 0 {
			m := spare[0]
			stop = &engine.PoolCall{Act: engine.PoolStop, Role: role, Machine: m.Name, Worker: m.Worker, Reason: fmt.Sprintf("it had no work for %s", idle)}
			if m.Stands == OnTheWay {
				stop.Reason = fmt.Sprintf("it did not join in %s", idle)
			}
		}
	}
	return rows, cmp.Or(start, Replace, stop)
}

func (f *Factory) IsStopped(h cloud.Host) (is bool) {
	f.Crew(false, func(c query.Crew) { is = c.IsStopped(h) })
	return is
}

func Serves(h cloud.Host) bool { return h.This || h.Serves && !h.Gone }

func unready(h cloud.Host) bool {
	return !h.This && !h.Gone && !h.Stopped() && !h.TakesNone() && h.Cannot() != ""
}

func (f *Factory) getsReady(c factory.Config, h cloud.Host) bool {
	if !unready(h) {
		return false
	}
	f.Hiring.Mu.Lock()
	defer f.Hiring.Mu.Unlock()
	since, noted := f.Hiring.Unready[h.Worker()]
	return !noted || time.Since(since) < time.Duration(c.Pool.Idle)
}

func (f *Factory) NotesMachineless(ctx context.Context, a engine.Action, who, why string, full []string) {
	c, err := f.Config(ctx)
	if err != nil || c.Pool == nil || !a.Works() {
		return
	}
	w := factory.Machineless{Visit: a.Visit, Waits: who == "" && f.waitsForMachine(ctx, c, a, why, full)}
	if w.Waits {
		f.Crew(false, func(c query.Crew) { w.Roles, _, _ = c.Applied.RolesWith(a.Workflow, a.Gate) })
		w.May = f.mayAt(ctx, c, a)
	}
	f.Hiring.Notes(work.PieceOf(a), w)
}

func (f *Factory) waitsForMachine(ctx context.Context, c factory.Config, a engine.Action, why string, full []string) bool {
	if run := f.RunOf(a.Item); a.Look != nil || f.StaysOnPrime(a) || run != nil && run.Machine != "" {
		return false
	}
	if paced, short := f.PacedBy(c, a); paced != "" {
		if !short {
			return false
		}
		who, _, full := f.seat(ctx, c, a)
		return who == "" && (len(full) != 0 || f.noneWithRole(ctx, c, a))
	}
	if len(full) != 0 {
		return true
	}
	if !f.noneWithRole(ctx, c, a) {
		return false
	}
	_, said, _ := f.seat(ctx, c, a)
	return said == why
}

func (f *Factory) mayTake(ctx context.Context, c factory.Config, a engine.Action) func(cloud.Host) bool {
	w := f.WorkFor(ctx, c, nil, a)
	return func(h cloud.Host) bool {
		return placing.Says(w, f.MachineFor(ctx, c, w, h, factory.Offer{}, false, nil), placing.Rests, placing.Role).Why == ""
	}
}

func (f *Factory) noneWithRole(ctx context.Context, c factory.Config, a engine.Action) bool {
	may := f.mayTake(ctx, c, a)
	var there []cloud.Host
	f.Crew(true, func(c query.Crew) { there = c.There() })
	return !slices.ContainsFunc(there, func(h cloud.Host) bool { return h.Cannot() == "" && may(h) }) &&
		!slices.ContainsFunc(f.Role.Known(), func(h cloud.Host) bool { return f.getsReady(c, h) && may(h) })
}

func (f *Factory) mayAt(ctx context.Context, c factory.Config, a engine.Action) map[string]factory.Refusing {
	target, err := f.Target(a.Item)
	if err != nil {
		return nil
	}
	may, has, takes := map[string]factory.Refusing{}, f.Has(c), f.mayTake(ctx, c, a)
	for _, h := range f.Role.Known() {
		if !Serves(h) {
			continue
		}
		may[h.Worker()] = Crowded
		if takes(h) {
			_, may[h.Worker()] = f.Unfit(ctx, h, a, target, has[h.Worker()])
		}
	}
	return may
}

func (f *Factory) machinelessNow(l factory.PoolList, all []Hired) (needs []Need, why string) {
	due, err := f.Book.Due()
	if err != nil {
		return nil, "what waits cannot be read: " + err.Error()
	}
	h := &f.Hiring
	h.Mu.Lock()
	defer h.Mu.Unlock()
	still, works, seen := map[factory.Piece]factory.Machineless{}, false, map[string]bool{}
	for _, a := range due {
		if !a.Works() || a.Revision.ID == "" {
			continue
		}
		works = true
		w, ok := h.Waits[work.PieceOf(a)]
		if !ok || w.Visit != a.Visit {
			continue
		}
		still[work.PieceOf(a)] = w
		if !w.Waits || seen[a.Item] {
			continue
		}
		n := Need{Roles: slices.DeleteFunc(slices.Sorted(maps.Keys(l.Roles)), func(role string) bool { return !slices.Contains(w.Roles, staff.MachineRole(role)) })}
		if len(n.Roles) == 0 {
			continue
		}
		elsewhere := maps.Clone(w.May)
		refused := false
		for _, m := range all {
			is, noted := w.May[m.Worker]
			delete(elsewhere, m.Worker)
			if m.Stands != JoinedNow {
				continue
			}
			refused = refused || noted && (is == never || is == Wanting)
			if !m.Since.IsZero() && is != Crowded {
				n.Fits = append(n.Fits, m.Name)
			}
		}
		for _, is := range elsewhere {
			refused = refused || is == perhaps || is == sending
		}
		if !refused {
			seen[a.Item] = true
			needs = append(needs, n)
		}
	}
	h.Waits = still
	if works && len(still) == 0 {
		return nil, "what waits is not known yet"
	}
	return needs, ""
}

func (f *Factory) worksHere(h cloud.Host, has, held map[string]map[string][]engine.Action) bool {
	if o, _ := f.OfferOf(h); len(has[h.Worker()])+len(held[h.Worker()])+len(o.Drains)+len(o.Does)+len(o.Unsent) != 0 {
		return true
	}
	s := &f.Share
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return slices.ContainsFunc(s.Errands, func(e *factory.Errand) bool { return e.Lease.Host == h.ID }) ||
		slices.ContainsFunc(s.Leases, func(l cloud.Lease) bool { return l.Host == h.ID && !slices.Contains(s.Ends, l.ID) })
}

func (f *Factory) SeesIdle(c factory.Config, now time.Time) {
	has, held, hosts := f.Has(c), f.Held(), f.Role.Known()
	works, there, seen, waiting := map[string]bool{}, map[string]bool{}, map[string]time.Time{}, map[string]time.Time{}
	for _, h := range hosts {
		seen[h.Worker()] = h.Seen
		if unready(h) {
			waiting[h.Worker()] = now
		}
		there[h.Worker()] = Serves(h)
		works[h.Worker()] = Serves(h) && f.worksHere(h, has, held)
	}
	m := &f.Hiring
	m.Mu.Lock()
	defer m.Mu.Unlock()
	for who := range waiting {
		if since, ok := m.Unready[who]; ok {
			waiting[who] = since
		}
	}
	m.Unready = waiting
	for who, at := range there {
		if _, since := m.Idle[who]; !at || works[who] {
			delete(m.Idle, who)
		} else if !since {
			m.Idle[who], m.Seen[who] = now, seen[who]
		}
	}
	for who, s := range m.Stopped {
		at, known := there[who]
		switch {
		case !known || at && (s.Left || now.After(s.Until)):
			delete(m.Stopped, who)
		case !at:
			m.Stopped[who] = factory.Stopped{Left: true}
		}
	}
}

func (f *Factory) HiredIn(l factory.PoolList, runner int64, now time.Time) (all []Hired, lost []string, why string) {
	begun := f.Book.Begun(func(a engine.Action) bool { return a.Machine != "" })
	gone := ""
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if last := state.Roll.Renewal; last != nil && !last.Failed {
			gone = last.Worker
		}
	})
	h := &f.Hiring
	h.Mu.Lock()
	defer h.Mu.Unlock()
	coming := map[string]time.Time{}
	for _, m := range l.Machines {
		one := Hired{Name: m.Name, Role: m.Role, Stands: OnTheWay}
		for _, o := range f.Role.Known() {
			if o.Machine != m.Name || o.Worker() == gone {
				continue
			}
			if Serves(o) {
				if one.Stands == JoinedNow {
					return nil, nil, "two machines that serve are called " + m.Name
				}
				one = Hired{Name: m.Name, Role: m.Role, Worker: o.Worker(), Stands: JoinedNow, Stays: o.This || o.Prime || o.ID == runner, Since: h.Idle[o.Worker()], Heard: o.Seen.After(h.Seen[o.Worker()])}
				continue
			}
			said, _ := factory.Offered(o)
			if ended := said.Stops && len(said.Drains) == 0 || h.Stopped[o.Worker()].Left; !ended && one.Stands == OnTheWay {
				one.Stands = LostNow
			}
		}
		if one.Stands == OnTheWay && slices.ContainsFunc(begun, func(a engine.Action) bool { at, _ := cloud.Recorded(a.Machine); return at.Machine == m.Name }) {
			one.Stands = LostNow
		}
		switch one.Stands {
		case OnTheWay:
			one.Since = now
			if since, ok := h.Coming[m.Name]; ok {
				one.Since = since
			}
			coming[m.Name] = one.Since
		case LostNow:
			lost = append(lost, m.Name)
		}
		all = append(all, one)
	}
	h.Coming = coming
	return all, lost, ""
}

func (f *Factory) poolRunner(c factory.Config) (host int64, can bool) {
	has := factory.SecretOf(c.Pool.Secret)
	hosts := slices.SortedStableFunc(slices.Values(f.Role.Known()), func(a, b cloud.Host) int {
		if a.This != b.This {
			if a.This {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.ID, b.ID))
	})
	for _, h := range hosts {
		o, _ := f.OfferOf(h)
		if Serves(h) && h.TakesAny() && (h.This || h.Cannot() == "" && !o.Ends) && slices.Contains(o.Has, has) {
			return h.ID, true
		}
	}
	return 0, false
}

func (f *Factory) poolSays(a factory.PoolAsk) (said *factory.PoolSaid, runs bool) {
	of := &factory.PoolOffer{}
	if a.Host == f.Role.This() {
		f.Hiring.Mu.Lock()
		of = &factory.PoolOffer{Runs: f.Hiring.Runs, Said: f.Hiring.Said}
		f.Hiring.Mu.Unlock()
	} else {
		for _, h := range f.Role.Known() {
			if o, _ := factory.Offered(h); h.ID == a.Host && o.Pool != nil {
				if of = o.Pool; !Serves(h) {
					of = &factory.PoolOffer{Said: o.Pool.Said}
				}
			}
		}
	}
	if of.Said != nil && of.Said.ID == a.ID {
		return of.Said, false
	}
	return nil, of.Runs == a.ID
}

func (f *Factory) poolRuns() bool {
	f.Hiring.Mu.Lock()
	runs := f.Hiring.Runs != ""
	f.Hiring.Mu.Unlock()
	return runs || slices.ContainsFunc(f.Role.Known(), func(h cloud.Host) bool {
		o, _ := factory.Offered(h)
		return !h.This && Serves(h) && o.Pool != nil && o.Pool.Runs != ""
	})
}

func (f *Factory) heeds(h cloud.Host) (o *factory.PoolOffer, is bool) {
	said, _ := factory.Offered(h)
	return said.Pool, h.This || said.Pool != nil && said.Pool.Led == f.Hiring.Led
}

func (f *Factory) neverBegan(a factory.PoolAsk) bool {
	return slices.ContainsFunc(f.Role.Known(), func(h cloud.Host) bool {
		o, heeds := f.heeds(h)
		return h.ID == a.Host && heeds && (h.This || o.Runs != a.ID)
	})
}

func (f *Factory) stillRuns() string {
	for _, h := range f.Role.Known() {
		if o, heeds := f.heeds(h); !heeds && o != nil && Serves(h) {
			return h.Name() + " has not said yet that it follows this lead, and may still run the command"
		}
	}
	return ""
}

func (f *Factory) listOpen(c factory.Config, limit time.Duration, now time.Time) *factory.PoolAsk {
	h := &f.Hiring
	if h.Lists == nil {
		return nil
	}
	ask := *h.Lists
	said, runs := f.poolSays(ask)
	switch {
	case said == nil && (runs || now.Sub(h.Asked) < limit):
		return &ask
	case said == nil:
		said = &factory.PoolSaid{Verdict: engine.Cannot, Text: fmt.Sprintf("%s did not answer in %s", f.Role.Name(ask.Host), limit)}
	}
	h.Lists = nil
	why := said.Text
	if said.Verdict == engine.Passed {
		var known []string
		f.Book.View(func(applied engine.Applied, _ engine.State) {
			if list := applied.Sets[applied.Current].CanRun; list != nil {
				known = list.Roles
			}
		})
		l, err := ReadList(said.Text, known)
		if err == nil {
			h.List, h.Listed, h.Stale = &l, now, false
			delete(h.Pause, engine.PoolList)
			if h.Failure != nil && h.Failure.Call == engine.PoolList {
				h.Failure = nil
			}
			return nil
		}
		why = err.Error()
	}
	h.Stale = true
	h.Fails(ask, why, now)
	return nil
}

func (f *Factory) CallOpen(c factory.Config, open *engine.OpenPoolCall, cannot string, limit time.Duration, now time.Time) *factory.PoolAsk {
	if open == nil {
		return nil
	}
	h := &f.Hiring
	at, _ := cloud.Recorded(open.Host)
	ask := factory.PoolAsk{ID: open.ID, Act: open.Act, Object: open.Object(), Host: at.ID}
	said, runs := f.poolSays(ask)
	if said == nil && !runs && now.Sub(open.At) >= limit {
		said = &factory.PoolSaid{Verdict: engine.Cannot, Text: fmt.Sprintf("%s did not answer in %s", f.Role.Name(ask.Host), limit)}
	}
	if said == nil && !runs && h.Handed != open.ID && open.Worker != "" {
		if !f.neverBegan(ask) {
			return nil
		}
		has, held, hosts := f.Has(c), f.Held(), f.Role.Known()
		i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Worker() == open.Worker && Serves(h) })
		if i < 0 {
			cannot = cmp.Or(cannot, "it is not heard")
		} else if hosts[i].This || hosts[i].Prime {
			cannot = cmp.Or(cannot, "it is prime")
		} else if f.worksHere(hosts[i], has, held) {
			cannot = cmp.Or(cannot, "it has work")
		}
		if cannot != "" {
			if err := f.Book.PoolNotCalled(open.ID, cannot, factory.Satelle); err != nil {
				f.Say(err.Error())
			}
			return nil
		}
	}
	if said == nil {
		h.Handed = open.ID
		return &ask
	}
	passed := said.Verdict == engine.Passed
	if passed && open.Act != engine.PoolStart && open.Worker != "" {
		h.Mu.Lock()
		h.Stopped[open.Worker] = factory.Stopped{Until: now.Add(c.Machine.WorkGraceTime())}
		h.Mu.Unlock()
	}
	if err := f.Book.PoolAnswered(open.ID, said.Verdict, said.Text, factory.Satelle); err != nil {
		f.Say(err.Error())
		return &ask
	}
	h.Stale = true
	switch {
	case !passed:
		h.Fails(ask, said.Text, now)
	case open.Act == engine.PoolReplace:
		delete(h.Pause, engine.PoolReplace)
		h.Refused = nil
	default:
		delete(h.Pause, engine.PoolStart)
		h.Failure = nil
	}
	return nil
}

func (f *Factory) poolCannot() string {
	j, err := f.Membership()
	switch {
	case err != nil:
		return err.Error()
	case j == nil:
		return "this factory is on no server, so no machine can join it"
	case !j.Away.IsZero():
		return "the server does not answer"
	case f.Ends.Load():
		return "the lead starts nothing new until it has changed its program"
	}
	return ""
}

func (f *Factory) recordsJoined(l factory.PoolList, all []Hired) {
	release := cmp.Or(f.Running(), &cloud.Program{}).Version
	joined := f.RollNow().Joined
	for _, m := range all {
		if _, known := joined[m.Worker]; m.Stands == JoinedNow && !known {
			if err := f.Book.PoolJoined(engine.PoolJoin{Machine: m.Name, Worker: m.Worker, Role: m.Role, Release: release}, factory.Satelle); err != nil {
				f.Say(err.Error())
			}
		}
	}
	roll := f.RollNow()
	if name := f.takesOver(roll.Renewal, l, roll.Joined); name != "" {
		if err := f.Book.PoolReplaced(roll.Renewal.ID, name, factory.Satelle); err != nil {
			f.Say(err.Error())
		}
	}
}

func (f *Factory) outdated(joined string) string {
	runs := f.Running()
	if runs == nil || runs.Build != factory.Released || factory.Order(runs.Version) == nil || factory.Order(joined) == nil || !factory.NewerThan(runs.Version, joined) {
		return ""
	}
	return fmt.Sprintf("the lead runs %s, and ran %s when it joined", runs.Version, joined)
}

func (f *Factory) rolls(c factory.Config, l factory.PoolList, all []Hired, now time.Time, s *factory.PoolStatus) {
	h, roll := &f.Hiring, f.RollNow()
	var next []int
	for i := range all {
		m := &all[i]
		m.Due = factory.Veil(l.Machines[i].Replace)
		for _, j := range roll.Joined {
			if c.Pool.Follows() && j.Machine == m.Name && (m.Worker == "" || m.Worker == j.Worker) {
				m.Due = cmp.Or(m.Due, f.outdated(j.Release))
			}
		}
		if _, joined := roll.Joined[m.Worker]; m.Due != "" && !m.Stays && m.Stands == JoinedNow && joined {
			next = append(next, i)
		}
	}
	turn := ""
	if last := roll.Renewal; f.awaitsNew(last, l) {
		s.Replaces = &factory.PoolTurn{PoolDue: factory.PoolDue{Machine: last.Machine, Reason: last.Reason}, Since: last.At, Called: true, New: last.New}
	} else if len(next) != 0 && !now.Before(h.Again) {
		rank := func(i int) int {
			switch {
			case all[i].Worker == h.Turn:
				return 0
			case l.Machines[i].Replace != "":
				return 1
			}
			return 2
		}
		m := &all[slices.MinFunc(next, func(a, b int) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(all[a].Name, all[b].Name))
		})]
		if turn, m.Turn = m.Worker, true; h.Turn != turn {
			h.Turned = now
		}
		s.Replaces = &factory.PoolTurn{PoolDue: factory.PoolDue{Machine: m.Name, Reason: m.Due}, Since: h.Turned, Holds: f.holdsStill(turn)}
	}
	for _, m := range all {
		if m.Due != "" && !m.Turn {
			s.Due = append(s.Due, factory.PoolDue{Machine: m.Name, Reason: m.Due})
		}
	}
	if s.Replaces == nil && len(s.Due) == 0 {
		h.Refused = nil
	}
	h.Mu.Lock()
	h.Turn = turn
	h.Mu.Unlock()
}

func (f *Factory) holdsStill(worker string) string {
	for _, o := range f.Role.Known() {
		if o.Worker() == worker {
			said, _ := factory.Offered(o)
			return said.Unsent
		}
	}
	return ""
}

func (f *Factory) RollNow() (roll engine.Roll) {
	f.Book.View(func(_ engine.Applied, state engine.State) { roll = state.Roll })
	return roll
}

func (f *Factory) awaitsNew(last *engine.Renewal, l factory.PoolList) bool {
	return last != nil && !(last.Failed && l.Names(last.Machine) && !slices.ContainsFunc(f.Role.Known(), func(o cloud.Host) bool {
		return Serves(o) && o.Machine == last.Machine && o.Worker() != last.Worker
	}))
}

func (f *Factory) takesOver(last *engine.Renewal, l factory.PoolList, joined map[string]engine.JoinedPool) string {
	if !f.awaitsNew(last, l) {
		return ""
	}
	for _, o := range f.Role.Known() {
		said, _ := f.OfferOf(o)
		if o.Worker() == last.Worker || !Serves(o) || said.Cannot != "" || said.Check == nil || said.Check.State != cloud.CheckPassed {
			continue
		}
		j, is := joined[o.Worker()]
		if last.New != "" && o.Machine == last.New || !l.Names(last.New) && is && j.Role == last.Role && j.At.After(last.At) {
			return o.Machine
		}
	}
	return ""
}

func (f *Factory) isLate(c factory.Config, sure bool, now time.Time) {
	h := &f.Hiring
	var late *engine.Trouble
	if last := f.RollNow().Renewal; sure && f.awaitsNew(last, *h.List) && now.Sub(last.At) >= time.Duration(c.Pool.Idle) {
		late = &engine.Trouble{Key: query.TroublePool, Kind: engine.KindLimit, For: engine.ForOrchestrator, Since: last.At, Title: "pool: no machine has joined for " + last.Machine,
			Follows: "No further machine of the pool is replaced", Reason: fmt.Sprintf("%s was replaced, and none has joined in its place and passed its machine check in %s", last.Machine, c.Pool.Idle)}
		if last.New != "" {
			late.Title = "pool: " + last.New + " has not joined"
			late.Reason = fmt.Sprintf("%s took the place of %s, and has not joined and passed its machine check in %s", last.New, last.Machine, c.Pool.Idle)
		}
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	h.Late, h.Sure = late, sure
}

func (f *Factory) LeadsPool(c factory.Config, now time.Time) (*factory.PoolAsk, *factory.PoolStatus) {
	h, s := &f.Hiring, &factory.PoolStatus{}
	var open *engine.OpenPoolCall
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	f.SeesIdle(c, now)
	limit := c.Pool.Limit() + c.Machine.WorkGraceTime()
	cannot := f.poolCannot()
	ask := cmp.Or(f.CallOpen(c, open, cannot, limit, now), f.listOpen(c, limit, now))
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	runner, can := f.poolRunner(c)
	if cannot == "" && !can {
		cannot = "no machine that serves can read secret " + c.Pool.Secret
	}
	var due *engine.PoolCall
	unknown := ""
	if h.List != nil {
		s.Used = factory.Veil(*h.List.Used)
		var all []Hired
		if all, s.Lost, unknown = f.HiredIn(*h.List, runner, now); unknown == "" {
			if cannot == "" && !h.Stale {
				f.recordsJoined(*h.List, all)
			}
			f.rolls(c, *h.List, all, now, s)
			var needs []Need
			if needs, unknown = f.machinelessNow(*h.List, all); unknown == "" {
				s.Roles, due = Reckon(*h.List, all, needs, time.Duration(c.Pool.Idle), now)
			}
		}
	}
	f.isLate(c, h.List != nil, now)
	if h.List == nil && now.Sub(h.Began) < limit {
		unknown = f.stillRuns()
	}
	since := now.Sub(h.Listed)
	switch {
	case ask != nil || open != nil || h.List == nil && unknown != "" || cannot != "" || now.Before(h.Next) || f.poolRuns():
	case h.List == nil || h.Stale || since >= relisted || due != nil && since >= fresh:
		ask = &factory.PoolAsk{ID: factory.NewUUID(), Act: engine.PoolList, Host: runner}
		h.Lists, h.Asked = ask, now
	case due != nil && unknown == "":
		due.ID, due.Host = factory.NewUUID(), cloud.Host{ID: runner}.Worker()
		if err := f.Book.CallsPool(*due, factory.Satelle); err != nil {
			f.Say(err.Error())
			break
		}
		if due.Worker == "" {
			ask = &factory.PoolAsk{ID: due.ID, Act: due.Act, Object: due.Object(), Host: runner}
			h.Handed = due.ID
		}
	}
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	if open != nil {
		s.Call, s.Since = open.Act+" "+open.Object(), &open.At
	}
	s.Why, s.Failure = cmp.Or(cannot, unknown), cmp.Or(h.Failure, h.Refused)
	return ask, s
}

func (f *Factory) runsPool(ctx context.Context, c factory.Config, ask *factory.PoolAsk, beside func(func())) {
	h := &f.Hiring
	if ask == nil || ask.Host != f.Role.This() || f.Ends.Load() {
		return
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	if h.Runs != "" || h.Said != nil && h.Said.ID == ask.ID {
		return
	}
	keeps := func(said factory.PoolSaid) error {
		text, err := json.Marshal(said)
		return cmp.Or(err, factory.ReplaceFile(f.Runtime(poolCallFile), string(text)))
	}
	if err := keeps(factory.PoolSaid{ID: ask.ID, Verdict: engine.Cannot, Text: "the call was cut short, because serve ended while it ran"}); err != nil {
		h.Said = &factory.PoolSaid{ID: ask.ID, Verdict: engine.Cannot, Text: factory.Veil(err.Error())}
		return
	}
	h.Runs = ask.ID
	beside(func() {
		r := f.CallsPool(ctx, c, *ask)
		said := &factory.PoolSaid{ID: ask.ID, Verdict: r.Verdict, Text: cmp.Or(r.Reason, "it printed nothing")}
		if ctx.Err() == nil {
			if err := keeps(*said); err != nil {
				f.Say("what the command of the pool answered is not kept: " + err.Error())
			}
		}
		h.Mu.Lock()
		h.Runs, h.Said = "", said
		if h.Offers != nil {
			told := *h.Offers
			told.Runs, told.Said = "", said
			h.Offers = &told
		}
		h.Mu.Unlock()
		f.Share.Hurry.Store(true)
	})
}

func (f *Factory) CallsPool(ctx context.Context, c factory.Config, a factory.PoolAsk) engine.Report {
	return inTime(ctx, c.Pool.Limit(), c.Pool.Command, func(ctx context.Context) (engine.Report, error) {
		value, err := f.ReadWithTools(ctx, c, c.Pool.Secret)
		if err != nil {
			f.MarksUnread(err)
			return engine.Report{}, err
		}
		dir, err := f.Substrate(ctx, c.Source)
		if err != nil {
			return engine.Report{}, err
		}
		args := []string{a.Act}
		if a.Object != "" {
			args = append(args, a.Object)
		}
		return f.runsScript(ctx, dir, f.Environ(c), []string{c.Pool.Secret + "=" + value}, false, c.Pool.Command, args...)
	})
}

func (f *Factory) endsPool(why string) {
	var open *engine.OpenPoolCall
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	if open != nil {
		if err := f.Book.PoolAnswered(open.ID, engine.Cannot, why, factory.Satelle); err != nil {
			f.Say(err.Error())
		}
	}
}

func (f *Factory) Hires(ctx context.Context, now time.Time, beside func(func())) error {
	if f.Lacks(ctx) != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	h := &f.Hiring
	term, may := f.Role.May()
	if c.Pool == nil {
		if h.Leads {
			h.Begins(false, 0)
		}
		h.Mu.Lock()
		h.Offers, h.Late, h.Sure = nil, nil, true
		h.Mu.Unlock()
		if may {
			f.endsPool("the factory names no command for a pool any more")
		}
		return nil
	}
	if !h.Read {
		h.Read = true
		var said factory.PoolSaid
		if data, err := os.ReadFile(f.Runtime(poolCallFile)); err == nil && json.Unmarshal(data, &said) == nil {
			h.Mu.Lock()
			h.Said = &said
			h.Mu.Unlock()
		}
	}
	if h.Leads != may || h.Term != term {
		h.Begins(may, term)
	}
	var ask *factory.PoolAsk
	var shows, tells *factory.PoolStatus
	led := ""
	if may {
		led = h.Led
		if ask, tells = f.LeadsPool(c, now); tells != nil {
			own := *tells
			own.At, shows = now, &own
		}
	} else if prime, named := cloud.PrimeOf(f.Role.Known()); named && !prime.This {
		if o, _ := factory.Offered(prime); o.Pool != nil {
			ask, led = o.Pool.Asks, o.Pool.Led
			if o.Pool.Shows != nil {
				theirs := *o.Pool.Shows
				theirs.At, shows = prime.Seen, &theirs
			}
		}
	}
	f.runsPool(ctx, c, ask, beside)
	h.Mu.Lock()
	was := h.Offers
	h.Offers = &factory.PoolOffer{Led: led, Runs: h.Runs, Said: h.Said, Shows: tells}
	if may {
		h.Offers.Asks = ask
	}
	news := was == nil || was.Led != led || was.Runs != h.Offers.Runs || (was.Asks == nil) != (h.Offers.Asks == nil) || was.Asks != nil && *was.Asks != *h.Offers.Asks
	h.Mu.Unlock()
	if news {
		f.Share.Hurry.Store(true)
	}
	if shows == nil {
		return nil
	}
	text, err := json.Marshal(shows)
	return cmp.Or(err, factory.ReplaceFile(f.Runtime(PoolFile), string(text)))
}

func (f *Factory) PoolNow() *factory.PoolStatus {
	s := &factory.PoolStatus{}
	data, err := os.ReadFile(f.Runtime(PoolFile))
	if err != nil || json.Unmarshal(data, s) != nil {
		return &factory.PoolStatus{Why: "nothing is known here yet"}
	}
	return s
}
