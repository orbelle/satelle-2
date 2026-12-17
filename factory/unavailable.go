package factory

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// An agent whose launch found its service unavailable (a quota, a rate
// limit, an expired sign-in, a program that cannot run) is recorded as
// such and cools, for performers as for judges: one agent has one quota
// whether it performs or judges (SPEC 22.3 decision 2).

const (
	// OpUnavailable records an unavailable launch of an agent: the agent,
	// the cause, the reset when known, the output as a blob, the host and
	// until when the agent cools.
	OpUnavailable = "agent.unavailable"
	// OpJudgeUnavailable is the operation an unavailable reviewer was
	// recorded under before agent.unavailable; a ledger's earlier events
	// of it are read as the same state.
	OpJudgeUnavailable = "judge.unavailable"
	// LapseUnavailable is the lapse of a session whose launch was
	// unavailable: it counts toward no abandonment and no round.
	LapseUnavailable = "unavailable"
	// Infrastructure is the obligation of a hold the infrastructure, not
	// the work, caused: an item whose agents stayed unavailable past the
	// bound.
	Infrastructure = "infrastructure"
)

// The bound on an item's unavailable lapses: at UnavailableBound within
// UnavailableWindow the item waits for the earliest reset of the agents
// that suit it, and after WaitBound with none available it holds as
// infrastructure.
const (
	UnavailableBound  = 6
	UnavailableWindow = 24 * time.Hour
)

// Scopes of an agent's cooling (design README question 14): a shared
// account's quota or rate limit is every host's; a launch failure or a
// host's expired sign-in is that host's.
const (
	ScopeFactory = "factory"
	ScopeHost    = "host"
)

// Unavailable is the agent.unavailable evidence.
type Unavailable struct {
	Agent string `json:"agent"`
	Cause string `json:"cause"`
	// Reset is when the service said it is available again (RFC 3339),
	// when known.
	Reset string `json:"reset,omitempty"`
	// Until is when the agent's cooling ends (RFC 3339, the hub clock):
	// the reset, else the cooldown from when it was recorded.
	Until string `json:"until"`
	// Output is the session's output as a blob digest.
	Output string `json:"output,omitempty"`
	Exit   int    `json:"exit"`
	// Host is where the launch ran; Scope says whether the agent cools on
	// every host (factory) or only there (host).
	Host  string `json:"host,omitempty"`
	Scope string `json:"scope"`
	// Consecutive counts the agent's unavailable launches since its last
	// successful one, this one included; Cooldown is the cooling applied
	// when no reset was known.
	Consecutive int    `json:"consecutive"`
	Cooldown    string `json:"cooldown,omitempty"`
	// Role is performer or judge; Session the session's name; Gate the
	// judge's gate.
	Role    string `json:"role"`
	Session string `json:"session,omitempty"`
	Gate    string `json:"gate,omitempty"`
	Why     string `json:"why,omitempty"`
	// Attempt is a judge's whole review attempt (prompt, context, output).
	Attempt *ReviewAttempt `json:"attempt,omitempty"`
}

// Cools reports whether an unavailable cause cools the agent. A reviewer's
// timeout or malformed verdict is no unavailability: it is recorded, and
// the roster moves on, but the agent does not cool.
func Cools(cause string) bool {
	switch cause {
	case kernel.CauseQuota, kernel.CauseRateLimit, kernel.CauseBusy, kernel.CauseExpired, kernel.CauseAuth, kernel.CauseLaunch:
		return true
	}
	return false
}

// ScopeOf is where an unavailable cause cools the agent: everywhere for a
// shared account's quota or rate limit, on the launch's host otherwise.
func ScopeOf(cause string) string {
	switch cause {
	case kernel.CauseQuota, kernel.CauseRateLimit, kernel.CauseBusy:
		return ScopeFactory
	}
	return ScopeHost
}

