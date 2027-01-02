package host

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
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/placing"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	relisted = time.Minute
	fresh    = 10 * time.Second

	poolFile     = "pool.json"
	poolCallFile = "pool-call.json"
)

type Pool struct {
	Command string
	Secret  string
	Idle    engine.Duration
	Time    *engine.Duration

	FollowPrime *bool `toml:"follow_prime"`
}

func (p Pool) follows() bool { return p.FollowPrime == nil || *p.FollowPrime }

func (p Pool) limit() time.Duration {
	if p.Time == nil {
		return trying
	}
	return time.Duration(*p.Time)
}

type poolList struct {
	Roles    map[string]span
	Machines []poolMachine
	Used     *string
}

type poolMachine struct{ Name, Role, Replace string }

func (l poolList) names(machine string) bool {
	return slices.ContainsFunc(l.Machines, func(m poolMachine) bool { return m.Name == machine })
}

type span struct{ Fewest, Most *int }

func (l poolList) has(role string) bool { _, there := l.Roles[role]; return there }

func readList(text string, known []string) (l poolList, err error) {
	text = strings.TrimSpace(text)
	if err := json.Unmarshal([]byte(text[strings.LastIndex(text, "\n")+1:]), &l); err != nil {
		return l, fmt.Errorf("the last line of the output is not the JSON object of a list: %w", err)
	}
	if l.Roles == nil || l.Machines == nil || l.Used == nil {
		return l, errors.New("the list lacks roles, machines or used")
	}
	if l.has(staff.Lead) && l.has(staff.Orchestrator) {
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

type (
	PoolRole    = query.PoolRole
	PoolFailure = query.PoolFailure
	PoolDue     = query.PoolDue
	PoolTurn    = query.PoolTurn
	PoolStatus  = query.PoolStatus
)

type stands int

const (
	joinedNow stands = iota
	onTheWay
	lostNow
)

type hired struct {
	name, role, worker string
	stands             stands
	stays              bool
	since              time.Time
	heard              bool
	due                string
	turn, may          bool
}

type need struct {
	roles []string
	fits  []string
}

func reckon(l poolList, all []hired, needs []need, idle time.Duration, now time.Time) (rows []PoolRole, due []*engine.PoolCall) {
	over := func(m hired) bool {
		return m.stands != lostNow && !m.stays && !m.since.IsZero() && now.Sub(m.since) >= idle
	}
	at := map[string]*PoolRole{}
	for _, role := range slices.Sorted(maps.Keys(l.Roles)) {
		at[role] = &PoolRole{Role: role, Fewest: *l.Roles[role].Fewest, Most: *l.Roles[role].Most}
	}
	for _, m := range all {
		at[m.role].There++
		if m.stands == onTheWay {
			at[m.role].Coming++
		}
	}
	covers, more := map[string]bool{}, map[string]int{}
	for _, n := range needs {
		i := slices.IndexFunc(all, func(m hired) bool {
			return !covers[m.name] && slices.Contains(n.roles, m.role) && (m.stands == onTheWay && !over(m) || m.stands == joinedNow && slices.Contains(n.fits, m.name))
		})
		if i < 0 {
			i = slices.IndexFunc(all, func(m hired) bool {
				return m.may && !m.since.IsZero() && !covers[m.name] && slices.Contains(n.roles, m.role)
			})
		}
		if i >= 0 {
			covers[all[i].name] = true
			at[all[i].role].Waiting++
			continue
		}
		role := n.roles[0]
		if i := slices.IndexFunc(n.roles, func(role string) bool { return at[role].There+more[role] < at[role].Most }); i >= 0 {
			role = n.roles[i]
			more[role]++
		}
		at[role].Waiting++
	}
	var start, replace, stop *engine.PoolCall
	for _, role := range slices.Sorted(maps.Keys(at)) {
		row := at[role]
		spare := slices.DeleteFunc(slices.Clone(all), func(m hired) bool { return m.role != role || covers[m.name] || !over(m) })
		slices.SortStableFunc(spare, func(a, b hired) int {
			if (a.due == "") != (b.due == "") {
				return cmp.Compare(b.due, a.due)
			}
			return cmp.Or(cmp.Compare(b.stands, a.stands), a.since.Compare(b.since))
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
		for _, m := range all {
			if m.role == role && m.may && m.heard && !m.since.IsZero() && (covers[m.name] || row.There <= row.Fewest) && (replace == nil || m.turn) {
				replace = &engine.PoolCall{Act: engine.PoolReplace, Role: role, Machine: m.name, Worker: m.worker, Reason: m.due}
			}
		}
		if stop == nil && len(spare) != 0 {
			m := spare[0]
			stop = &engine.PoolCall{Act: engine.PoolStop, Role: role, Machine: m.name, Worker: m.worker, Reason: fmt.Sprintf("it had no work for %s", idle)}
			if m.stands == onTheWay {
				stop.Reason = fmt.Sprintf("it did not join in %s", idle)
			}
		}
	}
	return rows, slices.DeleteFunc([]*engine.PoolCall{start, replace, stop}, func(c *engine.PoolCall) bool { return c == nil })
}

type machineless struct {
	visit int
	waits bool
	roles []string
	may   map[string]refusing
}

type stopped struct {
	until time.Time
	left  bool
}

type pausing struct {
	long    time.Duration
	next    time.Time
	failure *PoolFailure
}

type hiring struct {
	mu      sync.Mutex
	waits   map[piece]machineless
	idle    map[string]time.Time
	quiet   map[string]time.Time
	seen    map[string]time.Time
	unready map[string]time.Time
	stopped map[string]stopped
	turn    string
	sure    bool
	late    []engine.Trouble
	offers  *poolOffer
	runs    string
	said    *poolSaid

	leads  bool
	term   uint64
	led    string
	began  time.Time
	coming map[string]time.Time
	list   *poolList
	listed time.Time
	stale  bool
	lists  *poolAsk
	asked  time.Time
	handed string
	pauses map[string]pausing
	starts bool
	turned time.Time
	limits map[string]engine.Trouble
	read   bool
}

func (h *hiring) begins(leads bool, term uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.waits, h.idle, h.quiet, h.seen, h.unready, h.stopped = map[piece]machineless{}, map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}, map[string]time.Time{}, map[string]stopped{}
	h.turn, h.sure, h.late, h.starts, h.limits = "", false, nil, false, map[string]engine.Trouble{}
	h.leads, h.term, h.led, h.began, h.coming, h.pauses = leads, term, newUUID(), time.Now(), map[string]time.Time{}, map[string]pausing{}
	h.list, h.lists, h.stale, h.handed = nil, nil, false, ""
}

func (f *Factory) beginsPool(leads bool, term uint64) {
	h := &f.hiring
	h.begins(leads, term)
	f.Book.View(func(_ engine.Applied, state engine.State) {
		for _, t := range state.Troubles {
			if at, is := query.OfPool(t); is && leads {
				h.limits[at.Worker()] = t
			}
		}
	})
}

func (h *hiring) trouble() (late []engine.Trouble, sure bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.late, h.sure
}

func (h *hiring) stops() (workers []string, turn string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for worker, s := range h.stopped {
		if !s.left {
			workers = append(workers, worker)
		}
	}
	return workers, h.turn
}

func (h *hiring) offer() *poolOffer {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.offers
}

func (h *hiring) gives(worker string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.idle, worker)
	delete(h.quiet, worker)
}

func (h *hiring) notes(p piece, w machineless) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.leads {
		h.waits[p] = w
	}
}

func (f *Factory) isStopped(h cloud.Host) (is bool) {
	f.crew(false, func(c query.Crew) { is = c.IsStopped(h) })
	return is
}

func serves(h cloud.Host) bool { return h.This || h.Serves && !h.Gone }

func unready(h cloud.Host) bool {
	return !h.This && !h.Gone && !h.Stopped() && !h.TakesNone() && h.Cannot() != ""
}

func (f *Factory) getsReady(c Config, h cloud.Host) bool {
	if !unready(h) {
		return false
	}
	f.hiring.mu.Lock()
	defer f.hiring.mu.Unlock()
	since, noted := f.hiring.unready[h.Worker()]
	return !noted || time.Since(since) < time.Duration(c.Pool.Idle)
}

func (f *Factory) notesMachineless(ctx context.Context, a engine.Action, who, why string, full []string) {
	c, err := f.Config(ctx)
	if err != nil || c.Pool == nil || !a.Works() {
		return
	}
	w := machineless{visit: a.Visit, waits: who == "" && f.waitsForMachine(ctx, c, a, why, full)}
	if w.waits {
		f.crew(false, func(c query.Crew) { w.roles, _, _ = c.Applied.RolesWith(a.Workflow, a.Gate) })
		w.may = f.mayAt(ctx, c, a)
	}
	f.hiring.notes(pieceOf(a), w)
}

func (f *Factory) waitsForMachine(ctx context.Context, c Config, a engine.Action, why string, full []string) bool {
	if run := f.runOf(a.Item); a.Look != nil || f.staysOnPrime(a) || run != nil && run.Machine != "" {
		return false
	}
	if paced, short := f.pacedBy(c, a); paced != "" {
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

func (f *Factory) mayTake(ctx context.Context, c Config, a engine.Action) func(cloud.Host) bool {
	w := f.workFor(ctx, c, nil, a)
	return func(h cloud.Host) bool {
		return placing.Says(w, f.machineFor(ctx, c, w, h, offer{}, false, nil), placing.Rests, placing.Role).Why == ""
	}
}

func (f *Factory) noneWithRole(ctx context.Context, c Config, a engine.Action) bool {
	may := f.mayTake(ctx, c, a)
	var there []cloud.Host
	f.crew(true, func(c query.Crew) { there = c.There() })
	return !slices.ContainsFunc(there, func(h cloud.Host) bool { return h.Cannot() == "" && may(h) }) &&
		!slices.ContainsFunc(f.role.known(), func(h cloud.Host) bool { return f.getsReady(c, h) && may(h) })
}

func (f *Factory) mayAt(ctx context.Context, c Config, a engine.Action) map[string]refusing {
	target, err := f.target(a.Item)
	if err != nil {
		return nil
	}
	may, has, takes := map[string]refusing{}, f.has(c), f.mayTake(ctx, c, a)
	for _, h := range f.role.known() {
		if !serves(h) {
			continue
		}
		may[h.Worker()] = crowded
		if takes(h) {
			_, may[h.Worker()] = f.unfit(ctx, h, a, target, has[h.Worker()])
		}
	}
	return may
}

func (f *Factory) machinelessNow(l poolList, all []hired) (needs []need, why string) {
	due, err := f.Book.Due()
	if err != nil {
		return nil, "what waits cannot be read: " + err.Error()
	}
	h := &f.hiring
	h.mu.Lock()
	defer h.mu.Unlock()
	still, works, seen := map[piece]machineless{}, false, map[string]bool{}
	for _, a := range due {
		if !a.Works() || a.Revision.ID == "" {
			continue
		}
		works = true
		w, ok := h.waits[pieceOf(a)]
		if !ok || w.visit != a.Visit {
			continue
		}
		still[pieceOf(a)] = w
		if !w.waits || seen[a.Item] {
			continue
		}
		n := need{roles: slices.DeleteFunc(slices.Sorted(maps.Keys(l.Roles)), func(role string) bool { return !slices.Contains(w.roles, staff.MachineRole(role)) })}
		if len(n.roles) == 0 {
			continue
		}
		elsewhere := maps.Clone(w.may)
		refused := false
		for _, m := range all {
			is, noted := w.may[m.worker]
			delete(elsewhere, m.worker)
			if m.stands != joinedNow {
				continue
			}
			refused = refused || noted && (is == never || is == wanting)
			if !m.since.IsZero() && is != crowded {
				n.fits = append(n.fits, m.name)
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
	h.waits = still
	if works && len(still) == 0 {
		return nil, "what waits is not known yet"
	}
	return needs, ""
}

func (f *Factory) worksHere(h cloud.Host, has, held map[string]map[string][]engine.Action) bool {
	o, _ := f.offerOf(h)
	return len(o.Drains)+len(o.Unsent) != 0 || f.inUse(h, has, held)
}

func (f *Factory) inUse(h cloud.Host, has, held map[string]map[string][]engine.Action) bool {
	o, _ := f.offerOf(h)
	for _, items := range []map[string][]engine.Action{has[h.Worker()], held[h.Worker()]} {
		for id := range items {
			if !slices.Contains(o.Drains, id) {
				return true
			}
		}
	}
	if len(o.Does) != 0 {
		return true
	}
	s := &f.share
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.errands, func(e *errand) bool { return e.lease.Host == h.ID }) ||
		slices.ContainsFunc(s.leases, func(l cloud.Lease) bool { return l.Host == h.ID && !slices.Contains(s.ends, l.ID) })
}

func (f *Factory) seesIdle(c Config, now time.Time) {
	has, held, hosts := f.has(c), f.held(), f.role.known()
	works, runs, there, seen, waiting := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]time.Time{}, map[string]time.Time{}
	for _, h := range hosts {
		seen[h.Worker()] = h.Seen
		if unready(h) {
			waiting[h.Worker()] = now
		}
		there[h.Worker()] = serves(h)
		works[h.Worker()] = serves(h) && f.worksHere(h, has, held)
		runs[h.Worker()] = serves(h) && f.inUse(h, has, held)
	}
	m := &f.hiring
	m.mu.Lock()
	defer m.mu.Unlock()
	for who := range waiting {
		if since, ok := m.unready[who]; ok {
			waiting[who] = since
		}
	}
	m.unready = waiting
	for who, at := range there {
		if _, since := m.idle[who]; !at || works[who] {
			delete(m.idle, who)
		} else if !since {
			m.idle[who], m.seen[who] = now, seen[who]
		}
		if _, since := m.quiet[who]; !at || runs[who] {
			delete(m.quiet, who)
		} else if !since {
			m.quiet[who] = now
		}
	}
	for who, s := range m.stopped {
		at, known := there[who]
		switch {
		case !known || at && (s.left || now.After(s.until)):
			delete(m.stopped, who)
		case !at:
			m.stopped[who] = stopped{left: true}
		}
	}
}

func (f *Factory) hiredIn(l poolList, runner int64, now time.Time) (all []hired, lost []string, why string) {
	begun := f.Book.Begun(func(a engine.Action) bool { return a.Machine != "" })
	gone := ""
	f.Book.View(func(_ engine.Applied, state engine.State) {
		if last := state.Roll.Renewal; last != nil && !last.Failed {
			gone = last.Worker
		}
	})
	h := &f.hiring
	h.mu.Lock()
	defer h.mu.Unlock()
	coming := map[string]time.Time{}
	for _, m := range l.Machines {
		one := hired{name: m.Name, role: m.Role, stands: onTheWay}
		for _, o := range f.role.known() {
			if o.Machine != m.Name || o.Worker() == gone {
				continue
			}
			if serves(o) {
				if one.stands == joinedNow {
					return nil, nil, "two machines that serve are called " + m.Name
				}
				one = hired{name: m.Name, role: m.Role, worker: o.Worker(), stands: joinedNow, stays: o.This || o.Prime || o.ID == runner, since: h.idle[o.Worker()], heard: o.Seen.After(h.seen[o.Worker()])}
				continue
			}
			said, _ := offered(o)
			if ended := said.Stops && len(said.Drains) == 0 || h.stopped[o.Worker()].left; !ended && one.stands == onTheWay {
				one.stands = lostNow
			}
		}
		if one.stands == onTheWay && slices.ContainsFunc(begun, func(a engine.Action) bool { at, _ := cloud.Recorded(a.Machine); return at.Machine == m.Name }) {
			one.stands = lostNow
		}
		switch one.stands {
		case onTheWay:
			one.since = now
			if since, ok := h.coming[m.Name]; ok {
				one.since = since
			}
			coming[m.Name] = one.since
		case lostNow:
			lost = append(lost, m.Name)
		}
		all = append(all, one)
	}
	h.coming = coming
	return all, lost, ""
}

func (f *Factory) poolRunner(c Config) (host int64, can bool) {
	has := secretOf(c.Pool.Secret)
	hosts := slices.SortedStableFunc(slices.Values(f.role.known()), func(a, b cloud.Host) int {
		if a.This != b.This {
			if a.This {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.ID, b.ID))
	})
	for _, h := range hosts {
		o, _ := f.offerOf(h)
		if serves(h) && h.TakesAny() && (h.This || h.Cannot() == "" && !o.Ends) && slices.Contains(o.Has, has) {
			return h.ID, true
		}
	}
	return 0, false
}

func (f *Factory) poolSays(a poolAsk) (said *poolSaid, runs bool) {
	of := &poolOffer{}
	if a.Host == f.role.this() {
		f.hiring.mu.Lock()
		of = &poolOffer{Runs: f.hiring.runs, Said: f.hiring.said}
		f.hiring.mu.Unlock()
	} else {
		for _, h := range f.role.known() {
			if o, _ := offered(h); h.ID == a.Host && o.Pool != nil {
				if of = o.Pool; !serves(h) {
					of = &poolOffer{Said: o.Pool.Said}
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
	f.hiring.mu.Lock()
	runs := f.hiring.runs != ""
	f.hiring.mu.Unlock()
	return runs || slices.ContainsFunc(f.role.known(), func(h cloud.Host) bool {
		o, _ := offered(h)
		return !h.This && serves(h) && o.Pool != nil && o.Pool.Runs != ""
	})
}

func (f *Factory) heeds(h cloud.Host) (o *poolOffer, is bool) {
	said, _ := offered(h)
	return said.Pool, h.This || said.Pool != nil && said.Pool.Led == f.hiring.led
}

func (f *Factory) neverBegan(a poolAsk) bool {
	return slices.ContainsFunc(f.role.known(), func(h cloud.Host) bool {
		o, heeds := f.heeds(h)
		return h.ID == a.Host && heeds && (h.This || o.Runs != a.ID)
	})
}

func (f *Factory) stillRuns() string {
	for _, h := range f.role.known() {
		if o, heeds := f.heeds(h); !heeds && o != nil && serves(h) {
			return h.Name() + " has not said yet that it follows this lead, and may still run the command"
		}
	}
	return ""
}

func (h *hiring) fails(a poolAsk, why string, now time.Time) {
	long := longer(h.pauses[a.Act].long)
	next := now.Add(long)
	h.pauses[a.Act] = pausing{long, next, &PoolFailure{Call: a.String(), Why: why, Next: next}}
}

func (h *hiring) rests(act string, now time.Time) bool { return now.Before(h.pauses[act].next) }

func (h *hiring) forgets(act string, now time.Time) {
	if p := h.pauses[act]; !h.rests(act, now) {
		p.failure = nil
		h.pauses[act] = p
	}
}

func (h *hiring) failure() (first *PoolFailure) {
	for _, act := range []string{engine.PoolList, engine.PoolStart, engine.PoolStop, engine.PoolReplace} {
		first = cmp.Or(first, h.pauses[act].failure)
	}
	return first
}

func (f *Factory) listOpen(c Config, limit time.Duration, now time.Time) *poolAsk {
	h := &f.hiring
	if h.lists == nil {
		return nil
	}
	ask := *h.lists
	said, runs := f.poolSays(ask)
	switch {
	case said == nil && (runs || now.Sub(h.asked) < limit):
		return &ask
	case said == nil:
		said = &poolSaid{Verdict: engine.Cannot, Text: fmt.Sprintf("%s did not answer in %s", f.role.name(ask.Host), limit)}
	}
	h.lists = nil
	why := said.Text
	if said.Verdict == engine.Passed {
		var known []string
		f.Book.View(func(applied engine.Applied, _ engine.State) {
			if list := applied.Sets[applied.Current].CanRun; list != nil {
				known = list.Roles
			}
		})
		l, err := readList(said.Text, known)
		if err == nil {
			h.list, h.listed, h.stale = &l, now, false
			delete(h.pauses, engine.PoolList)
			return nil
		}
		why = err.Error()
	}
	h.stale = true
	h.fails(ask, why, now)
	return nil
}

func (f *Factory) callOpen(c Config, open *engine.OpenPoolCall, cannot string, limit time.Duration, now time.Time) *poolAsk {
	if open == nil {
		return nil
	}
	h := &f.hiring
	at, _ := cloud.Recorded(open.Host)
	ask := poolAsk{ID: open.ID, Act: open.Act, Object: open.Object(), Host: at.ID}
	said, runs := f.poolSays(ask)
	if said == nil && !runs && now.Sub(open.At) >= limit {
		said = &poolSaid{Verdict: engine.Cannot, Text: fmt.Sprintf("%s did not answer in %s", f.role.name(ask.Host), limit)}
	}
	if said == nil && !runs && h.handed != open.ID && open.Worker != "" {
		if !f.neverBegan(ask) {
			return nil
		}
		has, held, hosts := f.has(c), f.held(), f.role.known()
		i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Worker() == open.Worker && serves(h) })
		if i < 0 {
			cannot = cmp.Or(cannot, "it is not heard")
		} else if hosts[i].This || hosts[i].Prime {
			cannot = cmp.Or(cannot, "it is prime")
		} else if f.worksHere(hosts[i], has, held) {
			cannot = cmp.Or(cannot, "it has work")
		}
		if cannot != "" {
			if err := f.Book.PoolNotCalled(open.ID, cannot, satelle); err != nil {
				f.tell(err.Error())
			}
			return nil
		}
	}
	if said == nil {
		h.handed = open.ID
		return &ask
	}
	passed := said.Verdict == engine.Passed
	if passed && open.Act != engine.PoolStart && open.Worker != "" {
		h.mu.Lock()
		h.stopped[open.Worker] = stopped{until: now.Add(c.Machine.workGrace())}
		h.mu.Unlock()
		delete(h.limits, open.Worker)
	}
	if err := f.Book.PoolAnswered(open.ID, said.Verdict, said.Text, satelle); err != nil {
		f.tell(err.Error())
		return &ask
	}
	h.stale = true
	if passed {
		delete(h.pauses, open.Act)
	} else {
		h.fails(ask, said.Text, now)
	}
	return nil
}

func (f *Factory) poolCannot() string {
	j, err := f.joined()
	switch {
	case err != nil:
		return err.Error()
	case j == nil:
		return "this factory is on no server, so no machine can join it"
	case !j.Away.IsZero():
		return "the server does not answer"
	case f.ends.Load():
		return "the lead starts nothing new until it has changed its program"
	}
	return ""
}

func (f *Factory) recordsJoined(l poolList, all []hired) {
	release := cmp.Or(f.running(), &cloud.Program{}).Version
	joined := f.rollNow().Joined
	for _, m := range all {
		if _, known := joined[m.worker]; m.stands == joinedNow && !known {
			if err := f.Book.PoolJoined(engine.PoolJoin{Machine: m.name, Worker: m.worker, Role: m.role, Release: release}, satelle); err != nil {
				f.tell(err.Error())
			}
		}
	}
	roll := f.rollNow()
	if name := f.takesOver(roll.Renewal, l, roll.Joined); name != "" {
		if err := f.Book.PoolReplaced(roll.Renewal.ID, name, satelle); err != nil {
			f.tell(err.Error())
		}
	}
}

func (f *Factory) outdated(joined string) string {
	runs := f.running()
	if runs == nil || runs.Build != release || order(runs.Version) == nil || order(joined) == nil || !newerThan(runs.Version, joined) {
		return ""
	}
	return fmt.Sprintf("the lead runs %s, and ran %s when it joined", runs.Version, joined)
}

func (f *Factory) rolls(c Config, l poolList, all []hired, open *engine.OpenPoolCall, cannot string, now time.Time, s *PoolStatus) {
	h, roll := &f.hiring, f.rollNow()
	refused, calls := h.starts && h.pauses[engine.PoolStart].failure != nil, cannot == "" && !h.rests(engine.PoolReplace, now) && !f.awaitsNew(roll.Renewal, l)
	called := -1
	var next []int
	for i := range all {
		m := &all[i]
		m.due = veil(l.Machines[i].Replace)
		for _, j := range roll.Joined {
			if c.Pool.follows() && j.Machine == m.name && (m.worker == "" || m.worker == j.Worker) {
				m.due = cmp.Or(m.due, f.outdated(j.Release))
			}
		}
		if open != nil && open.Act == engine.PoolReplace && open.Stops(m.worker) {
			called = i
		}
		if _, joined := roll.Joined[m.worker]; !calls || m.due == "" || m.stays || m.stands != joinedNow || !joined {
			continue
		}
		_, again := h.limits[m.worker]
		idle := !m.since.IsZero()
		m.may = again || refused && idle
		if !again && (!refused || idle) {
			next = append(next, i)
		}
	}
	if called < 0 && len(next) != 0 {
		rank := func(i int) int {
			switch {
			case all[i].worker == h.turn:
				return 0
			case l.Machines[i].Replace != "":
				return 1
			}
			return 2
		}
		called = slices.MinFunc(next, func(a, b int) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(all[a].name, all[b].name))
		})
	}
	turn := ""
	if called >= 0 {
		m := &all[called]
		if turn, m.turn, m.may = m.worker, true, true; h.turn != turn {
			h.turned = now
		}
		s.Replaces = &PoolTurn{PoolDue: PoolDue{Machine: m.name, Reason: m.due}, Since: h.turned, Holds: f.holdsStill(turn)}
		if m.due == "" {
			s.Replaces.Reason = open.Reason
		}
	} else if last := roll.Renewal; f.awaitsNew(last, l) {
		s.Replaces = &PoolTurn{PoolDue: PoolDue{Machine: last.Machine, Reason: last.Reason}, Since: last.At, Called: true, New: last.New}
	}
	for _, m := range all {
		if m.due != "" && !m.turn {
			s.Due = append(s.Due, PoolDue{Machine: m.name, Reason: m.due})
		}
	}
	if s.Replaces == nil && len(s.Due) == 0 {
		p := h.pauses[engine.PoolReplace]
		p.failure = nil
		h.pauses[engine.PoolReplace] = p
	}
	h.turns(turn)
	maps.DeleteFunc(h.limits, func(worker string, t engine.Trouble) bool {
		at, _ := cloud.Recorded(t.Machines[0])
		i := slices.IndexFunc(all, func(m hired) bool { return m.name == at.Machine })
		return i < 0 || all[i].due == "" || all[i].worker != "" && all[i].worker != worker
	})
}

func (h *hiring) turns(worker string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.turn = worker
}

func (h *hiring) turnRests(now time.Time) (long time.Duration, rests bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	since, quiet := h.quiet[h.turn]
	if !quiet {
		return 0, false
	}
	if since.Before(h.turned) {
		since = h.turned
	}
	return now.Sub(since), true
}

func (f *Factory) takesAgain(c Config, all []hired, open *engine.OpenPoolCall, ask *poolAsk, due *engine.PoolCall, unknown string, now time.Time, s *PoolStatus) bool {
	h, idle := &f.hiring, time.Duration(c.Pool.Idle)
	i := slices.IndexFunc(all, func(m hired) bool { return m.turn })
	if i < 0 || open.Stops(all[i].worker) {
		return false
	}
	m := all[i]
	rested, rests := h.turnRests(now)
	follows := open == nil && !h.rests(engine.PoolList, now) && (unknown != "" || due != nil && due.Worker == m.worker)
	if !rests || rested <= idle || follows && rested <= idle+relisted {
		return false
	}
	at, _ := cloud.Recorded(m.worker)
	at.Machine = m.name
	h.limits[m.worker] = engine.Trouble{Key: query.PoolKey(at.ID), Kind: engine.KindLimit, For: engine.ForOrchestrator, Since: now, Title: "pool: " + m.name + " was not replaced",
		Follows: "It takes work again, and is replaced once that can follow at once", Reason: f.whyKept(m, open, ask, due, unknown, idle, now), Machines: []string{at.Name()}}
	h.turns("")
	h.mu.Lock()
	h.waits = map[piece]machineless{}
	h.mu.Unlock()
	s.Due = append(s.Due, s.Replaces.PoolDue)
	s.Replaces = nil
	return true
}

func (f *Factory) whyKept(m hired, open *engine.OpenPoolCall, ask *poolAsk, due *engine.PoolCall, unknown string, idle time.Duration, now time.Time) string {
	h := &f.hiring
	for _, o := range f.role.known() {
		if said, _ := offered(o); o.Worker() == m.worker {
			if said.Unsent != "" {
				return "it still holds what was not sent: " + said.Unsent
			}
			if len(said.Drains) != 0 {
				return "it still holds results that were not sent, of " + strings.Join(said.Drains, ", ")
			}
		}
	}
	for _, call := range []poolAsk{{Act: engine.PoolList}, {Act: engine.PoolStop, Object: m.name}, {Act: engine.PoolReplace, Object: m.name}} {
		if failed := h.pauses[call.Act].failure; failed != nil && failed.Call == call.String() {
			return "the call " + failed.Call + " failed: " + failed.Why
		}
	}
	switch {
	case open != nil:
		return "the call " + open.Act + " " + open.Object() + " still runs"
	case ask != nil:
		return "the call " + ask.String() + " still runs"
	case due != nil && due.Worker != m.worker:
		return "the call " + due.Act + " " + due.Object() + " comes first"
	case unknown != "":
		return unknown
	case !m.heard:
		return "it was not heard since its last work"
	case h.rests(engine.PoolStop, now):
		failed := h.pauses[engine.PoolStop].failure
		return "no machine is stopped for now, because the call " + failed.Call + " failed: " + failed.Why
	case due != nil:
		return "the call " + due.Act + " " + due.Object() + " could not be made in time"
	}
	return fmt.Sprintf("no item waits that it could do, and it was not without work for %s since it sent everything", idle)
}

func (f *Factory) holdsStill(worker string) string {
	for _, o := range f.role.known() {
		if o.Worker() == worker {
			said, _ := offered(o)
			return said.Unsent
		}
	}
	return ""
}

func (f *Factory) rollNow() (roll engine.Roll) {
	f.Book.View(func(_ engine.Applied, state engine.State) { roll = state.Roll })
	return roll
}

func (f *Factory) awaitsNew(last *engine.Renewal, l poolList) bool {
	return last != nil && !(last.Failed && l.names(last.Machine) && !slices.ContainsFunc(f.role.known(), func(o cloud.Host) bool {
		return serves(o) && o.Machine == last.Machine && o.Worker() != last.Worker
	}))
}

func (f *Factory) takesOver(last *engine.Renewal, l poolList, joined map[string]engine.JoinedPool) string {
	if !f.awaitsNew(last, l) {
		return ""
	}
	for _, o := range f.role.known() {
		said, _ := f.offerOf(o)
		if o.Worker() == last.Worker || !serves(o) || said.Cannot != "" || said.Check == nil || said.Check.State != cloud.CheckPassed {
			continue
		}
		j, is := joined[o.Worker()]
		if last.New != "" && o.Machine == last.New || !l.names(last.New) && is && j.Role == last.Role && j.At.After(last.At) {
			return o.Machine
		}
	}
	return ""
}

func (f *Factory) isLate(c Config, sure bool, now time.Time) {
	h := &f.hiring
	var late []engine.Trouble
	if last := f.rollNow().Renewal; sure && f.awaitsNew(last, *h.list) && now.Sub(last.At) >= time.Duration(c.Pool.Idle) {
		t := engine.Trouble{Key: query.TroublePool, Kind: engine.KindLimit, For: engine.ForOrchestrator, Since: last.At, Title: "pool: no machine has joined for " + last.Machine,
			Follows: "No further machine of the pool is replaced", Reason: fmt.Sprintf("%s was replaced, and none has joined in its place and passed its machine check in %s", last.Machine, c.Pool.Idle)}
		if last.New != "" {
			t.Title = "pool: " + last.New + " has not joined"
			t.Reason = fmt.Sprintf("%s took the place of %s, and has not joined and passed its machine check in %s", last.New, last.Machine, c.Pool.Idle)
		}
		late = append(late, t)
	}
	for _, worker := range slices.Sorted(maps.Keys(h.limits)) {
		late = append(late, h.limits[worker])
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.late, h.sure = late, sure
}

func (h *hiring) picks(calls []*engine.PoolCall, now time.Time) (due *engine.PoolCall) {
	wants := func(act string) bool {
		return slices.ContainsFunc(calls, func(c *engine.PoolCall) bool { return c.Act == act })
	}
	h.starts = wants(engine.PoolStart)
	for _, act := range []string{engine.PoolStart, engine.PoolStop} {
		if !wants(act) {
			h.forgets(act, now)
		}
	}
	if i := slices.IndexFunc(calls, func(c *engine.PoolCall) bool { return !h.rests(c.Act, now) }); i >= 0 {
		due = calls[i]
	}
	return due
}

func (f *Factory) leadsPool(c Config, now time.Time) (*poolAsk, *PoolStatus) {
	h, s := &f.hiring, &PoolStatus{}
	var open *engine.OpenPoolCall
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	f.seesIdle(c, now)
	limit := c.Pool.limit() + c.Machine.workGrace()
	cannot := f.poolCannot()
	ask := cmp.Or(f.callOpen(c, open, cannot, limit, now), f.listOpen(c, limit, now))
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	runner, can := f.poolRunner(c)
	if cannot == "" && !can {
		cannot = "no machine that serves can read secret " + c.Pool.Secret
	}
	var due *engine.PoolCall
	unknown := ""
	if h.list != nil {
		s.Used = veil(*h.list.Used)
		var all []hired
		if all, s.Lost, unknown = f.hiredIn(*h.list, runner, now); unknown == "" {
			if cannot == "" && !h.stale {
				f.recordsJoined(*h.list, all)
			}
			f.rolls(c, *h.list, all, open, cannot, now, s)
			var needs []need
			if needs, unknown = f.machinelessNow(*h.list, all); unknown == "" {
				var calls []*engine.PoolCall
				s.Roles, calls = reckon(*h.list, all, needs, time.Duration(c.Pool.Idle), now)
				due = h.picks(calls, now)
			}
			if f.takesAgain(c, all, open, ask, due, unknown, now, s) {
				due = nil
			}
		} else {
			h.turns("")
		}
	}
	f.isLate(c, h.list != nil, now)
	if h.list == nil && now.Sub(h.began) < limit {
		unknown = f.stillRuns()
	}
	since := now.Sub(h.listed)
	switch {
	case ask != nil || open != nil || h.list == nil && unknown != "" || cannot != "" || h.rests(engine.PoolList, now) || f.poolRuns():
	case h.list == nil || h.stale || since >= relisted || due != nil && since >= fresh:
		ask = &poolAsk{ID: newUUID(), Act: engine.PoolList, Host: runner}
		h.lists, h.asked = ask, now
	case due != nil && unknown == "":
		due.ID, due.Host = newUUID(), cloud.Host{ID: runner}.Worker()
		if err := f.Book.CallsPool(*due, satelle); err != nil {
			f.tell(err.Error())
			break
		}
		if due.Worker == "" {
			ask = &poolAsk{ID: due.ID, Act: due.Act, Object: due.Object(), Host: runner}
			h.handed = due.ID
		}
	}
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	if open != nil {
		s.Call, s.Since = open.Act+" "+open.Object(), &open.At
	}
	s.Why, s.Failure = cmp.Or(cannot, unknown), h.failure()
	return ask, s
}

func (f *Factory) runsPool(ctx context.Context, c Config, ask *poolAsk, beside func(func())) {
	h := &f.hiring
	if ask == nil || ask.Host != f.role.this() || f.ends.Load() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.runs != "" || h.said != nil && h.said.ID == ask.ID {
		return
	}
	keeps := func(said poolSaid) error {
		text, err := json.Marshal(said)
		return cmp.Or(err, replaceFile(f.runtime(poolCallFile), string(text)))
	}
	if err := keeps(poolSaid{ID: ask.ID, Verdict: engine.Cannot, Text: "the call was cut short, because serve ended while it ran"}); err != nil {
		h.said = &poolSaid{ID: ask.ID, Verdict: engine.Cannot, Text: veil(err.Error())}
		return
	}
	h.runs = ask.ID
	beside(func() {
		r := f.callsPool(ctx, c, *ask)
		said := &poolSaid{ID: ask.ID, Verdict: r.Verdict, Text: cmp.Or(r.Reason, "it printed nothing")}
		if ctx.Err() == nil {
			if err := keeps(*said); err != nil {
				f.tell("what the command of the pool answered is not kept: " + err.Error())
			}
		}
		h.mu.Lock()
		h.runs, h.said = "", said
		if h.offers != nil {
			told := *h.offers
			told.Runs, told.Said = "", said
			h.offers = &told
		}
		h.mu.Unlock()
		f.share.hurry.Store(true)
	})
}

func (f *Factory) callsPool(ctx context.Context, c Config, a poolAsk) engine.Report {
	return inTime(ctx, c.Pool.limit(), c.Pool.Command, func(ctx context.Context) (engine.Report, error) {
		value, err := f.readWithTools(ctx, c, c.Pool.Secret)
		if err != nil {
			f.marksUnread(err)
			return engine.Report{}, err
		}
		dir, err := f.substrate(ctx, c.source)
		if err != nil {
			return engine.Report{}, err
		}
		args := []string{a.Act}
		if a.Object != "" {
			args = append(args, a.Object)
		}
		return f.runsScript(ctx, dir, f.environ(c), []string{c.Pool.Secret + "=" + value}, false, c.Pool.Command, args...)
	})
}

func (f *Factory) endsPool(why string) {
	var open *engine.OpenPoolCall
	f.Book.View(func(_ engine.Applied, state engine.State) { open = state.Pool })
	if open != nil {
		if err := f.Book.PoolAnswered(open.ID, engine.Cannot, why, satelle); err != nil {
			f.tell(err.Error())
		}
	}
}

func (f *Factory) hires(ctx context.Context, now time.Time, beside func(func())) error {
	if f.lacks(ctx) != nil {
		return nil
	}
	c, err := f.Config(ctx)
	if err != nil {
		return err
	}
	h := &f.hiring
	term, may := f.role.may()
	if c.Pool == nil {
		if h.leads {
			h.begins(false, 0)
		}
		h.mu.Lock()
		h.offers, h.late, h.sure = nil, nil, true
		h.mu.Unlock()
		if may {
			f.endsPool("the factory names no command for a pool any more")
		}
		return nil
	}
	if !h.read {
		h.read = true
		var said poolSaid
		if data, err := os.ReadFile(f.runtime(poolCallFile)); err == nil && json.Unmarshal(data, &said) == nil {
			h.mu.Lock()
			h.said = &said
			h.mu.Unlock()
		}
	}
	if h.leads != may || h.term != term {
		f.beginsPool(may, term)
	}
	var ask *poolAsk
	var shows, tells *PoolStatus
	led := ""
	if may {
		led = h.led
		if ask, tells = f.leadsPool(c, now); tells != nil {
			own := *tells
			own.At, shows = now, &own
		}
	} else if prime, named := cloud.PrimeOf(f.role.known()); named && !prime.This {
		if o, _ := offered(prime); o.Pool != nil {
			ask, led = o.Pool.Asks, o.Pool.Led
			if o.Pool.Shows != nil {
				theirs := *o.Pool.Shows
				theirs.At, shows = prime.Seen, &theirs
			}
		}
	}
	f.runsPool(ctx, c, ask, beside)
	h.mu.Lock()
	was := h.offers
	h.offers = &poolOffer{Led: led, Runs: h.runs, Said: h.said, Shows: tells}
	if may {
		h.offers.Asks = ask
	}
	news := was == nil || was.Led != led || was.Runs != h.offers.Runs || (was.Asks == nil) != (h.offers.Asks == nil) || was.Asks != nil && *was.Asks != *h.offers.Asks
	h.mu.Unlock()
	if news {
		f.share.hurry.Store(true)
	}
	if shows == nil {
		return nil
	}
	text, err := json.Marshal(shows)
	return cmp.Or(err, replaceFile(f.runtime(poolFile), string(text)))
}

func (f *Factory) poolNow() *PoolStatus {
	s := &PoolStatus{}
	data, err := os.ReadFile(f.runtime(poolFile))
	if err != nil || json.Unmarshal(data, s) != nil {
		return &PoolStatus{Why: "nothing is known here yet"}
	}
	return s
}
