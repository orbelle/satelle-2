package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

const showUsage = "usage: satelle show ITEM [--json]"

// showItem is what satelle show prints of one ledger item: its state and
// route, any hold, its gate results, the evidence blobs its events cite
// and, for a release candidate or a request, what only they carry.
type showItem struct {
	ID        string               `json:"id"`
	Kind      string               `json:"kind"`
	Title     string               `json:"title"`
	Member    string               `json:"member"`
	Workflow  string               `json:"workflow"`
	State     string               `json:"state"`
	Station   string               `json:"station"`
	Route     []string             `json:"route"`
	Category  string               `json:"category,omitempty"`
	Tags      []string             `json:"tags,omitempty"`
	Risk      string               `json:"risk,omitempty"`
	Criteria  []factory.Criterion  `json:"criteria,omitempty"`
	Revision  string               `json:"revision,omitempty"`
	Branch    string               `json:"branch,omitempty"`
	Pushed    string               `json:"pushed,omitempty"`
	Lease     *showLease           `json:"lease,omitempty"`
	Waiting   string               `json:"waiting,omitempty"`
	Pending   *frame.Pending       `json:"pending_apply,omitempty"`
	Hold      *showHold            `json:"hold"`
	Gates     []showGate           `json:"gates"`
	Evidence  []showEvidence       `json:"evidence"`
	CarriedBy string               `json:"carried_by,omitempty"`
	Candidate *showCandidate       `json:"candidate,omitempty"`
	Request   *showRequest         `json:"request,omitempty"`
	Assessed  []factory.Assessment `json:"assessments,omitempty"`
	Held      string               `json:"held,omitempty"`
	Digest    string               `json:"digest,omitempty"`
}

type showLease struct {
	Owner   string `json:"owner"`
	Epoch   uint64 `json:"epoch"`
	Until   string `json:"until"`
	Session string `json:"session,omitempty"`
	Live    bool   `json:"live"`
}

type showHold struct {
	Station    string `json:"station"`
	Obligation string `json:"obligation"`
	Reason     string `json:"reason"`
	Role       string `json:"role,omitempty"`
	Recovery   string `json:"recovery"`
	Evidence   string `json:"evidence,omitempty"`
}

type showGate struct {
	Seq      uint64            `json:"seq"`
	Station  string            `json:"station"`
	Gate     string            `json:"gate"`
	Kind     string            `json:"kind"`
	Mode     string            `json:"mode"`
	Result   string            `json:"result"`
	Revision string            `json:"revision,omitempty"`
	Cause    string            `json:"cause,omitempty"`
	Findings []factory.Finding `json:"findings"`
	Output   string            `json:"output,omitempty"`
}

// showEvidence is one blob digest an event of the item cites; Local says
// whether this machine holds the blob.
type showEvidence struct {
	Seq     uint64 `json:"seq"`
	Op      string `json:"op"`
	Station string `json:"station,omitempty"`
	Digest  string `json:"digest"`
	Local   bool   `json:"local"`
}

type showCandidate struct {
	Base      string            `json:"base,omitempty"`
	Revision  string            `json:"revision,omitempty"`
	Branch    string            `json:"branch,omitempty"`
	Stories   []showMember      `json:"stories"`
	Extracted []string          `json:"extracted"`
	Refs      map[string]string `json:"refs"`
	Passed    []showPass        `json:"passed"`
	Failed    string            `json:"failed,omitempty"`
	// Probes are the isolation probes recorded for the failed revision;
	// Probe is the one waiting for the gate slot now.
	Probes []factory.TrainProbe `json:"probes,omitempty"`
	Probe  *showProbe           `json:"probe,omitempty"`
	Land   showLand             `json:"land"`
}

// showProbe is the isolation probe a candidate waits on: the story it
// rebuilds without, when its wait began and how long it has waited and,
// once starved, who holds the gate slot.
type showProbe struct {
	Without string `json:"without"`
	Since   string `json:"since"`
	Waited  string `json:"waited"`
	Starved bool   `json:"starved,omitempty"`
	Holder  string `json:"holder,omitempty"`
}