// UnavailableOf reads an agent.unavailable event, or an earlier
// judge.unavailable one as the same state.
func UnavailableOf(e Event) (Unavailable, bool) {
	switch e.Operation {
	case OpUnavailable:
		var u Unavailable
		if json.Unmarshal([]byte(e.Evidence), &u) != nil || u.Agent == "" {
			return Unavailable{}, false
		}
		return u, true
	case OpJudgeUnavailable:
		var a ReviewAttempt
		if json.Unmarshal([]byte(e.Evidence), &a) != nil || a.Agent == "" {
			return Unavailable{}, false
		}
		cause := availability(a.Cause)
		u := Unavailable{Agent: a.Agent, Cause: cause, Reset: a.Reset, Output: a.Output, Exit: a.Exit, Host: e.Host,
			Scope: ScopeOf(cause), Role: "judge", Session: a.Session, Attempt: &a, Consecutive: 1}
		if !Cools(cause) {
			return u, true
		}
		if reset, err := time.Parse(time.RFC3339, a.Reset); err == nil {
			u.Until = reset.UTC().Format(time.RFC3339)
		} else if at, err := time.Parse(time.RFC3339Nano, e.At); err == nil {
			u.Until = at.Add(kernel.DefaultCooldown).UTC().Format(time.RFC3339)
		}
		return u, true
	}
	return Unavailable{}, false
}

// Cooling maps each agent cooling at now, as seen from host, to the
// unavailable record it cools under (the one cooling longest): a record of
// scope factory cools it everywhere, one of scope host only on its host.
func (s *State) Cooling(host string, now time.Time) map[string]Unavailable {
	out := map[string]Unavailable{}
	for _, e := range s.PinnedEvents(OpUnavailable, OpJudgeUnavailable) {
		u, ok := UnavailableOf(e)
		if !ok || !Cools(u.Cause) {
			continue
		}
		until, err := time.Parse(time.RFC3339, u.Until)
		if err != nil || !until.After(now) {
			continue
		}
		if u.Scope == ScopeHost && u.Host != "" && host != "" && u.Host != host {
			continue
		}
		if prev, ok := out[u.Agent]; ok {
			if p, err := time.Parse(time.RFC3339, prev.Until); err == nil && !until.After(p) {
				continue
			}
		}
		out[u.Agent] = u
	}
	return out
}

