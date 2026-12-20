// Package judge runs one presented review station on the serve host. It
// neither schedules retries nor posts approvals or lands branches.
package judge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/policy"
)

type Result struct {
	Result   string                `json:"result"`
	Findings []factory.Finding     `json:"findings,omitempty"`
	Gates    []factory.CheckResult `json:"gates"`
}

func Run(ctx context.Context, f *factory.Factory, controlRoot, storyID string) (Result, error) {
	return Runner{Launcher: Headless{}}.Run(ctx, f, controlRoot, storyID)
}

// Runner lets the driver supply its own cold session launcher. A station's
// judge and approval gates run concurrently; their reviewer sessions are
// bounded by [driver] max_reviewers and each agent's max_parallel, through
// Sessions when set (the driver shares one across its runs) or else
// through the run's own.
type Runner struct {
	Launcher Launcher
	Sessions *Sessions
}

type Ledger interface {
	gate.Blobs
	Blob(sum string) ([]byte, error)
	Snapshot() (*factory.State, error)
	RecordReviews(before *factory.State, id string, results []factory.CheckResult) error
	RecordAssessment(before *factory.State, id string, a factory.Assessment, attempts []factory.ReviewAttempt) error
}

type suite struct {
	Runner
	f            Ledger
	control      string
	p            *policy.Policy
	state        *factory.State
	item         *factory.Item
	presentation factory.Presentation

	mu    sync.Mutex           // guards reset: a station's gates run concurrently
	reset map[string]time.Time // agent -> the quota or cooldown reset it waits on

	// weakening is what the weakening check reported on the presented
	// revision: with findings, every approval gate needs a second
	// reviewer (SPEC 13).
	weakening []factory.Finding
	records   []factory.RecordBody
}

type review struct {
	def    kernel.Gate
	roster []string
	// backupOf maps each roster agent that is a declared backup of an
	// entry to that entry: it judges only in its place.
	backupOf  map[string]string
	skill     string
	skillName string
	rubric    []string
	risk      kernel.SkillRisk
	checks    []factory.CheckResult
	timeout   time.Duration
	result    factory.CheckResult
	parts     kernel.Start
	resolves  *resolution

	// after, when set, is closed once the previous gate has started its
	// first session (or ended without one): sessions start in the
	// station's declared gate order. started is this gate's (see turn).
	after   <-chan struct{}
	started func()
}

