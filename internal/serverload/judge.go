package serverload

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

type Result struct {
	Commit      string        `json:"commit"`
	Events      int           `json:"events"`
	StateBytes  int           `json:"state_bytes"`
	SeedBytes   int64         `json:"seed_bytes"`
	SeedTook    time.Duration `json:"seed_ns"`
	CPUs        float64       `json:"cpus"`
	MemoryLimit int64         `json:"memory_limit_bytes"`
	Run         time.Duration `json:"run_ns"`
	Requests    int           `json:"requests"`
	Commands    int           `json:"commands"`
	Errors      int           `json:"errors"`
	P50         time.Duration `json:"p50_ns"`
	P95         time.Duration `json:"p95_ns"`
	Max         time.Duration `json:"max_ns"`
	MaxRequest  string        `json:"max_request,omitempty"`
	First       time.Duration `json:"first_minute_median_ns"`
	Last        time.Duration `json:"last_minute_median_ns"`
	MemoryPeak  int64         `json:"memory_peak_bytes"`
	MemoryReads int           `json:"memory_reads"`
	OOMKills    int           `json:"oom_kills"`
	Breaches    []string      `json:"breaches"`
	Summary     string        `json:"notes"`

	memoryMisses int
}

func (r *Result) Seeded(err error, mem Memory, running bool) {
	reads, misses := r.observe(mem)
	if err != nil {
		r.Breaches = append(r.Breaches, fmt.Sprintf("seed: the seed of %d events and %s failed: %v", r.Events, mib(r.SeedBytes), err))
	}
	r.memory(running, "seed", reads, misses, mem.Miss)
}

func (r *Result) Served(samples []Sample, l Limits, mem Memory, running bool) {
	reads, misses := r.observe(mem)
	r.Run, r.Requests = l.Run, len(samples)
	var commands []time.Duration
	var firstErr string
	for _, s := range samples {
		if d := s.Latency(); d > r.Max {
			r.Max, r.MaxRequest = d, fmt.Sprintf("%s %s at %s", s.Who, s.Kind, s.At.Round(time.Second))
		}
		if s.Err != "" {
			r.Errors++
			if firstErr == "" {
				firstErr = fmt.Sprintf("%s %s at %s: %s", s.Who, s.Kind, s.At.Round(time.Second), s.Err)
			}
			continue
		}
		if s.Kind == KindCommand {
			commands = append(commands, s.Took)
		}
	}
	r.Commands = len(commands)
	r.P50, r.P95 = percentile(commands, 50), percentile(commands, 95)
	window := min(time.Minute, l.Run/10)
	r.First, r.Last = median(samples, 0, window), median(samples, l.Run-window, l.Run)
	if r.Commands == 0 {
		r.Breaches = append(r.Breaches, "commands: the driver completed no command")
	}
	if r.Errors > 0 {
		r.Breaches = append(r.Breaches, fmt.Sprintf("errors: %d of %d requests failed, over the limit of none; the first: %s", r.Errors, r.Requests, firstErr))
	}
	if r.P95 >= l.P95 {
		r.Breaches = append(r.Breaches, fmt.Sprintf("p95: the 95th percentile of %d commands is %s, not under its limit of %s", r.Commands, ms(r.P95), ms(l.P95)))
	}
	if r.Max > l.Max {
		r.Breaches = append(r.Breaches, fmt.Sprintf("max: %s took %s beyond its wait, over the limit of %s for any request", r.MaxRequest, ms(r.Max), ms(l.Max)))
	}
	switch {
	case r.First == 0 || r.Last == 0:
		r.Breaches = append(r.Breaches, fmt.Sprintf("drift: the driver completed no request in the first or the last %s (medians %s and %s), so its drift against the limit of %.0f%% is unknown",
			window, ms(r.First), ms(r.Last), 100*l.Drift))
	case float64(r.Last) > float64(r.First)*(1+l.Drift):
		r.Breaches = append(r.Breaches, fmt.Sprintf("drift: the median of the last %s is %s, %.0f%% over the first %s's %s, over the limit of %.0f%%",
			window, ms(r.Last), 100*(float64(r.Last)/float64(r.First)-1), window, ms(r.First), 100*l.Drift))
	}
	r.memory(running, "traffic", reads, misses, mem.Miss)
}

func (r *Result) observe(mem Memory) (reads, misses int) {
	reads, misses = mem.Samples-r.MemoryReads, mem.Misses-r.memoryMisses
	r.MemoryPeak, r.OOMKills = max(r.MemoryPeak, mem.Peak), max(r.OOMKills, mem.OOMKills)
	r.MemoryReads, r.memoryMisses = mem.Samples, mem.Misses
	return reads, misses
}

func (r *Result) memory(running bool, phase string, reads, misses int, miss string) {
	switch {
	case r.OOMKills > 0:
		r.Breaches = append(r.Breaches, fmt.Sprintf("memory: satelle-server was killed out of memory during the %s, over its limit of %s", phase, mib(r.MemoryLimit)))
	case !running:
		r.Breaches = append(r.Breaches, fmt.Sprintf("memory: satelle-server stopped during the %s", phase))
	case reads == 0:
		r.Breaches = append(r.Breaches, fmt.Sprintf("memory: no reading of satelle-server's memory was taken during the %s, so it is not known to stay under its limit of %s; the last failed read: %s", phase, mib(r.MemoryLimit), orNone(miss)))
	case misses > 0:
		r.Breaches = append(r.Breaches, fmt.Sprintf("memory: %d of %d readings of satelle-server's memory failed during the %s, so it is not known to stay under its limit of %s; the last: %s", misses, reads+misses, phase, mib(r.MemoryLimit), orNone(miss)))
	case r.MemoryPeak >= r.MemoryLimit:
		r.Breaches = append(r.Breaches, fmt.Sprintf("memory: satelle-server's memory peaked at %s, not under its limit of %s", mib(r.MemoryPeak), mib(r.MemoryLimit)))
	}
}

func (r *Result) Notes() string {
	return fmt.Sprintf("Server load (%d events, %s folded state, %s seed in %s; 1 CPU at %.0f%%, %s): commands p50 %s, p95 %s; slowest request %s; memory peak %s.",
		r.Events, mib(int64(r.StateBytes)), mib(r.SeedBytes), r.SeedTook.Round(time.Second), 100*r.CPUs, mib(r.MemoryLimit),
		ms(r.P50), ms(r.P95), ms(r.Max), mib(r.MemoryPeak))
}

func (r *Result) JSON() ([]byte, error) {
	if r.Breaches == nil {
		r.Breaches = []string{}
	}
	r.Summary = r.Notes()
	return json.MarshalIndent(r, "", "  ")
}

func percentile(d []time.Duration, p int) time.Duration {
	if len(d) == 0 {
		return 0
	}
	sorted := slices.Clone(d)
	slices.Sort(sorted)
	i := (p*len(sorted)+99)/100 - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

func median(samples []Sample, from, to time.Duration) time.Duration {
	var d []time.Duration
	for _, s := range samples {
		if s.Err == "" && s.Who == "driver" && (s.Kind == KindCommand || s.Kind == KindRenew) && s.At >= from && s.At < to {
			d = append(d, s.Took)
		}
	}
	return percentile(d, 50)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func ms(d time.Duration) string { return d.Round(time.Millisecond).String() }

func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }
