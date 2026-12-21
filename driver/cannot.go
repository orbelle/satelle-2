package driver

import (
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

func cannotHere(it *factory.Item, host string, hosts []factory.HostLoad, needs []string) (string, bool) {
	joined := []factory.HostLoad{{Host: host}}
	for _, h := range hosts {
		if h.Host == host {
			joined[0] = h
		} else {
			joined = append(joined, h)
		}
	}
	if !unable(it, joined[0], needs) {
		return "", false
	}
	var named []string
	lacking, returned := 0, 0
	for _, h := range joined {
		lacks := h.Lacks(needs)
		c := it.CannotOn(it.Station, h.Host)
		switch {
		case len(lacks) > 0:
			lacking++
			named = append(named, fmt.Sprintf("host %s lacks %s", h.Host, strings.Join(lacks, ", ")))
		case c != nil:
			returned++
			named = append(named, fmt.Sprintf("host %s: %s", c.Host, c.Reason))
		default:
			return "", true
		}
	}
	switch {
	case returned == 0:
		return factory.NoHostHasProgramsCause(it.Member, needs, joined), true
	case lacking == 0:
		return fmt.Sprintf("every joined host returned it with satelle done --cannot (%s); it waits at %s for a host that can do its work, or until the cause is fixed and satelle retry %s --why REASON offers it to every host again", strings.Join(named, "; "), it.Station, it.ID), true
	}
	return fmt.Sprintf("no joined host can do it: each lacks a program member %s needs (%s) or returned it with satelle done --cannot (%s); it waits at %s for a host that can do its work",
		it.Member, strings.Join(needs, ", "), strings.Join(named, "; "), it.Station), true
}

func unable(it *factory.Item, h factory.HostLoad, needs []string) bool {
	return len(h.Lacks(needs)) > 0 || it.CannotOn(it.Station, h.Host) != nil
}

func ableHosts(others []factory.HostLoad, it *factory.Item) []factory.HostLoad {
	var out []factory.HostLoad
	for _, h := range others {
		if it.CannotOn(it.Station, h.Host) == nil {
			out = append(out, h)
		}
	}
	return out
}
