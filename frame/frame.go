// Package frame is the monitor model (SPEC 16, appendix A.7): the one view
// that satelle status --json prints and satelle tui will render.
package frame

import (
	"sort"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

type Frame struct {
	Factory string `json:"factory"`
	Policy  string `json:"policy"`
	Mode    string `json:"mode"`
	Hub     Hub    `json:"hub"`
	At      string `json:"at"`
	View    string `json:"view"`
	// Ledger is not in A.7; it lets a reader check which head it saw.
	Ledger    Ledger     `json:"ledger"`
	Stories   []Story    `json:"stories"`
	Approvals []Approval `json:"approvals"`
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
}

type Who struct {
	Agent   string `json:"agent"`
	Host    string `json:"host"`
	Session string `json:"session"`
}

// Approval is a forwarded request; none exist before the Andon stage.
type Approval struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Item     string   `json:"item"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
}

// Settings come from the repository (satelle.toml), not the ledger.
type Settings struct {
	Factory, Mode, Policy string
	Now                   time.Time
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
		Stories: []Story{}, Approvals: []Approval{},
	}
	claims := map[string]factory.Event{}
	refusals := map[string]int{}
	for _, e := range s.Events {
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
			reason := w.Gate + ": " + w.Cause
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
	return f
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
	st := Story{ID: it.ID, Member: it.Member, Title: it.Fields["title"], Station: it.Station, Route: []string{}, State: "queued"}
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
		switch {
		case it.Cancelled:
			st.State = "cancelled"
		case it.Hold != nil:
			st.State = "held"
		case it.Lease != nil && it.Lease.Until > now.UnixMilli():
			st.State = "running"
		case declared && station.Next == "":
			st.State, st.Progress = "done", 1
		}
	}
	if it.Lease != nil && it.Lease.Until > now.UnixMilli() {
		c := claims[it.ID]
		st.Who = &Who{Agent: it.Lease.Owner, Host: c.Host, Session: c.Session}
		if it.Lease.Session != "" { // the harness session bound to the lease (SPEC 8.2)
			st.Who.Session = it.Lease.Session
		}
	}
	return st
}
