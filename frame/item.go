package frame

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/v1x"
	"github.com/orbelle/satelle/v2/kernel"
)

var ErrNoItem = errors.New("no such item in the ledger")

type Item struct {
	ID            string                   `json:"id"`
	Kind          string                   `json:"kind"`
	Title         string                   `json:"title"`
	Member        string                   `json:"member"`
	Origin        string                   `json:"origin,omitempty"`
	Workflow      string                   `json:"workflow"`
	Version       int                      `json:"version,omitempty"`
	State         string                   `json:"state"`
	Station       string                   `json:"station"`
	Route         []string                 `json:"route"`
	Intent        string                   `json:"intent,omitempty"`
	Body          string                   `json:"body,omitempty"`
	Category      string                   `json:"category,omitempty"`
	Tags          []string                 `json:"tags,omitempty"`
	Service       string                   `json:"service"`
	FollowUpOf    *Parent                  `json:"follow_up_of,omitempty"`
	Superseding   string                   `json:"superseding"`
	SupersededBy  string                   `json:"superseded_by,omitempty"`
	Risk          string                   `json:"risk,omitempty"`
	Criteria      []factory.Criterion      `json:"criteria,omitempty"`
	Revision      string                   `json:"revision,omitempty"`
	Branch        string                   `json:"branch,omitempty"`
	Pushed        string                   `json:"pushed,omitempty"`
	Lease         *ItemLease               `json:"lease,omitempty"`
	Modes         []ItemMode               `json:"modes,omitempty"`
	Waiting       string                   `json:"waiting,omitempty"`
	Waits         []Wait                   `json:"waits,omitempty"`
	Pending       *Pending                 `json:"pending_apply,omitempty"`
	Hold          *ItemHold                `json:"hold"`
	Answers       []factory.Answer         `json:"answers,omitempty"`
	Gates         []ItemGate               `json:"gates"`
	Presentations []Presentation           `json:"presentations"`
	Transitions   []Transition             `json:"transitions"`
	Unpresented   []ItemGate               `json:"unpresented"`
	Requests      []ItemRequest            `json:"requests"`
	Evidence      []ItemEvidence           `json:"evidence"`
	CarriedBy     string                   `json:"carried_by,omitempty"`
	Candidate     *ItemCandidate           `json:"candidate,omitempty"`
	Request       *ItemRequest             `json:"request,omitempty"`
	Assessed      []factory.Assessment     `json:"assessments,omitempty"`
	Approvals     []factory.ApprovalRecord `json:"approvals,omitempty"`
	Held          string                   `json:"held,omitempty"`
	Digest        string                   `json:"digest,omitempty"`
	V1            *V1History               `json:"v1,omitempty"`
	Sessions      *factory.SessionUsage    `json:"sessions,omitempty"`
	StationTimes  []factory.StationSplit   `json:"station_times,omitempty"`
	Records       []factory.Record         `json:"records,omitempty"`
}

type V1History struct {
	Seq         uint64                     `json:"seq"`
	ID          string                     `json:"id"`
	Status      string                     `json:"status"`
	State       string                     `json:"state"`
	Unverified  bool                       `json:"unverified,omitempty"`
	History     string                     `json:"history"`
	Attachments []factory.ImportAttachment `json:"attachments"`
	Loaded      bool                       `json:"loaded"`
	Events      []V1Event                  `json:"events,omitempty"`
}

type V1Event struct {
	Seq     int64  `json:"seq,omitempty"`
	ID      string `json:"id"`
	At      string `json:"at"`
	Actor   string `json:"actor"`
	Kind    string `json:"kind"`
	Payload string `json:"payload,omitempty"`
	Hash    string `json:"hash"`
}

func v1Of(e factory.Event) *V1History {
	var p struct {
		V1ID        string                     `json:"v1_id"`
		Status      string                     `json:"v1_status"`
		State       string                     `json:"state"`
		Unverified  bool                       `json:"unverified"`
		History     string                     `json:"history"`
		Attachments []factory.ImportAttachment `json:"attachments"`
	}
	if json.Unmarshal([]byte(e.Evidence), &p) != nil {
		return nil
	}
	if p.Attachments == nil {
		p.Attachments = []factory.ImportAttachment{}
	}
	return &V1History{Seq: e.Sequence, ID: p.V1ID, Status: p.Status, State: p.State, Unverified: p.Unverified,
		History: p.History, Attachments: p.Attachments}
}

