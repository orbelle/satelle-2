package main

import (
	"fmt"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func remoteModeRefused(s *factory.State, control, host string, now time.Time) error {
	l := s.DriverLease
	if s.Policy == nil || !l.Live(now.UnixMilli()) || l.Host == host {
		return nil
	}
	mode := kernel.EffectiveMode(kernel.Mode(s.Policy.Mode))
	if mode == kernel.Enforce && s.Policy.Revision != "" {
		if p, err := policy.Load(control, s.Policy.Revision); err == nil {
			mode = kernel.EffectiveMode(p.Mode, p.Hooks["claude"].Mode)
		}
	}
	if mode == kernel.Enforce {
		return nil
	}
	name := s.Policy.Name
	if name == "" {
		name = s.Config.Name
	}
	return refused(fmt.Errorf("satelle serve refuses to drive on %s: it is a remote joined to factory %s, whose primary is %s, and the applied policy %.12s runs its hooks in %s mode, so they would refuse nothing an agent session does here; repair: run the factory in enforce mode (mode = \"enforce\" in .satelle/satelle.toml, with no [hooks.claude] mode below it, through a process story, applied), then start satelle serve here", host, name, l.Host, s.Policy.Revision, mode))
}