type showMember struct {
	ID       string `json:"id"`
	Approved string `json:"approved"`
}

type showPass struct {
	Station  string `json:"station"`
	Revision string `json:"revision"`
	Policy   string `json:"policy"`
	// Current: the pass is of the candidate's revision under the applied
	// policy, so it still counts toward landing.
	Current bool `json:"current"`
}

// showLand is the candidate's land status: landed, failed (the last land
// attempt failed) or pending, with the land command's output blob and,
// when this machine holds it, its text.
type showLand struct {
	Status   string `json:"status"`
	Revision string `json:"revision,omitempty"`
	Seq      uint64 `json:"seq,omitempty"`
	Why      string `json:"why,omitempty"`
	Repaired bool   `json:"repaired,omitempty"`
	Output   string `json:"output,omitempty"`
	Text     string `json:"text,omitempty"`
}

type showRequest struct {
	Kind       string   `json:"kind"`
	Question   string   `json:"question"`
	Status     string   `json:"status"`
	Role       string   `json:"role,omitempty"`
	Item       string   `json:"item,omitempty"`
	Asker      string   `json:"asker,omitempty"`
	Options    []string `json:"options,omitempty"`
	Answer     string   `json:"answer,omitempty"`
	AnsweredBy string   `json:"answered_by,omitempty"`
}

// showCommand is satelle show ITEM [--json]: one item's full state from the
// ledger (a joined replica refreshes first), never a write.
func showCommand(args []string, g globals) error {
	var id string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json" || a == "-json":
			asJSON = true
		case strings.HasPrefix(a, "-") || id != "":
			return errors.New(showUsage)
		default:
			id = a
		}
	}
	if id == "" {
		return errors.New(showUsage)
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	r, err := openReader(dir)
	if err != nil {
		return err
	}
	s, err := r.Snapshot()
	if err != nil {
		return err
	}
	blobs := &factory.Factory{Dir: dir}
	v, err := buildShow(s, id, time.Now(), blobs.Blob)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(v)
	}
	writeShow(os.Stdout, v)
	return nil
}

var blobRef = regexp.MustCompile(`sha256:[0-9a-f]{64}`)