func (h *V1History) Load(data []byte) error {
	hist, err := v1x.ReadHistory(data)
	if err != nil {
		return err
	}
	h.Events = make([]V1Event, 0, len(hist.Events))
	for _, e := range hist.Events {
		h.Events = append(h.Events, V1Event{Seq: e.Seq, ID: e.ID, At: e.At.UTC().Format(time.RFC3339), Actor: e.Actor,
			Kind: e.Kind, Payload: string(e.Payload), Hash: e.Hash})
	}
	h.Loaded = true
	return nil
}

type ItemMode struct {
	Seq     uint64 `json:"seq"`
	Epoch   uint64 `json:"epoch"`
	Session string `json:"session"`
	kernel.ModeChange
}

func (m ItemMode) Line() string {
	return fmt.Sprintf("session %s (epoch %d): %s", m.Session, m.Epoch, m.ModeChange.Line())
}

type ItemLease struct {
	Owner   string `json:"owner"`
	Epoch   uint64 `json:"epoch"`
	Until   string `json:"until"`
	Session string `json:"session,omitempty"`
	Live    bool   `json:"live"`
}

type ItemHold struct {
	Station    string `json:"station"`
	Obligation string `json:"obligation"`
	Reason     string `json:"reason"`
	Role       string `json:"role,omitempty"`
	Recovery   string `json:"recovery"`
	Evidence   string `json:"evidence,omitempty"`
}

type Wait struct {
	Seq      uint64   `json:"seq,omitempty"`
	Gate     string   `json:"gate,omitempty"`
	Cause    string   `json:"cause"`
	Reset    string   `json:"reset,omitempty"`
	Since    string   `json:"since,omitempty"`
	Current  bool     `json:"current,omitempty"`
	WaitsFor []string `json:"waits_for,omitempty"`
}

type JudgeDigests struct {
	Agent    string            `json:"agent,omitempty"`
	Family   string            `json:"family,omitempty"`
	Result   string            `json:"result,omitempty"`
	Findings []factory.Finding `json:"findings,omitempty"`
	Prompt   string            `json:"prompt"`
	Context  string            `json:"context"`
	Output   string            `json:"output,omitempty"`
}

type Transition struct {
	Seq     uint64 `json:"seq"`
	Op      string `json:"op"`
	Station string `json:"station"`
	At      string `json:"at"`
	By      string `json:"by"`
}

type ItemGate struct {
	Seq       uint64            `json:"seq"`
	Station   string            `json:"station"`
	Gate      string            `json:"gate"`
	Kind      string            `json:"kind"`
	Mode      string            `json:"mode"`
	Result    string            `json:"result"`
	Revision  string            `json:"revision,omitempty"`
	Base      string            `json:"base,omitempty"`
	Round     int               `json:"round,omitempty"`
	Presented uint64            `json:"presented,omitempty"`
	Cause     string            `json:"cause,omitempty"`
	Reset     string            `json:"reset,omitempty"`
	Findings  []factory.Finding `json:"findings"`
	QueuedMS  int64             `json:"queued_ms"`
	MS        int64             `json:"ms"`
	Judges    []JudgeDigests    `json:"judges,omitempty"`
	Output    string            `json:"output,omitempty"`
}

type Presentation struct {
	Seq      uint64     `json:"seq"`
	At       string     `json:"at,omitempty"`
	Station  string     `json:"station"`
	Revision string     `json:"revision"`
	Base     string     `json:"base"`
	Round    int        `json:"round"`
	By       string     `json:"by,omitempty"`
	Gates    []ItemGate `json:"gates"`
}

type ItemEvidence struct {
	Seq     uint64 `json:"seq"`
	Op      string `json:"op"`
	Station string `json:"station,omitempty"`
	Gate    string `json:"gate,omitempty"`
	Field   string `json:"field"`
	Digest  string `json:"digest"`
	Local   bool   `json:"local"`
}

type ItemCandidate struct {
	Base      string               `json:"base,omitempty"`
	Revision  string               `json:"revision,omitempty"`
	Branch    string               `json:"branch,omitempty"`
	Stories   []ItemMember         `json:"stories"`
	Extracted []string             `json:"extracted"`
	Refs      map[string]string    `json:"refs"`
	Passed    []ItemPass           `json:"passed"`
	Failed    string               `json:"failed,omitempty"`
	Probes    []factory.TrainProbe `json:"probes,omitempty"`
	Probe     *ItemProbe           `json:"probe,omitempty"`
	Land      ItemLand             `json:"land"`
	Abandoned string               `json:"abandoned,omitempty"`
	Emptied   string               `json:"emptied,omitempty"`
}

