// Package frame is the monitor model (SPEC 16, appendix A.7): the one view
// that satelle status --json prints and satelle tui renders.
package frame

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// Frame is one monitor frame. Candidates lists the release train's
// unfinished candidates (active or held) in the order they opened; a done
// or cancelled one is not listed.
type Frame struct {
	Factory     string      `json:"factory"`
	Member      string      `json:"member,omitempty"`
	Policy      string      `json:"policy"`
	Mode        string      `json:"mode"`
	Hub         Hub         `json:"hub"`
	At          string      `json:"at"`
	View        string      `json:"view"`
	Ledger      Ledger      `json:"ledger"`
	Stories     []Story     `json:"stories"`
	Candidates  []Candidate `json:"candidates"`
	Approvals   []Approval  `json:"approvals"`
	Counts      Counts      `json:"counts"`
	NoWorkflows bool        `json:"no_workflows,omitempty"`
	Sessions    []string    `json:"sessions,omitempty"`
	// Backups are the declared backup agents in use, each with the item it
	// serves and the cooling agent it stands in for (SPEC 22.3 decision 3);
	// a paid one says so (spend "paid").
	Backups []Backup `json:"backups,omitempty"`
	// Agents is each agent's availability (SPEC 22.3 decision 5):
	// available, cooling until T with its cause, or in use as a backup for
	// another agent with the items it serves.
	Agents []Agent `json:"agents,omitempty"`
	// Driver is the build the local satelle serve runs and whether the
	// compared member's main is ahead of it; absent when no satelle serve
	// recorded itself on this host (or the frame is read from a hub).
	Driver *Driver `json:"driver,omitempty"`
	// Reload is the applied policy's effective [driver] reload and whether
	// it is the default or declared, such as "binary, policy (default)";
	// absent when no policy is applied or it is read from a hub.
	Reload  string   `json:"reload,omitempty"`
	Pending *Pending `json:"pending,omitempty"`
	// Flow is the open work against the applied [flow] open_limit and the
	// deferred story files still waiting, oldest first; absent when no limit
	// is applied and nothing waits.
	Flow          *Flow                 `json:"flow,omitempty"`
	Invalid       *InvalidPolicy        `json:"invalid,omitempty"`
	Primary       *Primary              `json:"primary,omitempty"`
	Hosts         []factory.HostLoad    `json:"hosts,omitempty"`
	Workers       []factory.HostAgents  `json:"workers,omitempty"`
	Connections   []Worker              `json:"connections,omitempty"`
	Orchestrators []Orchestrator        `json:"orchestrators,omitempty"`
	Allocation    *Allocation           `json:"orchestrator_allocation,omitempty"`
	FlowLimits    []factory.FlowBreach  `json:"flow_limits,omitempty"`
	Phases        *factory.Phases       `json:"phases,omitempty"`
	Warnings      []Warning             `json:"warnings,omitempty"`
	Checks        []factory.CheckRun    `json:"checks,omitempty"`
	Stopped       *factory.StoppedSpell `json:"stopped,omitempty"`
	BreakGlass    *factory.BreakGlass   `json:"breakglass,omitempty"`
	Queues        []factory.Queue       `json:"queues,omitempty"`
	Constraint    *factory.Constraint   `json:"constraint,omitempty"`
	Sections      map[string]any        `json:"-"`
}

func HostsLine(hosts []factory.HostLoad) string {
	parts := make([]string, 0, len(hosts))
	for _, h := range hosts {
		part := fmt.Sprintf("%s %d/%d sessions", h.Host, h.Running, h.MaxParallel)
		if h.Primary {
			part += " (primary)"
		}
		if !h.Ready {
			part += " (can start none of the queued stories)"
		}
		part += AdmissionLine(h.Admission)
		parts = append(parts, part)
	}
	return "hosts: " + strings.Join(parts, ", ")
}

