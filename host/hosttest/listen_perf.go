//go:build perf

package hosttest

func (fl *Fleet) Hears(notices bool) {
	fl.T.Helper()
	way := Unknown404
	if notices {
		way = passes
	}
	for _, m := range fl.Hosts {
		m.Wire.Goes(way)
	}
	for _, m := range fl.Hosts {
		if notices {
			m.Listens()
		} else {
			m.HearsNothing()
		}
	}
}