type ItemProbe struct {
	Without string `json:"without,omitempty"`
	Alone   string `json:"alone,omitempty"`
	Since   string `json:"since"`
	Waited  string `json:"waited"`
	Starved bool   `json:"starved,omitempty"`
	Holder  string `json:"holder,omitempty"`
}

type ItemMember struct {
	ID       string `json:"id"`
	Approved string `json:"approved"`
}

type ItemPass struct {
	Station  string `json:"station"`
	Revision string `json:"revision"`
	Policy   string `json:"policy"`
	Current  bool   `json:"current"`
}

type ItemLand struct {
	Status   string `json:"status"`
	Revision string `json:"revision,omitempty"`
	Seq      uint64 `json:"seq,omitempty"`
	Why      string `json:"why,omitempty"`
	Repaired bool   `json:"repaired,omitempty"`
	Output   string `json:"output,omitempty"`
	Text     string `json:"text,omitempty"`
}

type ItemOption struct {
	ID          string `json:"id"`
	Label       string `json:"label,omitempty"`
	Consequence string `json:"consequence,omitempty"`
}

type ItemRequest struct {
	ID         string       `json:"id,omitempty"`
	Kind       string       `json:"kind"`
	Question   string       `json:"question"`
	Status     string       `json:"status"`
	Role       string       `json:"role,omitempty"`
	Item       string       `json:"item,omitempty"`
	Asker      string       `json:"asker,omitempty"`
	Options    []string     `json:"options,omitempty"`
	Choices    []ItemOption `json:"choices,omitempty"`
	Verdict    string       `json:"verdict,omitempty"`
	Screener   string       `json:"screener,omitempty"`
	Unscreened bool         `json:"unscreened,omitempty"`
	Answer     string       `json:"answer,omitempty"`
	AnsweredBy string       `json:"answered_by,omitempty"`
}

