package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	OpImprovementDue      = "improvement.due"
	OpImprovementFinding  = "improvement.finding"
	OpImprovementFailed   = "improvement.failed"
	OpImprovementWait     = "improvement.wait"
	OpImprovementRaised   = "improvement.raised"
	OpImprovementDropped  = "improvement.dropped"
	OpImprovementMerged   = "improvement.merged"
	OpImprovementDeferred = "improvement.deferred"
)

const OriginImprovement = "improvement"

const (
	ImprovementNone     = "none"
	ImprovementRaised   = "raised"
	ImprovementDropped  = "dropped"
	ImprovementMerged   = "merged"
	ImprovementDeferred = "deferred"
	ImprovementFailed   = "failed"
)

type Cost struct {
	Workflow  string   `json:"workflow"`
	Station   string   `json:"station"`
	Gate      string   `json:"gate,omitempty"`
	Findings  []string `json:"findings,omitempty"`
	Source    string   `json:"source,omitempty"`
	Cause     string   `json:"cause,omitempty"`
	Signature string   `json:"signature,omitempty"`
	Events    []uint64 `json:"events,omitempty"`
}

func (c Cost) Sign() (string, error) {
	if strings.TrimSpace(c.Workflow) == "" || strings.TrimSpace(c.Station) == "" {
		return "", errors.New("a signature names its workflow and station")
	}
	if c.Source == "" {
		if strings.TrimSpace(c.Gate) == "" {
			return "", errors.New("a signature names a gate with its finding IDs, or a source (wait, hold, ...) with its cause")
		}
		sig, ok := faultSignature(c.Workflow, c.Station, c.Gate, classifiedFindings(c.Findings))
		if !ok {
			return "", fmt.Errorf("gate %s: a gate signature names at least one classified finding ID", c.Gate)
		}
		return sig, nil
	}
	if strings.TrimSpace(c.Gate) == "" && strings.TrimSpace(c.Cause) == "" {
		return "", fmt.Errorf("source %s: a signature names its gate or its cause", c.Source)
	}
	sum := sha256.Sum256([]byte(c.Workflow + "\x00" + c.Station + "\x00" + c.Source + "\x00" + c.Gate + "\x00" + c.Cause))
	return hex.EncodeToString(sum[:]), nil
}

func (c Cost) Describe() string {
	where := c.Workflow + "/" + c.Station
	if c.Source == "" {
		return fmt.Sprintf("%s gate %s findings %s", where, c.Gate, strings.Join(classifiedFindings(c.Findings), ", "))
	}
	what := c.Source
	if c.Gate != "" {
		what += " at gate " + c.Gate
	}
	if c.Cause != "" {
		what += " (" + c.Cause + ")"
	}
	return where + " " + what
}

type ImprovementProposal struct {
	Title    string   `json:"title"`
	Change   string   `json:"change"`
	Cost     Cost     `json:"signature"`
	Evidence []uint64 `json:"evidence"`
}

type ImprovementReply struct {
	Change   bool                 `json:"change"`
	Proposal *ImprovementProposal `json:"proposal,omitempty"`
}