func AdmissionLine(a *factory.HostAdmission) string {
	if !a.Set() {
		return ""
	}
	var parts []string
	for _, p := range a.Pressure {
		if p.Unread != "" {
			parts = append(parts, fmt.Sprintf("%s pressure unread (limit %g): %s", p.Resource, p.Limit, p.Unread))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s pressure %.2f of limit %g", p.Resource, p.Avg60, p.Limit))
	}
	for _, b := range a.Buffers {
		parts = append(parts, fmt.Sprintf("buffer %s %d of %d", b.Name, b.Count, b.Buffer))
	}
	held := "holding no session back"
	if a.Holding != "" {
		held = "holding sessions back: " + a.Holding
	}
	return " [" + strings.Join(append(parts, held), "; ") + "]"
}

type Primary struct {
	Holder   string  `json:"holder"`
	Host     string  `json:"host"`
	Epoch    uint64  `json:"epoch"`
	Version  string  `json:"version,omitempty"`
	Commit   string  `json:"commit,omitempty"`
	Until    string  `json:"until"`
	Live     bool    `json:"live"`
	Build    string  `json:"build,omitempty"`
	Reported string  `json:"reported,omitempty"`
	Agents   []Agent `json:"agents,omitempty"`
}

func PrimaryOf(s *factory.State, now time.Time) *Primary {
	l := s.DriverLease
	if l == nil {
		return nil
	}
	p := &Primary{Holder: l.Holder, Host: l.Host, Epoch: l.Epoch, Version: l.Version, Commit: l.Commit,
		Until: time.UnixMilli(l.Until).UTC().Format(time.RFC3339), Live: l.Live(now.UnixMilli())}
	if r := l.Report; r != nil {
		p.Build, p.Reported, p.Agents = r.Build, time.UnixMilli(r.At).UTC().Format(time.RFC3339), AgentsReported(r.Agents)
	}
	return p
}

func (p Primary) Line() string {
	build := ""
	if p.Version != "" || p.Commit != "" {
		build = fmt.Sprintf(", build %s %.7s", cmp.Or(p.Version, "?"), p.Commit)
	}
	if !p.Live {
		return fmt.Sprintf("primary: none (the driver lease of epoch %d on %s is released or lapsed; a standby claims it at its next sweep)", p.Epoch, p.Host)
	}
	return fmt.Sprintf("primary: %s epoch %d (%s%s, until %s)", p.Host, p.Epoch, p.Holder, build, p.Until)
}

type InvalidPolicy struct {
	Revision    string             `json:"revision"`
	Build       string             `json:"build"`
	Diagnostics []PolicyDiagnostic `json:"diagnostics"`
}

type PolicyDiagnostic struct {
	Where   string `json:"where"`
	Message string `json:"message"`
	Repair  string `json:"repair,omitempty"`
}

func InvalidOf(revision, build string, ds kernel.Diagnostics) *InvalidPolicy {
	errs := ds.Errors()
	if len(errs) == 0 {
		return nil
	}
	out := &InvalidPolicy{Revision: revision, Build: build}
	for _, d := range errs {
		where := d.File + ":" + d.Location
		if d.Location == "" {
			where = d.File
		}
		out.Diagnostics = append(out.Diagnostics, PolicyDiagnostic{Where: where, Message: d.Message, Repair: d.Suggestion})
	}
	return out
}

func (p *InvalidPolicy) Lines() []string {
	lines := []string{fmt.Sprintf("POLICY INVALID: the applied policy %.12s has %d error(s) under this build (%s); a validate gate on it fails until it is repaired",
		p.Revision, len(p.Diagnostics), p.Build)}
	for _, d := range p.Diagnostics {
		lines = append(lines, "  error: "+d.Where+": "+d.Message)
		if d.Repair != "" {
			lines = append(lines, "  repair: "+d.Repair+" (in a process story, then satelle policy apply)")
		}
	}
	return lines
}

type Pending struct {
	Revision string   `json:"revision"`
	Via      string   `json:"via,omitempty"`
	Items    []string `json:"items,omitempty"`
	By       string   `json:"by"`
	Since    string   `json:"since"`
	Waited   string   `json:"waited"`
	Waits    []string `json:"waits"`
	Paused   bool     `json:"paused"`
	Overdue  bool     `json:"overdue,omitempty"`
	Scoped   bool     `json:"scoped,omitempty"`
	Stations []string `json:"stations,omitempty"`
	Gates    []string `json:"gates,omitempty"`
}

func PendingOf(s *factory.State, now time.Time) *Pending {
	p := s.Pending
	if p == nil {
		return nil
	}
	waits := s.ApplyWaits(now)
	if waits == nil {
		waits = []string{}
	}
	return &Pending{Revision: p.Revision, Via: p.Via, Items: p.Items, By: p.By, Since: time.UnixMilli(p.Since).UTC().Format(time.RFC3339),
		Waited: p.Waited(now).String(), Waits: waits, Paused: true, Overdue: p.Overdue,
		Scoped: p.Scoped, Stations: p.Stations, Gates: p.Gates}
}

func (p Pending) Lines(width int) []string {
	via, overdue := "", ""
	if p.Via != "" {
		via = " via " + p.Via
	}
	if len(p.Items) != 0 {
		via += " carrying " + strings.Join(p.Items, ", ")
	}
	if p.Overdue {
		overdue = ", overdue (andon raised)"
	}
	lines := []string{fmt.Sprintf("policy apply pending: %s%s by %s for %s%s", p.Revision[:min(12, len(p.Revision))], via, p.By, p.Waited, overdue),
		p.pausedLine()}
	if len(p.Waits) == 0 {
		return append(lines, "  waits for nothing: it applies at the next sweep")
	}
	line := "  waits for"
	for i, id := range p.Waits {
		next := " " + id
		if i < len(p.Waits)-1 {
			next += ","
		}
		if len(line)+len(next) > width && line != "  waits for" {
			lines = append(lines, line)
			line = "   "
		}
		line += next
	}
	return append(lines, line)
}

func (p Pending) pausedLine() string {
	switch {
	case !p.Scoped:
		return "  new gate runs are paused for it"
	case len(p.Stations) == 0:
		return "  it changes no gate run: none is paused for it"
	}
	line := "  gate runs it changes are paused for it, at " + strings.Join(p.Stations, ", ")
	if len(p.Gates) != 0 {
		line += " (changed gates: " + strings.Join(p.Gates, ", ") + ")"
	}
	return line
}

// Flow is the unstarted count (stories in the inbox or queued at their
// workflow's start station) against the applied limit (0: none), the
// stories an agent raised over the limit that wait for a person, and the
// story files an earlier limit deferred that are still waiting, oldest first.
type Flow struct {
	Open           int                       `json:"open"`
	Limit          int                       `json:"limit,omitempty"`
	InForce        *factory.OpenLimitInForce `json:"limit_in_force,omitempty"`
	OverLimitRoles []string                  `json:"over_limit_roles,omitempty"`
	AwaitingPerson []factory.AwaitingPerson  `json:"awaiting_person"`
	Deferred       []factory.DeferredStory   `json:"deferred"`
	Window         string                    `json:"flake_window,omitempty"`
	Flakes         []factory.FlakeCount      `json:"flakes,omitempty"`
	factory.OpenWork
	VelocityWindow string              `json:"window,omitempty"`
	Velocity       *factory.Period     `json:"velocity,omitempty"`
	StaleAge       string              `json:"stale_age,omitempty"`
	Stale          []factory.StaleItem `json:"stale,omitempty"`
	StaleAfter     string              `json:"stale_after,omitempty"`
	Unstarted      []factory.StaleItem `json:"stale_unstarted,omitempty"`
	StaleRequest   string              `json:"stale_request,omitempty"`
	Substrate      map[string]int      `json:"substrate_bytes,omitempty"`
}

func FlowOf(s *factory.State, now time.Time) *Flow {
	window, windowText := s.FlakeWindow()
	flakes := s.Flakes(now, window)
	velocity, velocityText := s.FlowWindow()
	stale, staleText := s.StaleAgeLimit()
	after, afterText := s.StaleAfterLimit()
	inForce, deferred, awaiting := s.OpenLimitAt(now), s.DeferredStories(), s.AwaitingPersonStories()
	limit := inForce.Limit
	if limit <= 0 && len(deferred) == 0 && len(awaiting) == 0 && len(flakes) == 0 && velocity <= 0 && stale <= 0 && after <= 0 {
		return nil
	}
	fl := &Flow{Open: s.UnstartedStories(), Limit: limit, AwaitingPerson: awaiting, Deferred: deferred, OpenWork: s.OpenWork(now)}
	if limit > 0 {
		fl.InForce, fl.OverLimitRoles = &inForce, s.OverLimitRoles()
	}
	if fl.Deferred == nil {
		fl.Deferred = []factory.DeferredStory{}
	}
	if fl.AwaitingPerson == nil {
		fl.AwaitingPerson = []factory.AwaitingPerson{}
	}
	if len(flakes) > 0 {
		fl.Window, fl.Flakes = windowText, flakes
	}
	if velocity > 0 {
		p := s.Period(now.Add(-velocity), now)
		p.Stations = nil
		fl.VelocityWindow, fl.Velocity = velocityText, &p
	}
	if stale > 0 {
		fl.StaleAge, fl.Stale = staleText, s.Stale(now)
		if fl.Stale == nil {
			fl.Stale = []factory.StaleItem{}
		}
	}
	if after > 0 {
		fl.StaleAfter, fl.Unstarted, fl.StaleRequest = afterText, s.StaleUnstarted(now), s.OpenStaleRequest()
		if fl.Unstarted == nil {
			fl.Unstarted = []factory.StaleItem{}
		}
	}
	return fl
}

// Driver states (Driver.State).
const (
	DriverCurrent = "current" // the build contains the member's main
	DriverBehind  = "behind"  // the member's main is ahead of the build
	DriverUnknown = "unknown" // no comparison could be made (Why says why)
)

// Driver is the build satelle serve runs on this host, from its runtime
// record (.satelle/runtime/driver.json), compared with a member's main: the
// [driver] member, or the member whose checkout holds the build's commit.
// Ahead counts the commits on that main the build does not contain: landed
// changes the running driver does not run yet.
type Driver struct {
	Version    string `json:"version"`
	Commit     string `json:"commit,omitempty"`
	Modified   bool   `json:"modified,omitempty"`
	Running    bool   `json:"running"`
	PID        int    `json:"pid,omitempty"`
	Role       string `json:"role,omitempty"`
	Started    string `json:"started,omitempty"`
	Member     string `json:"member,omitempty"`
	Main       string `json:"main,omitempty"` // the main tip compared
	Ahead      int    `json:"ahead"`
	State      string `json:"state"`
	Why        string `json:"why,omitempty"`
	ReloadHold string `json:"reload_hold,omitempty"`
	// Upgrade says why the build serve runs is still unproven past its
	// health window's deadline (slow sweeps, a hub that did not answer),
	// with the times; empty otherwise.
	Upgrade   string `json:"upgrade,omitempty"`
	Build     string `json:"build,omitempty"`
	Latest    string `json:"latest,omitempty"`
	Releases  int    `json:"releases_behind,omitempty"`
	LatestWhy string `json:"latest_why,omitempty"`
}

// Counts summarises the frame's stories by where they stand, so a monitor
// can show a large backlog as totals rather than rows. Held excludes parked
// items: a parked hold is a person's choice, not a call for attention.
type Counts struct {
	Running   int    `json:"running"`
	Gates     int    `json:"gates"`
	Waiting   int    `json:"waiting"`
	Held      int    `json:"held"`
	Approvals int    `json:"approvals"`
	Parked    int    `json:"parked"`
	Queued    int    `json:"queued"`
	Unplaced  int    `json:"unplaced"`
	Done      int    `json:"done"`
	Cancelled int    `json:"cancelled"`
	Inbox     *Inbox `json:"inbox,omitempty"`
}

type Inbox struct {
	Submitted   int `json:"submitted"`
	Returned    int `json:"returned"`
	Parked      int `json:"parked"`
	Held        int `json:"held"`
	Unconfirmed int `json:"unconfirmed,omitempty"`
}

func (i Inbox) Total() int { return i.Submitted + i.Returned + i.Parked + i.Held + i.Unconfirmed }

type Hub struct {
	OK               bool   `json:"ok"`
	AgeMS            int64  `json:"age_ms"`
	UnreachableSince string `json:"unreachable_since,omitempty"`
	SlowMedianMS     int64  `json:"slow_median_ms,omitempty"`
}

func StoppedOf(s *factory.State, now time.Time) *factory.StoppedSpell {
	if l := s.DriverLease; l.Live(now.UnixMilli()) && l.Report != nil {
		return l.Report.Stopped
	}
	return nil
}

type Ledger struct {
	Schema int    `json:"schema"`
	HubID  string `json:"hub_id"`
	Seq    uint64 `json:"seq"`
	Head   string `json:"head"`
}

type Story struct {
	ID      string `json:"id"`
	Member  string `json:"member"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Station string `json:"station"`
	// Round is the rejections at the current station; Rejections counts
	// them across every station, so a story returned to an earlier station
	// still shows the rounds it spent.
	Round           int      `json:"round"`
	Rejections      int      `json:"rejections"`
	Route           []string `json:"route"`
	RouteCategories []string `json:"route_categories,omitempty"`
	FlowCategory    string   `json:"flow_category,omitempty"`
	Progress        float64  `json:"progress"`
	Who             *Who     `json:"who"`
	Waiting         *string  `json:"waiting"`
	WaitsFor        []string `json:"waits_for,omitempty"`
	WouldRefuse     int      `json:"would_refuse"`
	// Tags, Category and Criteria (the number of acceptance criteria, AC1
	// to AC<n>) come from the story file and its kind's shape.
	Tags       []string `json:"tags"`
	Category   string   `json:"category"`
	Criteria   int      `json:"criteria"`
	Service    string   `json:"service"`
	Obligation string   `json:"obligation,omitempty"`
	// Hold is set for a held story: why it is held and whether a person
	// parked it (parked) or it needs an operator's attention.
	Hold        *Hold                 `json:"hold,omitempty"`
	Inbox       string                `json:"inbox,omitempty"`
	Unconfirmed *factory.Unconfirmed  `json:"unconfirmed,omitempty"`
	Since       string                `json:"since,omitempty"`
	FollowUpOf  *Parent               `json:"follow_up_of,omitempty"`
	Revision    int                   `json:"revision,omitempty"`
	Findings    []string              `json:"findings,omitempty"`
	Risk        []string              `json:"risk,omitempty"`
	Candidate   string                `json:"candidate,omitempty"` // the unfinished candidate carrying it
	Queue       string                `json:"queue,omitempty"`
	Events      []Event               `json:"events,omitempty"`
	Sessions    *factory.SessionUsage `json:"sessions,omitempty"`
}

// Hold is a held story's hold. Reason is the hold's evidence: the text a
// person gave, or a summary of a structured record (its cause, the failed
// gates, the round), never its payload of outputs.
type Hold struct {
	Station  string `json:"station"`
	Reason   string `json:"reason"`
	Parked   bool   `json:"parked"`
	Recovery string `json:"recovery,omitempty"`
	Release  string `json:"release,omitempty"`
}

// Candidate is one unfinished release candidate (an item of a train
// workflow): the stories it carries, its revision and, when held, why.
type Candidate struct {
	ID              string   `json:"id"`
	Member          string   `json:"member"`
	Workflow        string   `json:"workflow"`
	Station         string   `json:"station"`
	State           string   `json:"state"`
	Stories         []string `json:"stories"`
	Route           []string `json:"route,omitempty"`
	RouteCategories []string `json:"route_categories,omitempty"`
	FlowCategory    string   `json:"flow_category,omitempty"`
	Base            string   `json:"base,omitempty"`
	Revision        string   `json:"revision,omitempty"`
	Holder          string   `json:"holder,omitempty"`
	Waiting         string   `json:"waiting,omitempty"`
	Probing         string   `json:"probing,omitempty"`
	ProbingAlone    bool     `json:"probing_alone,omitempty"`
	Since           string   `json:"since,omitempty"`
	// Starved names the gate slot's holder when the probe has waited past
	// its gates' timeout (state starved).
	Starved string `json:"starved,omitempty"`
	// Obligation and Reason are a held candidate's hold cause and the why
	// its hold evidence gives.
	Obligation string `json:"obligation,omitempty"`
	Reason     string `json:"reason,omitempty"`
	HeldSince  string `json:"held_since,omitempty"`
	Landed     string `json:"landed,omitempty"`
}

// Event is a recent story event, newest first. Include references, not the
// evidence payload (which can include arbitrary commands and file contents).
type Event struct {
	Seq      uint64 `json:"seq"`
	Op       string `json:"op"`
	Actor    string `json:"actor"`
	Station  string `json:"station,omitempty"`
	Gate     string `json:"gate,omitempty"`
	Result   string `json:"result,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type Who struct {
	Agent   string `json:"agent,omitempty"`
	Person  string `json:"person,omitempty"`
	Host    string `json:"host"`
	Session string `json:"session"`
	// InsteadOf names the cooling agent a backup agent stands in for, and
	// Spend is the backup's declared spend ("paid").
	InsteadOf string `json:"instead_of,omitempty"`
	Spend     string `json:"spend,omitempty"`
}

// Backup is a declared backup agent in use: the agent, the item it serves
// at its station, the agent it stands in for and its spend.
type Backup struct {
	Agent     string `json:"agent"`
	Item      string `json:"item"`
	Station   string `json:"station"`
	InsteadOf string `json:"instead_of"`
	Spend     string `json:"spend,omitempty"`
}

// selection is what the frame reads of a dispatch's agent.selected.
type selection struct {
	Chosen    string `json:"chosen"`
	Principal string `json:"principal"`
	Fallback  bool   `json:"fallback"`
	InsteadOf string `json:"instead_of"`
	Spend     string `json:"spend"`
}

// Approval is a forwarded request, oldest first. Delegated and answered
// requests are not listed; the operator answers a row with satelle answer.
type Approval struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Item      string     `json:"item"`
	Question  string     `json:"question"`
	Options   []string   `json:"options"`
	Role      string     `json:"role,omitempty"`
	Screening *Screening `json:"screening,omitempty"`
	Why       string     `json:"why,omitempty"`
	Evidence  []string   `json:"evidence,omitempty"`
	Act       []string   `json:"act,omitempty"`
	Choices   []Choice   `json:"choices,omitempty"`
	Failure   string     `json:"failure,omitempty"`
	Asker     string     `json:"asker,omitempty"`
	Raised    string     `json:"raised,omitempty"`
}

