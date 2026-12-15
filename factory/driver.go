package factory

import (
	"errors"
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// The driver's own acts on the ledger (SPEC 8): which agent it selected,
// the session it launched under a lease, a lease whose session is gone, a
// judge station's verdict and a wait it cannot resolve yet. They are
// Satelle's acts (actor satelle), never an agent's or a person's.

const (
	// OpSelected records an agent selection: the candidates, the reason each
	// was dropped, the choice and the rule (appendix A.1).
	OpSelected = "agent.selected"
	// OpLaunch records a session started under a lease: the agent, the
	// launcher, the session name, the prompt's blob and the log.
	OpLaunch = "session.launch"
	// OpLapse records a lease whose session is gone without satelle done.
	OpLapse = "lease.lapse"
	// OpDriverWait records a station the driver cannot work yet.
	OpDriverWait = "driver.wait"
)

// Lapse causes.
const (
	LapseExpired = "lapsed" // the lease expired unrenewed
	LapseEnded   = "ended"  // the session ended without satelle done
)

// Lapse ends a dispatched (non-interactive) lease whose session is gone:
// it expired unrenewed (LapseExpired) or the session ended without satelle
// done while the lease was live (LapseEnded). The lease is cleared so the
// item can be dispatched again; once more than redispatch lapses have
// happened at the station since the item last presented or moved, the item
// is held as abandoned (SPEC 8.1: re-dispatched once, then a fault). The
// hold is the driver's in every mode: in observe there is no normal edge
// for a session that never presents, only another launch. It reports
// whether the item was held.
func (f *Factory) Lapse(id string, epoch uint64, cause string, redispatch int, evidence map[string]any) (bool, error) {
	held := false
	err := f.update(func(s *State) error {
		now := f.now().UnixMilli()
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Interactive {
			return fmt.Errorf("%w: %s epoch %d is not a dispatched lease", ErrFenced, id, epoch)
		}
		if cause == LapseExpired && it.Lease.Until > now {
			return fmt.Errorf("%s epoch %d is live until %s", id, epoch, time.UnixMilli(it.Lease.Until).UTC().Format(time.RFC3339))
		}
		if cause != LapseExpired && cause != LapseEnded {
			return fmt.Errorf("unknown lapse cause %q", cause)
		}
		count := s.lapses(it) + 1
		ev := map[string]any{"epoch": epoch, "cause": cause, "holder": it.Lease.Owner, "lapses": count, "redispatch": redispatch}
		for k, v := range evidence {
			if _, set := ev[k]; !set {
				ev[k] = v
			}
		}
		it.Lease = nil
		it.Git.pending("")
		s.recordEpoch("satelle", OpLapse, id, it.Station, epoch, mustJSON(ev))
		if count <= redispatch {
			return nil
		}
		st, _ := s.stationOf(it)
		hold := mustJSON(map[string]any{"cause": "abandoned", "lapses": count, "last": cause, "epoch": epoch})
		s.record("satelle", OpFault, id, it.Station, hold)
		it.Hold = &Hold{Station: it.Station, Obligation: "abandoned", Evidence: hold, Role: st.Role,
			Recovery: "find why the sessions ended without satelle done (runtime/logs), then resume the story (satelle resume is not built yet)"}
		s.record("satelle", OpHold, id, it.Station, hold)
		held = true
		return nil
	})
	return held, err
}

func (g *StoryGit) pending(to string) {
	if g != nil {
		g.Pending = to
	}
}

// lapses counts the item's lapses at its current station since it last
// presented, advanced, returned or was held.
func (s *State) lapses(it *Item) int {
	n := 0
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		if e.Subject != it.ID {
			continue
		}
		switch e.Operation {
		case OpPresent, OpAdvance, OpReturn, OpHold:
			return n
		case OpLapse:
			if e.Station == it.Station {
				n++
			}
		}
	}
	return n
}

// Lapses is how many times the item's sessions lapsed or ended without
// satelle done at its current station since it last progressed.
func (s *State) Lapses(id string) int {
	if it := s.Items[id]; it != nil {
		return s.lapses(it)
	}
	return 0
}

