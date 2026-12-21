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

const OpDriverUpdateFailed = "driver.update-failed"

type DriverUpdateFailed struct {
	Host    string `json:"host"`
	From    string `json:"from"`
	Release string `json:"release"`
	Path    string `json:"path"`
	Error   string `json:"error"`
}

func (f *Factory) RecordDriverUpdateFailed(u DriverUpdateFailed) error {
	return f.update(func(s *State) error {
		u.Host = cmp.Or(s.origin.Host, hostname())
		s.record("satelle", OpDriverUpdateFailed, "", "", mustJSON(u))
		return nil
	})
}

const OpHooksRepinned = "hook.repinned"

type HooksRepinned struct {
	Host       string `json:"host"`
	Checkout   string `json:"checkout"`
	Was        string `json:"was"`
	WasVersion string `json:"was_version"`
	Binary     string `json:"binary"`
	Version    string `json:"version"`
}

func (f *Factory) RecordHooksRepinned(r HooksRepinned) error {
	return f.update(func(s *State) error {
		r.Host = cmp.Or(s.origin.Host, hostname())
		s.record("satelle", OpHooksRepinned, "", "", mustJSON(r))
		return nil
	})
}
