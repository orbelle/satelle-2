package factory

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	OpFactoryStopped     = "andon.factory_stopped"
	FactoryStoppedCause  = "factory-stopped"
	FactoryStoppedPerson = "person"
)

const (
	StoppedHubSilent     = "hub-silent"
	StoppedLeaseChurn    = "lease-churn"
	StoppedSessionExpiry = "session-expiry"
)

type StoppedSpell struct {
	Since    string          `json:"since"`
	Until    string          `json:"until,omitempty"`
	Reason   string          `json:"reason"`
	Causes   []string        `json:"causes,omitempty"`
	Stopped  StoppedWork     `json:"stopped"`
	Evidence StoppedEvidence `json:"evidence"`
	Request  string          `json:"request,omitempty"`
}

type StoppedWork struct {
	Sessions int `json:"sessions"`
	Reviews  int `json:"reviews"`
	Trains   int `json:"trains"`
}

type StoppedEvidence struct {
	LastHubOK       string   `json:"last_hub_ok,omitempty"`
	HubFailingSince string   `json:"hub_failing_since,omitempty"`
	HubMedianMS     int64    `json:"hub_median_ms"`
	HubSamples      int      `json:"hub_samples"`
	LeaseReclaims   int      `json:"lease_reclaims"`
	StoppedSessions []string `json:"stopped_sessions,omitempty"`
}

func (w StoppedWork) String() string {
	return fmt.Sprintf("%s, %s, %s", plural(w.Sessions, "session"), plural(w.Reviews, "review"), plural(w.Trains, "train"))
}

func (e StoppedEvidence) String() string {
	parts := []string{fmt.Sprintf("hub median latency %dms over %d samples", e.HubMedianMS, e.HubSamples)}
	if e.LastHubOK != "" {
		parts = append(parts, "last hub command succeeded at "+e.LastHubOK)
	}
	parts = append(parts, fmt.Sprintf("driver lease re-claimed %d times in 10m", e.LeaseReclaims))
	if len(e.StoppedSessions) > 0 {
		parts = append(parts, "stopped at cached lease expiry: "+strings.Join(e.StoppedSessions, ", "))
	}
	return strings.Join(parts, "; ")
}

func (sp StoppedSpell) Line() string {
	return fmt.Sprintf("FACTORY STOPPED since %s: %s; stopped: %s", sp.Since, sp.Reason, sp.Stopped)
}

func (sp StoppedSpell) HubSilent() bool { return slices.Contains(sp.Causes, StoppedHubSilent) }

func (sp StoppedSpell) FailingSince() string { return cmp.Or(sp.Evidence.HubFailingSince, sp.Since) }

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func spellCause(since string) string { return FactoryStoppedCause + ":" + since }

func (s *State) ownerActionPolicy() (string, string, error) {
	if s.Policy == nil {
		return "", "", errors.New("no policy is applied; requests.toml is not in force")
	}
	for _, name := range slices.Sorted(maps.Keys(s.Policy.Requests.Policies)) {
		p := s.Policy.Requests.Policies[name]
		if p.Mode == FactoryStoppedPerson && p.Role == OwnerRole {
			return name, p.Mode, nil
		}
	}
	return "", "", fmt.Errorf("no request policy of mode %s for role %s is declared", FactoryStoppedPerson, OwnerRole)
}

func (s *State) stoppedRequest(since string) string {
	cause := spellCause(since)
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		if it := s.Items[id]; it.Kind == RequestKind && it.Andon != nil && it.Andon.Cause == cause {
			return id
		}
	}
	return ""
}

func (f *Factory) RaiseFactoryStopped(sp StoppedSpell) (string, bool, error) {
	var id string
	var wrote bool
	err := f.update(func(s *State) error {
		id, wrote = "", false
		if sp.Since == "" {
			return errors.New("a factory-stopped request needs the spell's start")
		}
		if id = s.stoppedRequest(sp.Since); id != "" {
			return errUnchanged
		}
		name, mode, err := s.ownerActionPolicy()
		if err != nil {
			return err
		}
		if id, err = s.newID(s.Prefix(RequestKind)); err != nil {
			return err
		}
		question := fmt.Sprintf("The factory has been stopped since %s: %s. Restore the hub or the driver so work moves again.", sp.Since, sp.Reason)
		why := fmt.Sprintf("no story can move: stopped %s; %s", sp.Stopped, sp.Evidence)
		evidence := []string{sp.Reason, "stopped: " + sp.Stopped.String(), sp.Evidence.String()}
		s.Items[id] = &Item{ID: id, Kind: RequestKind, Fields: map[string]string{"title": question}, Andon: &Andon{
			Policy: name, Mode: mode, Role: OwnerRole, Kind: "action", Question: question, Why: why,
			Asker: "satelle", Status: "forwarded", Verdict: "forward", Screener: "unscreened", Unscreened: true,
			Cause: spellCause(sp.Since), Evidence: evidence,
		}}
		s.record("satelle", "request.new", id, "", mustJSON(map[string]any{
			"policy": name, "mode": mode, "kind": "action", "question": question, "why_unsettled": why,
			"asker": "satelle", "cause": FactoryStoppedCause, "spell": sp,
		}))
		s.record("satelle", "request.screened", id, "", mustJSON(map[string]any{"verdict": "forward", "screener": "unscreened", "unscreened": true, "family": ""}))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return id, wrote, err
}

func (s *State) spellRecorded(since string) bool {
	for i := len(s.Events) - 1; i >= 0; i-- {
		if e := s.Events[i]; e.Operation == OpFactoryStopped && e.Subject == since {
			return true
		}
	}
	return false
}

func (f *Factory) RecordFactorySpell(sp StoppedSpell) (bool, error) {
	wrote := false
	err := f.update(func(s *State) error {
		wrote = false
		if sp.Since == "" || sp.Until == "" {
			return errors.New("a factory-stopped spell needs its start and end")
		}
		if s.spellRecorded(sp.Since) {
			return errUnchanged
		}
		if sp.Request == "" {
			sp.Request = s.stoppedRequest(sp.Since)
		}
		s.record("satelle", OpFactoryStopped, sp.Since, "", mustJSON(sp))
		wrote = true
		return nil
	})
	if errors.Is(err, errUnchanged) {
		err = nil
	}
	return wrote, err
}
