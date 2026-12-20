package factory

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Trains (SPEC 14, appendix A.6): a train is one run of a contained,
// repeatable workflow whose start station selects items of another
// workflow. Its item (one per member main at a time) gathers the items
// waiting at the station the select action names, merges their recorded
// revisions onto the member's main, runs its check gates on the merged
// revision, extracts an item that conflicts or that isolation proves breaks
// it, and lands the tested revision as a fast-forward of main. Any workflow
// may compose these station actions; nothing here knows which one does. The Git work is the driver's (package driver); the
// ledger records each step under the candidate's lease, so any machine
// holding the lease resumes from what the ledger says, and the hub's lock
// makes one candidate per member main and one holder at a time.
//
// Nothing here names a station, branch or count: the stations are those of
// any workflow whose start station's action is select, and what each step
// may do follows from the station's declared action, gates, return,
// extract and rounds.

// Train operations recorded on the ledger.
const (
	OpTrainOpen    = "train.open"
	OpTrainClaim   = "train.claim"
	OpTrainStep    = "train.step"
	OpTrainEmptied = "train.emptied"
)

// DriverRole is the role a principal other than satelle needs to drive a
// train: a joined machine's driver acts under its own token.
const DriverRole = "driver"

// Train steps (TrainStep.Step).
const (
	StepSelect  = "select"  // the stories the candidate carries
	StepMerged  = "merged"  // the candidate revision merged onto main
	StepTested  = "tested"  // the station's check gate results on the candidate revision
	StepExtract = "extract" // one story leaves the candidate for its extract station
	StepRebuild = "rebuild" // the candidate returns to its merge station (main moved, revision lost)
	StepLanded  = "landed"  // main is at (or contains) the candidate revision
	StepRan     = "ran"     // a post-land station's command exited 0 after the landing
	StepFailed  = "failed"  // a land attempt failed; counts a round, holds past the rounds
	StepHold    = "hold"    // the candidate stops (interaction, infrastructure, not built)
	StepWait    = "wait"    // the step cannot run yet; recorded once per cause
	StepProbed  = "probed"  // one isolation probe's gate results on its rebuilt revision
	StepStarved = "starved" // an isolation probe waited past its gates' timeout for the slot
)

const StepUntraceable = "untraceable"

// TrainActions are the station actions the train performs.
var TrainActions = []string{"select", "merge", "isolate", "land", "run"}

// PostLandSteps are the steps a candidate records once it has landed: its
// stories are done at the landed revision, so nothing may rebuild, extract
// or land it again, only run its post-land commands, count their failures,
// hold or wait.
var PostLandSteps = []string{StepRan, StepFailed, StepHold, StepWait}

// ErrTrainLocked refuses a second candidate for a member main.
var ErrTrainLocked = errors.New("the member's train is locked")

// Train is what the ledger keeps of a candidate: the stories it carries in
// merge order with the approved revision of each, the candidate revision
// and the main it was merged onto, which stations' gates passed on which
// revision, and the landed revision.
type Train struct {
	Stories   []string          `json:",omitempty"`
	Revisions map[string]string `json:",omitempty"`
	// Branch is the current build's candidate ref on the member's remote
	// (TrainBranch), set when the build is recorded.
	Branch string `json:",omitempty"`
	// Base is the member main the candidate revision was merged onto.
	Base     string `json:",omitempty"`
	Revision string `json:",omitempty"`
	// Passed maps a gated station to its enforced pass: every gate of the
	// station ran in mode enforce and passed, on the candidate revision under
	// the applied policy revision. A pass under another policy revision is
	// void (a policy applied since may change the gates), and nothing but an
	// enforced pass is recorded: a gate that fails or is not enforced holds
	// the candidate.
	Passed map[string]TrainPass `json:",omitempty"`
	// Refs are the candidate refs pushed on the remote for this candidate's
	// builds (branch -&gt; the revision pushed to it). Each build pushes its own
	// ref, derived from the candidate and its revision, and never moves an
	// existing one; cleanup deletes only these, each only while it is still
	// at its revision.
	Refs map[string]string `json:",omitempty"`
	// Failed is the revision whose enforced gates rejected at the current
	// station: isolation runs before anything else.
	Failed  string `json:",omitempty"`
	Landed  string `json:",omitempty"`
	Cleaned bool   `json:",omitempty"`
	// Extracted lists the stories that left this candidate, in order.
	Extracted []string `json:",omitempty"`
	// Upgrade is set while the candidate awaits the upgrade its install
	// step (a settle = "upgrade" post-land station) installed: the train
	// neither claims it nor records another step for it until
	// driver.upgraded or driver.rolled-back for that digest settles it.
	Upgrade *TrainUpgrade `json:",omitempty"`
	// Probes are the isolation rebuilds recorded for the Failed revision,
	// in the order they finished: a later sweep resumes after them.
	Probes       []TrainProbe `json:",omitempty"`
	Probing      string       `json:",omitempty"`
	ProbingAlone bool         `json:",omitempty"`
	// Starved is set once the waiting probe has waited past its gates'
	// timeout with no result (one andon-class event records it).
	Starved     *TrainStarved `json:",omitempty"`
	Abandoned   string        `json:",omitempty"`
	Emptied     string        `json:",omitempty"`
	Untraceable string        `json:",omitempty"`
}

