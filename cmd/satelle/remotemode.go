package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

func appliedHookModes(p *factory.AppliedPolicy, control string) map[string]kernel.Mode {
	out := map[string]kernel.Mode{}
	for h, hook := range p.Hooks {
		out[h] = kernel.EffectiveMode(kernel.Mode(p.Mode), hook.Mode)
	}
	if p.Revision == "" {
		return out
	}
	if proc, err := policy.Load(control, p.Revision); err == nil {
		for h := range proc.Hooks {
			out[h] = factory.HookMode(proc.Process, h)
		}
	}
	return out
}

func remoteModeRefused(s *factory.State, control, host string, now time.Time) error {
	l := s.DriverLease
	if s.Policy == nil || !l.Live(now.UnixMilli()) || l.Host == host {
		return nil
	}
	top := kernel.EffectiveMode(kernel.Mode(s.Policy.Mode))
	var lax []string
	if top != kernel.Enforce {
		lax = append(lax, fmt.Sprintf("mode %s", top))
	}
	modes := appliedHookModes(s.Policy, control)
	for _, h := range slices.Sorted(maps.Keys(modes)) {
		if modes[h] != kernel.Enforce {
			lax = append(lax, fmt.Sprintf("[hooks.%s] %s mode", h, modes[h]))
		}
	}
	if len(lax) == 0 {
		return nil
	}
	name := s.Policy.Name
	if name == "" {
		name = s.Config.Name
	}
	return refused(fmt.Errorf("satelle serve refuses to drive on %s: it is a remote joined to factory %s, whose primary is %s, and the applied policy %.12s runs hooks in observe mode (%s), so they would refuse nothing an agent session does here; repair: run the factory in enforce mode (mode = \"enforce\" in .satelle/satelle.toml, with every [hooks.<harness>] mode it declares enforce or unset, through a process story, applied), then start satelle serve here", host, name, l.Host, s.Policy.Revision, strings.Join(lax, ", ")))
}

func remoteRefusedNow(store *replica.Store, control string) error {
	s, err := store.Snapshot()
	if err != nil {
		return err
	}
	return remoteModeRefused(s, control, store.Origin.Host, time.Now())
}
