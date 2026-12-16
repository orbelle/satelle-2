package factory

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Back to the primary (SPEC 22.3 decision 5): a cooling agent is offered
// no work until its reset or cooldown passes. Then it is recovering: if it
// declares a probe, the driver runs it once and records agent.recovered or
// cools it again (agent.unavailable, the cooldown doubled); without one,
// its next real launch is the test, and a session of it that binds, or a
// verdict it gives as a reviewer, records agent.recovered.

// OpRecovered records that an agent whose cooling had passed proved
// available again: by its probe, or by a real launch.
const OpRecovered = "agent.recovered"

// Recovered is the agent.recovered evidence.
type Recovered struct {
	Agent string `json:"agent"`
	// By is "probe" (its declared probe exited 0) or "launch" (its next
	// real launch: a session that bound, or a reviewer's verdict).
	By string `json:"by"`
	// Cause and Until are those of the cooling it ends.
	Cause string `json:"cause,omitempty"`
	Until string `json:"until,omitempty"`
	// Probe is the probe's argv, Output its output as a blob digest and
	// Exit its exit status (a probe's recovery only).
	Probe  []string `json:"probe,omitempty"`
	Output string   `json:"output,omitempty"`
	Exit   int      `json:"exit"`
	// Session is the session whose launch proved it (By launch); Role is
	// performer or judge.
	Session string `json:"session,omitempty"`
	Role    string `json:"role,omitempty"`
	Host    string `json:"host,omitempty"`
}

// Ways an agent is proved available again (Recovered.By).
const (
	RecoveredByProbe  = "probe"
	RecoveredByLaunch = "launch"
)

// ProbeRole is the Unavailable.Role of a probe that found the agent still
// unavailable.
const ProbeRole = "probe"

// Recovering maps each agent whose cooling has passed at now, as seen from
// host, and that has not proved available since, to the unavailable record
// it cooled under: such an agent is offered work again, but its probe runs
// first, or its next real launch is the test. A record of scope host
// counts only on its host; agent.recovered, a session of the agent that
// bound, presented or ended other than unavailable, or a verdict it gave,
// after the record ends the recovery.
func (s *State) Recovering(host string, now time.Time) map[string]Unavailable {
	last := map[string]Unavailable{} // the latest cooling record of each agent that counts here
	settled := map[string]bool{}
	mine := func(principal string) string { return strings.TrimPrefix(principal, "agent:") }
	for _, e := range s.Events {
		switch e.Operation {
		case OpUnavailable, OpJudgeUnavailable:
			u, ok := UnavailableOf(e)
			if !ok || !Cools(u.Cause) || u.Scope == ScopeHost && u.Host != "" && host != "" && u.Host != host {
				continue
			}
			last[u.Agent], settled[u.Agent] = u, false
		case OpRecovered:
			var r Recovered
			if json.Unmarshal([]byte(e.Evidence), &r) != nil {
				continue
			}
			if u, ok := last[r.Agent]; ok && (u.Scope != ScopeHost || r.Host == "" || host == "" || r.Host == host) {
				settled[r.Agent] = true
			}
		case OpBind, OpLapse:
			var ev struct{ Holder, Cause string }
			if json.Unmarshal([]byte(e.Evidence), &ev) == nil && ev.Holder != "" && ev.Cause != LapseUnavailable {
				settled[mine(ev.Holder)] = true
			}
		case OpPresent:
			settled[mine(e.Actor)] = true
		case OpGateResult:
			var r CheckResult
			if json.Unmarshal([]byte(e.Evidence), &r) != nil {
				continue
			}
			for _, a := range r.Reviews {
				if !a.Reused && (a.Result == "pass" || a.Result == "reject") {
					settled[a.Agent] = true
				}
			}
		}
	}
	out := map[string]Unavailable{}
	for agent, u := range last {
		if settled[agent] {
			continue
		}
		until, err := time.Parse(time.RFC3339, u.Until)
		if err != nil || until.After(now) {
			continue // still cooling (Cooling), or a record with no end
		}
		out[agent] = u
	}
	return out
}

// recovered records agent.recovered for agent, which proved available by
// a real launch, when it was recovering here at now: role and session say
// which launch.
func (s *State) recovered(agent, role, session string, now time.Time, subject, station string) {
	host := s.origin.Host
	if host == "" {
		host = hostname()
	}
	u, ok := s.Recovering(host, now)[agent]
	if !ok {
		return
	}
	s.record("satelle", OpRecovered, subject, station, mustJSON(Recovered{Agent: agent, By: RecoveredByLaunch,
		Cause: u.Cause, Until: u.Until, Session: session, Role: role, Host: host}))
}

// RecordRecovered records that agent, recovering here (Recovering), proved
// available by its probe: r carries the probe's argv, output and exit.
// It records nothing (and reports false) when the agent is not recovering
// at the hub's clock, so a probe that raced another is recorded once.
func (f *Factory) RecordRecovered(subject, station string, r Recovered) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		r.Host = s.origin.Host
		if r.Host == "" {
			r.Host = hostname()
		}
		u, ok := s.Recovering(r.Host, f.now())[r.Agent]
		if !ok {
			return errUnchanged
		}
		r.Cause, r.Until = u.Cause, u.Until
		if r.By == "" {
			r.By = RecoveredByProbe
		}
		s.record("satelle", OpRecovered, subject, station, mustJSON(r))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}

// RecordProbeUnavailable records that agent's probe found it still
// unavailable: agent.unavailable with role probe, the agent cooling again
// with its cooldown doubled for each consecutive unavailable record
// (recordUnavailable). It records nothing (and reports false) when the
// agent is no longer recovering here.
func (f *Factory) RecordProbeUnavailable(subject, station string, u Unavailable, decl kernel.Unavailability) (Unavailable, bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		host := s.origin.Host
		if host == "" {
			host = hostname()
		}
		if _, ok := s.Recovering(host, f.now())[u.Agent]; !ok {
			return errUnchanged
		}
		u.Role = ProbeRole
		u = s.recordUnavailable(u, decl, f.now(), subject, station)
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return u, wrote, err
}