// TrainUpgrade is the executable an install step installed, awaiting the
// driver that runs it (SPEC 22.1 decision 5).
type TrainUpgrade struct {
	Digest string // the installed executable's SHA-256
	From   string // the digest the driver ran when the step was recorded
	Since  int64  // when the step was recorded (Unix milliseconds)
}

func (t *Train) clone() *Train {
	if t == nil {
		return nil
	}
	c := *t
	c.Stories = slices.Clone(t.Stories)
	c.Extracted = slices.Clone(t.Extracted)
	c.Revisions = maps.Clone(t.Revisions)
	c.Passed = maps.Clone(t.Passed)
	c.Refs = maps.Clone(t.Refs)
	c.Probes = slices.Clone(t.Probes)
	if t.Starved != nil {
		starved := *t.Starved
		c.Starved = &starved
	}
	if t.Upgrade != nil {
		u := *t.Upgrade
		c.Upgrade = &u
	}
	return &c
}

// TrainPass is an enforced pass of a station's gates.
type TrainPass struct {
	Revision string // the candidate revision
	Policy   string // the applied policy revision the gates ran under
}

// PassedOn reports whether station's gates passed, enforced, on the
// candidate's current revision under the applied policy revision policy.
func (t *Train) PassedOn(station, policy string) bool {
	if t == nil || t.Revision == "" {
		return false
	}
	p, ok := t.Passed[station]
	return ok && p.Revision == t.Revision && p.Policy == policy
}

// TrainBranch is the candidate ref a build of candidate id (of kind) at
// revision is pushed to: always derived, never named by a caller, and one
// per build, so a push never moves a ref another build or machine pushed.
func TrainBranch(kind, id, revision string) string {
	return kind + "/" + id + "-" + short(revision)
}

// TrainBranchOf reports whether branch is a candidate ref of candidate id.
func TrainBranchOf(kind, id, branch string) bool {
	rest, ok := strings.CutPrefix(branch, kind+"/"+id+"-")
	return ok && rest != "" && !strings.ContainsAny(rest, "/")
}

// TrainStep is one recorded step of a candidate. The driver proposes it;
// the hub checks it against the item, the station and the lease.
type TrainStep struct {
	Step     string        `json:"step"`
	Stories  []string      `json:"stories,omitempty"`
	Base     string        `json:"base,omitempty"`
	Revision string        `json:"revision,omitempty"`
	Branch   string        `json:"branch,omitempty"`
	Story    string        `json:"story,omitempty"`
	Cause    string        `json:"cause,omitempty"`
	Why      string        `json:"why,omitempty"`
	Evidence string        `json:"evidence,omitempty"` // a blob digest
	Findings []Finding     `json:"findings,omitempty"`
	Results  []CheckResult `json:"results,omitempty"`
	// Output is a blob digest of the plain failing output an extracted
	// story's rework sees (a merge conflict); gate failures carry their own.
	Output string `json:"output,omitempty"`
	// Repaired marks a landing found on the remote rather than made now (a
	// driver stopped between the push and its record).
	Repaired bool `json:"repaired,omitempty"`
	// Installed and Running are, on a ran step of a settle = "upgrade"
	// station, the digest of the executable the command installed and the
	// digest of the one the driver runs (driver.Reloader.Running).
	Installed string `json:"installed,omitempty"`
	Running   string `json:"running,omitempty"`
	// Probe is a probed step's rebuild: the story it leaves out, the
	// stories and revision it built and what its gates said.
	Probe *TrainProbe `json:"probe,omitempty"`
	Alone bool        `json:"alone,omitempty"`
	// Holder names who holds the gate slot a starved probe waits for.
	Holder  string   `json:"holder,omitempty"`
	Commits []string `json:"commits,omitempty"`
}

// IsTrain reports whether flow is a train: its start station
// selects items of another workflow.
func IsTrain(flow kernel.Flow) bool {
	return flow.Stations[flow.Start].Action == "select"
}

// TrainStation reports whether the driver's train performs station st of
// a train workflow (every station no agent performs).
func TrainStation(flow kernel.Flow, st kernel.Station) bool {
	return IsTrain(flow) && !st.Performed()
}

// TrainSelection is the select action of a train workflow (its start).
func TrainSelection(flow kernel.Flow) kernel.Selection {
	return flow.Stations[flow.Start].Select
}

// Selects reports whether it waits where sel selects from: at its station,
// of its kind and, when sel names one, on its workflow. Station, kind and
// workflow only; whether the item is free to take is the caller's.
func Selects(sel kernel.Selection, it *Item) bool {
	return it.Station != "" && it.Station == sel.Station && (sel.Kind == "" || it.Kind == sel.Kind) &&
		(sel.Workflow == "" || it.Workflow == sel.Workflow)
}

// ExtractStation is where a story extracted at station at goes: the
// station's own extract, else the first one declared along the route.
func ExtractStation(flow kernel.Flow, at string) string {
	if e := flow.Stations[at].Extract; e != "" {
		return e
	}
	for _, name := range Route(flow) {
		if e := flow.Stations[name].Extract; e != "" {
			return e
		}
	}
	return ""
}

// MergeStation is the station of flow whose action is merge ("" none).
func MergeStation(flow kernel.Flow) string {
	for _, name := range Route(flow) {
		if flow.Stations[name].Action == "merge" {
			return name
		}
	}
	return ""
}

// GatedStations are the stations along flow's route up to and including
// at that declare gates: a landing needs each passed on its revision.
func GatedStations(flow kernel.Flow, at string) []string {
	var out []string
	for _, name := range Route(flow) {
		if len(flow.Stations[name].Gates) > 0 {
			out = append(out, name)
		}
		if name == at {
			break
		}
	}
	return out
}

