package hub

import (
	"context"
	"errors"
	"net/url"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/observe"
)

const ObservationsPath = "/v1/observations"

type ObserveReport struct {
	Groups   []*observe.Group  `json:"groups"`
	Evidence []HarnessEvidence `json:"evidence"`
}

type HarnessEvidence struct {
	Harness        string `json:"harness"`
	Runs           int    `json:"runs"`
	Items          int    `json:"items"`
	WouldRefuse    int    `json:"would_refuse"`
	Unclassified   int    `json:"unclassified"`
	FalsePositives int    `json:"false_positives"`
}

func ReportObservations(s *factory.State, item string) (*ObserveReport, error) {
	obs, err := s.Observations()
	if err != nil {
		return nil, err
	}
	rep := &ObserveReport{Groups: observe.Report(obs, item), Evidence: []HarnessEvidence{}}
	for _, h := range factory.Harnesses {
		ev := s.EvidenceOf(obs, h)
		rep.Evidence = append(rep.Evidence, HarnessEvidence{Harness: h, Runs: ev.Runs, Items: ev.Items, WouldRefuse: ev.WouldRefuse,
			Unclassified: ev.Unclassified, FalsePositives: ev.FalsePositives})
	}
	return rep, nil
}

func (r *ObserveReport) HookEvidence(harness string) factory.HookEvidence {
	for _, e := range r.Evidence {
		if e.Harness == harness {
			return factory.HookEvidence{Harness: harness, Runs: e.Runs, Items: e.Items, WouldRefuse: e.WouldRefuse,
				Unclassified: e.Unclassified, FalsePositives: e.FalsePositives}
		}
	}
	return factory.HookEvidence{Harness: harness}
}

func (c *Client) Observations(ctx context.Context, item string) (*ObserveReport, error) {
	path := ObservationsPath
	if item != "" {
		path += "?item=" + url.QueryEscape(item)
	}
	rep, err := c.call(ctx, "GET", path, nil, nil)
	if err != nil {
		return nil, err
	}
	if rep.Observations == nil {
		return nil, errors.New("the hub returned no observe report")
	}
	return rep.Observations, nil
}