// buildShow folds item id of s. blob reads a blob this machine holds.
func buildShow(s *factory.State, id string, now time.Time, blob func(string) ([]byte, error)) (showItem, error) {
	it := s.Items[id]
	if it == nil {
		return showItem{}, fmt.Errorf("no item %q in the ledger (satelle status lists the items)", id)
	}
	if it.Stubbed() {
		st := it.Stub()
		return showItem{ID: st.ID, Kind: st.Kind, Title: st.Title, State: st.Finished, Station: st.Station, Route: []string{},
			Gates: []showGate{}, Evidence: []showEvidence{}, Held: "stub", Digest: it.HeldDigest()}, nil
	}
	local := func(sum string) bool {
		_, err := blob(sum)
		return err == nil
	}
	v := showItem{ID: it.ID, Kind: it.Kind, Title: cmp.Or(it.Fields["title"], it.Fields["intent"]),
		Member: cmp.Or(it.Member, it.Repo), Workflow: it.Workflow, Station: it.Station, Route: []string{},
		Category: it.Category, Tags: it.Tags, Risk: it.Risk, Criteria: it.Criteria, Revision: it.Revision,
		Gates: []showGate{}, Evidence: []showEvidence{}, CarriedBy: s.TrainCarrying()[it.ID]}
	if it.Done && it.Route != nil {
		v.Route = it.Route
	} else if flow, ok := s.Policy.Workflow(it.Workflow); ok {
		v.Route = factory.Route(flow)
	}
	if it.Git != nil {
		v.Branch, v.Pushed = it.Git.Branch, it.Git.Pushed
	}
	if l := it.Lease; l != nil {
		v.Lease = &showLease{Owner: l.Owner, Epoch: l.Epoch, Until: time.UnixMilli(l.Until).UTC().Format(time.RFC3339),
			Session: l.Session, Live: l.Until > now.UnixMilli()}
	}
	if w := it.CheckWait; w != nil && !it.Done && !it.Cancelled {
		v.Waiting = w.Cause
		if w.Gate != "" {
			v.Waiting = w.Gate + ": " + w.Cause
		}
		if w.Reset != "" {
			v.Waiting += " until " + w.Reset
		}
	}
	if h := it.Hold; h != nil {
		v.Hold = &showHold{Station: h.Station, Obligation: h.Obligation, Reason: frame.HoldReason(h), Role: h.Role,
			Recovery: factory.HoldRecovery(it), Evidence: h.Evidence}
	}
	v.State = showState(s, it, now)
	if it.Station != "" && !it.Done && !it.Cancelled {
		v.Pending = frame.PendingOf(s, now)
	}
	seen := map[string]bool{}
	for _, e := range s.ItemEvents(it.ID) {
		if e.Operation == factory.OpGateResult {
			var r factory.CheckResult
			if json.Unmarshal([]byte(e.Evidence), &r) == nil {
				findings := r.Findings
				if findings == nil {
					findings = []factory.Finding{}
				}
				v.Gates = append(v.Gates, showGate{Seq: e.Sequence, Station: e.Station, Gate: r.Gate, Kind: r.Kind,
					Mode: string(r.Mode), Result: r.Result, Revision: r.Revision, Cause: r.Cause, Findings: findings, Output: r.Output})
			}
		}
		for _, sum := range blobRef.FindAllString(e.Evidence, -1) {
			if !seen[sum] {
				seen[sum] = true
				v.Evidence = append(v.Evidence, showEvidence{Seq: e.Sequence, Op: e.Operation, Station: e.Station, Digest: sum, Local: local(sum)})
			}
		}
	}
	v.Assessed = s.Assessments(it.ID)
	if it.Train != nil {
		v.Candidate = showTrain(s, it, now, blob)
	}
	if a := it.Andon; a != nil {
		r := &showRequest{Kind: a.Kind, Question: a.Question, Status: a.Status, Role: a.Role, Item: a.Item,
			Asker: a.Asker, Answer: a.Answer, AnsweredBy: a.AnsweredBy}
		for _, o := range a.Options {
			r.Options = append(r.Options, o.ID)
		}
		v.Request = r
	}
	return v, nil
}

func showState(s *factory.State, it *factory.Item, now time.Time) string {
	_, presented := s.PresentedRevision(it.ID)
	switch {
	case it.Cancelled:
		return "cancelled"
	case it.Done:
		return "done"
	case it.Hold != nil && it.Hold.Obligation == factory.Parked:
		return "parked"
	case it.Hold != nil:
		return "held"
	case it.Train != nil && it.Train.Starved != nil:
		return "starved"
	case it.CheckWait != nil:
		return "waiting"
	case it.Lease != nil && it.Lease.Until > now.UnixMilli():
		return "running"
	case it.Station == "":
		return "unplaced"
	case presented:
		return "gates"
	}
	return "queued"
}