// TrainCarrying maps each story an unfinished candidate carries (held
// ones included) to that candidate.
func (s *State) TrainCarrying() map[string]string {
	out := map[string]string{}
	for _, it := range s.Items {
		if it.Train == nil || !active(it) {
			continue
		}
		for _, id := range it.Train.Stories {
			out[id] = it.ID
		}
	}
	return out
}

// Arrived is when story id last arrived at its current station (the
// sequence and time of the event that moved it there): the train's order
// and its max_wait clock.
func (s *State) Arrived(id string) (uint64, time.Time) {
	it := s.Items[id]
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		if it != nil && e.Station == it.Station && (e.Operation == OpAdvance || e.Operation == OpReturn || e.Operation == "item.place") {
			at, _ := time.Parse(time.RFC3339Nano, e.At)
			return e.Sequence, at
		}
	}
	return 0, time.Time{}
}

func (s *State) trainDriver(actor string) error {
	if actor == "satelle" {
		return nil
	}
	p, ok := s.Authority[actor]
	switch {
	case !ok:
		return fmt.Errorf("principal %q is not declared", actor)
	case p.Person:
		return errors.New("a person does not drive the train; satelle serve does")
	case !slices.Contains(p.Roles, DriverRole):
		return fmt.Errorf("principal %q lacks role %s, which driving a train needs", actor, DriverRole)
	}
	return nil
}