func ParseImprovementReply(raw []byte) (ImprovementReply, error) {
	start, end := bytes.IndexByte(raw, '{'), bytes.LastIndexByte(raw, '}')
	if start < 0 || end < start {
		return ImprovementReply{}, errors.New("the reply holds no JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw[start : end+1]))
	dec.DisallowUnknownFields()
	var r ImprovementReply
	if err := dec.Decode(&r); err != nil {
		return ImprovementReply{}, fmt.Errorf("the reply is not an improvement finding: %w", err)
	}
	switch {
	case !r.Change && r.Proposal != nil:
		return ImprovementReply{}, errors.New("the reply says nothing to change and carries a proposal")
	case r.Change && r.Proposal == nil:
		return ImprovementReply{}, errors.New("the reply proposes a change and carries no proposal")
	}
	return r, nil
}

type ImprovementReport struct {
	Agent  string           `json:"agent"`
	Family string           `json:"family,omitempty"`
	Output string           `json:"output,omitempty"`
	Reply  ImprovementReply `json:"reply"`
}

type ImprovementOutcome struct {
	Outcome   string `json:"outcome"`
	Signature string `json:"signature,omitempty"`
	Story     string `json:"story,omitempty"`
	Count     int    `json:"count,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type ImprovementFailure struct {
	Agent  string `json:"agent"`
	Family string `json:"family,omitempty"`
	Cause  string `json:"cause"`
	Reason string `json:"reason,omitempty"`
	Output string `json:"output,omitempty"`
}

func (s *State) storyDone(it *Item) {
	if it.Kind != StoryKind || !it.Done || s.Policy == nil || s.Policy.Kaizen == nil || s.Policy.Kaizen.Skill == "" {
		return
	}
	k := s.Policy.Kaizen
	s.record("satelle", OpImprovementDue, it.ID, it.Station, mustJSON(map[string]string{
		"skill": k.Skill, "roster": k.Roster, "policy": s.Policy.Revision}))
}

func (s *State) ImprovementsDue() []string {
	due := map[string]bool{}
	var order []string
	for _, r := range s.IndexByOperation(OpImprovementDue, OpImprovementFinding, OpImprovementFailed) {
		switch r.Operation {
		case OpImprovementDue:
			if !due[r.Item] {
				order = append(order, r.Item)
			}
			due[r.Item] = true
		default:
			due[r.Item] = false
		}
	}
	var out []string
	for _, id := range order {
		if due[id] && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// ImprovementWaitsSince counts id's improvement.wait events at or after
// since: each is a review of the story that could not start or did not
// finish. It reads the index only, so a replica holding the story as its
// stub counts them too.
func (s *State) ImprovementWaitsSince(id string, since time.Time) int {
	n := 0
	for _, r := range s.IndexByOperation(OpImprovementWait) {
		if r.Item != id {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, r.At); err == nil && !at.Before(since) {
			n++
		}
	}
	return n
}

func (s *State) improvementDue(id string) bool {
	return slices.Contains(s.ImprovementsDue(), id)
}

type RecordEvent struct {
	Seq       uint64          `json:"seq"`
	At        string          `json:"at"`
	Operation string          `json:"operation"`
	Station   string          `json:"station,omitempty"`
	Actor     string          `json:"actor"`
	ActorKind string          `json:"actor_kind,omitempty"`
	Evidence  json.RawMessage `json:"evidence,omitempty"`
}

type StationTime struct {
	Station string  `json:"station"`
	Visits  int     `json:"visits"`
	Seconds float64 `json:"seconds"`
}

type ImprovementRecord struct {
	Story        string        `json:"story"`
	Title        string        `json:"title"`
	Member       string        `json:"member"`
	Workflow     string        `json:"workflow"`
	ReworkRounds int           `json:"rework_rounds"`
	Stations     []StationTime `json:"stations"`
	Costs        []Cost        `json:"costs"`
	Events       []RecordEvent `json:"events"`
}

func (s *State) ImprovementRecord(id string) (ImprovementRecord, error) {
	it := s.Items[id]
	if it == nil || it.Kind != StoryKind {
		return ImprovementRecord{}, fmt.Errorf("no story %s", id)
	}
	events := s.ItemEvents(id)
	rec := ImprovementRecord{Story: id, Title: it.Fields["title"], Member: it.Member, Workflow: it.Workflow,
		Costs: costsOf(it, events), Stations: []StationTime{}, Events: []RecordEvent{}}
	for _, e := range events {
		if e.Operation == OpReturn {
			rec.ReworkRounds++
		}
		re := RecordEvent{Seq: e.Sequence, At: e.At, Operation: e.Operation, Station: e.Station, Actor: e.Actor, ActorKind: e.ActorKind}
		if json.Valid([]byte(e.Evidence)) {
			re.Evidence = json.RawMessage(e.Evidence)
		} else if e.Evidence != "" {
			re.Evidence = json.RawMessage(mustJSON(e.Evidence))
		}
		rec.Events = append(rec.Events, re)
	}
	byStation := map[string]*StationTime{}
	var order []string
	for _, v := range stationVisits(events, s.wallNow(), s.terminalOf(it.Workflow)) {
		st := byStation[v.Station]
		if st == nil {
			st = &StationTime{Station: v.Station}
			byStation[v.Station] = st
			order = append(order, v.Station)
		}
		st.Visits++
		if !v.Final {
			st.Seconds += v.To.Sub(v.From).Seconds()
		}
	}
	for _, name := range order {
		rec.Stations = append(rec.Stations, *byStation[name])
	}
	if rec.Costs == nil {
		rec.Costs = []Cost{}
	}
	return rec, nil
}

func costsOf(it *Item, events []Event) []Cost {
	bySig := map[string]*Cost{}
	var order []string
	add := func(c Cost, seq uint64) {
		c.Workflow = it.Workflow
		sig, err := c.Sign()
		if err != nil {
			return
		}
		if x, ok := bySig[sig]; ok {
			if !slices.Contains(x.Events, seq) {
				x.Events = append(x.Events, seq)
			}
			return
		}
		c.Signature, c.Events = sig, []uint64{seq}
		c.Findings = classifiedFindings(c.Findings)
		bySig[sig] = &c
		order = append(order, sig)
	}
	for _, e := range events {
		var ev map[string]json.RawMessage
		if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
			ev = nil
		}
		text := func(key string) string {
			var v string
			_ = json.Unmarshal(ev[key], &v)
			return v
		}
		ids := func(key string) []string {
			var list []Finding
			if json.Unmarshal(ev[key], &list) != nil {
				var plain []string
				_ = json.Unmarshal(ev[key], &plain)
				return plain
			}
			var out []string
			for _, f := range list {
				if !f.Unclassified {
					out = append(out, f.ID)
				}
			}
			return out
		}
		switch e.Operation {
		case OpGateResult:
			var r CheckResult
			if json.Unmarshal([]byte(e.Evidence), &r) != nil {
				continue
			}
			switch r.Result {
			case "reject":
				var found []string
				for _, f := range r.Findings {
					if !f.Unclassified {
						found = append(found, f.ID)
					}
				}
				add(Cost{Station: e.Station, Gate: r.Gate, Findings: found}, e.Sequence)
			case "wait":
				add(Cost{Station: e.Station, Gate: r.Gate, Source: "wait", Cause: r.Cause}, e.Sequence)
			}
		case OpReturn:
			add(Cost{Station: text("from"), Gate: text("gate"), Findings: ids("findings")}, e.Sequence)
		case OpWouldRefuse:
			if found := ids("findings"); len(classifiedFindings(found)) > 0 {
				add(Cost{Station: e.Station, Gate: text("gate"), Findings: found}, e.Sequence)
			} else {
				add(Cost{Station: e.Station, Gate: text("gate"), Source: "would_refuse", Cause: text("cause")}, e.Sequence)
			}
		case OpFault:
			add(Cost{Station: e.Station, Gate: text("gate"), Findings: ids("findings")}, e.Sequence)
		case OpHold:
			add(Cost{Station: e.Station, Source: "hold", Cause: cmpOr(text("cause"), "held")}, e.Sequence)
		case OpDriverWait:
			add(Cost{Station: e.Station, Source: "wait", Cause: text("cause")}, e.Sequence)
		}
	}
	out := make([]Cost, 0, len(order))
	for _, sig := range order {
		out = append(out, *bySig[sig])
	}
	return out
}

func (s *State) doneSignatureCount(sig string) int {
	byItem := map[string][]Event{}
	for _, e := range s.bodies() {
		if it := s.Items[e.Subject]; it != nil && it.Kind == StoryKind && it.Done {
			byItem[e.Subject] = append(byItem[e.Subject], e)
		}
	}
	n := 0
	for _, id := range slices.Sorted(maps.Keys(byItem)) {
		if slices.ContainsFunc(costsOf(s.Items[id], byItem[id]), func(c Cost) bool { return c.Signature == sig }) {
			n++
		}
	}
	return n
}

func openProposal(s *State, sig string) *Item {
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == StoryKind && it.Finished() == "" && it.Fields["origin"] == OriginImprovement && strings.TrimSpace(it.Fields["signature"]) == sig {
			return it
		}
	}
	return nil
}

// ErrNoImprovementDue refuses an improvement record on a story whose review
// is not due: never asked for, or already settled by a finding or a failure.
var ErrNoImprovementDue = errors.New("no improvement review due")

func (f *Factory) RecordImprovement(id string, rep ImprovementReport) (ImprovementOutcome, error) {
	var out ImprovementOutcome
	err := f.update(func(s *State) error {
		out = ImprovementOutcome{}
		if !s.improvementDue(id) {
			return fmt.Errorf("%s: %w", id, ErrNoImprovementDue)
		}
		it := s.Items[id]
		base := map[string]any{"agent": rep.Agent, "family": rep.Family, "output": rep.Output}
		if !rep.Reply.Change {
			base["outcome"] = ImprovementNone
			s.record("satelle", OpImprovementFinding, id, it.Station, mustJSON(base))
			out = ImprovementOutcome{Outcome: ImprovementNone}
			return nil
		}
		p := *rep.Reply.Proposal
		p.Cost.Signature, p.Cost.Events = "", nil
		p.Cost.Workflow = cmpOr(p.Cost.Workflow, it.Workflow)
		sig, err := s.checkProposal(it, p)
		if err != nil {
			base["cause"], base["reason"] = "reply", err.Error()
			s.record("satelle", OpImprovementFailed, id, it.Station, mustJSON(base))
			out = ImprovementOutcome{Outcome: ImprovementFailed, Reason: err.Error()}
			return nil
		}
		p.Cost.Signature = sig
		base["outcome"], base["proposal"] = "proposal", p
		s.record("satelle", OpImprovementFinding, id, it.Station, mustJSON(base))
		out, err = s.filterProposal(it, p, s.Sequence)
		return err
	})
	return out, err
}

func (s *State) checkProposal(it *Item, p ImprovementProposal) (string, error) {
	if strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Change) == "" {
		return "", errors.New("a proposal names its title and the change it makes")
	}
	sig, err := p.Cost.Sign()
	if err != nil {
		return "", err
	}
	if len(p.Evidence) == 0 {
		return "", errors.New("a proposal cites the story's events as evidence")
	}
	own := map[uint64]bool{}
	for _, e := range s.ItemEvents(it.ID) {
		own[e.Sequence] = true
	}
	for _, seq := range p.Evidence {
		if !own[seq] {
			return "", fmt.Errorf("evidence event %d is not an event of %s", seq, it.ID)
		}
	}
	return sig, nil
}

func (s *State) filterProposal(src *Item, p ImprovementProposal, finding uint64) (ImprovementOutcome, error) {
	k := s.Policy.Kaizen
	sig := p.Cost.Signature
	if open := openProposal(s, sig); open != nil {
		s.record("satelle", OpImprovementMerged, open.ID, open.Station, mustJSON(map[string]any{
			"signature": sig, "from": src.ID, "finding": finding, "evidence": p.Evidence, "title": p.Title, "change": p.Change}))
		return ImprovementOutcome{Outcome: ImprovementMerged, Signature: sig, Story: open.ID}, nil
	}
	repeat := 0
	if k != nil && k.Repeat != nil {
		repeat = *k.Repeat
	}
	n := s.doneSignatureCount(sig)
	if repeat <= 0 || n < repeat {
		s.record("satelle", OpImprovementDropped, src.ID, src.Station, mustJSON(map[string]any{
			"signature": sig, "count": n, "repeat": repeat, "finding": finding}))
		return ImprovementOutcome{Outcome: ImprovementDropped, Signature: sig, Count: n}, nil
	}
	if limit, open := s.OpenLimit(), s.UnstartedStories(); limit > 0 && open >= limit {
		s.record("satelle", OpImprovementDeferred, src.ID, src.Station, mustJSON(map[string]any{
			"signature": sig, "count": n, "open": open, "limit": limit, "finding": finding}))
		return ImprovementOutcome{Outcome: ImprovementDeferred, Signature: sig, Count: n}, nil
	}
	st, workflow, err := s.proposalStory(src, p, n)
	if err != nil {
		s.record("satelle", OpImprovementDropped, src.ID, src.Station, mustJSON(map[string]any{
			"signature": sig, "count": n, "repeat": repeat, "finding": finding, "unraised": err.Error()}))
		return ImprovementOutcome{Outcome: ImprovementDropped, Signature: sig, Count: n, Reason: err.Error()}, nil
	}
	r, err := s.raiseStory("satelle", st, workflow)
	if err != nil {
		return ImprovementOutcome{}, err
	}
	s.record("satelle", OpImprovementRaised, src.ID, src.Station, mustJSON(map[string]any{
		"signature": sig, "count": n, "repeat": repeat, "finding": finding, "story": r.ID}))
	return ImprovementOutcome{Outcome: ImprovementRaised, Signature: sig, Story: r.ID, Count: n}, nil
}

func (s *State) proposalStory(src *Item, p ImprovementProposal, count int) (StoryFile, string, error) {
	k := s.Policy.Kaizen
	member := cmpOr(k.Member, src.Member)
	if _, ok := s.Policy.Members[member]; !ok {
		return StoryFile{}, "", fmt.Errorf("member %q is not declared", member)
	}
	flow, ok := s.Policy.Workflow(k.Workflow)
	if !ok || flow.Kind != StoryKind {
		return StoryFile{}, "", fmt.Errorf("workflow %q cannot carry an improvement story", k.Workflow)
	}
	if len(s.Policy.Missing[member][k.Workflow]) != 0 {
		return StoryFile{}, "", fmt.Errorf("member %q cannot run workflow %q", member, k.Workflow)
	}
	sig := p.Cost.Signature
	var cited strings.Builder
	for _, seq := range p.Evidence {
		fmt.Fprintf(&cited, "- %s event %d\n", src.ID, seq)
	}
	body := fmt.Sprintf(`## Description

As a factory owner, I want %s, so that the recurring cost %s stops recurring.

## Acceptance criteria

1. Given the recurring cost %s (signature %s) shown by %d done stories, when this change lands, then the responsible station removes it at its source.

## Change

%s

## Evidence

%s
## Signature

%s
`, oneLine(strings.TrimSuffix(lowerFirst(p.Change), ".")), p.Cost.Describe(), p.Cost.Describe(), sig, count, strings.TrimSpace(p.Change), cited.String(), sig)
	text := fmt.Sprintf("+++\ntitle = %s\nmember = %s\nworkflow = %s\norigin = %s\ncategory = \"process\"\ntags = [\"kaizen\"]\n+++\n%s",
		tomlString(p.Title), tomlString(member), tomlString(k.Workflow), tomlString(OriginImprovement), body)
	st, err := ParseStory([]byte(text))
	if err != nil {
		return StoryFile{}, "", err
	}
	if err := st.check(); err != nil {
		return StoryFile{}, "", err
	}
	st.Source = fmt.Sprintf("improvement/%s/%d", sig[:12], s.Sequence)
	return st, k.Workflow, nil
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func lowerFirst(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > 1 && text[0] >= 'A' && text[0] <= 'Z' && !(text[1] >= 'A' && text[1] <= 'Z') {
		return strings.ToLower(text[:1]) + text[1:]
	}
	return text
}

func tomlString(v string) string {
	v = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, oneLine(v))
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

func (f *Factory) RecordImprovementFailure(id string, in ImprovementFailure) error {
	return f.update(func(s *State) error {
		if !s.improvementDue(id) {
			return fmt.Errorf("%s: %w", id, ErrNoImprovementDue)
		}
		it := s.Items[id]
		s.record("satelle", OpImprovementFailed, id, it.Station, mustJSON(map[string]string{
			"agent": in.Agent, "family": in.Family, "cause": in.Cause, "reason": in.Reason, "output": in.Output}))
		return nil
	})
}

func (f *Factory) RecordImprovementWait(id, cause, reason string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false
		if !s.improvementDue(id) {
			return fmt.Errorf("%s: %w", id, ErrNoImprovementDue)
		}
		events := s.ItemEvents(id)
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			if e.Operation == OpImprovementDue {
				break
			}
			if e.Operation != OpImprovementWait {
				continue
			}
			var ev struct{ Cause, Reason string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Cause == cause && ev.Reason == reason {
				return nil
			}
			break
		}
		it := s.Items[id]
		s.record("satelle", OpImprovementWait, id, it.Station, mustJSON(map[string]string{"cause": cause, "reason": reason}))
		wrote = true
		return nil
	})
	return wrote, err
}

type stationVisit struct {
	Station  string
	From, To time.Time
	Final    bool
	Open     bool
}

func (s *State) terminalOf(workflow string) func(string) bool {
	flow, ok := s.Policy.Workflow(workflow)
	return func(station string) bool { return ok && flow.Stations[station].Terminal }
}

func stationVisits(events []Event, now time.Time, terminal func(string) bool) []stationVisit {
	var out []stationVisit
	for _, e := range events {
		if e.Operation != "item.place" && e.Operation != OpAdvance && e.Operation != OpReturn {
			continue
		}
		at, ok := eventTime(e.At)
		if !ok || e.Station == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Open {
			out[n-1].To, out[n-1].Open = at, false
		}
		final := terminal(e.Station)
		out = append(out, stationVisit{Station: e.Station, From: at, To: at, Open: !final, Final: final})
	}
	if n := len(out); n > 0 && out[n-1].Open {
		out[n-1].To = now
	}
	return out
}

func eventTime(at string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
