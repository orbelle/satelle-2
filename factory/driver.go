package factory

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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
	OpLaunch     = "session.launch"
	OpSuperseded = "session.superseded"
	// OpLapse records a lease whose session is gone without satelle done.
	OpLapse = "lease.lapse"
	// OpDriverWait records a station the driver cannot work yet.
	OpDriverWait = "driver.wait"
)

// Lapse causes.
const (
	LapseExpired = "lapsed" // the lease expired unrenewed
	LapseEnded   = "ended"  // the session ended without satelle done
	LapseBlocked = "blocked"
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
var ErrUnknownLapseCause = errors.New("unknown lapse cause")

func (f *Factory) Lapse(id string, epoch uint64, cause string, redispatch int, evidence map[string]any) (bool, error) {
	held := false
	err := f.update(func(s *State) error {
		held = false // a stale-head retry starts over (transact)
		now := f.now().UnixMilli()
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Interactive {
			return fmt.Errorf("%w: %s epoch %d is not a dispatched lease", ErrFenced, id, epoch)
		}
		if cause == LapseExpired && it.Lease.Until > now {
			return fmt.Errorf("%s epoch %d is live until %s", id, epoch, time.UnixMilli(it.Lease.Until).UTC().Format(time.RFC3339))
		}
		if cause != LapseExpired && cause != LapseEnded && cause != LapseBlocked {
			return fmt.Errorf("%w %q", ErrUnknownLapseCause, cause)
		}
		count := s.lapses(it) + 1
		ev := map[string]any{"epoch": epoch, "cause": cause, "holder": it.Lease.Owner, "lapses": count, "redispatch": redispatch}
		if renewed := s.LastRenewal(id, epoch); renewed != 0 {
			ev["renewed"] = renewed
		}
		for k, v := range evidence {
			if _, set := ev[k]; !set {
				ev[k] = v
			}
		}
		it.Lease = nil
		it.Git.pending("")
		s.recordEpoch("satelle", OpLapse, id, it.Station, epoch, mustJSON(ev))
		if cause == LapseBlocked && s.Policy != nil {
			why, _ := evidence["reason"].(string)
			s.launchHold(it, it.Station, why, evidence)
			held = true
			return nil
		}
		if count <= redispatch {
			return nil
		}
		st, _ := s.stationOf(it)
		hold := mustJSON(map[string]any{"cause": "abandoned", "lapses": count, "last": cause, "epoch": epoch})
		s.record("satelle", OpFault, id, it.Station, hold)
		it.Hold = &Hold{Station: it.Station, Obligation: "abandoned", Evidence: hold, Role: st.Role,
			Recovery: resumeRecovery(id, ResumeAbandoned)}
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
// presented, advanced, returned or was held. An unavailable lapse (the
// agent's service was unavailable, LapseUnavailable) is not counted: it is
// the infrastructure's, not the work's.
func (s *State) lapses(it *Item) int {
	n := 0
	events := s.ItemEvents(it.ID)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != it.ID {
			continue
		}
		switch e.Operation {
		case OpPresent, OpAdvance, OpReturn, OpHold, OpResume, OpCannot:
			return n
		case OpLapse:
			if _, _, unavailable := unavailableLapse(e); e.Station == it.Station && !unavailable {
				n++
			}
		}
	}
	return n
}

// Lapses is how many times the item's sessions lapsed or ended without
// satelle done at its current station since it last progressed, its
// unavailable lapses not counted.
func (s *State) Lapses(id string) int {
	if it := s.Items[id]; it != nil {
		return s.lapses(it)
	}
	return 0
}

// A driver-launched session is one small state machine, recorded in the
// ledger (session.launch, then session.state):
//
//	starting -> live | stopped | unknown
//	live     -> stopping | stopped | unknown
//	stopping -> stopped | unknown
//	unknown  -> live | stopping | stopped
//
// starting is recorded before the start command runs, so a session can
// never exist unrecorded; live names what identifies the process (a child's
// process group, registered before the session may work, or a launcher's
// probe); stopped is only ever a confirmed exit of the whole session. Until
// the item's last session is stopped no claim, the driver's or an
// operator's, may reuse its tree.
const (
	RunStarting = "starting"
	RunLive     = "live"
	RunStopping = "stopping"
	RunStopped  = "stopped"
	RunUnknown  = "unknown"
	// OpRunState records a session's state change.
	OpRunState = "session.state"
)

// Run is a driver-launched session's ledger record.
type Run struct {
	Epoch    uint64
	Session  string
	Launcher string
	State    string
	// Group is a child session's process group (registered before the
	// child may work); 0 for a session held by a launcher.
	Group int `json:",omitempty"`
	// Pid is an interactive harness's process (satelle open), which keeps
	// the terminal's process group; 0 otherwise.
	Pid int `json:",omitempty"`
	// Alive and Stop are a launcher-held session's probe and stop commands.
	Alive, Stop []string `json:",omitempty"`
	// Dir is the directory the session was launched in, where its probe and
	// stop commands run.
	Dir string `json:",omitempty"`
	// Driver names the process that started it (host:pid:token).
	Driver string `json:",omitempty"`
	// Since is when starting was recorded (Unix milliseconds, authority's
	// clock): a start still in flight cannot be told from an absent session.
	Since int64 `json:",omitempty"`
	// Interactive marks a harness satelle open launched for Owner, a person
	// steering it: the driver waits for it to end and never stops it.
	Interactive bool   `json:",omitempty"`
	Owner       string `json:",omitempty"`
	Dispatcher  string `json:",omitempty"`
}

// Unresolved reports whether a session may still be running.
func (r *Run) Unresolved() bool { return r != nil && r.State != RunStopped }

func (r *Run) Host() string {
	if r == nil {
		return ""
	}
	host, _, _ := strings.Cut(r.Driver, ":")
	return host
}

func (r *Run) supersedable(host string) bool {
	return r != nil && !r.Interactive && host != "" && r.Host() != "" && r.Host() != host
}

func (it *Item) supersededOn(host string) *Run {
	for i := range it.Superseded {
		if r := &it.Superseded[i]; r.Unresolved() && (host == "" || r.Host() == "" || r.Host() == host) {
			return r
		}
	}
	return nil
}

func (it *Item) superseded(epoch uint64) *Run {
	for i := range it.Superseded {
		if it.Superseded[i].Epoch == epoch {
			return &it.Superseded[i]
		}
	}
	return nil
}

// RecordLaunch records a session about to start under a live lease, in
// state starting, with evidence for session.launch. The item's previous
// session must be confirmed stopped.
func (f *Factory) RecordLaunch(id string, epoch uint64, run Run, evidence any) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Interactive || it.Lease.Until <= f.now().UnixMilli() {
			return fmt.Errorf("%w: %s epoch %d", ErrFenced, id, epoch)
		}
		if it.Run.Unresolved() {
			return fmt.Errorf("%s's session %s (epoch %d) is %s, not stopped", id, it.Run.Session, it.Run.Epoch, it.Run.State)
		}
		run := run // each attempt builds its own run (transact)
		run.Epoch, run.State, run.Since = epoch, RunStarting, f.now().UnixMilli()
		run.Interactive, run.Owner, run.Dispatcher = false, "", it.Lease.Dispatcher
		it.Run = &run
		s.recordEpoch("satelle", OpLaunch, id, it.Station, epoch, mustJSON(evidence))
		return nil
	})
}