// turn waits until the previous gate has started its first session, so
// concurrent gates start theirs in declared order.
func (r *review) turn(ctx context.Context) error {
	if r.after == nil {
		return nil
	}
	select {
	case <-r.after:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// begun records that this gate has started its first session (or will
// start none), letting the next gate start its own.
func (r *review) begun() {
	if r.started != nil {
		r.started()
	}
}

func (runner Runner) Run(ctx context.Context, f Ledger, control, id string) (Result, error) {
	if runner.Launcher == nil {
		runner.Launcher = Headless{}
	}
	if runner.Sessions == nil {
		runner.Sessions = &Sessions{}
	}
	s, err := f.Snapshot()
	if err != nil {
		return Result{}, err
	}
	it := s.Items[id]
	pres, ok := s.ReviewPresentation(id)
	if !ok || it.Kind != factory.StoryKind || it.Lease != nil || it.Hold != nil {
		return Result{}, fmt.Errorf("%s needs a current, unheld presentation under the applied policy", id)
	}
	p, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return Result{}, err
	}
	flow := p.Workflows[it.Workflow]
	st := flow.Stations[it.Station]
	if p.Revision != pres.Policy || st.Next == "" || st.Wait != "" || st.Action != "" || st.Command != "" {
		return Result{}, fmt.Errorf("%s needs a review station without a driver action", it.Station)
	}
	x := &suite{Runner: runner, f: f, control: control, p: p, state: s, item: it, presentation: pres, reset: map[string]time.Time{},
		weakening: s.WeakeningFindings(id, pres.Revision)}
	found, missing := s.LatestRecords(id, st.Reads)
	if len(missing) > 0 {
		return Result{}, errors.New(factory.MissingRecordsCause(it.Station, missing))
	}
	if pres.Revision == "" {
		presented, ok := s.PresentedRecords(id)
		if !ok {
			return Result{}, fmt.Errorf("%s presented no revision and no records at %s", id, it.Station)
		}
		found = mergeRecords(found, presented)
	}
	if x.records, err = factory.ReadRecords(f.Blob, found); err != nil {
		return Result{}, err
	}
	families, err := x.performers(flow)
	if err != nil {
		return Result{}, err
	}
	var checks []string
	var reviews []review
	for _, name := range st.Gates {
		g := p.Gates[name]
		switch g.Kind {
		case "check":
			checks = append(checks, name)
		case "judge", "approval":
			r, err := x.prepare(name, g, flow, st, families)
			if err != nil {
				return Result{}, err
			}
			reviews = append(reviews, r)
		default:
			return Result{}, fmt.Errorf("cannot judge gate %q of kind %q", name, g.Kind)
		}
	}
	if len(reviews) == 0 {
		return Result{}, errors.New("station has no judge or approval gate")
	}
	checkCtx := gate.WithQuarantine(ctx, gate.QuarantineFor(s, it), true)
	if pres.Revision == "" {
		checkCtx = gate.WithRecords(checkCtx, x.records)
	}
	checked, err := gate.Evaluate(checkCtx, f, control, it, p, checks, pres.Base, pres.Revision, false)
	if err != nil {
		return Result{}, err
	}
	// A review holds one of [driver] max_reviewers review slots, never the
	// host check slot: checks keep running while long reviews are under way.
	queued := time.Now()
	slot, queueErr := gate.AcquireReview(ctx, p.Driver.ReviewLimit())
	delay := time.Since(queued).Milliseconds()
	if slot != nil {
		defer slot.Close()
		// Another process may have completed a review while we were queued.
		// Refresh votes and reset times before spending another session.
		current, err := f.Snapshot()
		if err != nil {
			return Result{}, err
		}
		if current.Policy == nil || current.Policy.Revision != p.Revision || current.HubID != s.HubID ||
			!factory.SameItem(current.Items[id], it) || !reflect.DeepEqual(current.Authority, s.Authority) {
			return Result{}, errors.New("review inputs changed while queued")
		}
		x.state, s = current, current
		host, _ := os.Hostname()
		for agent, reset := range waitsOn(s, host) {
			x.noteReset(factory.ReviewAttempt{Agent: agent, Reset: reset})
		}
	}
	if err := x.reviewAll(ctx, reviews, append(slices.Clip(checked), reportedChecks(s, p, flow, st, id, pres)...), delay, queueErr); err != nil {
		return Result{}, err
	}
	var results []factory.CheckResult
	for _, name := range st.Gates {
		if p.Gates[name].Kind == "check" {
			results, checked = append(results, checked[0]), checked[1:]
		} else {
			results, reviews = append(results, reviews[0].result), reviews[1:]
		}
	}
	digests := gate.CheckDigests(p, it, flow, factory.Route(flow))
	for i := range results {
		if results[i].Kind == "approval" {
			results[i].Digests = digests
		}
	}
	if err := f.RecordReviews(s, id, results); err != nil {
		return Result{}, err
	}
	out := Result{Result: "pass", Gates: results}
	for _, r := range results {
		if r.Result == "wait" || r.Result == "reject" && out.Result == "pass" {
			out.Result = r.Result
		}
		out.Findings = append(out.Findings, r.Findings...)
	}
	return out, nil
}

// reviewAll runs the station's judge and approval gates, each into its
// own entry of reviews, so their results keep the station's declared gate
// order whatever order they finish in. Under max_reviewers = 1 they run
// one after another in that order, as one session at a time allows; above
// it they run concurrently, their first sessions started in declared
// order, every session waiting for a place under max_reviewers and its
// agent's max_parallel (panel).
func (x *suite) reviewAll(ctx context.Context, reviews []review, checked []factory.CheckResult, delay int64, queueErr error) error {
	run := func(r *review) error {
		defer r.begun()
		r.result.QueuedMS = delay
		start := time.Now()
		defer func() { r.result.MS = time.Since(start).Milliseconds() }()
		if queueErr != nil {
			return x.wait(&r.result, "queue", queueErr)
		}
		return x.panel(ctx, r, checked)
	}
	if x.p.Driver.ReviewLimit() == 1 || len(reviews) < 2 {
		for i := range reviews {
			if err := run(&reviews[i]); err != nil {
				return err
			}
		}
		return nil
	}
	var after <-chan struct{}
	for i := range reviews {
		started := make(chan struct{})
		var once sync.Once
		reviews[i].after, reviews[i].started = after, func() { once.Do(func() { close(started) }) }
		after = started
	}
	errs := make([]error, len(reviews))
	var wg sync.WaitGroup
	for i := range reviews {
		wg.Add(1)
		go func(r *review) {
			defer wg.Done()
			errs[i] = run(r)
		}(&reviews[i])
	}
	wg.Wait()
	return errors.Join(errs...)
}

// The pinned performer still counts on an interactive lease. Include every
// actual agent holder as well, even one that did not finish its lease.
func (x *suite) performers(flow kernel.Flow) (map[string]bool, error) {
	families := map[string]bool{}
	for _, e := range x.state.ItemEvents(x.item.ID) {
		if e.Subject != x.item.ID || e.Operation != factory.OpClaim {
			continue
		}
		if pinned := flow.Stations[e.Station].Agent; pinned != "" {
			families[x.p.Agents[pinned].Family] = true
		}
		var claim struct {
			For string `json:"for"`
		}
		switch {
		case json.Unmarshal([]byte(e.Evidence), &claim) == nil && claim.For != "":
			families[x.p.Agents[strings.TrimPrefix(claim.For, "agent:")].Family] = true
		case e.ActorKind == ledger.KindAgent:
			families[x.p.Agents[strings.TrimPrefix(e.Actor, "agent:")].Family] = true
		}
	}
	if len(families) == 0 || families[""] {
		return nil, errors.New("cannot establish every performer's family")
	}
	return families, nil
}

func (x *suite) prepare(name string, g kernel.Gate, flow kernel.Flow, st kernel.Station, families map[string]bool) (review, error) {
	g, roster := x.p.ReviewRoster(st, g)
	second := ""
	if g.Kind == "approval" && len(x.weakening) > 0 && g.Panel < factory.SecondApproval {
		// A gate removed, weakened or demoted needs a second approval by a
		// different reviewer, also of a family other than the performers'
		// (the roster below excludes those): the panel grows to two.
		g.Panel = factory.SecondApproval
		second = " (the weakening report has findings, so a second approval is required)"
	}
	if g.Skill == "" {
		g.Skill = st.Skill
	}
	r := review{def: g, timeout: 15 * time.Minute}
	var err error
	if g.Timeout != "" {
		if r.timeout, err = time.ParseDuration(g.Timeout); err != nil || r.timeout <= 0 {
			return r, fmt.Errorf("%s: invalid timeout", name)
		}
	}
	r.skillName = g.Skill
	if g.Skill == "" && g.Kind == "approval" {
		r.skillName = policy.DefaultApprovalSkillName
		if r.skill, err = x.p.ApprovalSkill(x.control); err != nil {
			return r, err
		}
	}
	if g.Skill != "" {
		if r.skill, err = x.p.Skill(x.control, g.Skill); err != nil {
			return r, err
		}
	}
	if r.skill != "" {
		if r.rubric, err = rubricIDs(r.skill); err != nil {
			return r, err
		}
		if g.Kind == "approval" {
			if r.risk, err = kernel.ParseSkillRisk(r.skill); err != nil {
				return r, fmt.Errorf("%s: skill %s: %w", name, r.skillName, err)
			}
		}
	}
	excluded := map[string]string{}
	// Each entry is followed in place by its declared backups, each legal
	// by the same rules (SPEC 12.2, 22.3 decision 4): a backup of a
	// performer's family is dropped as any entry is.
	entries, backupOf := x.p.RosterWithBackups(roster)
	r.backupOf = map[string]string{}
	seats := map[string]bool{}
	for _, agent := range entries {
		a := x.p.Agents[agent]
		prefix := ""
		if of := backupOf[agent]; of != "" {
			prefix = "backup of " + of + ": "
		}
		switch {
		case a.Family == "" || families[a.Family]:
			excluded[agent] = prefix + "performer or unknown family"
		case x.state.Authority[agent].Person:
			excluded[agent] = prefix + "person"
		case g.Kind == "approval" && !x.hasRole(agent, g.Role):
			excluded[agent] = prefix + "missing role " + g.Role
		case !slices.Contains(r.roster, agent):
			r.roster = append(r.roster, agent)
			if of := backupOf[agent]; of != "" {
				r.backupOf[agent] = of
			}
			seats[cmp.Or(backupOf[agent], agent)] = true
		}
	}
	// A backup fills its entry's seat, never another: a panel needs as
	// many entries with a legal agent.
	if len(seats) < max(1, g.Panel) {
		return r, fmt.Errorf("%s: roster %q cannot supply %d independent agents outside performer families with required role %q%s", name, g.Roster, max(1, g.Panel), g.Role, second)
	}
	if g.Combine != "" && g.Combine != "all" {
		return r, fmt.Errorf("%s: unsupported combine rule %q", name, g.Combine)
	}
	// Do not reuse votes recorded before isolated launch and verdict channels.
	b, _ := json.Marshal([]any{"cold-review-v2", name, g, r.skill, roster, x.p.Agents})
	roster = entries // the evidence lists the backups in their places
	p := x.presentation
	r.result = factory.CheckResult{Gate: name, Kind: g.Kind, GateDigest: factory.BlobDigest(b),
		Roster: g.Roster, Candidates: roster, Excluded: excluded,
		Mode: kernel.EffectiveMode(x.p.Mode, flow.Mode, st.Mode, g.Mode), Policy: p.Policy, Base: p.Base,
		Revision: p.Revision, Presented: p.Seq, Round: x.item.Rejections[x.item.Station] + 1}
	return r, nil
}

func (x *suite) hasRole(name, role string) bool {
	for _, actor := range []string{name, "agent:" + name} {
		if !x.state.Authority[actor].Person && kernel.Require(x.state.Authority, actor, role) == nil {
			return true
		}
	}
	return false
}

// waitsOn maps each agent the runner does not ask before a time, as seen
// from host, to that time (the latest wins in noteReset): an agent
// unavailable until a known reset, whether it was performing or judging
// (agent.unavailable, or an earlier judge.unavailable), and one whose probe
// found it still unavailable, until that cooling ends (SPEC 22.3 decision
// 5): the probe already tested it this period. A cooling with neither a
// reset nor a probe's record does not hold a reviewer back.
func waitsOn(s *factory.State, host string) map[string]string {
	out := map[string]string{}
	for _, e := range s.PinnedEvents(factory.OpUnavailable, factory.OpJudgeUnavailable) {
		u, ok := factory.UnavailableOf(e)
		if !ok || !factory.Cools(u.Cause) || u.Scope == factory.ScopeHost && u.Host != "" && u.Host != host {
			continue
		}
		until := u.Reset
		if until == "" && u.Role == factory.ProbeRole {
			until = u.Until
		}
		t, err := time.Parse(time.RFC3339, until)
		if err != nil {
			continue
		}
		if prev, err := time.Parse(time.RFC3339, out[u.Agent]); err != nil || t.After(prev) {
			out[u.Agent] = until
		}
	}
	return out
}

func mergeRecords(read, presented []factory.Record) []factory.Record {
	out := slices.Clone(read)
	for _, r := range presented {
		out = slices.DeleteFunc(out, func(x factory.Record) bool { return x.Name == r.Name })
		out = append(out, r)
	}
	return out
}