// trainOf returns a candidate's workflow and station, refusing anything
// that is not an active, unheld candidate at a train station.
func (s *State) trainOf(it *Item) (kernel.Flow, kernel.Station, error) {
	if it == nil || s.Policy == nil {
		return kernel.Flow{}, kernel.Station{}, errors.New("no such candidate")
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	st, declared := flow.Stations[it.Station]
	switch {
	case !ok || !declared || !IsTrain(flow):
		return flow, st, fmt.Errorf("%s is not on a train workflow", it.ID)
	case !active(it):
		return flow, st, fmt.Errorf("%s is finished", it.ID)
	case it.Hold != nil:
		return flow, st, fmt.Errorf("%s is held at %s", it.ID, it.Hold.Station)
	case st.Performed() || st.Terminal:
		return flow, st, fmt.Errorf("station %s is not the train's", it.Station)
	}
	return flow, st, nil
}

// OpenTrain opens the train of member on workflow under the hub's
// lock: refused (ErrTrainLocked) while an unfinished, unheld candidate of
// that workflow exists for the member, so one candidate exists per member
// main and one machine opens it. The opener holds its lease (epoch 1). A
// select step, when given, is applied in the same transaction.
func (f *Factory) OpenTrain(actor, workflow, member string, sel TrainStep) (*Item, error) {
	var out *Item
	err := f.update(func(s *State) error {
		out = nil // a stale-head retry starts over (transact)
		if !s.Blank || s.Policy == nil {
			return errors.New("a train needs a ledger created by satelle init with an applied policy")
		}
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		if s.Pending != nil {
			return fmt.Errorf("%w: %s; no candidate opens until it is applied", ErrApplyPending, short(s.Pending.Revision))
		}
		flow, ok := s.Policy.Workflow(workflow)
		if !ok || !IsTrain(flow) {
			return fmt.Errorf("workflow %q is not a train (its start station must select)", workflow)
		}
		if _, ok := s.Policy.Members[member]; !ok {
			return fmt.Errorf("member %q is not declared", member)
		}
		if missing := s.Policy.Missing[member][workflow]; len(missing) > 0 {
			return fmt.Errorf("member %s does not declare %s, which workflow %s needs", member, strings.Join(missing, ", "), workflow)
		}
		for _, id := range slices.Sorted(maps.Keys(s.Items)) {
			it := s.Items[id]
			if it.Workflow == workflow && it.Member == member && active(it) && it.Hold == nil {
				return fmt.Errorf("%w: %s is %s's candidate on %s", ErrTrainLocked, id, member, workflow)
			}
		}
		id, err := s.newID(s.Prefix(flow.Kind))
		if err != nil {
			return err
		}
		now := f.now().UnixMilli()
		it := &Item{ID: id, Kind: flow.Kind, Member: member, Workflow: workflow, Station: flow.Start,
			Epoch: 1, Train: &Train{}}
		it.Lease = &Lease{Owner: actor, Epoch: 1, Until: now + 1000*LeaseSeconds, Train: true}
		s.Items[id] = it
		s.record(actor, OpTrainOpen, id, it.Station, mustJSON(map[string]any{
			"workflow": workflow, "member": member, "epoch": 1, "until": it.Lease.Until, "policy": s.Policy.Revision}))
		if sel.Step != "" {
			if sel.Step != StepSelect {
				return fmt.Errorf("a train opens with a select step, not %q", sel.Step)
			}
			if err := s.trainStep(actor, it, sel, now); err != nil {
				return err
			}
		}
		out = cloneItem(it)
		return nil
	})
	return out, err
}

// ClaimTrain takes the lease of a candidate whose lease is free or
// expired: a driver that stopped mid-step is replaced by whichever machine
// claims next, which resumes from the ledger. A live lease is refused to
// everyone, the same actor name included (two serve processes on one host,
// two machines sharing a driver token): its holder extends it with Renew.
func (f *Factory) ClaimTrain(actor, id string) (*Item, error) {
	var out *Item
	err := f.update(func(s *State) error {
		out = nil // a stale-head retry starts over (transact)
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		it := s.Items[id]
		if _, _, err := s.trainOf(it); err != nil {
			return err
		}
		if u := it.Train.Upgrade; u != nil {
			return fmt.Errorf("%s awaits the upgrade to %.12s its install step installed; it is not claimed until driver.upgraded or driver.rolled-back settles it", id, u.Digest)
		}
		now := f.now().UnixMilli()
		prev := map[string]any{}
		if l := it.Lease; l != nil {
			if l.Until > now {
				return fmt.Errorf("%w: %s's train is held by %s (epoch %d)", ErrLeased, id, l.Owner, l.Epoch)
			}
			prev = map[string]any{"owner": l.Owner, "epoch": l.Epoch, "until": l.Until}
		}
		it.Epoch++
		it.Lease = &Lease{Owner: actor, Epoch: it.Epoch, Until: now + 1000*LeaseSeconds, Train: true}
		s.record(actor, OpTrainClaim, id, it.Station, mustJSON(map[string]any{
			"epoch": it.Epoch, "until": it.Lease.Until, "previous": prev, "policy": s.Policy.Revision}))
		out = cloneItem(it)
		return nil
	})
	return out, err
}

// RecordTrain records one step of a candidate under its lease (actor at
// epoch). Each step is checked against the candidate's station and what
// the ledger holds; a step that no longer applies is refused and changes
// nothing.
func (f *Factory) RecordTrain(actor, id string, epoch uint64, step TrainStep) error {
	err := f.update(func(s *State) error {
		if err := s.trainDriver(actor); err != nil {
			return err
		}
		now := f.now().UnixMilli()
		it, err := s.held(actor, id, epoch, now)
		if err != nil {
			return err
		}
		if !it.Lease.Train {
			return fmt.Errorf("%w: %s's lease is not a train lease", ErrFenced, id)
		}
		return s.trainStep(actor, it, step, now)
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

func (s *State) trainStep(actor string, it *Item, step TrainStep, now int64) error {
	flow, st, err := s.trainOf(it)
	if err != nil {
		return err
	}
	if it.Train == nil {
		it.Train = &Train{}
	}
	t := it.Train
	if u := t.Upgrade; u != nil {
		return fmt.Errorf("%s awaits the upgrade to %.12s its install step at %s installed; no other step (%q) is recorded until driver.upgraded or driver.rolled-back for it",
			it.ID, u.Digest, it.Station, step.Step)
	}
	if t.Landed != "" && !slices.Contains(PostLandSteps, step.Step) {
		return fmt.Errorf("%s landed %s and its stories are done; after the landing only %s are recorded, not %q",
			it.ID, short(t.Landed), strings.Join(PostLandSteps, ", "), step.Step)
	}
	for _, b := range []string{step.Evidence, step.Output} {
		if b != "" && !blobName.MatchString(b) {
			return fmt.Errorf("evidence %q is not a blob digest", b)
		}
	}
	record := func(extra map[string]any) {
		ev := map[string]any{"step": step.Step}
		for k, v := range extra {
			ev[k] = v
		}
		if step.Cause != "" {
			ev["cause"] = step.Cause
		}
		if step.Why != "" {
			ev["why"] = step.Why
		}
		if step.Evidence != "" {
			ev["evidence"] = step.Evidence
		}
		s.recordEpoch(actor, OpTrainStep, it.ID, it.Station, it.Epoch, mustJSON(ev))
	}
	switch step.Step {
	case StepSelect:
		if st.Action != "select" {
			return fmt.Errorf("station %s does not select", it.Station)
		}
		sel := st.Select
		if len(step.Stories) == 0 {
			return errors.New("a selection needs at least one story")
		}
		if sel.Max > 0 && len(step.Stories) > sel.Max {
			return fmt.Errorf("the selection takes at most %d stories, got %d", sel.Max, len(step.Stories))
		}
		carried := s.TrainCarrying()
		revisions := map[string]string{}
		for _, sid := range step.Stories {
			story := s.Items[sid]
			switch {
			case story == nil || !active(story):
				return fmt.Errorf("%s is not an active item", sid)
			case revisions[sid] != "":
				return fmt.Errorf("%s is selected twice", sid)
			case sel.Kind != "" && story.Kind != sel.Kind:
				return fmt.Errorf("%s is a %s, not a %s", sid, story.Kind, sel.Kind)
			case sel.Workflow != "" && story.Workflow != sel.Workflow:
				return fmt.Errorf("%s is on workflow %s, not on workflow %s the train selects from", sid, story.Workflow, sel.Workflow)
			case story.Station != sel.Station || story.Member != it.Member:
				return fmt.Errorf("%s is not at %s of member %s", sid, sel.Station, it.Member)
			case story.Hold != nil || story.Lease != nil:
				return fmt.Errorf("%s is held or leased", sid)
			case story.Git == nil || story.Git.Pushed == "":
				return fmt.Errorf("%s has no recorded revision to merge", sid)
			case carried[sid] != "" && carried[sid] != it.ID:
				return fmt.Errorf("%s is carried by %s", sid, carried[sid])
			}
			revisions[sid] = story.Git.Pushed
		}
		it.Train = &Train{Stories: slices.Clone(step.Stories), Revisions: revisions, Extracted: t.Extracted, Refs: t.Refs}
		record(map[string]any{"stories": step.Stories, "revisions": revisions})
		return s.advance(it, flow, "", s.Policy.Revision)
	case StepMerged:
		if st.Action != "merge" {
			return fmt.Errorf("station %s does not merge", it.Station)
		}
		if len(t.Stories) == 0 || !slices.Equal(step.Stories, t.Stories) {
			return fmt.Errorf("the merge carries %v, the candidate %v", step.Stories, t.Stories)
		}
		if !commitShape.MatchString(step.Base) || !commitShape.MatchString(step.Revision) {
			return errors.New("a merge records full base and revision commit IDs")
		}
		branch := TrainBranch(it.Kind, it.ID, step.Revision)
		if step.Branch != "" && step.Branch != branch {
			return fmt.Errorf("the candidate ref of %s at %s is %s, derived from the candidate; a step does not name it (%q)", it.ID, short(step.Revision), branch, step.Branch)
		}
		t.Base, t.Revision, t.Passed, t.Failed, t.Branch, t.Untraceable = step.Base, step.Revision, nil, "", branch, ""
		t.endIsolation()
		if t.Refs == nil {
			t.Refs = map[string]string{}
		}
		t.Refs[branch] = step.Revision
		record(map[string]any{"base": t.Base, "revision": t.Revision, "branch": t.Branch, "stories": t.Stories, "revisions": t.Revisions})
		return s.advance(it, flow, t.Revision, s.Policy.Revision)
	case StepTested:
		return s.trainTested(it, flow, st, step, time.UnixMilli(now))
	case StepProbed:
		return s.trainProbed(it, flow, st, step, record)
	case StepStarved:
		return s.trainStarved(it, st, step, time.UnixMilli(now))
	case StepExtract:
		return s.trainExtract(actor, it, flow, st, step, record)
	case StepRebuild:
		to := MergeStation(flow)
		if to == "" {
			return fmt.Errorf("workflow %s has no merge station to rebuild at", flow.Name)
		}
		if step.Cause == "" {
			return errors.New("a rebuild names its cause")
		}
		record(map[string]any{"revision": t.Revision, "base": t.Base, "to": to})
		from := it.Station
		t.Base, t.Revision, t.Passed, t.Failed = "", "", nil, ""
		t.endIsolation()
		it.Station, it.CheckWait = to, nil
		s.record("satelle", OpReturn, it.ID, to, mustJSON(map[string]any{"from": from, "to": to, "cause": step.Cause, "round": 0}))
		return nil
	case StepLanded:
		if st.Action != "land" {
			return fmt.Errorf("station %s does not land", it.Station)
		}
		if t.Revision == "" || step.Revision != t.Revision {
			return fmt.Errorf("the landing names %s, the candidate is %s", short(step.Revision), short(t.Revision))
		}
		if t.Landed != "" {
			return fmt.Errorf("%s already landed %s", it.ID, short(t.Landed))
		}
		for _, gated := range GatedStations(flow, it.Station) {
			if !t.PassedOn(gated, s.Policy.Revision) {
				return fmt.Errorf("the candidate revision %s has no enforced pass of the gates of %s under the applied policy %s", short(t.Revision), gated, short(s.Policy.Revision))
			}
		}
		sel := TrainSelection(flow)
		record(map[string]any{"revision": t.Revision, "base": t.Base, "stories": t.Stories, "revisions": t.Revisions, "repaired": step.Repaired})
		for _, sid := range t.Stories {
			story := s.Items[sid]
			if story == nil || !active(story) {
				continue
			}
			sflow, ok := s.Policy.Workflow(story.Workflow)
			if !ok || !Selects(sel, story) {
				continue
			}
			next := sflow.Stations[story.Station].Next
			if next == "" {
				continue
			}
			story.Completed = append(story.Completed, story.Station)
			story.Station, story.CheckWait, story.Revision, story.Hold = next, nil, t.Revision, nil
			if sflow.Stations[next].Terminal {
				story.Done = true
				story.Route = Route(sflow)
			}
			s.record("satelle", OpAdvance, sid, next, mustJSON(map[string]any{
				"revision": t.Revision, "approved": t.Revisions[sid], "candidate": it.ID, "policy": s.Policy.Revision}))
			s.storyDone(story)
			if err := s.raiseFollowUps(story, t.Revision); err != nil {
				return err
			}
		}
		t.Landed = t.Revision
		s.recordLanding(it.Member, t.Revision, true)
		if err := s.advance(it, flow, t.Revision, s.Policy.Revision); err != nil {
			return err
		}
		if it.Done {
			it.Lease = nil
		}
		// A post-land station keeps the lease: the same pass runs its command.
		return nil
	case StepRan:
		if st.Action != "run" {
			return fmt.Errorf("station %s runs no post-land command", it.Station)
		}
		if t.Landed == "" {
			return fmt.Errorf("%s has not landed; a post-land command runs only after the landing", it.ID)
		}
		if step.Revision != "" && step.Revision != t.Landed {
			return fmt.Errorf("the post-land step names %s, the candidate landed %s", short(step.Revision), short(t.Landed))
		}
		if st.Settle == kernel.SettleUpgrade {
			if !digestShape.MatchString(step.Installed) || !digestShape.MatchString(step.Running) {
				return fmt.Errorf("station %s settles on the upgrade: its ran step names the installed and the running executables' SHA-256 digests (got %q, %q)", it.Station, step.Installed, step.Running)
			}
			if step.Installed != step.Running {
				// The candidate stays here, in flight, until the driver
				// running the installed build records driver.upgraded (or
				// driver.rolled-back) for it.
				record(map[string]any{"revision": t.Landed, "command": st.Command, "installed": step.Installed,
					"running": step.Running, "settle": st.Settle, "awaiting": true})
				t.Upgrade = &TrainUpgrade{Digest: step.Installed, From: step.Running, Since: now}
				return nil
			}
			// Nothing new installed (an install that installs nothing): no
			// reload will record driver.upgraded for it, so it settles now.
			record(map[string]any{"revision": t.Landed, "command": st.Command, "installed": step.Installed,
				"running": step.Running, "settle": st.Settle, "unchanged": true})
		} else {
			record(map[string]any{"revision": t.Landed, "command": st.Command})
		}
		if err := s.advance(it, flow, t.Landed, s.Policy.Revision); err != nil {
			return err
		}
		if it.Done {
			it.Lease = nil
		}
		return nil
	case StepFailed:
		if step.Cause == "" {
			return errors.New("a failure names its cause")
		}
		if it.Rejections == nil {
			it.Rejections = map[string]int{}
		}
		it.Rejections[it.Station]++
		round := it.Rejections[it.Station]
		record(map[string]any{"revision": t.Revision, "round": round, "rounds": st.Rounds})
		if round < st.Rounds {
			return nil
		}
		return s.trainHold(it, step.Cause+" (rounds)", step)
	case StepHold:
		if step.Cause == "" {
			return errors.New("a hold names its cause")
		}
		record(map[string]any{"revision": t.Revision, "stories": t.Stories})
		return s.trainHold(it, step.Cause, step)
	case StepUntraceable:
		return s.trainUntraceable(it, st, step, record)
	case StepWait:
		if step.Cause == "" {
			return errors.New("a wait names its cause")
		}
		// A probe's wait is one wait while the same probe waits: its start
		// stays, so how long the probe has waited is the wait's age.
		if w := it.CheckWait; w != nil && w.Gate == "" && w.Cause == step.Cause && t.Probing == step.Story && t.ProbingAlone == step.Alone {
			return errUnchanged
		}
		if step.Alone && step.Story == "" {
			return errors.New("a wait of a probe of one story alone names the story")
		}
		if step.Story != "" && (t.Failed == "" || t.Failed != t.Revision || !slices.Contains(t.Stories, step.Story)) {
			return fmt.Errorf("a wait names a probe without %s, and %s isolates no failed revision carrying it", step.Story, it.ID)
		}
		ev := map[string]string{"cause": step.Cause, "why": step.Why}
		if step.Story != "" {
			ev["story"] = step.Story
		}
		if step.Alone {
			ev["alone"] = "true"
		}
		s.record("satelle", OpDriverWait, it.ID, it.Station, mustJSON(ev))
		it.CheckWait = &CheckWait{Cause: step.Cause, Since: time.UnixMilli(now)}
		t.Probing, t.ProbingAlone, t.Starved = step.Story, step.Alone, nil
		return nil
	}
	return fmt.Errorf("unknown train step %q", step.Step)
}

func (s *State) trainHold(it *Item, cause string, step TrainStep) error {
	evidence := mustJSON(map[string]any{"cause": cause, "why": step.Why, "evidence": step.Evidence,
		"revision": it.Train.Revision, "stories": it.Train.Stories, "findings": step.Findings})
	st, _ := s.stationOf(it)
	recovery := "the candidate keeps its stories (no other candidate selects them); fix the cause, then satelle unpark " + it.ID + " to rebuild it, or satelle candidate abandon " + it.ID + " --why REASON to end it and return its stories to their approved station"
	if it.Train.Landed != "" {
		recovery = "the candidate landed " + short(it.Train.Landed) + " and its stories stay done (nothing is reverted); fix the cause, then satelle unpark " + it.ID + " to run the post-land command at " + it.Station + " again"
	}
	it.Hold = &Hold{Station: it.Station, Obligation: cause, Evidence: evidence, Role: st.Role, Recovery: recovery}
	it.Lease, it.CheckWait = nil, nil
	it.Train.endProbeWait()
	s.record("satelle", OpHold, it.ID, it.Station, evidence)
	return nil
}

// trainTested records the check gate results of the candidate revision at
// its station. Kind and mode come from the applied policy, never from the
// caller: a result whose kind or mode differs from what the policy resolves
// is refused. Only an enforced pass of every gate counts: the station's
// gates passed on that revision under the applied policy revision and,
// unless it lands, the candidate moves on. An enforced rejection marks the
// revision failed and the candidate stays for isolation. A rejection or a
// pass of a gate that is not enforced records what it would refuse and
// holds the candidate: a candidate never lands on gates that do not bind.
// A wait is kept as the candidate's wait: the same wait again within
// WaitBound (same gate, cause, reset, revision, base and policy) records
// nothing and keeps its start.
func (s *State) trainTested(it *Item, flow kernel.Flow, st kernel.Station, step TrainStep, now time.Time) error {
	t := it.Train
	if len(st.Gates) == 0 || t.Revision == "" {
		return fmt.Errorf("station %s has no gates to test, or the candidate no revision", it.Station)
	}
	if len(step.Results) != len(st.Gates) {
		return errors.New("incomplete station checks")
	}
	var wait *CheckWait
	rejected := false
	var unenforced, refused []string
	for i, r := range step.Results {
		name := st.Gates[i]
		g, declared := s.Policy.Gates[name]
		mode := kernel.EffectiveMode(kernel.Mode(s.Policy.Mode), flow.Mode, st.Mode, g.Mode)
		if !declared || g.Kind != "check" || r.Kind != "check" || r.Gate != name || r.Mode != mode ||
			r.Policy != s.Policy.Revision || r.Revision != t.Revision ||
			r.Base != t.Base || !blobName.MatchString(r.GateDigest) || !blobName.MatchString(r.Output) {
			return fmt.Errorf("invalid evidence for gate %q (the applied policy resolves it as a %s in mode %s)", r.Gate, cmp.Or(g.Kind, "undeclared gate"), mode)
		}
		if mode != kernel.Enforce {
			unenforced = append(unenforced, name+" ("+string(mode)+")")
		}
		switch r.Result {
		case "wait":
			if wait == nil {
				wait = &CheckWait{Gate: r.Gate, Cause: r.Cause, Reset: r.Reset, Revision: r.Revision, Base: r.Base, Policy: r.Policy, Slots: r.Slots}
			}
		case "reject":
			if mode == kernel.Enforce {
				rejected = true
			} else {
				refused = append(refused, name)
			}
		case "pass":
		default:
			return errors.New("unknown check result")
		}
	}
	if w := it.CheckWait; wait != nil && sameWait(w, wait) && now.Sub(w.Since) < WaitBound {
		return errUnchanged
	}
	for i := range step.Results {
		r := step.Results[i]
		r.Members = t.Revisions
		s.record("satelle", OpGateResult, it.ID, it.Station, mustJSON(r))
		if r.Result == "reject" && r.Mode != kernel.Enforce && wait == nil {
			s.record("satelle", OpWouldRefuse, it.ID, it.Station, mustJSON(map[string]any{
				"gate": r.Gate, "obligation": r.Gate, "kind": r.Kind, "result_event": s.Sequence, "output": r.Output,
				"policy": r.Policy, "revision": r.Revision, "members": t.Revisions, "action": "hold",
				"mode": r.Mode, "applied_mode": kernel.Observe}))
		}
	}
	if wait != nil {
		at, _ := time.Parse(time.RFC3339Nano, s.Events[len(s.Events)-1].At)
		if w := it.CheckWait; w != nil && w.Revision == wait.Revision && w.Gate == wait.Gate {
			at = w.Since
		}
		wait.Since = at
		it.CheckWait = wait
		return nil
	}
	it.CheckWait = nil
	t.endIsolation()
	if rejected {
		t.Failed = t.Revision
		return nil
	}
	if len(unenforced) > 0 {
		cause, why := "not-enforced", fmt.Sprintf("station %s's gates %s are not enforced; a candidate lands only on an enforced pass (set mode = \"enforce\" on them)", it.Station, strings.Join(unenforced, ", "))
		if len(refused) > 0 {
			cause, why = "gate-failed", fmt.Sprintf("gates %s failed on %s and are not enforced, so isolation does not run; a failing candidate never lands", strings.Join(refused, ", "), short(t.Revision))
		}
		return s.trainHold(it, cause, TrainStep{Why: why})
	}
	if t.Passed == nil {
		t.Passed = map[string]TrainPass{}
	}
	t.Passed[it.Station] = TrainPass{Revision: t.Revision, Policy: s.Policy.Revision}
	t.Failed = ""
	if st.Action == "land" {
		return nil // the landing step moves it
	}
	return s.advance(it, flow, t.Revision, s.Policy.Revision)
}

// trainExtract sends one story of the candidate to the extract station on
// its own workflow, with the evidence as its finding and no round counted
// on the story, and takes it out of the candidate. At an isolating station
// the extraction counts a round of the candidate's station; the candidate
// returns to its return station (or, with no story left, to its start).
func (s *State) trainExtract(actor string, it *Item, flow kernel.Flow, st kernel.Station, step TrainStep, record func(map[string]any)) error {
	t := it.Train
	if !slices.Contains(t.Stories, step.Story) {
		return fmt.Errorf("%s is not in candidate %s", step.Story, it.ID)
	}
	if step.Cause == "" {
		return errors.New("an extraction names its cause")
	}
	to := ExtractStation(flow, it.Station)
	if to == "" {
		return fmt.Errorf("workflow %s declares no extract station", flow.Name)
	}
	alone := step.Probe != nil
	if alone {
		if err := t.failedAlone(step); err != nil {
			return err
		}
	}
	story := s.Items[step.Story]
	failed := s.trainFailures(it, step)
	ev := map[string]any{"story": step.Story, "to": to, "revision": t.Revision, "approved": t.Revisions[step.Story]}
	if alone {
		ev["alone"], ev["failing"] = step.Probe.Revision, step.Probe.Failing
	}
	record(ev)
	if story != nil && active(story) && story.Lease == nil {
		sflow, ok := s.Policy.Workflow(story.Workflow)
		if _, declared := sflow.Stations[to]; !ok || !declared {
			return fmt.Errorf("%s's workflow has no station %s to extract it to", step.Story, to)
		}
		from := story.Station
		story.Station, story.CheckWait = to, nil
		if story.Git != nil {
			story.Git.Presented = nil
		}
		s.record("satelle", OpReturn, story.ID, to, mustJSON(map[string]any{
			"from": from, "to": to, "return": to, "cause": step.Cause, "candidate": it.ID, "revision": t.Revision,
			"approved": t.Revisions[step.Story], "evidence": step.Evidence, "findings": step.Findings, "failed": failed, "round": 0}))
	}
	t.Stories = slices.DeleteFunc(slices.Clone(t.Stories), func(id string) bool { return id == step.Story })
	delete(t.Revisions, step.Story)
	t.Extracted = append(t.Extracted, step.Story)
	if alone && t.pendingAlone() {
		it.CheckWait = nil
		t.endProbeWait()
		return nil
	}
	t.Base, t.Revision, t.Passed, t.Failed = "", "", nil, ""
	t.endIsolation()
	it.CheckWait = nil
	if st.Action == "isolate" || len(st.Gates) > 0 {
		if it.Rejections == nil {
			it.Rejections = map[string]int{}
		}
		it.Rejections[it.Station]++
	}
	from, target := it.Station, ""
	switch {
	case len(t.Stories) == 0:
		s.trainEmptied(it, step)
		return nil
	case st.Action == "merge":
		return nil // rebuilt where it is
	default:
		target = cmp.Or(st.Failure, MergeStation(flow))
	}
	if target == "" {
		return fmt.Errorf("station %s has no return station to rebuild at", from)
	}
	it.Station = target
	s.record("satelle", OpReturn, it.ID, target, mustJSON(map[string]any{"from": from, "to": target, "cause": "extracted " + step.Story,
		"round": it.Rejections[from], "rounds": st.Rounds}))
	return nil
}

func (t *Train) failedAlone(step TrainStep) error {
	if !t.isolating() {
		return fmt.Errorf("the candidate isolates no failed revision; %s cannot leave for its rebuild alone", step.Story)
	}
	for _, p := range t.AloneProbes() {
		if p.Alone != step.Story {
			continue
		}
		if !p.FailsAlone() {
			return fmt.Errorf("%s rebuilt alone on the base passes; it is not extracted for it", step.Story)
		}
		if step.Probe.Alone != p.Alone || step.Probe.Revision != p.Revision {
			return fmt.Errorf("the extraction names the probe of %s at %s, the recorded one is at %s", step.Probe.Story(), short(step.Probe.Revision), short(p.Revision))
		}
		step.Probe.Failing = p.Failing
		return nil
	}
	return fmt.Errorf("no probe of %s alone is recorded for the failed revision %s", step.Story, short(t.Failed))
}

func (s *State) aloneFailures(it *Item, step TrainStep) []map[string]any {
	var failed []map[string]any
	for _, e := range s.ItemEvents(it.ID) {
		if e.Subject != it.ID || e.Operation != OpProbeResult {
			continue
		}
		var r ProbeResult
		if json.Unmarshal([]byte(e.Evidence), &r) != nil || r.Alone != step.Story || r.Candidate != it.Train.Failed || r.Revision != step.Probe.Revision {
			continue
		}
		if r.Result == "reject" {
			failed = append(failed, map[string]any{"gate": r.Gate, "findings": r.Findings, "output": r.Output, "alone": r.Revision})
		}
	}
	if len(failed) == 0 {
		findings := step.Findings
		if findings == nil {
			findings = []Finding{}
		}
		failed = append(failed, map[string]any{"gate": step.Cause, "findings": findings, "output": cmp.Or(step.Output, step.Evidence)})
	}
	return failed
}

func (s *State) trainEmptied(it *Item, step TrainStep) {
	t := it.Train
	why := fmt.Sprintf("every story %s carried was extracted (the last, %s, for %s); it carries nothing and closes, releasing the train lock of member %s",
		it.ID, step.Story, step.Cause, it.Member)
	it.Train = &Train{Extracted: t.Extracted, Refs: t.Refs, Emptied: why}
	it.Cancelled = true
	it.Lease, it.CheckWait, it.Hold = nil, nil, nil
	s.record("satelle", OpTrainEmptied, it.ID, it.Station, mustJSON(map[string]any{
		"why": why, "cause": step.Cause, "story": step.Story, "extracted": t.Extracted,
		"refs": slices.Sorted(maps.Keys(t.Refs)), "epoch": it.Epoch, "released": true}))
}

// trainFailures is what an extracted story's rework is shown (the failed
// list of its item.return, as a gated return carries): each check gate
// that rejected the candidate's revision with its findings and output, or,
// for an extraction no gate decided (a merge conflict), the cause with the
// step's findings and output.
func (s *State) trainFailures(it *Item, step TrainStep) []map[string]any {
	var failed []map[string]any
	seen := map[string]bool{}
	if step.Probe != nil {
		return s.aloneFailures(it, step)
	}
	if rev := it.Train.Revision; rev != "" {
		events := s.ItemEvents(it.ID)
		for i := len(events) - 1; i >= 0; i-- {
			e := events[i]
			if e.Subject != it.ID || e.Operation != OpGateResult {
				continue
			}
			var r CheckResult
			if json.Unmarshal([]byte(e.Evidence), &r) != nil || r.Revision != rev {
				break
			}
			if r.Result == "reject" && !seen[r.Gate] {
				seen[r.Gate] = true
				failed = append(failed, map[string]any{"gate": r.Gate, "findings": r.Findings, "output": r.Output})
			}
		}
	}
	if len(failed) == 0 {
		findings := step.Findings
		if findings == nil {
			findings = []Finding{}
		}
		failed = append(failed, map[string]any{"gate": step.Cause, "findings": findings, "output": cmp.Or(step.Output, step.Evidence)})
	}
	return failed
}