type Choice struct {
	ID    string   `json:"id"`
	Label string   `json:"label,omitempty"`
	Act   []string `json:"act,omitempty"`
}

type Screening struct {
	Verdict  string `json:"verdict"`
	Screener string `json:"screener"`
	Family   string `json:"family"`
}

// Settings come from the repository (satelle.toml), not the ledger.
type Settings struct {
	Factory, Mode, Policy string
	Now                   time.Time
	// Mine, when nonempty, selects the raising principal and their roles.
	Mine string
	// Agents are the applied policy's declared agents, listed in the
	// frame's agents with their availability (none when unknown, as when
	// the frame is read from a hub); Host is the host whose view of a
	// host-scoped cooling is shown (default this host).
	Agents map[string]kernel.Agent
	Host   string
	Phases bool
}

// Build folds one frame from a snapshot. Kernel stories come first in the
// order raised; items of the v2 compiled substrate follow, by ID.
func Build(s *factory.State, set Settings) Frame {
	if set.Factory == "" {
		set.Factory = s.Config.Name
	}
	if set.Mode == "" {
		set.Mode = "observe"
	}
	if s.Policy != nil { // the applied revision's name and mode, never the working tree's
		set.Policy = s.Policy.Revision
		if s.Policy.Name != "" {
			set.Factory = s.Policy.Name
		}
		if s.Policy.Mode != "" {
			set.Mode = s.Policy.Mode
		}
	}
	if set.Now.IsZero() {
		set.Now = time.Now()
	}
	if set.Host == "" {
		set.Host, _ = os.Hostname()
	}
	seq, head := s.Head()
	f := Frame{
		Factory: set.Factory, Policy: set.Policy, Mode: set.Mode,
		Hub: Hub{OK: true}, At: set.Now.UTC().Format(time.RFC3339), View: "all",
		Ledger:  Ledger{Schema: s.Schema, HubID: s.HubID, Seq: seq, Head: head},
		Stories: []Story{}, Candidates: []Candidate{}, Approvals: []Approval{},
		NoWorkflows: s.Blank && (s.Policy == nil || len(s.Policy.Workflows) == 0),
		Pending:     PendingOf(s, set.Now),
		Primary:     PrimaryOf(s, set.Now),
		Hosts:       s.Hosts(set.Now.UnixMilli()),
		Workers:     s.WorkerAgents(set.Now.UnixMilli()),
		Connections: WorkersOf(s, set.Now),
		Stopped:     StoppedOf(s, set.Now),
		BreakGlass:  s.BreakGlassAt(set.Now),
		Queues:      s.Queues(set.Now),
	}
	f.Orchestrators, f.Allocation = OrchestratorsOf(s, set.Now)
	constraint := factory.ConstraintOf(f.Queues, f.Hosts)
	f.Constraint = &constraint
	claims := map[string]factory.Event{}
	refusals := map[string]int{}
	mine := map[string]bool{}
	selected := map[string]selection{}
	if set.Mine != "" {
		for _, r := range s.IndexByOperation("story.new", "submit") {
			if r.Actor == set.Mine {
				mine[r.Item] = true
			}
		}
	}
	for id, it := range s.Items {
		if it.Lease == nil || it.Lease.Until <= set.Now.UnixMilli() {
			continue
		}
		events := s.ItemEvents(id)
		for i, e := range events {
			if e.Operation != factory.OpClaim {
				continue
			}
			claims[id] = e
			delete(selected, id)
			var sel selection
			if i == 0 {
				continue
			}
			if prev := events[i-1]; prev.Sequence == e.Sequence-1 && prev.Operation == factory.OpSelected &&
				json.Unmarshal([]byte(prev.Evidence), &sel) == nil && sel.Fallback {
				selected[id] = sel
			}
		}
	}
	last := map[string]string{}
	for _, r := range s.IndexSince(0) {
		if r.Operation == factory.OpWouldRefuse {
			refusals[r.Item]++
		} else if r.Item != "" {
			last[r.Item] = r.At
		}
	}
	if f.NoWorkflows {
		obs, _ := s.Observations(factory.OpSessionSeen)
		for _, e := range obs {
			f.Sessions = append(f.Sessions, e.Session)
		}
	}
	usages := s.SessionUsages(set.Now)
	for _, it := range s.Stories() {
		row := story(s, it, claims[it.ID], set.Now)
		row.Sessions = usages[it.ID]
		if sel, ok := selected[it.ID]; ok && row.Who != nil && row.Who.Agent != "" &&
			(row.Who.Agent == sel.Principal || row.Who.Agent == sel.Chosen) {
			row.Who.InsteadOf, row.Who.Spend = sel.InsteadOf, sel.Spend
			f.Backups = append(f.Backups, Backup{Agent: sel.Chosen, Item: it.ID, Station: row.Station, InsteadOf: sel.InsteadOf, Spend: sel.Spend})
		}
		row.WouldRefuse = refusals[it.ID]
		row.Since = since(row, claims[it.ID], last[it.ID])
		if it.Assessed != nil {
			row.Risk = factory.AssessmentLines(s.Assessments(it.ID))
		}
		f.Stories = append(f.Stories, row)
	}
	var legacy []string
	for id, it := range s.Items {
		if it.Kind == "" {
			legacy = append(legacy, id)
		}
	}
	sort.Strings(legacy)
	for _, id := range legacy {
		f.Stories = append(f.Stories, story(s, s.Items[id], claims[id], set.Now))
	}
	f.Agents = agents(s, set, f.Backups)
	f.Flow = FlowOf(s, set.Now)
	f.FlowLimits = s.FlowLimitEvents()
	f.Checks = s.CheckFailures()
	if set.Phases {
		p := s.PhasesOf(set.Now.Add(-factory.DefaultPhaseWindow), set.Now, factory.DefaultPhaseWindowText)
		f.Phases = &p
	}
	f.Approvals = approvals(s)
	f.Candidates = candidates(s, set.Now)
	carrying := map[string]string{}
	for _, c := range f.Candidates {
		for _, id := range c.Stories {
			carrying[id] = c.ID
		}
	}
	for i := range f.Stories {
		f.Stories[i].Candidate = carrying[f.Stories[i].ID]
	}
	for i := range f.Candidates {
		if c := &f.Candidates[i]; c.State == "held" {
			c.HeldSince = rfc3339(last[c.ID])
		}
	}
	if set.Mine != "" {
		f.View = "mine"
		f.Stories = slices.DeleteFunc(f.Stories, func(st Story) bool { return !mine[st.ID] })
		f.Candidates = slices.DeleteFunc(f.Candidates, func(c Candidate) bool {
			return !slices.ContainsFunc(c.Stories, func(id string) bool { return mine[id] })
		})
		f.FlowLimits = slices.DeleteFunc(f.FlowLimits, func(b factory.FlowBreach) bool { return !mine[b.Item] })
		roles := s.Authority[set.Mine].Roles
		f.Approvals = slices.DeleteFunc(f.Approvals, func(a Approval) bool { return !slices.Contains(roles, a.Role) })
	}
	f.Counts = Count(f.Stories, len(f.Approvals))
	rows := make(map[string]*Story)
	for i := range f.Stories {
		row := &f.Stories[i]
		if row.State != Done {
			rows[row.ID] = row
		}
	}
	for id, row := range rows {
		if it := s.Items[id]; it == nil || it.Stubbed() {
			continue
		}
		events := s.ItemEvents(id)
		for i := len(events) - 1; i >= 0 && len(row.Events) < 5; i-- {
			row.Events = append(row.Events, summary(events[i]))
		}
	}
	f.Sections = buildSections(s, set)
	return f
}