func showTrain(s *factory.State, it *factory.Item, now time.Time, blob func(string) ([]byte, error)) *showCandidate {
	t := it.Train
	c := &showCandidate{Base: t.Base, Revision: t.Revision, Branch: t.Branch, Stories: []showMember{},
		Extracted: append([]string{}, t.Extracted...), Refs: map[string]string{}, Passed: []showPass{}, Failed: t.Failed,
		Probes: t.ProbesOf()}
	if w := it.CheckWait; w != nil && t.Probing != "" && it.Hold == nil {
		c.Probe = &showProbe{Without: t.Probing, Since: w.Since.UTC().Format(time.RFC3339),
			Waited: now.Sub(w.Since).Round(time.Second).String()}
		if t.Starved != nil {
			c.Probe.Starved, c.Probe.Holder = true, t.Starved.Holder
		}
	}
	for _, id := range t.Stories {
		c.Stories = append(c.Stories, showMember{ID: id, Approved: t.Revisions[id]})
	}
	for ref, rev := range t.Refs {
		c.Refs[ref] = rev
	}
	policy := ""
	if s.Policy != nil {
		policy = s.Policy.Revision
	}
	for station, p := range t.Passed {
		c.Passed = append(c.Passed, showPass{Station: station, Revision: p.Revision, Policy: p.Policy,
			Current: t.PassedOn(station, policy)})
	}
	sort.Slice(c.Passed, func(i, j int) bool { return c.Passed[i].Station < c.Passed[j].Station })
	c.Land = showLand{Status: "pending"}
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
		c.Land = showLand{Status: "failed", Revision: step.Revision, Seq: e.Sequence, Why: step.Why,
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

// plain keeps ledger text out of terminal control sequences; multi keeps
// its line breaks (an output blob), otherwise it is one line.
func plain(s string, multi bool) string {
	return strings.Map(func(r rune) rune {
		if multi && (r == '\n' || r == '\t') {
			return r
		}
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
}

func writeShow(w io.Writer, v showItem) {
	p := func(format string, a ...any) {
		for i, x := range a {
			if s, ok := x.(string); ok {
				a[i] = plain(s, false)
			}
		}
		fmt.Fprintf(w, format, a...)
	}
	p("%s  %s  %s\n", v.ID, cmp.Or(v.Kind, "item"), v.Title)
	if v.Held == "stub" {
		p("state:     %s\n", v.State)
		p("station:   %s\n", cmp.Or(v.Station, "-"))
		p("digest:    %s\n", v.Digest)
		p("finished: held at the hub; run online for fields, gates and evidence\n")
		return
	}
	p("member:    %s\n", cmp.Or(v.Member, "-"))
	p("workflow:  %s\n", cmp.Or(v.Workflow, "-"))
	p("state:     %s\n", v.State)
	p("station:   %s\n", cmp.Or(v.Station, "-"))
	p("route:     %s\n", cmp.Or(strings.Join(v.Route, " -> "), "-"))
	if v.Category != "" || len(v.Tags) > 0 {
		p("labels:    %s %s\n", cmp.Or(v.Category, "-"), strings.Join(v.Tags, " "))
	}
	if v.Risk != "" {
		p("risk:      %s\n", v.Risk)
	}
	for _, line := range factory.AssessmentLines(v.Assessed) {
		p("%s\n", line)
	}
	for _, c := range v.Criteria {
		p("  %s %s\n", c.ID, c.Text)
	}
	if v.Revision != "" {
		p("revision:  %s\n", v.Revision)
	}
	if v.Branch != "" || v.Pushed != "" {
		p("branch:    %s at %s\n", cmp.Or(v.Branch, "-"), cmp.Or(v.Pushed, "-"))
	}
	if l := v.Lease; l != nil {
		live := "expired"
		if l.Live {
			live = "live"
		}
		p("lease:     %s epoch %d until %s (%s) %s\n", l.Owner, l.Epoch, l.Until, live, l.Session)
	}
	if v.Waiting != "" {
		p("waiting:   %s\n", v.Waiting)
	}
	if v.Pending != nil {
		for _, line := range v.Pending.Lines(100) {
			p("%s\n", line)
		}
	}
	if v.CarriedBy != "" {
		p("carried:   by candidate %s (satelle show %s)\n", v.CarriedBy, v.CarriedBy)
	}
	if h := v.Hold; h != nil {
		p("hold:      %s at %s\n", h.Obligation, cmp.Or(h.Station, "-"))
		if h.Reason != "" {
			p("  reason:   %s\n", h.Reason)
		}
		if h.Role != "" {
			p("  role:     %s\n", h.Role)
		}
		p("  recovery: %s\n", cmp.Or(h.Recovery, "-"))
	} else {
		p("hold:      none\n")
	}
	if r := v.Request; r != nil {
		p("request:   %s %s (%s)\n", r.Kind, r.Status, cmp.Or(r.Role, "-"))
		p("  question: %s\n", r.Question)
		if len(r.Options) > 0 {
			p("  options:  %s\n", strings.Join(r.Options, " | "))
		}
		if r.Item != "" || r.Asker != "" {
			p("  item:     %s asked by %s\n", cmp.Or(r.Item, "-"), cmp.Or(r.Asker, "-"))
		}
		if r.Answer != "" {
			p("  answer:   %s by %s\n", r.Answer, r.AnsweredBy)
		}
	}
	if c := v.Candidate; c != nil {
		p("candidate:\n")
		p("  base:      %s\n", cmp.Or(c.Base, "-"))
		p("  revision:  %s\n", cmp.Or(c.Revision, "-"))
		if c.Branch != "" {
			p("  ref:       %s\n", c.Branch)
		}
		p("  carries:\n")
		for _, m := range c.Stories {
			p("    %s approved %s\n", m.ID, cmp.Or(m.Approved, "-"))
		}
		if len(c.Stories) == 0 {
			p("    none\n")
		}
		if len(c.Extracted) > 0 {
			p("  extracted: %s\n", strings.Join(c.Extracted, " "))
		}
		if len(c.Refs) > 0 {
			p("  refs:\n")
			for _, ref := range slices.Sorted(maps.Keys(c.Refs)) {
				p("    %s %s\n", ref, c.Refs[ref])
			}
		}
		for _, ps := range c.Passed {
			current := "void"
			if ps.Current {
				current = "current"
			}
			p("  passed:    %s on %s under policy %s (%s)\n", ps.Station, ps.Revision, ps.Policy, current)
		}
		if c.Failed != "" {
			p("  failed:    %s\n", c.Failed)
		}
		for _, pr := range c.Probes {
			p("  probed:    without %s: %s %s\n", pr.Without, pr.Result, cmp.Or(pr.Revision, "-"))
		}
		if pr := c.Probe; pr != nil {
			p("  probe:     without %s waits for the gate slot since %s (%s)\n", pr.Without, pr.Since, pr.Waited)
			if pr.Starved {
				p("  starved:   past its gates' timeout; the slot is held by %s\n", pr.Holder)
			}
		}
		l := c.Land
		p("  land:      %s", l.Status)
		if l.Revision != "" {
			p(" %s", l.Revision)
		}
		if l.Seq != 0 {
			p(" (#%d)", l.Seq)
		}
		if l.Repaired {
			p(" repaired")
		}
		p("\n")
		if l.Why != "" {
			p("    why:    %s\n", l.Why)
		}
		if l.Output != "" {
			p("    output: %s\n", l.Output)
		}
		if l.Text != "" {
			for _, line := range strings.Split(strings.TrimRight(plain(l.Text, true), "\n"), "\n") {
				fmt.Fprintf(w, "      | %s\n", line)
			}
		}
	}
	p("gate results:\n")
	for _, g := range v.Gates {
		p("  #%d %s %s %s %s %s", g.Seq, g.Station, g.Gate, g.Kind, g.Mode, g.Result)
		if g.Revision != "" {
			p(" on %.12s", g.Revision)
		}
		if g.Cause != "" {
			p(" (%s)", g.Cause)
		}
		p("\n")
		for _, f := range g.Findings {
			p("    finding %s: %s\n", f.ID, f.Text)
		}
		if g.Output != "" {
			p("    output %s\n", g.Output)
		}
	}
	if len(v.Gates) == 0 {
		p("  none\n")
	}
	p("evidence:\n")
	for _, e := range v.Evidence {
		where := "not on this machine"
		if e.Local {
			where = "local"
		}
		p("  #%d %s %s (%s)\n", e.Seq, e.Op, e.Digest, where)
	}
	if len(v.Evidence) == 0 {
		p("  none\n")
	}
}
