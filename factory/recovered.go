package factory

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

// Back to the primary (SPEC 22.3 decision 5): a cooling agent is offered
// no work until its reset or cooldown passes. Then it is recovering: if it
// declares a probe, the driver runs it once and records agent.recovered or
// cools it again (agent.unavailable, the cooldown doubled); without one,
// its next real launch is the test, and a session of it that binds or
// presents, or a verdict it gives as a reviewer, records agent.recovered.

// OpRecovered records that an agent whose cooling had passed proved
// available again: by its probe, or by a real launch.
const OpRecovered = "agent.recovered"

// Recovered is the agent.recovered evidence.
type Recovered struct {
	Agent string `json:"agent"`
	// By is "probe" (its declared probe exited 0) or "launch" (its next
	// real launch: a session that bound or presented, or a reviewer's
	// verdict).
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
// host, and that has not proved available since, to the record it cooled
// under (the one cooling longest since it last proved available), while
// Cooling holds none for it: such an agent is offered work again, but its
// probe runs first, or its next real launch is the test. A record of scope
// host counts only on its host. Only agent.recovered (by probe, or by a
// launch that bound, presented or gave a verdict) after the latest record
// that counts ends the recovery, and one from another host ends a
// host-scoped cooling only where it counts.
func (s *State) Recovering(host string, now time.Time) map[string]Unavailable {
	longest := map[string]Unavailable{}
	settled := map[string]bool{}
	hostScoped := map[string]bool{}
	for _, e := range s.PinnedEvents(OpUnavailable, OpJudgeUnavailable, OpRecovered) {
		switch e.Operation {
		case OpUnavailable, OpJudgeUnavailable:
			u, ok := UnavailableOf(e)
			if !ok || !Cools(u.Cause) || u.Scope == ScopeHost && u.Host != "" && host != "" && u.Host != host {
				continue
			}
			until, err := time.Parse(time.RFC3339, u.Until)
			if err != nil {
				continue
			}
			if settled[u.Agent] {
				settled[u.Agent], hostScoped[u.Agent] = false, false
				delete(longest, u.Agent)
			}
			hostScoped[u.Agent] = hostScoped[u.Agent] || u.Scope == ScopeHost
			if prev, ok := longest[u.Agent]; ok {
				if p, err := time.Parse(time.RFC3339, prev.Until); err == nil && !until.After(p) {
					continue
				}
			}
			longest[u.Agent] = u
		case OpRecovered:
			var r Recovered
			if json.Unmarshal([]byte(e.Evidence), &r) != nil {
				continue
			}
			if _, ok := longest[r.Agent]; !ok {
				continue
			}
			if !hostScoped[r.Agent] || r.Host == "" || host == "" || r.Host == host {
				settled[r.Agent] = true
			}
		}
	}
	cooling := s.Cooling(host, now)
	out := map[string]Unavailable{}
	for agent, u := range longest {
		if _, still := cooling[agent]; still || settled[agent] {
			continue
		}
		until, err := time.Parse(time.RFC3339, u.Until)
		if err != nil || until.After(now) {
			continue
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
