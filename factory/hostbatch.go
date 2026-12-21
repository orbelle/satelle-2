package factory

import "fmt"

type HostEntry struct {
	Origin      Origin
	Observation *Observation
	Report      *DriverClaim
}

func (f *Factory) RecordHostBatch(actor string, entries []HostEntry) ([]string, error) {
	log := f.observationLog()
	var reports []HostEntry
	var observations []LateObservation
	for _, e := range entries {
		switch {
		case e.Report != nil:
			reports = append(reports, e)
		case log != nil && e.Observation.Op != OpRefused && logged(e.Observation.Op, e.Observation.Evidence, false):
			observations = append(observations, LateObservation{Origin: e.Origin, Observation: *e.Observation})
		default:
			return f.recordHostRuns(actor, entries)
		}
	}
	refused, err := f.reportAll(actor, reports)
	if err != nil {
		return refused, err
	}
	if len(observations) == 0 {
		return refused, nil
	}
	return refused, f.RecordLateBatch(actor, observations)
}

func (f *Factory) recordHostRuns(actor string, entries []HostEntry) ([]string, error) {
	var refused []string
	var observations []LateObservation
	var reports []HostEntry
	settle := func() error {
		if len(observations) > 0 {
			err := f.RecordLateBatch(actor, observations)
			observations = nil
			return err
		}
		r, err := f.reportAll(actor, reports)
		refused, reports = append(refused, r...), nil
		return err
	}
	for _, e := range entries {
		if e.Report != nil && len(observations) > 0 || e.Report == nil && len(reports) > 0 {
			if err := settle(); err != nil {
				return refused, err
			}
		}
		if e.Report != nil {
			reports = append(reports, e)
		} else {
			observations = append(observations, LateObservation{Origin: e.Origin, Observation: *e.Observation})
		}
	}
	return refused, settle()
}

func (f *Factory) reportAll(actor string, reports []HostEntry) ([]string, error) {
	var refused []string
	for len(reports) > 0 {
		n := 1
		for n < len(reports) && reports[n].Origin == reports[0].Origin {
			n++
		}
		at := *f
		at.Origin = reports[0].Origin
		var group []string
		err := at.update(func(s *State) error {
			group = nil
			for _, e := range reports[:n] {
				if err := at.reportIn(s, actor, *e.Report); err != nil {
					group = append(group, fmt.Sprintf("the report of host %s: %v", e.Report.Host, err))
				}
			}
			return nil
		})
		if err != nil {
			return refused, err
		}
		refused, reports = append(refused, group...), reports[n:]
	}
	return refused, nil
}