func Count(stories []Story, approvals int) Counts {
	c := Counts{Approvals: approvals}
	var inbox Inbox
	for _, st := range stories {
		switch st.Inbox {
		case factory.InboxSubmitted, factory.InboxAssessing:
			inbox.Submitted++
			continue
		case factory.InboxReturned:
			inbox.Returned++
			continue
		case factory.Parked:
			inbox.Parked++
			continue
		case factory.InboxHeld:
			inbox.Held++
			continue
		case factory.InboxUnconfirmed:
			inbox.Unconfirmed++
			continue
		}
		switch st.State {
		case Unplaced:
			c.Unplaced++
		case Running:
			c.Running++
		case Gates:
			c.Gates++
		case Waiting:
			c.Waiting++
		case Held:
			c.Held++
		case Parked:
			c.Parked++
		case Done:
			c.Done++
		case Cancelled:
			c.Cancelled++
		default:
			c.Queued++
		}
	}
	if inbox.Total() > 0 {
		c.Inbox = &inbox
	}
	return c
}

// reasonLimit caps a hold reason taken verbatim from free text.
const reasonLimit = 240

// reason summarises hold evidence. A person's text is kept (capped); a
// structured record (a gate hold, an abandoned lease) is reduced to its
// cause, the gates that failed, its round and the last lapse cause, so
// outputs and file contents in its failed[] stay out of the frame.
func reason(evidence string) string {
	evidence = strings.TrimSpace(evidence)
	var rec struct {
		Cause  string `json:"cause"`
		Last   string `json:"last"`
		Round  int    `json:"round"`
		Rounds int    `json:"rounds"`
		Lapses int    `json:"lapses"`
		Failed []struct {
			Gate string `json:"gate"`
		} `json:"failed"`
	}
	if strings.HasPrefix(evidence, "{") && json.Unmarshal([]byte(evidence), &rec) == nil {
		var parts []string
		if rec.Cause != "" {
			parts = append(parts, rec.Cause)
		}
		var gates []string
		for _, g := range rec.Failed {
			if g.Gate != "" && !slices.Contains(gates, g.Gate) {
				gates = append(gates, g.Gate)
			}
		}
		if len(gates) > 0 {
			parts = append(parts, "failed "+strings.Join(gates, ","))
		}
		if rec.Rounds > 0 {
			parts = append(parts, fmt.Sprintf("round %d/%d", rec.Round, rec.Rounds))
		}
		if rec.Lapses > 0 {
			parts = append(parts, fmt.Sprintf("%d lapses", rec.Lapses))
		}
		if rec.Last != "" {
			parts = append(parts, "last "+rec.Last)
		}
		if len(parts) > 0 {
			return clip(strings.Join(parts, "; "))
		}
	}
	return clip(evidence)
}

