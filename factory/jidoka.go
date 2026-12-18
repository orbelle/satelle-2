package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// FaultReport is one classified fault (satelle fault, or a later gate that
// names its findings). Ordinary rejections are not faults and never count.
type FaultReport struct {
	Gate, Cause, Evidence string
	Findings              []string
	Epoch                 uint64
}

const FaultHold = "fault"

// RecordFault records a fault on an in-flight item. Classified finding ids
// (not blank, not "unclassified") form the signature sha256(workflow,
// station, gate, sorted ids). When that signature has occurred jidoka.repeat
// times inside jidoka.window, one correction story opens on the
// jidoka.correction workflow, citing every counted fault. A signature that
// already has an open correction does not open another. With no repeat, no
// window or no correction workflow, the fault is recorded and nothing opens.
// The returned id is the correction story, or "" when none opened.
func (f *Factory) RecordFault(actor, id string, in FaultReport) (string, error) {
	in.Gate = strings.TrimSpace(in.Gate)
	if in.Gate == "" {
		return "", errors.New("a fault names its gate")
	}
	if strings.TrimSpace(in.Cause) == "" {
		in.Cause = "reported"
	}
	var opened string
	err := f.update(func(s *State) error {
		opened = "" // a stale-head retry starts over (transact)
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; fault needs a ledger created by satelle init")
		}
		if _, ok := s.Authority[actor]; !ok && !slices.Contains(ReservedActors, actor) {
			return fmt.Errorf("principal %q is not declared", actor)
		}
		it := s.Items[id]
		if it == nil || it.Kind == "" || !active(it) {
			return fmt.Errorf("%s is not in flight", id)
		}
		enforced := s.itemMode(it) == kernel.Enforce && it.Hold == nil
		if enforced {
			now := f.now().UnixMilli()
			if l := it.Lease; l != nil && l.Until > now {
				if _, err := s.held(actor, id, in.Epoch, now); err != nil {
					return err
				}
			} else if p, ok := s.Authority[actor]; !ok || !p.Person {
				return fmt.Errorf("%w: %s has no live lease; an enforced fault on it is a person's act, not %s's", ErrFenced, id, actor)
			}
		}
		var err error
		if opened, err = s.fault(actor, it, in); err != nil || !enforced {
			return err
		}
		s.holdOnFault(it, in)
		return nil
	})
	return opened, err
}

// fault records a classified fault on the in-flight item it, in the
// caller's transaction, and opens the correction its repeat calls for (the
// returned id, or "" when none opened).
func (s *State) fault(actor string, it *Item, in FaultReport) (string, error) {
	ids := classifiedFindings(in.Findings)
	sig, counted := faultSignature(it.Workflow, it.Station, in.Gate, ids)
	window := time.Duration(0)
	if s.Policy != nil {
		if d, err := kernel.ParseWindow(s.Policy.Jidoka.Window); err == nil {
			window = d
		}
	}
	now := s.wallNow().UTC()
	n := 0
	if counted && window > 0 {
		n = 1 + countSignature(s.Events, sig, now, window)
	}
	repeat := 0
	if s.Policy != nil {
		repeat = s.Policy.Jidoka.Repeat
	}
	unopened := ""
	launch := false
	if counted && repeat > 0 && n >= repeat {
		switch name, err := correctionReady(s, it); {
		case openCorrection(s, sig) != nil:
			// One open correction per signature.
		case err != nil:
			unopened = err.Error()
		default:
			launch = true
			_ = name
		}
	}
	ev := map[string]any{
		"gate": in.Gate, "findings": in.Findings, "cause": in.Cause,
		"evidence": in.Evidence, "mode": string(s.itemMode(it)),
	}
	if counted {
		ev["signature"] = sig
	}
	if unopened != "" {
		ev["unopened"] = unopened
	}
	s.record(actor, OpFault, it.ID, it.Station, mustJSON(ev))
	if !launch {
		return "", nil
	}
	return raiseCorrection(s, it, in.Gate, ids, sig, now, window)
}

func (s *State) holdOnFault(it *Item, in FaultReport) {
	st, _ := s.stationOf(it)
	evidence := mustJSON(map[string]any{"cause": FaultHold, "gate": in.Gate, "fault": in.Cause, "findings": in.Findings, "evidence": in.Evidence})
	it.Hold = &Hold{Station: it.Station, Obligation: in.Gate, Evidence: evidence, Role: st.Role, Recovery: resumeRecovery(it.ID, FaultHold)}
	it.CheckWait, it.Lease = nil, nil
	s.record("satelle", OpHold, it.ID, it.Station, evidence)
}

