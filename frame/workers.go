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
		case age > WorkerLapsed:
			w.Colour, w.Connection = WorkerRed, WorkerNotReporting
			why = append(why, fmt.Sprintf("no report within the driver lease of %s: last report %s ago", factory.FormatAge(WorkerLapsed), w.Age))
		case age > WorkerFresh:
			why = append(why, fmt.Sprintf("last report %s ago, older than two report intervals (%s)", w.Age, factory.FormatAge(WorkerFresh)))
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