func clip(s string) string {
	if r := []rune(s); len(r) > reasonLimit {
		return string(r[:reasonLimit-1]) + "~"
	}
	return s
}

// candidates lists the unfinished release candidates (items carrying a
// train), active or held, in the order they opened.
func candidates(s *factory.State, now time.Time) []Candidate {
	opened := map[string]uint64{}
	for _, r := range s.IndexByOperation(factory.OpTrainOpen) {
		if _, ok := opened[r.Item]; !ok {
			opened[r.Item] = r.Sequence
		}
	}
	var items []*factory.Item
	for _, it := range s.Items {
		if it.Train != nil && it.Kind != "" && !it.Done && !it.Cancelled {
			items = append(items, it)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if opened[items[i].ID] != opened[items[j].ID] {
			return opened[items[i].ID] < opened[items[j].ID]
		}
		return items[i].ID < items[j].ID
	})
	out := make([]Candidate, 0, len(items))
	for _, it := range items {
		c := Candidate{ID: it.ID, Member: it.Member, Workflow: it.Workflow, Station: it.Station, State: "queued",
			Stories: append([]string{}, it.Train.Stories...), Base: it.Train.Base, Revision: it.Train.Revision, Landed: it.Train.Landed}
		if flow, ok := s.Policy.Workflow(it.Workflow); ok {
			c.Route = factory.Route(flow)
			c.RouteCategories, c.FlowCategory = categories(flow, c.Route), flow.Category(it.Station)
		}
		if w := it.CheckWait; w != nil && it.Train.Probing != "" {
			c.Probing, c.ProbingAlone, c.Since = it.Train.Probing, it.Train.ProbingAlone, w.Since.UTC().Format(time.RFC3339)
		}
		switch {
		case it.Hold != nil:
			c.State, c.Obligation, c.Reason = "held", it.Hold.Obligation, HoldReason(it.Hold)
		case it.Train.Starved != nil:
			// A starved candidate is not running, whoever holds its lease:
			// its probe has waited past its gates' timeout for the slot.
			st := it.Train.Starved
			c.State, c.Starved = "starved", st.Holder
			c.Waiting = fmt.Sprintf("the probe %s has waited since %s (past its gates' timeout %s) for the gate slot held by %s",
				factory.ProbeLabel(st.Without, st.Alone), st.Since.UTC().Format(time.RFC3339), st.Timeout, st.Holder)
		case it.Lease != nil && it.Lease.Until > now.UnixMilli():
			c.State, c.Holder = "running", it.Lease.Owner
		case it.CheckWait != nil:
			c.State, c.Waiting = "waiting", it.CheckWait.Reason()
			if c.Probing != "" {
				c.Waiting += ": the probe " + factory.ProbeLabel(c.Probing, c.ProbingAlone) + " waits for the gate slot since " + c.Since
			}
		}
		out = append(out, c)
	}
	return out
}

