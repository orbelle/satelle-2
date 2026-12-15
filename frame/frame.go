// Package frame is the monitor model (SPEC 16, appendix A.7): the one view
// that satelle status --json prints and satelle tui renders.
package frame

import (
	"encoding/json"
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
	Policy      string      `json:"policy"`
	Mode        string      `json:"mode"`
	Hub         Hub         `json:"hub"`
	At          string      `json:"at"`
	View        string      `json:"view"`
	Ledger      Ledger      `json:"ledger"`
	Stories     []Story     `json:"stories"`
	Candidates  []Candidate `json:"candidates"`
	Approvals   []Approval  `json:"approvals"`
	NoWorkflows bool        `json:"no_workflows,omitempty"`
	Sessions    []string    `json:"sessions,omitempty"`
}

type Hub struct {
	OK    bool  `json:"ok"`
	AgeMS int64 `json:"age_ms"`
}

type Ledger struct {
	Schema int    `json:"schema"`
	HubID  string `json:"hub_id"`
	Seq    uint64 `json:"seq"`
	Head   string `json:"head"`
}

type Story struct {
	ID          string   `json:"id"`
	Member      string   `json:"member"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	Station     string   `json:"station"`
	Round       int      `json:"round"`
	Route       []string `json:"route"`
	Progress    float64  `json:"progress"`
	Who         *Who     `json:"who"`
	Waiting     *string  `json:"waiting"`
	WouldRefuse int      `json:"would_refuse"`
	// Tags, Category and Criteria (the number of acceptance criteria, AC1
	// to AC<n>) come from the story file and its kind's shape.
	Tags       []string `json:"tags"`
	Category   string   `json:"category"`
	Criteria   int      `json:"criteria"`
	Obligation string   `json:"obligation,omitempty"`
	Candidate  string   `json:"candidate,omitempty"` // the unfinished candidate carrying it
	Events     []Event  `json:"events,omitempty"`
}

// Candidate is one unfinished release candidate (an item of a train
// workflow): the stories it carries, its revision and, when held, why.
type Candidate struct {
	ID       string   `json:"id"`
	Member   string   `json:"member"`
	Workflow string   `json:"workflow"`
	Station  string   `json:"station"`
	State    string   `json:"state"`
	Stories  []string `json:"stories"`
	Base     string   `json:"base,omitempty"`
	Revision string   `json:"revision,omitempty"`
	Holder   string   `json:"holder,omitempty"`
	Waiting  string   `json:"waiting,omitempty"`
	// Obligation and Reason are a held candidate's hold cause and the why
	// its hold evidence gives.
	Obligation string `json:"obligation,omitempty"`
	Reason     string `json:"reason,omitempty"`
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
	seq, head := ledger.Head(s.Events)
	f := Frame{
		Factory: set.Factory, Policy: set.Policy, Mode: set.Mode,
		Hub: Hub{OK: true}, At: set.Now.UTC().Format(time.RFC3339), View: "all",
		Ledger:  Ledger{Schema: s.Schema, HubID: s.HubID, Seq: seq, Head: head},
		Stories: []Story{}, Candidates: []Candidate{}, Approvals: []Approval{},
		NoWorkflows: s.Blank && (s.Policy == nil || len(s.Policy.Workflows) == 0),
	}
	claims := map[string]factory.Event{}
	refusals := map[string]int{}
	mine := map[string]bool{}
	for _, e := range s.Events {
		if e.Operation == factory.OpSessionSeen && f.NoWorkflows {
			f.Sessions = append(f.Sessions, e.Session)
		}
		if set.Mine != "" && e.Actor == set.Mine && (e.Operation == "story.new" || e.Operation == "submit") {
			mine[e.Subject] = true
		}
		if e.Operation == factory.OpWouldRefuse {
			refusals[e.Subject]++
		}
		if e.Operation == "claim" {
			claims[e.Subject] = e
		}
	}
	for _, it := range s.Stories() {
		row := story(s, it, claims, set.Now)
		row.WouldRefuse = refusals[it.ID]
		row.Round = it.Rejections[it.Station]
		if w := it.CheckWait; w != nil && !it.Done && !it.Cancelled {
			reason := w.Cause
			if w.Gate != "" { // a gate's wait; a driver wait names no gate
				reason = w.Gate + ": " + w.Cause
			}
			if w.Reset != "" {
				reason += " until " + w.Reset
			}
			row.State, row.Waiting = "waiting", &reason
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
		f.Stories = append(f.Stories, story(s, s.Items[id], claims, set.Now))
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
	if set.Mine != "" {
		f.View = "mine"
		f.Stories = slices.DeleteFunc(f.Stories, func(st Story) bool { return !mine[st.ID] })
		f.Candidates = slices.DeleteFunc(f.Candidates, func(c Candidate) bool {
			return !slices.ContainsFunc(c.Stories, func(id string) bool { return mine[id] })
		})
		roles := s.Authority[set.Mine].Roles
		f.Approvals = slices.DeleteFunc(f.Approvals, func(a Approval) bool { return !slices.Contains(roles, a.Role) })
	}
	rows := make(map[string]*Story)
	for i := range f.Stories {
		row := &f.Stories[i]
		if row.State != "done" {
			rows[row.ID] = row
		}
	}
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if row := rows[e.Subject]; row != nil && len(row.Events) < 5 {
			row.Events = append(row.Events, summary(e))
		}
	}
	return f
}

// candidates lists the unfinished release candidates (items carrying a
// train), active or held, in the order they opened.
func candidates(s *factory.State, now time.Time) []Candidate {
	opened := map[string]uint64{}
	for _, e := range s.Events {
		if e.Operation == factory.OpTrainOpen {
			if _, ok := opened[e.Subject]; !ok {
				opened[e.Subject] = e.Sequence
			}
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
			Stories: append([]string{}, it.Train.Stories...), Base: it.Train.Base, Revision: it.Train.Revision}
		switch {
		case it.Hold != nil:
			c.State, c.Obligation, c.Reason = "held", it.Hold.Obligation, HoldReason(it.Hold)
		case it.Lease != nil && it.Lease.Until > now.UnixMilli():
			c.State, c.Holder = "running", it.Lease.Owner
		case it.CheckWait != nil:
			c.State, c.Waiting = "waiting", it.CheckWait.Cause
			if it.CheckWait.Gate != "" {
				c.Waiting = it.CheckWait.Gate + ": " + it.CheckWait.Cause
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
		it  *factory.Item
	}
	var rows []row
	seen := map[string]bool{}
	for _, e := range s.Events {
		if e.Operation != "request.new" || seen[e.Subject] {
			continue
		}
		seen[e.Subject] = true
		it := s.Items[e.Subject]
		if it == nil || it.Kind != "request" || it.Andon == nil || it.Done || it.Cancelled || it.Andon.Status != "forwarded" {
			continue
		}
		rows = append(rows, row{e.Sequence, it})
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
		row := Approval{ID: r.it.ID, Kind: a.Kind, Item: a.Item, Question: a.Question, Role: a.Role}
		for _, o := range a.Options {
			row.Options = append(row.Options, o.ID)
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

func story(s *factory.State, it *factory.Item, claims map[string]factory.Event, now time.Time) Story {
	st := Story{ID: it.ID, Member: it.Member, Title: it.Fields["title"], Station: it.Station, Route: []string{}, State: "queued",
		Tags: append([]string{}, it.Tags...), Category: it.Category, Criteria: len(it.Criteria)}
	if it.Kind != "" { // kernel item: unplaced, placed on an applied workflow, or done
		switch flow, ok := s.Policy.Workflow(it.Workflow); {
		case it.Done: // its route as it finished, never a later version's
			st.State, st.Progress = "done", 1
			if it.Route != nil {
				st.Route = it.Route
			}
			// A done story is at its route's final station, or at none: never
			// the last active station the ledger still holds.
			st.Station = ""
			if n := len(st.Route); n > 0 {
				st.Station = st.Route[n-1]
			}
		case ok && it.Station != "":
			st.Route, st.Progress = route(flow, it.Station)
			if _, presented := s.PresentedRevision(it.ID); presented {
				st.State = "gates" // satelle done presented; the station's gates decide
			} else if it.Lease != nil && it.Lease.Until > now.UnixMilli() {
				st.State = "running"
			}
		}
	}
	if it.Kind == "" { // v2 compiled substrate
		st.Member = it.Repo
		if st.Title == "" {
			st.Title = it.Fields["intent"]
		}
		flow := s.Config.Flow
		if s.Config.Substrate == factory.Workflows {
			flow = s.Config.Workflows[it.Repo]
		}
		st.Route, st.Progress = route(flow, it.Station)
		station, declared := flow.Stations[it.Station]
		if declared && station.Next == "" {
			st.State, st.Progress = "done", 1
		}
	}
	switch {
	case it.Cancelled:
		st.State = "cancelled"
	case it.Hold != nil:
		st.State, st.Obligation = "held", it.Hold.Obligation
	case it.Lease != nil && it.Lease.Until > now.UnixMilli():
		st.State = "running"
		c := claims[it.ID]
		st.Who = &Who{Host: c.Host, Session: c.Session}
		if c.ActorKind == ledger.KindPerson || c.ActorKind == "" && s.Authority[it.Lease.Owner].Person {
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