// LaunchInteractive records, in state starting, the harness satelle open
// is about to start under actor's live interactive lease: until it is
// confirmed stopped no claim reuses the tree, even after the lease expires.
func (f *Factory) LaunchInteractive(actor, id string, epoch uint64, run Run) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		now := f.now().UnixMilli()
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Owner != actor || !it.Lease.Interactive || it.Lease.Until <= now {
			return fmt.Errorf("%w: %s epoch %d is not %s's live interactive lease", ErrFenced, id, epoch, actor)
		}
		if it.Run.Unresolved() {
			return fmt.Errorf("%s's session %s (epoch %d) is %s, not stopped", id, it.Run.Session, it.Run.Epoch, it.Run.State)
		}
		run := run // each attempt builds its own run (transact)
		run.Epoch, run.State, run.Since, run.Interactive, run.Owner = epoch, RunStarting, now, true, actor
		run.Group, run.Pid, run.Alive, run.Stop = 0, 0, nil, nil
		it.Run = &run
		s.recordEpoch(actor, OpLaunch, id, it.Station, epoch, mustJSON(map[string]any{
			"session": run.Session, "launcher": run.Launcher, "dir": run.Dir, "interactive": true}))
		return nil
	})
}

var runMoves = map[string][]string{
	RunStarting: {RunLive, RunStopped, RunUnknown},
	RunLive:     {RunStopping, RunStopped, RunUnknown},
	RunStopping: {RunStopped, RunUnknown},
	RunUnknown:  {RunLive, RunStopping, RunStopped},
}