func ItemOf(s *factory.State, id string, now time.Time, blob func(string) ([]byte, error)) (Item, error) {
	it := s.Items[id]
	if it == nil {
		return Item{}, fmt.Errorf("%w: no item %q in the ledger (satelle status lists the items)", ErrNoItem, id)
	}
	if it.Stubbed() {
		st := it.Stub()
		return Item{ID: st.ID, Kind: st.Kind, Title: st.Title, State: st.Finished, Station: st.Station, Route: []string{},
			Gates: []ItemGate{}, Presentations: []Presentation{}, Transitions: []Transition{}, Unpresented: []ItemGate{}, Requests: []ItemRequest{},
			Evidence: []ItemEvidence{}, Held: "stub", Digest: it.HeldDigest()}, nil
	}
	if blob == nil {
		blob = func(string) ([]byte, error) { return nil, errors.New("no blobs") }
	}
	local := func(sum string) bool {
		_, err := blob(sum)
		return err == nil
	}
	v := Item{ID: it.ID, Kind: it.Kind, Title: cmp.Or(it.Fields["title"], it.Fields["intent"]),
		Member: cmp.Or(it.Member, it.Repo), Workflow: it.Workflow, Station: it.Station, Route: []string{},
		Intent: cmp.Or(it.Fields["intent"], it.Fields["description"]), Body: it.Fields["body"], Category: it.Category, Tags: it.Tags, Service: kernel.ServiceOf(it.Tags), Risk: it.Risk, Criteria: it.Criteria,
		Revision: it.Revision, Gates: []ItemGate{}, Presentations: []Presentation{}, Transitions: []Transition{}, Unpresented: []ItemGate{}, Requests: []ItemRequest{},
		Evidence: []ItemEvidence{}, CarriedBy: s.TrainCarrying()[it.ID], FollowUpOf: ParentOf(s, it, now),
		Superseding: s.Superseding(it.ID), SupersededBy: s.SupersededBy(it.ID), Sessions: s.SessionUsage(it.ID, now), Records: s.Records(it.ID),
		StationTimes: s.StationSplits(it.ID, now), Answers: s.Answers(it.ID)}
	if s.Policy != nil {
		v.Origin = s.Policy.Origins[v.Member]
	}
	flow, placed := s.Policy.Workflow(it.Workflow)
	if placed {
		v.Version = flow.Version
	}
	if it.Done && it.Route != nil {
		v.Route = it.Route
	} else if placed {
		v.Route = factory.Route(flow)
	}
	if it.Git != nil {
		v.Branch, v.Pushed = it.Git.Branch, it.Git.Pushed
	}
	if l := it.Lease; l != nil {
		v.Lease = &ItemLease{Owner: l.Owner, Epoch: l.Epoch, Until: time.UnixMilli(l.Until).UTC().Format(time.RFC3339),
			Session: l.Session, Live: l.Until > now.UnixMilli()}
	}
	if w := s.DependencyWait(it); w != nil && !it.Done && !it.Cancelled {
		v.Waiting = w.Reason()
		since := ""
		if !w.Since.IsZero() {
			since = w.Since.UTC().Format(time.RFC3339)
		}
		v.Waits = append(v.Waits, Wait{Gate: w.Gate, Cause: w.Cause, Reset: w.Reset, Since: since, Current: true, WaitsFor: slices.Clone(w.WaitsFor)})
	}
	if h := it.Hold; h != nil {
		v.Hold = &ItemHold{Station: h.Station, Obligation: h.Obligation, Reason: HoldReason(h), Role: h.Role,
			Recovery: factory.HoldRecovery(it), Evidence: h.Evidence}
	}
	v.State = StateOf(s, it, now)
	if it.Station != "" && !it.Done && !it.Cancelled {
		v.Pending = PendingOf(s, now)
	}
	seen := map[string]bool{}
	rounds := map[string]int{}
	for _, e := range s.ItemEvents(it.ID) {
		switch e.Operation {
		case factory.OpStoryImport:
			if v.V1 = v1Of(e); v.V1 != nil {
				if data, err := blob(v.V1.History); err == nil {
					_ = v.V1.Load(data)
				}
			}
		case "item.place", factory.OpAdvance, factory.OpReturn:
			v.Transitions = append(v.Transitions, Transition{Seq: e.Sequence, Op: e.Operation, Station: e.Station, At: e.At, By: e.Actor})
		case factory.OpLaunch:
			var l struct {
				Session string
				Mode    *kernel.ModeChange
			}
			if json.Unmarshal([]byte(e.Evidence), &l) == nil && l.Mode != nil {
				v.Modes = append(v.Modes, ItemMode{Seq: e.Sequence, Epoch: e.Epoch, Session: l.Session, ModeChange: *l.Mode})
			}
		case factory.OpPresent:
			var p struct {
				Revision, Base string
			}
			_ = json.Unmarshal([]byte(e.Evidence), &p)
			rounds[e.Station]++
			v.Presentations = append(v.Presentations, Presentation{Seq: e.Sequence, At: e.At, Station: e.Station,
				Revision: p.Revision, Base: p.Base, Round: rounds[e.Station], By: e.Actor, Gates: []ItemGate{}})
		case factory.OpGateResult:
			var r factory.CheckResult
			if json.Unmarshal([]byte(e.Evidence), &r) == nil {
				g := gateOf(e, r)
				v.Gates = append(v.Gates, g)
				if r.Result == "wait" {
					v.Waits = append(v.Waits, Wait{Seq: e.Sequence, Gate: r.Gate, Cause: r.Cause, Reset: r.Reset, Since: e.At})
				}
				if p := presentationOf(v.Presentations, g); p != nil {
					p.Gates = append(p.Gates, g)
				} else {
					v.Unpresented = append(v.Unpresented, g)
				}
			}
		}
		for _, c := range Cited(e) {
			if !seen[c.Digest] {
				seen[c.Digest] = true
				v.Evidence = append(v.Evidence, ItemEvidence{Seq: e.Sequence, Op: e.Operation, Station: e.Station, Gate: c.Gate,
					Field: c.Field, Digest: c.Digest, Local: local(c.Digest)})
			}
		}
	}
	v.Requests = RequestsOn(s, it.ID)
	v.Assessed = s.Assessments(it.ID)
	v.Approvals = s.Approvals(it.ID)
	if it.Train != nil {
		v.Candidate = candidateOf(s, it, now, blob)
	}
	if a := it.Andon; a != nil {
		r := requestOf(it.ID, a)
		r.ID = ""
		v.Request = &r
	}
	return v, nil
}

func gateOf(e factory.Event, r factory.CheckResult) ItemGate {
	findings := r.Findings
	if findings == nil {
		findings = []factory.Finding{}
	}
	g := ItemGate{Seq: e.Sequence, Station: e.Station, Gate: r.Gate, Kind: r.Kind, Mode: string(r.Mode), Result: r.Result,
		Revision: r.Revision, Base: r.Base, Round: r.Round, Presented: r.Presented, Cause: r.Cause, Reset: r.Reset,
		Findings: findings, QueuedMS: r.QueuedMS, MS: r.MS, Output: r.Output}
	for _, a := range r.Reviews {
		g.Judges = append(g.Judges, JudgeDigests{Agent: a.Agent, Family: a.Family, Result: a.Result, Findings: a.Findings,
			Prompt: a.Prompt, Context: a.Context, Output: a.Output})
	}
	return g
}