// HoldReason is the why of a hold: the why (else the cause) its JSON
// evidence gives, or its evidence itself when that is plain text.
func HoldReason(h *factory.Hold) string {
	if h == nil {
		return ""
	}
	var ev struct{ Why, Cause string }
	if json.Unmarshal([]byte(h.Evidence), &ev) == nil {
		if ev.Why != "" {
			return ev.Why
		}
		return ev.Cause
	}
	return strings.TrimSpace(h.Evidence)
}

// approvals lists forwarded requests in the order they were raised.
func approvals(s *factory.State) []Approval {
	type row struct {
		seq uint64
		at  string
		it  *factory.Item
	}
	var rows []row
	seen := map[string]bool{}
	for _, e := range s.IndexByOperation("request.new") {
		if seen[e.Item] {
			continue
		}
		seen[e.Item] = true
		it := s.Items[e.Item]
		if it == nil || it.Kind != "request" || it.Andon == nil || it.Done || it.Cancelled || it.Andon.Status != "forwarded" {
			continue
		}
		rows = append(rows, row{e.Sequence, e.At, it})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].seq != rows[j].seq {
			return rows[i].seq < rows[j].seq
		}
		return rows[i].it.ID < rows[j].it.ID
	})
	out := make([]Approval, 0, len(rows))
	for _, r := range rows {
		a := r.it.Andon
		row := Approval{ID: r.it.ID, Kind: a.Kind, Item: a.Item, Question: a.Question, Role: a.Role,
			Why: a.Why, Evidence: a.Evidence, Act: a.Act, Failure: a.Failure, Asker: a.Asker, Raised: rfc3339(r.at)}
		for _, o := range a.Options {
			row.Options = append(row.Options, o.ID)
			row.Choices = append(row.Choices, Choice{ID: o.ID, Label: o.Label, Act: o.Act})
		}
		if a.Verdict != "" || a.Screener != "" {
			row.Screening = &Screening{Verdict: a.Verdict, Screener: a.Screener, Family: a.Family}
		}
		out = append(out, row)
	}
	return out
}