// SetRunState moves the item's session of epoch to state (group, when not
// zero, registers its process group). It reports whether it wrote; the
// same state again writes nothing.
func (f *Factory) SetRunState(id string, epoch uint64, state string, group int, why string) (bool, error) {
	return f.setRunState("satelle", id, epoch, state, group, why, RunEnd{})
}

// SetOwnRunState is SetRunState for the harness satelle open launched for
// actor; for it, process names the harness's pid.
func (f *Factory) SetOwnRunState(actor, id string, epoch uint64, state string, process int, why string) (bool, error) {
	return f.setRunState(actor, id, epoch, state, process, why, RunEnd{})
}

func (f *Factory) setRunState(actor, id string, epoch uint64, state string, process int, why string, end RunEnd) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false // a stale-head retry starts over (transact)
		it := s.Items[id]
		if it == nil {
			return fmt.Errorf("%w: %s has no session of epoch %d", ErrFenced, id, epoch)
		}
		r := it.Run
		if r == nil || r.Epoch != epoch {
			if r = it.superseded(epoch); r == nil || actor != "satelle" {
				return fmt.Errorf("%w: %s has no session of epoch %d", ErrFenced, id, epoch)
			}
		}
		if actor != "satelle" && (!r.Interactive || r.Owner != actor) {
			return fmt.Errorf("%w: %s's session %s is not %s's interactive session", ErrFenced, id, r.Session, actor)
		}
		group := &r.Group
		if r.Interactive {
			group = &r.Pid
		}
		if r.State == state && (process == 0 || process == *group) {
			return errUnchanged
		}
		if r.State != state && !slices.Contains(runMoves[r.State], state) {
			return fmt.Errorf("%s's session %s cannot go from %s to %s", id, r.Session, r.State, state)
		}
		r.State = state
		if process != 0 {
			*group = process
		}
		ev := map[string]any{"session": r.Session, "state": state}
		if process != 0 && r.Interactive {
			ev["pid"] = process
		} else if process != 0 {
			ev["group"] = process
		}
		if why != "" {
			ev["why"] = why
		}
		if r != it.Run {
			ev["superseded"] = true
		}
		if end.Usage != nil && state == RunStopped {
			ev["usage"] = end.Usage
		}
		if end.Ended != nil && state == RunStopped {
			ev["ended"] = end.Ended
		}
		s.recordEpoch(actor, OpRunState, id, it.Station, epoch, mustJSON(ev))
		if r != it.Run && state == RunStopped {
			it.Superseded = slices.DeleteFunc(it.Superseded, func(o Run) bool { return o.Epoch == epoch })
			if len(it.Superseded) == 0 {
				it.Superseded = nil
			}
		}
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// AdoptRun records that driver (host:pid:token), a driver restarted on the
// host where the item's dispatched session of epoch was launched, now
// supervises it: the session is live and names driver, so a later restart
// asks whether this driver still runs, not the one that launched it. Only a
// live dispatched lease of epoch whose session may still run (starting,
// live or unknown) is adopted.
func (f *Factory) AdoptRun(id string, epoch uint64, driver, why string) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		now := f.now().UnixMilli()
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Interactive || it.Lease.Train || it.Lease.Until <= now {
			return fmt.Errorf("%w: %s epoch %d is not a live dispatched lease", ErrFenced, id, epoch)
		}
		r := it.Run
		if r == nil || r.Epoch != epoch || r.Interactive || !slices.Contains([]string{RunStarting, RunLive, RunUnknown}, r.State) {
			return fmt.Errorf("%w: %s has no adoptable session of epoch %d", ErrFenced, id, epoch)
		}
		ev := map[string]any{"session": r.Session, "state": RunLive, "adopted": true, "driver": driver, "from": r.Driver}
		if r.State != RunLive {
			ev["was"] = r.State
		}
		if why != "" {
			ev["why"] = why
		}
		r.State, r.Driver = RunLive, driver
		s.recordEpoch("satelle", OpRunState, id, it.Station, epoch, mustJSON(ev))
		return nil
	})
}