// consecutive counts agent's unavailable launches since its last
// successful one: a session of it that bound, presented or ended other
// than unavailable, a verdict it gave as a reviewer, or agent.recovered.
// A probe that finds the agent still unavailable is such a record too, so
// it cools again with its cooldown doubled.
func (s *State) consecutive(agent string) int {
	n := 0
	mine := func(principal string) bool { return strings.TrimPrefix(principal, "agent:") == agent }
	for i := len(s.Events) - 1; i >= 0; i-- {
		e := s.Events[i]
		switch e.Operation {
		case OpUnavailable, OpJudgeUnavailable:
			if u, ok := UnavailableOf(e); ok && u.Agent == agent && Cools(u.Cause) {
				n++
			}
		case OpRecovered:
			var r Recovered
			if json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Agent == agent {
				return n // it proved available again (SPEC 22.3 decision 5)
			}
		case OpBind, OpLapse:
			var ev struct{ Holder, Cause string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && mine(ev.Holder) && ev.Cause != LapseUnavailable {
				return n
			}
		case OpPresent:
			if mine(e.Actor) {
				return n
			}
		case OpGateResult:
			var r CheckResult
			if json.Unmarshal([]byte(e.Evidence), &r) != nil {
				continue
			}
			for _, a := range r.Reviews {
				if a.Agent == agent && !a.Reused && (a.Result == "pass" || a.Result == "reject") {
					return n
				}
			}
		}
	}
	return n
}

// recordUnavailable records u on subject's station at now: the agent
// cools until the reset when it is known, else for its cooldown (decl),
// doubled for each consecutive unavailable launch before it, up to
// kernel.MaxCooldown. A cause that does not cool records no until.
func (s *State) recordUnavailable(u Unavailable, decl kernel.Unavailability, now time.Time, subject, station string) Unavailable {
	u.Host = s.origin.Host
	if u.Host == "" {
		u.Host = hostname()
	}
	u.Scope = ScopeOf(u.Cause)
	u.Until, u.Cooldown, u.Consecutive = "", "", 0
	if Cools(u.Cause) {
		u.Consecutive = s.consecutive(u.Agent) + 1
		if reset, err := time.Parse(time.RFC3339, u.Reset); err == nil {
			u.Reset = reset.UTC().Format(time.RFC3339)
			u.Until = u.Reset
		} else {
			u.Reset = ""
			d := decl.CooldownFor(u.Consecutive)
			u.Cooldown = d.String()
			u.Until = now.Add(d).UTC().Format(time.RFC3339)
		}
	}
	s.record("satelle", OpUnavailable, subject, station, mustJSON(u))
	return u
}

// LapseUnavailable settles a dispatched lease whose session's launch was
// unavailable: it records agent.unavailable (the agent cools, decl giving
// its cooldown) and the lapse, with cause unavailable, which counts toward
// no abandonment and no round. The worktree is kept, and the next session
// at the station starts in situation resume. It returns the record.
func (f *Factory) LapseUnavailable(id string, epoch uint64, u Unavailable, decl kernel.Unavailability, evidence map[string]any) (Unavailable, error) {
	err := f.update(func(s *State) error {
		now := f.now()
		it := s.Items[id]
		if it == nil || it.Lease == nil || it.Lease.Epoch != epoch || it.Lease.Interactive {
			return fmt.Errorf("%w: %s epoch %d is not a dispatched lease", ErrFenced, id, epoch)
		}
		if u.Agent == "" || !Cools(u.Cause) {
			return fmt.Errorf("an unavailable lapse needs an agent and a cause that cools (got %q, %q)", u.Agent, u.Cause)
		}
		u.Role = "performer"
		u = s.recordUnavailable(u, decl, now, id, it.Station)
		ev := map[string]any{"epoch": epoch, "cause": LapseUnavailable, "holder": it.Lease.Owner, "lapses": s.lapses(it),
			"agent": u.Agent, "unavailable": u.Cause, "until": u.Until, "at": now.UTC().Format(time.RFC3339Nano)}
		for k, v := range evidence {
			if _, set := ev[k]; !set {
				ev[k] = v
			}
		}
		it.Lease = nil
		it.Git.pending("")
		s.recordEpoch("satelle", OpLapse, id, it.Station, epoch, mustJSON(ev))
		return nil
	})
	return u, err
}

// unavailableLapse reads a lapse event of cause unavailable: when it was
// (the hub clock; zero when unrecorded) and the agent.
func unavailableLapse(e Event) (time.Time, string, bool) {
	if e.Operation != OpLapse {
		return time.Time{}, "", false
	}
	var ev struct{ Cause, At, Agent string }
	if json.Unmarshal([]byte(e.Evidence), &ev) != nil || ev.Cause != LapseUnavailable {
		return time.Time{}, "", false
	}
	at, _ := time.Parse(time.RFC3339Nano, ev.At)
	return at, ev.Agent, true
}

// UnavailableLapses lists, oldest first, the item's unavailable lapses of
// its current unavailable streak (see UnavailableStreak) within
// UnavailableWindow before now.
func (s *State) UnavailableLapses(id string, now time.Time) []time.Time {
	var out []time.Time
	for _, at := range s.UnavailableStreak(id) {
		if !at.Before(now.Add(-UnavailableWindow)) && !at.After(now) {
			out = append(out, at)
		}
	}
	return out
}

// UnavailableStreak lists, oldest first, when the item's unavailable
// lapses happened since an agent was last available to it: since a
// session of it bound, a session of it ended other than unavailable, or
// it presented, advanced, returned, held or was unparked.
func (s *State) UnavailableStreak(id string) []time.Time {
	var out []time.Time
	events := s.ItemEvents(id)
walk:
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		if at, _, ok := unavailableLapse(e); ok {
			if !at.IsZero() {
				out = append(out, at)
			}
			continue
		}
		switch e.Operation {
		case OpBind, OpLapse, OpPresent, OpAdvance, OpReturn, OpHold, OpUnpark, OpResume:
			break walk // an agent was available to the item here
		}
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}

// UnavailableBoundReached reports when the item's current unavailable
// streak first had UnavailableBound lapses within UnavailableWindow. The
// bound, once reached, stays reached until an agent is available to the
// item again, however the window slides: no agent has been available to it
// since.
func (s *State) UnavailableBoundReached(id string) (time.Time, bool) {
	streak := s.UnavailableStreak(id)
	for k := UnavailableBound - 1; k < len(streak); k++ {
		if streak[k].Sub(streak[k-UnavailableBound+1]) <= UnavailableWindow {
			return streak[k], true
		}
	}
	return time.Time{}, false
}

// Interrupted reports whether a session of the item at its current station
// ended without presenting since the item last progressed: a lapse of any
// cause, an unavailable one included. The next session resumes.
func (s *State) Interrupted(id string) bool {
	events := s.ItemEvents(id)
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Subject != id {
			continue
		}
		switch e.Operation {
		case OpPresent, OpAdvance, OpReturn, OpHold:
			return false
		case OpLapse:
			if it := s.Items[id]; it != nil && e.Station == it.Station {
				return true
			}
		}
	}
	return false
}

