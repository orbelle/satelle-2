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
	Alone       = "serve"
	Here        = "this machine"
	Nobody      = "no machine can do it: "
	NothingNew  = "it takes nothing new: max_stories is 0"
	NothingMore = "it takes nothing new: it is being stopped"
	NothingLast = "it takes nothing new: it is being replaced"

	CanRunAtStart = "SATELLE_CAN_RUN"
)

type CanRun struct {
	Roles   []string `json:",omitempty"`
	Unknown []string `json:",omitempty"`

	Takes   *engine.RoleWork `json:",omitempty"`
	Renamed bool             `json:",omitempty"`
}

func (c CanRun) String() string {
	switch {
	case len(c.Unknown) != 0:
		return "gets no work: " + c.unlisted()
	case len(c.Roles) != 0:
		return "can run " + strings.Join(c.Roles, ", ")
	}
	return "can run every role"
}

func (c CanRun) unlisted() string {
	roles := "role"
	if len(c.Unknown) > 1 {
		roles = "roles"
	}
	return fmt.Sprintf("%s names %s %s, which the workflows do not list", CanRunAtStart, roles, strings.Join(c.Unknown, ", "))
}

func (c CanRun) lacksRoles(roles []string, of string) string {
	can := strings.Join(c.Roles, ", ")
	switch {
	case len(c.Roles) == 0:
		return ""
	case len(c.Unknown) != 0:
		return c.unlisted()
	case slices.ContainsFunc(c.Roles, func(role string) bool { return slices.Contains(roles, role) }):
		return ""
	case len(roles) == 0:
		return fmt.Sprintf("it can run %s, and no role lists %s", can, of)
	}
	return fmt.Sprintf("it can run %s, and %s is for %s", can, of, strings.Join(roles, " or "))
}

type Own struct {
	Machine string
	Worker  string
	Host    string
	Type    string
	Tags    []string
	Stories int
	Now     int
	CanRun  []string
	Has     []string
	Lacks   map[string]string
	Check   *cloud.Check
}

type Crew struct {
	Applied engine.Applied
	State   engine.State
	Hosts   []cloud.Host
	Many    bool
	Serving bool
	Own     Own
	Stopped []string
	Turn    string
}

func (c Crew) machineOf(h cloud.Host) string {
	if h.This {
		return c.Own.Machine
	}
	return h.Machine
}

func (c Crew) equipment(h cloud.Host) equipped {
	if h.This {
		return equipped{c.Own.Has, c.Own.Lacks}
	}
	return equipmentOf(h)
}

func (c Crew) CanRun(h cloud.Host) (can CanRun) {
	can.Roles, can.Unknown = c.Applied.CanRun(c.machineOf(h), c.saidAtStart(h))
	return can
}

func (c Crew) saidAtStart(h cloud.Host) []string {
	if h.This {
		return c.Own.CanRun
	}
	return h.CanRun()
}

func (c Crew) ShowsRoles(h cloud.Host) (can CanRun, shown bool) {
	can = c.CanRun(h)
	takes := c.Applied.Takes(can.Roles, can.Unknown)
	can.Takes, can.Renamed = &takes, slices.Contains(c.saidAtStart(h), staff.Orchestrator)
	return can, c.Applied.ListsRoles() || len(can.Roles) != 0
}

func (c Crew) LacksRole(a engine.Action, h cloud.Host, bare bool) string {
	roles, of, _ := c.Applied.RolesWith(a.Workflow, a.Gate)
	can := c.CanRun(h)
	if len(can.Roles) == 0 && !c.isLead(h) && c.ByRole(a, bare) {
		return fmt.Sprintf("it has no roles, and a session of %s goes here only to a machine with a role for it", of)
	}
	return can.lacksRoles(roles, of)
}

func (c Crew) LacksRoleOf(schedule string, h cloud.Host) string {
	set := c.Applied.Sets[c.Applied.Current]
	if set == nil || set.Schedules[schedule].On != engine.OnMachine {
		return ""
	}
	roles, of, _ := c.Applied.RolesWith(set.Schedules[schedule].Workflow, "")
	return c.CanRun(h).lacksRoles(roles, of)
}