func classifiedFindings(findings []string) []string {
	var out []string
	for _, id := range findings {
		id = strings.TrimSpace(id)
		if id == "" || id == "unclassified" {
			continue
		}
		out = append(out, id)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// faultSignature is sha256 of the workflow, station, gate and sorted
// classified finding ids. Unclassified findings do not count.
func faultSignature(workflow, station, gate string, findings []string) (string, bool) {
	if len(findings) == 0 {
		return "", false
	}
	sum := sha256.Sum256([]byte(workflow + "\x00" + station + "\x00" + gate + "\x00" + strings.Join(findings, "\x00")))
	return hex.EncodeToString(sum[:]), true
}

func countSignature(events []Event, sig string, now time.Time, window time.Duration) int {
	n := 0
	for _, e := range events {
		if eventSignature(e) == sig && withinWindow(e.At, now, window) {
			n++
		}
	}
	return n
}

func eventSignature(e Event) string {
	if e.Operation != OpFault {
		return ""
	}
	var ev struct {
		Signature string `json:"signature"`
	}
	if json.Unmarshal([]byte(e.Evidence), &ev) != nil {
		return ""
	}
	return ev.Signature
}

func withinWindow(at string, now time.Time, window time.Duration) bool {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		if t, err = time.Parse(time.RFC3339, at); err != nil {
			return false
		}
	}
	if t.After(now) {
		return true
	}
	return now.Sub(t) <= window
}

func openCorrection(s *State, sig string) *Item {
	for _, it := range s.Items {
		if it.Kind == StoryKind && !it.Done && !it.Cancelled && it.Fields["signature"] == sig {
			return it
		}
	}
	return nil
}

func correctionReady(s *State, src *Item) (string, error) {
	if s.Policy == nil || s.Policy.Jidoka.Correction == "" {
		return "", errors.New("jidoka.correction names no workflow")
	}
	name := s.Policy.Jidoka.Correction
	flow, ok := s.Policy.Workflow(name)
	if !ok || flow.Kind != StoryKind {
		return "", fmt.Errorf("workflow %q cannot carry a correction story", name)
	}
	if _, declared := flow.Stations[flow.Start]; !declared {
		return "", fmt.Errorf("workflow %q has no start station", name)
	}
	member := src.Member
	if _, ok := s.Policy.Members[member]; !ok {
		return "", fmt.Errorf("member %q is not declared", member)
	}
	if len(s.Policy.Missing[member][name]) != 0 {
		return "", fmt.Errorf("member %q cannot run workflow %q", member, name)
	}
	return name, nil
}

func raiseCorrection(s *State, src *Item, gate string, findings []string, sig string, now time.Time, window time.Duration) (string, error) {
	name, err := correctionReady(s, src)
	if err != nil {
		return "", err
	}
	id, err := s.newID(s.Prefix(StoryKind))
	if err != nil {
		return "", err
	}
	listed := strings.Join(findings, ", ")
	cited := citeFaults(s, sig, now, window)
	title := fmt.Sprintf("Correct process: %s %s", gate, listed)
	fields := map[string]string{
		"title":     title,
		"origin":    "jidoka",
		"signature": sig,
		"description": fmt.Sprintf("As an owner, I want the process to stop fault %s at %s/%s gate %s, so that the same finding does not recur.",
			sig[:12], src.Workflow, src.Station, gate),
		"intent": fmt.Sprintf("Change %s/%s so gate %s stops findings %s at the source.", src.Workflow, src.Station, gate, listed),
		"acceptance-criteria": fmt.Sprintf("1. Given the fault signature %s at %s/%s gate %s, when the process change lands, then the responsible station stops the fault at its source.\n2. Given the original inputs cited in Evidence, when the regression check replays them, then the fault does not recur.",
			sig, src.Workflow, src.Station, gate),
		"evidence": cited + "\nsignature: " + sig + "\ngate: " + gate + "\nstation: " + src.Workflow + "/" + src.Station,
	}
	it := &Item{ID: id, Kind: StoryKind, Member: src.Member, Workflow: name, Fields: fields,
		Source: fmt.Sprintf("jidoka/%s/%d", sig[:12], s.Sequence), SourceDigest: digest(fields),
		Tags: []string{"jidoka"}, Category: "process"}
	s.Items[id] = it
	s.record("satelle", "story.new", id, "", mustJSON(map[string]any{
		"member": src.Member, "workflow": name, "origin": "jidoka", "signature": sig,
		"fields": digest(fields), "source": it.Source, "sha256": it.SourceDigest,
	}))
	s.place("satelle", it, name)
	return id, nil
}

func citeFaults(s *State, sig string, now time.Time, window time.Duration) string {
	var b strings.Builder
	for _, e := range s.Events {
		if eventSignature(e) == sig && withinWindow(e.At, now, window) {
			fmt.Fprintf(&b, "%s event %d\n", e.Subject, e.Sequence)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
