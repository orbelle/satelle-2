package driver

import (
	"fmt"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

func cannotHere(it *factory.Item, host string, hosts []factory.HostLoad) (string, bool) {
	if it.CannotOn(it.Station, host) == nil {
		return "", false
	}
	joined := []string{host}
	for _, h := range hosts {
		if h.Host != host {
			joined = append(joined, h.Host)
		}
	}
	var named []string
	for _, h := range joined {
		c := it.CannotOn(it.Station, h)
		if c == nil {
			return "", true
		}
		named = append(named, fmt.Sprintf("host %s: %s", c.Host, c.Reason))
	}
	return fmt.Sprintf("every joined host returned it with satelle done --cannot (%s); it waits at %s for a host that can do its work", strings.Join(named, "; "), it.Station), true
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
