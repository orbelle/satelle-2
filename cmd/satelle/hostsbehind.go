package main

import (
	"fmt"
	"io"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/release"
)

func buildName(v string) string {
	if _, ok := release.Parse(v); ok {
		return v
	}
	return "a build that printed no version"
}

func hostsBehindLines(hosts []factory.HostBuild, latest string) []string {
	l, ok := release.Parse(latest)
	if !ok || l.Dev {
		return nil
	}
	latest = l.String()
	var out []string
	for _, h := range hosts {
		if h.Version != "" && driver.OlderBuild(h.Version, latest) {
			out = append(out, fmt.Sprintf("Host %s is behind: its satelle serve runs %s, the factory's latest release is %s; repair on %s: satelle update, and set [driver] update = \"release\" in its .satelle/host.local.toml so serve keeps itself current between sweeps",
				h.Host, buildName(h.Version), latest, h.Host))
		}
		if h.Hooks != "" && driver.OlderBuild(h.Hooks, latest) {
			out = append(out, fmt.Sprintf("Host %s is behind: its hooks run satelle %s, the factory's latest release is %s; repair on %s: satelle update, then restart its satelle serve, which re-pins hooks older than its own build to it",
				h.Host, buildName(h.Hooks), latest, h.Host))
		}
	}
	return out
}

func printHostsBehind(w io.Writer, s *factory.State) error {
	hosts := s.HostBuilds(time.Now().UnixMilli())
	if len(hosts) == 0 {
		return nil
	}
	for _, line := range hostsBehindLines(hosts, cachedLatest().Latest) {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}