func HostOf(who, me string, hosts []cloud.Host) cloud.Host {
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Worker() == who }); i >= 0 && who != me {
		return hosts[i]
	}
	return cloud.Host{This: true}
}

func (c Crew) There() (hosts []cloud.Host) {
	if !c.Many {
		return []cloud.Host{{This: true}}
	}
	for _, h := range c.Hosts {
		there := h.Serves && !h.Gone
		if h.This {
			there = c.Serving
		}
		if there && !h.TakesNone() {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

func Fleet(hosts []cloud.Host) (there, gone []string) {
	for _, h := range hosts {
		if h.Gone && !h.This {
			gone = append(gone, h.Worker())
		} else if h.TakesAny() {
			there = append(there, h.Worker())
		}
	}
	return there, gone
}

func waitsFor(workflow string, roles []string) string {
	if len(roles) == 0 {
		return "waits for a machine without roles, because no role lists workflow " + workflow
	}
	return "waits for a machine that can run " + strings.Join(roles, " or ")
}

func (c Crew) WithoutRole(a engine.Action, bare bool) string {
	if !a.Works() && a.Kind != engine.KindCheck {
		return ""
	}
	if why := c.noneFor(a, bare); why != "" {
		return why + ": " + engine.WorkOf(a.Gate)
	}
	return ""
}

func (c Crew) noneFor(a engine.Action, bare bool) string {
	roles, _, byWorkflow := c.Applied.RolesWith(a.Workflow, a.Gate)
	if !byWorkflow || c.StaysOnPrime(a, bare) || slices.ContainsFunc(c.There(), func(h cloud.Host) bool { return c.LacksRole(a, h, bare) == "" }) {
		return ""
	}
	return waitsFor(a.Workflow, roles)
}

func (c Crew) givesUp(h cloud.Host) string {
	open, last, who := c.State.Pool, c.State.Roll.Renewal, h.Worker()
	switch {
	case last != nil && !last.Failed && last.Worker == who, open.Stops(who) && open.Act == engine.PoolReplace:
		return NothingLast
	case open.Stops(who), open != nil && open.Act == engine.PoolStop && open.Worker == "" && open.Machine == h.Machine:
		return NothingMore
	case c.Turn != "" && c.Turn == who:
		return NothingLast
	case slices.Contains(c.Stopped, who):
		return NothingMore
	}
	return ""
}

func (c Crew) IsStopped(h cloud.Host) bool { return c.givesUp(h) != "" }

func (c Crew) Rests(r engine.Running, h cloud.Host, a engine.Action) string {
	if why := c.givesUp(h); why != "" {
		return why
	}
	if it := c.State.Items[a.Item]; !r.TakesNothing(c.machineOf(h)) || it != nil && it.Run != nil && it.Run.Machine != "" {
		return ""
	}
	return NothingNew
}

func (c Crew) Resting(r engine.Running, a engine.Action, stays bool) (whys string) {
	rests := func(h cloud.Host) string {
		if h.This && stays {
			return ""
		}
		return c.Rests(r, h, a)
	}
	if !c.Many {
		if why := rests(cloud.Host{This: true}); why != "" {
			return "; " + why
		}
		return ""
	}
	for _, h := range c.Hosts {
		if why := rests(h); why != "" && !h.Gone {
			whys += "; " + cloud.Short(h.Worker(), c.Hosts) + ": " + why
		}
	}
	return whys
}

func Applies(applied engine.Applied, a engine.Action) bool {
	set := applied.Sets[applied.Current]
	return set != nil && set.Applies != nil && a.Workflow == set.Applies.Workflow && a.Command != "" && a.Gate == ""
}

func (c Crew) withoutCommits(a engine.Action) bool {
	it := c.State.Items[a.Item]
	if it == nil || it.Repository != "" || it.Queue == "" {
		return it != nil && it.Repository == ""
	}
	return len(it.Carries) != 0 && !slices.ContainsFunc(it.Carries, func(carried engine.Carried) bool {
		of := c.State.Items[carried.Item]
		return of == nil || of.Repository != ""
	})
}

func secretsOf(applied engine.Applied, can CanRun, prime bool) (names []string) {
	set := applied.Sets[applied.Current]
	if set == nil {
		return nil
	}
	takes := func(workflow, gate string) bool {
		roles, of, _ := applied.RolesWith(workflow, gate)
		return can.lacksRoles(roles, of) == ""
	}
	add := func(secrets []string) {
		for _, name := range secrets {
			names = with(names, name)
		}
	}
	for name, w := range set.Workflows {
		var gates []string
		for _, s := range w.Steps {
			stays := s.Prime || Applies(applied, engine.Action{Workflow: name, Command: s.Command})
			if stays && prime || !stays && takes(name, "") {
				add(s.Secrets)
				for _, gate := range s.BeforePush {
					add(set.Gates[gate].Secrets)
				}
			}
			gates = slices.Concat(gates, s.Needs, slices.Concat(s.Gates...))
		}
		for _, r := range w.Routes {
			gates = slices.Concat(gates, slices.Concat(r.Gates...))
		}
		for _, gate := range gates {
			if takes(name, gate) {
				add(set.Gates[gate].Secrets)
			}
		}
		if w.Look != nil && prime {
			add(set.Gates[w.Look.Gate].Secrets)
		}
	}
	return names
}

func (c Crew) lead() cloud.Host {
	if prime, named := cloud.PrimeOf(c.Hosts); named {
		return prime
	}
	return cloud.Host{This: true}
}

func (c Crew) isLead(h cloud.Host) bool {
	lead := c.lead()
	return h.This == lead.This && (h.This || h.ID == lead.ID)
}

func (c Crew) rolesDecide(workflow, gate string) bool {
	roles, _, _ := c.Applied.RolesWith(workflow, gate)
	leads := c.CanRun(c.lead()).Roles
	return len(roles) != 0 && len(leads) != 0 && (len(c.Hosts) > 1 || !c.Applied.CallsAgents(leads))
}

func (c Crew) ByRole(a engine.Action, bare bool) bool {
	return a.Agent != "" && !a.Prime && (a.Look != nil || bare) && c.rolesDecide(a.Workflow, a.Gate)
}

func (c Crew) StaysOnPrime(a engine.Action, bare bool) bool {
	return a.Prime || Applies(c.Applied, a) || (a.Look != nil || bare) && !c.ByRole(a, bare)
}

const OfTalk engine.Kind = "talk"

func TheAnswer(it engine.Item, agent string) engine.Action {
	return engine.Action{Item: it.ID, Workflow: it.Workflow, Kind: OfTalk, Agent: agent}
}

func (c Crew) talksWaiting() (lines []StatusLine) {
	set := c.Applied.Sets[c.Applied.Current]
	if set == nil || set.Requests == nil || set.Requests.Talk == nil {
		return nil
	}
	for _, id := range c.State.Unheard {
		it := c.State.Items[id]
		if it == nil || it.Talk.Open == 0 || it.Talk.Turn != nil {
			continue
		}
		if why := c.noneFor(TheAnswer(*it, set.Requests.Talk.Agent), true); why != "" {
			lines = append(lines, StatusLine{Item: id, Step: it.Step, What: why + ": the answer to the request"})
		}
	}
	return lines
}

type WordNeed struct {
	Need    string
	Items   []string
	Prime   bool
	Script  bool
	Offered bool
	Nowhere bool
}

type WordsWait struct {
	Why   string
	Needs []WordNeed
}

func (n WordNeed) Name() string {
	if n.Prime {
		return n.Need + cloud.OnPrime
	}
	return n.Need
}

func (c Crew) WordsOf(a engine.Action, stays bool) (needs []WordNeed) {
	set, it := c.Applied.Sets[c.Applied.Current], c.State.Items[a.Item]
	var scripts map[string]string
	if set != nil && set.Offers != nil {
		scripts = set.Offers.Scripts
	}
	if set != nil && set.Offers != nil && it != nil && !stays {
		items := []string{it.ID}
		for _, carried := range it.Carries {
			items = append(items, carried.Item)
		}
		for _, id := range items {
			if c.State.Items[id] == nil {
				continue
			}
			for _, word := range set.Words(c.State.Items[id].Tags) {
				i := slices.IndexFunc(needs, func(n WordNeed) bool { return n.Need == cloud.OfWord+word })
				if i < 0 {
					i = len(needs)
					needs = append(needs, WordNeed{Need: cloud.OfWord + word, Script: scripts[word] != ""})
				}
				needs[i].Items = append(needs[i].Items, id)
			}
		}
	}
	for _, word := range a.PrimeOffers {
		needs = append(needs, WordNeed{Need: cloud.OfWord + word, Items: []string{a.Item}, Prime: true, Script: scripts[word] != ""})
	}
	return needs
}

func (c Crew) Unoffered(a engine.Action, stays bool) (w WordsWait) {
	if w.Needs = c.WordsOf(a, stays); len(w.Needs) == 0 {
		return w
	}
	var whys []string
	surely := false
	for i := range w.Needs {
		n := &w.Needs[i]
		if why := c.offeredWhere(n); n.Nowhere || n.Prime && !n.Offered {
			whys = append(whys, why)
		}
		surely = surely || n.Nowhere
	}
	w.Why = strings.Join(whys, "; and ")
	if surely {
		w.Why = Nobody + w.Why
	}
	return w
}

func (c Crew) offeredWhere(n *WordNeed) (why string) {
	needs := " needs "
	if len(n.Items) > 1 {
		needs = " need "
	}
	why = strings.Join(n.Items, ", ") + needs + n.Name()
	if !n.Script {
		n.Nowhere = true
		return why + ", and offers.scripts names no script for it"
	}
	if n.Prime {
		return why + ": " + c.primeOffers(n)
	}
	var lacks []string
	unsaid := false
	for _, h := range c.There() {
		e, name := c.equipment(h), Here
		if c.Many {
			name = cloud.Short(h.Worker(), c.Hosts)
		}
		switch {
		case !h.This && h.Cannot() != "":
		case e.Lacks[n.Need] != "":
			lacks = append(lacks, name+": it has not got it: "+e.Lacks[n.Need])
		case slices.Contains(e.Has, n.Need):
			n.Offered = true
		default:
			unsaid = true
		}
	}
	n.Nowhere = len(lacks) != 0 && !unsaid && !n.Offered
	return why + ": " + strings.Join(lacks, "; ")
}

func (c Crew) primeOffers(n *WordNeed) (why string) {
	prime, name := cloud.Host{This: true}, Here
	if c.Many {
		var found bool
		if prime, found = cloud.PrimeOf(c.Hosts); !found {
			return "no machine leads now"
		}
		name = cloud.Short(prime.Worker(), c.Hosts)
	}
	e := c.equipment(prime)
	why, n.Nowhere = HasNot(e.Has, e.Lacks, []string{n.Need})
	n.Offered = why == ""
	return name + ": " + why
}

func HasNot(has []string, lacks map[string]string, needs []string) (why string, surely bool) {
	for _, need := range needs {
		if why := lacks[need]; why != "" {
			return fmt.Sprintf("it has not got %s: %s", need, why), true
		}
		if !slices.Contains(has, need) {
			return "it has not said that it has " + need, false
		}
	}
	return "", false
}

func WordsIn(has []string) (words []string) {
	for _, need := range has {
		if word, is := strings.CutPrefix(need, cloud.OfWord); is {
			words = append(words, word)
		}
	}
	return words
}

func (c Crew) schedules(now time.Time, hosts []cloud.Host, there, gone []string) []engine.Scheduled {
	of := c
	of.Hosts = hosts
	rows := of.whereItRuns(engine.Schedules(c.Applied, c.State, now, there, gone), c.There())
	for i, r := range rows {
		if r.Machine == "" {
			continue
		}
		if r.Machine == Alone {
			rows[i].Machine = c.Own.Host
		} else {
			rows[i].Machine = cloud.Called(c.State.Named(r.Machine), hosts)
		}
	}
	return rows
}

func (c Crew) whereItRuns(rows []engine.Scheduled, there []cloud.Host) (kept []engine.Scheduled) {
	for i, r := range rows {
		if r.Machine == "" || r.Running != nil || c.LacksRoleOf(r.Name, HostOf(r.Machine, c.Own.Worker, c.Hosts)) == "" {
			kept = append(kept, r)
			continue
		}
		last := i == len(rows)-1 || rows[i+1].Name != r.Name
		if last && !slices.ContainsFunc(kept, func(k engine.Scheduled) bool { return k.Name == r.Name }) {
			kept = append(kept, engine.Scheduled{Name: r.Name, Workflow: r.Workflow, When: r.When, On: r.On, Held: r.Held})
		}
	}
	for i, r := range kept {
		roles, _, byWorkflow := c.Applied.RolesWith(r.Workflow, "")
		if !byWorkflow || r.On != engine.OnMachine || r.Running != nil {
			continue
		}
		if r.Machine == "" || !slices.ContainsFunc(there, func(h cloud.Host) bool {
			return (h.TakesAny() || !c.Many) && c.LacksRoleOf(r.Name, h) == ""
		}) {
			kept[i].Waits = waitsFor(r.Workflow, roles)
		}
	}
	return kept
}

func (c Crew) this() int64 {
	if i := slices.IndexFunc(c.Hosts, func(h cloud.Host) bool { return h.This }); i >= 0 {
		return c.Hosts[i].ID
	}
	return 0
}

func (c Crew) worksAt(worker string) int64 {
	if worker != Alone && worker != c.Own.Worker {
		if h, numbered := cloud.Recorded(worker); numbered {
			return h.ID
		}
	}
	return c.this()
}

func (c Crew) Named(worker string) string {
	name := cloud.Host{ID: c.worksAt(worker)}.Worker()
	if i := slices.IndexFunc(c.Hosts, func(h cloud.Host) bool { return h.Worker() == name }); i >= 0 {
		name = c.Hosts[i].Name()
	}
	if h, _ := cloud.Recorded(name); h.Machine == "" {
		return ""
	}
	return name
}

func (c Crew) WhereOf(worker string) string {
	if name := c.Named(worker); name != "" {
		return c.State.Named(name)
	}
	return c.State.Named(worker)
}

func (c Crew) WhoAt(who, worker string, hosts []cloud.Host, here string) string {
	if c.worksAt(worker) != 0 {
		here = cloud.Short(c.WhereOf(worker), hosts)
	}
	return who + "@" + here
}

func (c Crew) NameWho(views []engine.View, hosts []cloud.Host, here string) {
	for _, v := range views {
		for _, e := range v.Entries {
			for i, w := range e.Runs {
				e.Runs[i].Who = c.WhoAt(w.Who, w.Worker, hosts, here)
			}
		}
	}
}

func IsAt(l engine.Lacking, h cloud.Host, here string) bool {
	if l.Worker == Alone {
		return l.Machine == cmp.Or(h.Machine, here)
	}
	return l.Worker == h.Worker()
}

func LackedAt(l engine.Lacking, hosts []cloud.Host, here string) string {
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return IsAt(l, h, here) }); i >= 0 && hosts[i].Machine != "" {
		return cloud.NameOf(hosts, hosts[i].ID)
	}
	if h, numbered := cloud.Recorded(l.Machine); numbered && h.Machine == "" {
		return cloud.NameOf(nil, h.ID)
	}
	return cloud.Called(l.Machine, hosts)
}