// DriverWaitQuota records that no agent that may perform the item's
// station is available (driver.wait cause quota): why names each agent and
// until when it cools; reset is the earliest. The same wait (cause and
// reset) is recorded once, and its bound runs from the first.
func (f *Factory) DriverWaitQuota(id, station, why, reset string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil {
			return errChanged
		}
		if w := it.CheckWait; w != nil && w.Gate == "" && w.Cause == kernel.CauseQuota && w.Reset == reset {
			return errUnchanged
		}
		s.record("satelle", OpDriverWait, id, station, mustJSON(map[string]string{"cause": kernel.CauseQuota, "why": why, "reset": reset}))
		at, _ := time.Parse(time.RFC3339Nano, s.Events[len(s.Events)-1].At)
		since := at
		if w := it.CheckWait; w != nil && w.Gate == "" && w.Cause == kernel.CauseQuota && !w.Since.IsZero() {
			since = w.Since
		}
		it.CheckWait = &CheckWait{Cause: kernel.CauseQuota, Reset: reset, Since: since}
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// InfrastructureHold holds the item because the agents that suit its
// station stayed unavailable past the bound (UnavailableBound lapses in
// UnavailableWindow, then WaitBound with none available). Its obligation
// is Infrastructure, which satelle unpark releases. agents names
// them; a person releases it with satelle unpark once one is available.
func (f *Factory) InfrastructureHold(id, station, why string, agents []string) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || !active(it) || it.Station != station || it.Hold != nil || it.Lease != nil || s.Policy == nil {
			return errUnchanged
		}
		evidence := mustJSON(map[string]any{"cause": Infrastructure, "why": why, "agents": agents})
		role := s.Policy.Workflows[it.Workflow].Stations[station].Role
		it.Hold = &Hold{Station: station, Obligation: Infrastructure, Evidence: evidence, Role: role,
			Recovery: "restore the service of " + strings.Join(agents, ", ") + " (quota, sign-in, installation), or declare another suited agent through a process item, then satelle unpark " + id}
		it.CheckWait = nil
		s.record("satelle", OpHold, id, station, evidence)
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// RecordUnavailable records an unavailable launch outside a lease (a
// reviewer's), the agent cooling as LapseUnavailable's does.
func (f *Factory) RecordUnavailable(subject, station string, u Unavailable, decl kernel.Unavailability) (Unavailable, error) {
	err := f.update(func(s *State) error {
		u = s.recordUnavailable(u, decl, f.now(), subject, station)
		return nil
	})
	return u, err
}