// DriverWait records that the driver cannot work the item's station yet
// (no agent available, a station kind not built): a wait, not a hold. The
// same wait is recorded once; it reports whether it wrote.
func (f *Factory) DriverWait(id, station, cause string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false // a stale-head retry starts over (transact)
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

// Verdict is what a judge or approval station's Judge reports to the
// driver. Through the driver's seam only a wait is recorded: a pass or a
// rejection moves the story only when the guarded judge runner (stage 8)
// commits complete per-gate results for the presentation it reviewed, so
// RecordVerdict refuses them. A wait names its cause and, when known, the
// reset time; Evidence is a blob digest.
type Verdict struct {
	Gate, Result, Cause, Reset, Evidence string
	Findings                             []Finding
}

// ErrUnguardedVerdict refuses a pass or a rejection offered through the
// driver's seam: it carries neither the reviewed presentation nor a result
// for every obligation of the station.
var ErrUnguardedVerdict = errors.New("only a wait is recorded through the driver's judge seam: a pass or rejection is committed by the judge runner with complete per-gate results")

// RecordVerdict records a judge station's wait on the item's current
// revision, once per gate, cause, reset, revision and policy (the judge
// bounds its own waits, SPEC 12.2). The gate must be one of the station's
// (the driver passes its judge or approval gate). It reports whether it
// wrote; the item never moves.
func (f *Factory) RecordVerdict(id, station string, v Verdict) (bool, error) {
	if v.Result != "wait" {
		return false, fmt.Errorf("%w (got %q)", ErrUnguardedVerdict, v.Result)
	}
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false // a stale-head retry starts over (transact)
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil || it.Lease != nil || s.Policy == nil {
			return errChanged
		}
		st := s.Policy.Workflows[it.Workflow].Stations[it.Station]
		if !slices.Contains(st.Gates, v.Gate) {
			return fmt.Errorf("%s is not a gate of station %s", v.Gate, station)
		}
		r := CheckResult{Gate: v.Gate, Kind: "judge", Mode: kernel.Observe, Result: "wait", Policy: s.Policy.Revision,
			Output: v.Evidence, Cause: v.Cause, Reset: v.Reset}
		if it.Git != nil {
			r.Revision, r.Base = it.Git.Pushed, it.Git.Base
		}
		if w := it.CheckWait; w != nil && w.Gate == v.Gate && w.Cause == v.Cause && w.Reset == v.Reset && w.Revision == r.Revision && w.Policy == r.Policy {
			return errUnchanged
		}
		s.record("satelle", OpGateResult, id, it.Station, mustJSON(r))
		at, _ := time.Parse(time.RFC3339Nano, s.Events[len(s.Events)-1].At)
		it.CheckWait = &CheckWait{Gate: v.Gate, Cause: v.Cause, Reset: v.Reset, Revision: r.Revision, Base: r.Base, Policy: r.Policy, Since: at}
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

func (s *State) LeaseDispatchedBy(actor, id string, epoch uint64, now time.Time) error {
	it := s.Items[id]
	if actor != "" && it != nil && it.Lease != nil && it.Lease.Epoch == epoch && !it.Lease.Interactive &&
		it.Lease.Dispatcher == actor && it.Lease.Until > now.UnixMilli() {
		return nil
	}
	return fmt.Errorf("%w: %s's lease of epoch %d is not a live lease dispatched by %s", ErrFenced, id, epoch, actor)
}

func (s *State) RunDispatchedBy(actor, id string, epoch uint64) error {
	it := s.Items[id]
	if actor != "" && it != nil && it.Run != nil && it.Run.Epoch == epoch && !it.Run.Interactive && it.Run.Dispatcher == actor {
		return nil
	}
	return fmt.Errorf("%w: %s's session of epoch %d was not dispatched by %s", ErrFenced, id, epoch, actor)
}

func (s *State) SupersededDispatchedBy(actor, id string, epoch uint64) error {
	it := s.Items[id]
	if actor != "" && it != nil {
		if r := it.superseded(epoch); r != nil && r.Dispatcher == actor {
			return nil
		}
	}
	return fmt.Errorf("%w: %s's session of epoch %d was not dispatched by %s", ErrFenced, id, epoch, actor)
}
