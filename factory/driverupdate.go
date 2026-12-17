package factory

import "cmp"

const OpDriverUpdated = "driver.updated"

type DriverUpdated struct {
	Host string `json:"host"`
	From string `json:"from"`
	To   string `json:"to"`
	Path string `json:"path"`
}

func (f *Factory) RecordDriverUpdated(u DriverUpdated) error {
	return f.update(func(s *State) error {
		u.Host = cmp.Or(s.origin.Host, hostname())
		s.record("satelle", OpDriverUpdated, "", "", mustJSON(u))
		return nil
	})
}