func presentationOf(ps []Presentation, g ItemGate) *Presentation {
	for i := len(ps) - 1; i >= 0; i-- {
		p := &ps[i]
		if g.Presented != 0 {
			if p.Seq == g.Presented {
				return p
			}
			continue
		}
		if p.Station == g.Station && p.Seq < g.Seq {
			return p
		}
	}
	return nil
}

func RequestsOn(s *factory.State, id string) []ItemRequest {
	out := []ItemRequest{}
	for _, rid := range sortedIDs(s.Items) {
		r := s.Items[rid]
		if r.Andon != nil && r.Andon.Item == id {
			out = append(out, requestOf(rid, r.Andon))
		}
	}
	return out
}

func sortedIDs(items map[string]*factory.Item) []string {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func requestOf(id string, a *factory.Andon) ItemRequest {
	r := ItemRequest{ID: id, Kind: a.Kind, Question: a.Question, Status: a.Status, Role: a.Role, Item: a.Item,
		Asker: a.Asker, Verdict: a.Verdict, Screener: a.Screener, Unscreened: a.Unscreened, Answer: a.Answer,
		AnsweredBy: a.AnsweredBy}
	for _, o := range a.Options {
		r.Options = append(r.Options, o.ID)
		r.Choices = append(r.Choices, ItemOption{ID: o.ID, Label: o.Label, Consequence: o.Consequence})
	}
	return r
}

func candidateOf(s *factory.State, it *factory.Item, now time.Time, blob func(string) ([]byte, error)) *ItemCandidate {
	t := it.Train
	c := &ItemCandidate{Base: t.Base, Revision: t.Revision, Branch: t.Branch, Stories: []ItemMember{},
		Extracted: append([]string{}, t.Extracted...), Refs: map[string]string{}, Passed: []ItemPass{}, Failed: t.Failed,
		Probes: t.ProbesOf(), Abandoned: t.Abandoned, Emptied: t.Emptied}
	if w := it.CheckWait; w != nil && t.Probing != "" && it.Hold == nil {
		c.Probe = &ItemProbe{Without: t.Probing, Since: w.Since.UTC().Format(time.RFC3339),
			Waited: now.Sub(w.Since).Round(time.Second).String()}
		if t.ProbingAlone {
			c.Probe.Without, c.Probe.Alone = "", t.Probing
		}
		if t.Starved != nil {
			c.Probe.Starved, c.Probe.Holder = true, t.Starved.Holder
		}
	}
	for _, id := range t.Stories {
		c.Stories = append(c.Stories, ItemMember{ID: id, Approved: t.Revisions[id]})
	}
	for ref, rev := range t.Refs {
		c.Refs[ref] = rev
	}
	policy := ""
	if s.Policy != nil {
		policy = s.Policy.Revision
	}
	for station, p := range t.Passed {
		c.Passed = append(c.Passed, ItemPass{Station: station, Revision: p.Revision, Policy: p.Policy,
			Current: t.PassedOn(station, policy)})
	}
	sort.Slice(c.Passed, func(i, j int) bool { return c.Passed[i].Station < c.Passed[j].Station })
	c.Land = ItemLand{Status: "pending"}
	events := s.ItemEvents(it.ID)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Operation != factory.OpTrainStep {
			continue
		}
		var step struct {
			Step, Cause, Why, Evidence, Revision string
			Repaired                             bool
		}
		if json.Unmarshal([]byte(e.Evidence), &step) != nil {
			continue
		}
		if step.Step != factory.StepLanded && !(step.Step == factory.StepFailed && step.Cause == "land") {
			continue
		}
		c.Land = ItemLand{Status: "failed", Revision: step.Revision, Seq: e.Sequence, Why: step.Why,
			Repaired: step.Repaired, Output: step.Evidence}
		if step.Step == factory.StepLanded {
			c.Land.Status = "landed"
		}
		if step.Evidence != "" {
			if data, err := blob(step.Evidence); err == nil {
				c.Land.Text = string(data)
			}
		}
		break
	}
	if t.Landed != "" {
		c.Land.Status, c.Land.Revision = "landed", t.Landed
	}
	return c
}
