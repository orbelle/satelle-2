package factory

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/orbelle/satelle/v2/kernel"
)

const DefaultFlakeWindow = 7 * 24 * time.Hour

type FlakeCount struct {
	Package string `json:"package"`
	Test    string `json:"test"`
	Gate    string `json:"gate"`
	Count   int    `json:"count"`
	Last    string `json:"last"`
}

func (s *State) FlakeWindow() (time.Duration, string) {
	if s.Policy != nil {
		if d, err := kernel.ParseWindow(s.Policy.Jidoka.Window); err == nil && d > 0 {
			return d, s.Policy.Jidoka.Window
		}
	}
	return DefaultFlakeWindow, "7d"
}

func (s *State) Flakes(now time.Time, window time.Duration) []FlakeCount {
	type key struct{ gate, pkg, test string }
	counts := map[key]*FlakeCount{}
	for _, e := range s.HeldEvents() {
		if e.Operation != OpGateResult || !withinWindow(e.At, now, window) {
			continue
		}
		var r CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) != nil {
			continue
		}
		for _, f := range r.Findings {
			if !f.Flake || f.Test == "" {
				continue
			}
			k := key{r.Gate, f.Location, f.Test}
			c := counts[k]
			if c == nil {
				c = &FlakeCount{Package: f.Location, Test: f.Test, Gate: r.Gate}
				counts[k] = c
			}
			c.Count++
			c.Last = e.At
		}
	}
	out := make([]FlakeCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Package != b.Package {
			return a.Package < b.Package
		}
		return a.Test < b.Test
	})
	return out
}
