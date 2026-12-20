package frame

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const (
	WorkerGreen  = "green"
	WorkerYellow = "yellow"
	WorkerRed    = "red"
)

const (
	WorkerReporting    = "reporting"
	WorkerAttention    = "reporting, needs attention"
	WorkerNotReporting = "not reporting"
)

const (
	WorkerFresh  = 2 * factory.HostReportEvery
	WorkerLapsed = factory.LeaseSeconds * time.Second
)

const noVersion = "no version reported"

type Worker struct {
	Host        string `json:"host"`
	Version     string `json:"version,omitempty"`
	Reported    string `json:"reported"`
	Age         string `json:"age"`
	Running     int    `json:"running"`
	MaxParallel int    `json:"max_parallel"`
	Lease       bool   `json:"lease,omitempty"`
	Colour      string `json:"colour"`
	Connection  string `json:"connection"`
	Why         string `json:"why,omitempty"`
}

func (w Worker) Words() string {
	return w.Colour + ": " + w.Connection
}

func WorkersOf(s *factory.State, now time.Time) []Worker {
	at := now.UnixMilli()
	l := s.DriverLease
	primary := l.Live(at)
	var out []Worker
	for _, host := range slices.Sorted(maps.Keys(s.Drivers)) {
		r := s.Drivers[host]
		if r == nil {
			continue
		}
		age := now.Sub(time.UnixMilli(r.At))
		w := Worker{Host: host, Version: r.Version, Reported: time.UnixMilli(r.At).UTC().Format(time.RFC3339), Age: factory.FormatAge(age),
			Running: s.SessionsOn(host, at), MaxParallel: r.MaxParallel, Lease: primary && l.Host == host}
		if w.Lease && w.Version == "" {
			w.Version = l.Version
		}
		var why []string
		switch {
		case age >= WorkerLapsed:
			w.Colour, w.Connection = WorkerRed, WorkerNotReporting
			why = append(why, fmt.Sprintf("no report within the driver lease of %s: last report %s ago", reportAge(WorkerLapsed), reportAge(age)))
		case age >= WorkerFresh:
			why = append(why, fmt.Sprintf("no report within two report intervals (%s): last report %s ago", reportAge(WorkerFresh), reportAge(age)))
		}
		if primary && !w.Lease && w.Version != l.Version {
			why = append(why, fmt.Sprintf("runs %s, the primary on %s runs %s", cmp.Or(w.Version, noVersion), l.Host, cmp.Or(l.Version, noVersion)))
		}
		switch {
		case w.Colour == WorkerRed:
		case len(why) > 0:
			w.Colour, w.Connection = WorkerYellow, WorkerAttention
		default:
			w.Colour, w.Connection = WorkerGreen, WorkerReporting
		}
		w.Why = strings.Join(why, "; ")
		out = append(out, w)
	}
	return out
}

func reportAge(d time.Duration) string {
	d = max(d, 0).Truncate(time.Second)
	if d >= time.Hour {
		return factory.FormatAge(d)
	}
	m, sec := int(d/time.Minute), int(d%time.Minute/time.Second)
	switch {
	case m == 0:
		return fmt.Sprintf("%ds", sec)
	case sec == 0:
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dm%ds", m, sec)
}
