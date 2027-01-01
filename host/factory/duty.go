package factory

import (
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
)

func (f *Factory) Self() (h cloud.Host) {
	hosts := f.Role.Known()
	if len(hosts) == 0 {
		if j, err := f.Membership(); err == nil && j != nil {
			hosts = j.Hosts
		}
	}
	return ThisOf(hosts)
}

func ThisOf(hosts []cloud.Host) (h cloud.Host) {
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.This }); i >= 0 {
		h = hosts[i]
	}
	return h
}
