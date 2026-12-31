package host

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) shortAt(h cloud.Host) *cloud.Shortage {
	var l *cloud.Load
	if h.This {
		l = f.loaded()
	} else {
		o, _ := offered(h)
		l = o.Load
	}
	if l == nil {
		return nil
	}
	return l.Short
}

func (f *Factory) mayClear(a engine.Action) bool {
	of := f.machineOfTask(a.Item)
	return of != "" && f.shortAt(f.hostOf(of, f.role.known())) != nil
}

func (f *Factory) shortFor(h cloud.Host, a engine.Action) string {
	short, who := f.shortAt(h), h.Worker()
	if h.This {
		who = f.me()
	}
	if short == nil || f.machineOfTask(a.Item) == who || h.This && f.staysOnPrime(a) {
		return ""
	}
	return "it is " + short.String()
}

func (f *Factory) shortHere(a engine.Action) string { return f.shortFor(cloud.Host{This: true}, a) }

func (f *Factory) shortages(r engine.Running, a engine.Action) (whys string) {
	if !f.role.many() {
		if why := f.shortHere(a); why != "" {
			return "; " + why
		}
		return ""
	}
	hosts := f.role.known()
	for _, h := range hosts {
		if h.Gone || a.Prime && !h.This || f.rests(r, h, a) != "" || f.lacksRole(a, h, h.This) != "" || f.bound(a.Item, h.Worker()) != "" {
			continue
		}
		if why := f.shortFor(h, a); why != "" {
			whys += "; " + cloud.Short(h.Worker(), hosts) + ": " + why
		}
	}
	return whys
}

func (f *Factory) withoutShort(full []string) []string {
	hosts := f.role.known()
	return slices.DeleteFunc(slices.Clone(full), func(who string) bool { return f.shortAt(f.hostOf(who, hosts)) != nil })
}