func summary(e factory.Event) Event {
	ev := Event{Seq: e.Sequence, Op: e.Operation, Actor: e.Actor, Station: e.Station}
	var ref struct{ Gate, Result, Output, SHA256 string }
	if strings.HasPrefix(e.Evidence, "sha256:") {
		ev.Evidence = e.Evidence
	} else if json.Unmarshal([]byte(e.Evidence), &ref) == nil {
		ev.Gate, ev.Result, ev.Evidence = ref.Gate, ref.Result, ref.Output
		if ev.Evidence == "" && ref.SHA256 != "" {
			ev.Evidence = "sha256:" + strings.TrimPrefix(ref.SHA256, "sha256:")
		}
	}
	return ev
}

// route is the normal route through flow and the share of it before station.
func route(flow kernel.Flow, station string) ([]string, float64) {
	out := factory.Route(flow)
	progress := 0.0
	for i, name := range out {
		if name == station {
			progress = float64(i) / float64(len(out))
		}
	}
	return out, progress
}

func categories(flow kernel.Flow, route []string) []string {
	out := make([]string, len(route))
	for i, name := range route {
		out[i] = flow.Category(name)
	}
	return out
}

func rfc3339(at string) string {
	if t, err := time.Parse(time.RFC3339Nano, at); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return at
}

