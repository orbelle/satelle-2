package factory

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

// OpRebase records the driver's update of a story branch at an
// action = "rebase" station: the member's main it merged (or found already
// merged), the tip before and after, and the new base.
const OpRebase = "driver.rebase"

// Rebase is what the driver did at a rebase station: it merged the member's
// main at Main into the story branch, whose recorded tip was From, and
// pushed the result Revision (From itself when the branch already contained
// Main); Base is the merge-base of Revision with Main. Output is a blob of
// the merge's output ("" when nothing was merged).
type Rebase struct {
	Station, From, Main, Revision, Base, Output string
	Merged                                      bool
}

// RebaseConflict is a story branch that does not merge cleanly with the
// member's main branch MainBranch at Main: Paths are the conflicting files
// and Output a blob of the merge's output.
type RebaseConflict struct {
	Station, From, MainBranch, Main, Output string
	Paths                                   []string
}

// rebaseItem is the item a rebase transaction may change: unchanged since
// the driver read before, unleased and unheld, at a rebase station, with
// its recorded tip at from and no push in flight.
func (s *State) rebaseItem(pre Precondition, id, station, from string) (*Item, kernel.Flow, kernel.Station, error) {
	it := s.Items[id]
	if it == nil || !active(it) || it.Hold != nil || it.Lease != nil || it.Station != station || s.Policy == nil {
		return nil, kernel.Flow{}, kernel.Station{}, errChanged
	}
	if err := pre.Check(s, id); err != nil {
		return nil, kernel.Flow{}, kernel.Station{}, err
	}
	flow, ok := s.Policy.Workflow(it.Workflow)
	st, declared := flow.Stations[station]
	if !ok || !declared || st.Action != "rebase" {
		return nil, kernel.Flow{}, kernel.Station{}, fmt.Errorf("%s is not a rebase station", station)
	}
	if it.Git == nil || it.Git.Pushed == "" || it.Git.Pushed != from || it.Git.Pending != "" {
		return nil, kernel.Flow{}, kernel.Station{}, errChanged
	}
	return it, flow, st, nil
}

// RecordRebase records the driver's update of a story branch at a rebase
// station (Driver.Sweep, never a client command). The pushed tip and base
// become r.Revision and r.Base and a presentation of them is recorded (a
// present event by satelle, in the item's epoch), so the downstream checks
// and reviews (ReviewPresentation) are bound to the updated revision and the
// new main. A station with gates keeps that presentation for its own checks
// (the driver runs them next); one without moves the story on at once.
func (f *Factory) RecordRebase(before *State, id string, r Rebase) error {
	return f.RecordRebaseAt(PreconditionOf(before, id), id, r)
}

func (f *Factory) RecordRebaseAt(pre Precondition, id string, r Rebase) error {
	if r.Revision == "" || r.Base == "" || r.Main == "" {
		return errors.New("a rebase names the merged main, the revision and its base")
	}
	return f.update(func(s *State) error {
		it, flow, st, err := s.rebaseItem(pre, id, r.Station, r.From)
		if err != nil {
			return err
		}
		if !r.Merged && r.Revision != r.From {
			return fmt.Errorf("an unmerged rebase keeps the tip %s, not %s", short(r.From), short(r.Revision))
		}
		g := it.Git
		g.Pushed, g.Base = r.Revision, r.Base
		if it.Revision != "" && it.Revision != r.Revision {
			it.Revision, it.ApprovedBy = "", ""
		}
		it.CheckWait = nil
		ev := map[string]any{"from": r.From, "main": r.Main, "revision": r.Revision, "base": r.Base,
			"merged": r.Merged, "branch": g.Branch, "policy": s.Policy.Revision}
		if r.Output != "" {
			ev["output"] = r.Output
		}
		s.record("satelle", OpRebase, id, it.Station, mustJSON(ev))
		s.keepOrigin(it)
		p := Presentation{Station: it.Station, Revision: r.Revision, Base: r.Base, Policy: s.Policy.Revision, By: "satelle", Epoch: it.Epoch}
		s.recordEpoch("satelle", OpPresent, id, it.Station, it.Epoch, mustJSON(map[string]any{
			"epoch": it.Epoch, "revision": p.Revision, "base": p.Base, "policy": p.Policy, "branch": g.Branch, "rebase": true}))
		p.Seq = s.Sequence
		if len(st.Gates) > 0 {
			g.Presented = &p
			return nil
		}
		g.Presented = nil
		return s.advance(it, flow, r.Revision, s.Policy.Revision)
	})
}

// RecordRebaseConflict records that the story branch conflicts with the
// member's main at a rebase station: the story returns along the station's
// return route with a finding naming the conflicting paths (its rework
// reads it from the item.return), within the station's rounds, else it is
// held. Like a train's extraction it is the driver's act in every mode: a
// branch that cannot merge is never sent on to review.
func (f *Factory) RecordRebaseConflict(before *State, id string, c RebaseConflict) error {
	return f.RecordRebaseConflictAt(PreconditionOf(before, id), id, c)
}

func (f *Factory) RecordRebaseConflictAt(pre Precondition, id string, c RebaseConflict) error {
	if !blobName.MatchString(c.Output) {
		return errors.New("a rebase conflict carries its merge output as evidence")
	}
	return f.update(func(s *State) error {
		it, flow, st, err := s.rebaseItem(pre, id, c.Station, c.From)
		if err != nil {
			return err
		}
		if it.Rejections == nil {
			it.Rejections = map[string]int{}
		}
		round := it.Rejections[it.Station] + 1
		it.Rejections[it.Station] = round
		where := strings.Join(c.Paths, ", ")
		text := fmt.Sprintf("%s conflicts with %s at %s", it.Git.Branch, cmp.Or(c.MainBranch, "main"), short(c.Main))
		if where != "" {
			text += " in " + where
		}
		text += fmt.Sprintf("; merge %s into the branch, resolve the conflicts, push and present again", cmp.Or(c.MainBranch, "main"))
		findings := []Finding{{ID: "rebase:conflict", Text: text, Location: where}}
		failed := []map[string]any{{
			"gate": "rebase", "obligation": "rebase", "kind": "rebase", "output": c.Output,
			"revision": c.From, "main": c.Main, "paths": c.Paths, "findings": findings,
			"action": "return", "round": round, "mode": kernel.Enforce, "applied_mode": kernel.Enforce,
		}}
		if st.Failure == "" || round >= st.Rounds {
			failed[0]["action"] = "hold"
		}
		return s.settleFailure(it, flow, st, true, round, c.From, s.Policy.Revision, failed)
	})
}