// RecordLaunch records the session the driver started under a live lease.
func (f *Factory) RecordLaunch(id string, epoch uint64, evidence any) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Until <= f.now().UnixMilli() {
			return fmt.Errorf("%w: %s epoch %d", ErrFenced, id, epoch)
		}
		s.recordEpoch("satelle", OpLaunch, id, it.Station, epoch, mustJSON(evidence))
		return nil
	})
}

// DriverWait records that the driver cannot work the item's station yet
// (no agent available, a station kind not built): a wait, not a hold. The
// same wait is recorded once; it reports whether it wrote.
func (f *Factory) DriverWait(id, station, cause string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil {
			return errChanged
		}
		if w := it.CheckWait; w != nil && w.Gate == "" && w.Cause == cause {
			return errUnchanged
		}
		s.record("satelle", OpDriverWait, id, station, mustJSON(map[string]string{"cause": cause}))
		at, _ := time.Parse(time.RFC3339Nano, s.Events[len(s.Events)-1].At)
		it.CheckWait = &CheckWait{Cause: cause, Since: at}
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

var errUnchanged = errors.New("unchanged")

// Verdict is the result of a judge or approval station's gates, as the
// judge reports it (stage 8 builds the judges). Result is pass, reject or
// wait; a wait names its cause and, when known, the reset time. Evidence
// is a blob digest (the exact prompt and context given, the output).
type Verdict struct {
	Gate, Result, Cause, Reset, Evidence string
	Findings                             []Finding
}

// RecordVerdict records a judge station's verdict on the item's current
// revision and moves the item: pass advances; reject in enforce mode
// returns within rounds or holds, in observe mode is recorded as
// would_refuse and advances (SPEC 10.1); a wait is recorded once per cause
// and keeps the item where it is (the judge bounds its own waits, 12.2).
// It reports whether it wrote.
func (f *Factory) RecordVerdict(id, station string, mode kernel.Mode, v Verdict) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil || it.Lease != nil || s.Policy == nil {
			return errChanged
		}
		flow := s.Policy.Workflows[it.Workflow]
		st := flow.Stations[it.Station]
		r := CheckResult{Gate: v.Gate, Kind: "judge", Mode: mode, Result: v.Result, Findings: v.Findings,
			Policy: s.Policy.Revision, Output: v.Evidence, Cause: v.Cause, Reset: v.Reset}
		if it.Git != nil {
			r.Revision, r.Base = it.Git.Pushed, it.Git.Base
		}
		switch v.Result {
		case "wait":
			if w := it.CheckWait; w != nil && w.Gate == v.Gate && w.Cause == v.Cause && w.Reset == v.Reset && w.Revision == r.Revision && w.Policy == r.Policy {
				return errUnchanged
			}
			s.record("satelle", OpGateResult, id, it.Station, mustJSON(r))
			at, _ := time.Parse(time.RFC3339Nano, s.Events[len(s.Events)-1].At)
			it.CheckWait = &CheckWait{Gate: v.Gate, Cause: v.Cause, Reset: v.Reset, Revision: r.Revision, Base: r.Base, Policy: r.Policy, Since: at}
		case "pass":
			s.record("satelle", OpGateResult, id, it.Station, mustJSON(r))
			if err := s.advance(it, flow, r.Revision, r.Policy); err != nil {
				return err
			}
		case "reject":
			round := it.Rejections[it.Station] + 1
			if it.Rejections == nil {
				it.Rejections = map[string]int{}
			}
			it.Rejections[it.Station] = round
			s.record("satelle", OpGateResult, id, it.Station, mustJSON(r))
			action, target := "hold", ""
			if st.Failure != "" && round < st.Rounds {
				action, target = "return", st.Failure
			}
			failed := map[string]any{"gate": v.Gate, "obligation": v.Gate, "result_event": s.Sequence, "output": v.Evidence,
				"policy": r.Policy, "revision": r.Revision, "action": action, "return": target, "round": round,
				"mode": mode, "applied_mode": mode, "findings": v.Findings}
			if mode == kernel.Enforce {
				if err := s.settleFailure(it, flow, st, true, round, r.Revision, r.Policy, []map[string]any{failed}); err != nil {
					return err
				}
				break
			}
			failed["applied_mode"] = kernel.Observe
			s.record("satelle", OpWouldRefuse, id, it.Station, mustJSON(failed))
			if err := s.advance(it, flow, r.Revision, r.Policy); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown verdict %q (pass, reject or wait)", v.Result)
		}
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}