func since(st Story, claim factory.Event, last string) string {
	if st.State == Done || st.State == Cancelled {
		return ""
	}
	at := last
	if st.Who != nil && claim.At != "" {
		at = claim.At
	}
	if t, err := time.Parse(time.RFC3339Nano, at); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return at
}

func story(s *factory.State, it *factory.Item, claim factory.Event, now time.Time) Story {
	st := Story{ID: it.ID, Member: it.Member, Title: it.Fields["title"], Station: it.Station, Route: []string{},
		State: StateOf(s, it, now), Round: it.Rejections[it.Station],
		Tags: append([]string{}, it.Tags...), Category: it.Category, Service: kernel.ServiceOf(it.Tags), Criteria: len(it.Criteria)}
	for _, n := range it.Rejections {
		st.Rejections += n
	}
	if it.Kind != "" { // kernel item: unplaced, placed on an applied workflow, or done
		switch flow, ok := s.Policy.Workflow(it.Workflow); {
		case it.Done: // its route as it finished, never a later version's
			st.Progress = 1
			if it.Route != nil {
				st.Route = it.Route
			}
			st.Station = it.Stub().Station
		case ok && it.Station != "":
			st.Route, st.Progress = route(flow, it.Station)
			st.RouteCategories, st.FlowCategory = categories(flow, st.Route), flow.Category(it.Station)
		}
	}
	if it.InInbox() {
		st.Inbox, st.Revision = it.InboxState(), it.InboxRevision()
	}
	if it.AwaitsConfirmation() {
		u := *it.Unconfirmed
		st.Unconfirmed = &u
	}
	st.FollowUpOf = ParentOf(s, it, now)
	if it.Returned != nil && !it.Done && !it.Cancelled {
		st.Findings = factory.InboxFindingLines(it.Returned)
	}
	if it.Kind == "" { // v2 compiled substrate
		st.Member = it.Repo
		if st.Title == "" {
			st.Title = it.Fields["intent"]
		}
		flow := substrateFlow(s, it)
		st.Route, st.Progress = route(flow, it.Station)
		st.RouteCategories, st.FlowCategory = categories(flow, st.Route), flow.Category(it.Station)
		if st.State == Done {
			st.Progress = 1
		}
	}
	switch st.State {
	case Cancelled:
		st.Progress = 0
	case Held, Parked:
		st.Obligation = it.Hold.Obligation
		st.Hold = &Hold{Station: it.Hold.Station, Reason: reason(it.Hold.Evidence), Parked: st.State == Parked,
			Recovery: factory.HoldRecovery(it), Release: factory.ReleaseCommand(it)}
	case Waiting:
		if w := s.DependencyWait(it); w != nil {
			reason := w.Reason()
			st.Waiting = &reason
			st.WaitsFor = slices.Clone(w.WaitsFor)
		}
	}
	if live(it, now) && st.State != Done && st.State != Cancelled {
		st.Who = &Who{Host: claim.Host, Session: claim.Session}
		if claim.ActorKind == ledger.KindPerson || claim.ActorKind == "" && s.Authority[it.Lease.Owner].Person {
			st.Who.Person = it.Lease.Owner
		} else {
			st.Who.Agent = it.Lease.Owner
		}
		if it.Lease.Session != "" { // the harness session bound to the lease (SPEC 8.2)
			st.Who.Session = it.Lease.Session
		}
	}
	return st
}
