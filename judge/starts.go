package judge

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

type ReviewStart struct {
	Gate  string
	Start kernel.Start
}

func ReviewStation(st kernel.Station, p *policy.Policy) bool {
	if st.Next == "" || st.Wait != "" || st.Action != "" || st.Command != "" {
		return false
	}
	for _, name := range st.Gates {
		if k := p.Gates[name].Kind; k == "judge" || k == "approval" {
			return true
		}
	}
	return false
}

func Starts(ctx context.Context, f *factory.Factory, control string, p *policy.Policy, s *factory.State, id string) (map[string]ReviewStart, error) {
	it := s.Items[id]
	if it == nil {
		return nil, nil
	}
	flow := p.Workflows[it.Workflow]
	st := flow.Stations[it.Station]
	pres, ok := s.ReviewPresentation(id)
	if !ok || !ReviewStation(st, p) {
		return nil, nil
	}
	x := &suite{f: f, control: control, p: p, state: s, item: it, presentation: pres, reset: map[string]time.Time{},
		weakening: s.WeakeningFindings(id, pres.Revision)}
	families, err := x.performers(flow)
	if err != nil {
		return nil, err
	}
	repo, err := gate.Checkout(control, it.Member)
	if err != nil {
		return nil, err
	}
	checks := append(recordedChecks(s, p, st, id, pres), reportedChecks(s, p, flow, st, id, pres)...)
	session := id + "-" + rand.Text()
	out := map[string]ReviewStart{}
	for _, name := range st.Gates {
		g := p.Gates[name]
		if g.Kind != "judge" && g.Kind != "approval" {
			continue
		}
		r, err := x.prepare(name, g, flow, st, families)
		if err != nil {
			return nil, err
		}
		previous, _ := x.history(&r.result)
		input, err := x.inputs(ctx, repo, &r, previous, checks)
		if err != nil {
			return nil, err
		}
		for _, agent := range r.roster {
			_, _, start := x.prompt(session, agent, input, &r, 0)
			if cur, seen := out[agent]; !seen || start.Total > cur.Start.Total {
				out[agent] = ReviewStart{Gate: name, Start: start}
			}
		}
	}
	return out, nil
}

func recordedChecks(s *factory.State, p *policy.Policy, st kernel.Station, id string, pres factory.Presentation) []factory.CheckResult {
	latest := map[string]factory.CheckResult{}
	for _, e := range s.ItemEvents(id) {
		if e.Subject != id || e.Operation != factory.OpGateResult {
			continue
		}
		var r factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Kind == "check" && r.Revision == pres.Revision && r.Policy == pres.Policy {
			latest[r.Gate] = r
		}
	}
	var out []factory.CheckResult
	for _, name := range st.Gates {
		if r, ok := latest[name]; ok && p.Gates[name].Kind == "check" {
			out = append(out, r)
		}
	}
	return out
}

func reportedChecks(s *factory.State, p *policy.Policy, flow kernel.Flow, st kernel.Station, id string, pres factory.Presentation) []factory.CheckResult {
	latest := map[string]factory.CheckResult{}
	policies := s.ReconciledPolicies(id, pres.Policy)
	for _, e := range s.ItemEvents(id) {
		if e.Subject != id || e.Operation != factory.OpGateResult {
			continue
		}
		var r factory.CheckResult
		if json.Unmarshal([]byte(e.Evidence), &r) == nil && r.Kind == "check" && r.Revision == pres.Revision && policies[r.Policy] {
			latest[e.Station+"/"+r.Gate] = r
		}
	}
	var out []factory.CheckResult
	for _, station := range factory.Route(flow) {
		for _, name := range flow.Stations[station].Gates {
			if slices.Contains(st.Gates, name) || p.Gates[name].Report != kernel.ReportWhole {
				continue
			}
			if r, ok := latest[station+"/"+name]; ok {
				out = append(out, r)
			}
		}
	}
	return out
}
