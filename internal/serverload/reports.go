package serverload

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

type ReportMix struct {
	CPUs         float64 `json:"cpus"`
	Hosts        int     `json:"hosts"`
	Reports      int     `json:"reports"`
	Observations int     `json:"observations"`
	Intervals    int     `json:"intervals"`
	Turns        int     `json:"turns"`
}

var ProductionMix = ReportMix{CPUs: 1.0 / 16, Hosts: 3, Reports: 3, Observations: 8, Intervals: 8, Turns: 4}

func (m ReportMix) Entries() int { return m.Reports + m.Observations }

var ReportLimits = func() Limits {
	l := Production
	l.Events, l.Stories, l.StateBytes, l.SeedBytes = 1500, 30, 100<<10, 8<<20
	return l
}()

const ReportShare = 0.2

type ReportsResult struct {
	Commit           string        `json:"commit"`
	CPUs             float64       `json:"cpus"`
	Mix              ReportMix     `json:"mix"`
	Idle             time.Duration `json:"idle"`
	OneByOne         time.Duration `json:"one_by_one"`
	Batched          time.Duration `json:"batched"`
	OneByOneCommands int           `json:"one_by_one_commands"`
	BatchedCommands  int           `json:"batched_commands"`
}

func (r *ReportsResult) Share() float64 {
	if r.OneByOne <= 0 {
		return 1
	}
	return float64(r.Batched) / float64(r.OneByOne)
}

func (r *ReportsResult) Breach() string {
	if r.Share() <= ReportShare {
		return ""
	}
	return fmt.Sprintf("reports: the hub spent %s of CPU on batched state reports against %s sent one by one as 2.2.220 sends them, %.0f%%, over the %.0f%% allowed",
		r.Batched, r.OneByOne, 100*r.Share(), 100*ReportShare)
}

func (r *ReportsResult) Notes() string {
	return fmt.Sprintf("State reports (%d hosts, %d reports and %d observations each per interval, %d turns of %d intervals; 1 CPU at %.2f%%): one by one %s of hub CPU in %d commands, batched %s in %d commands, %.0f%%.",
		r.Mix.Hosts, r.Mix.Reports, r.Mix.Observations, r.Mix.Turns, r.Mix.Intervals, 100*r.CPUs, r.OneByOne, r.OneByOneCommands, r.Batched, r.BatchedCommands, 100*r.Share())
}

func MeasureReports(ctx context.Context, dir, commit string, l Limits, m ReportMix) (*ReportsResult, string, error) {
	bin := filepath.Join(dir, "satelle-server")
	if err := Build(ctx, bin, commit); err != nil {
		return nil, "", err
	}
	lg, err := Generate(filepath.Join(dir, "ledger"), l)
	if err != nil {
		return nil, "", err
	}
	s, err := Start(ctx, bin, l)
	if err != nil {
		return nil, "", err
	}
	defer s.Close()
	if _, err := Seed(ctx, s.URL, s.Tokens.Owner, lg); err != nil {
		return nil, s.Logs(), err
	}
	if err := s.Throttle(ctx, m.CPUs); err != nil {
		return nil, s.Logs(), err
	}
	r := &ReportsResult{Commit: commit, CPUs: float64(s.NanoCPUs) / 1e9, Mix: m}
	h, err := newHosts(ctx, s.URL, s.Tokens.Driver)
	if err != nil {
		return r, s.Logs(), err
	}
	if _, err := h.round(ctx, m, false); err != nil {
		return r, s.Logs(), fmt.Errorf("the first reports: %w", err)
	}
	stop, err := followers(ctx, s.URL, s.Tokens, h.head, l)
	if err != nil {
		return r, s.Logs(), err
	}
	defer stop()
	idle, err := s.spent(ctx, func() (int, error) {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(5 * time.Second):
			return 0, nil
		}
	})
	if err != nil {
		return r, s.Logs(), err
	}
	r.Idle = idle.cpu
	measure := func(batched bool, cpu *time.Duration, commands *int) error {
		sp, err := s.spent(ctx, func() (int, error) {
			n := 0
			for range m.Intervals {
				k, err := h.round(ctx, m, batched)
				n += k
				if err != nil {
					return n, err
				}
			}
			return n, nil
		})
		*cpu += sp.cpu - time.Duration(float64(idle.cpu)*float64(sp.wall)/float64(max(idle.wall, time.Millisecond)))
		*commands += sp.commands
		return err
	}
	for range m.Turns {
		if err := measure(false, &r.OneByOne, &r.OneByOneCommands); err != nil {
			return r, s.Logs(), fmt.Errorf("reports one by one: %w", err)
		}
		if err := measure(true, &r.Batched, &r.BatchedCommands); err != nil {
			return r, s.Logs(), fmt.Errorf("batched reports: %w", err)
		}
	}
	r.Batched = max(r.Batched, 0)
	return r, s.Logs(), nil
}

func (s *Stack) Throttle(ctx context.Context, cpus float64) error {
	if _, err := docker(ctx, "update", "--cpus", strconv.FormatFloat(cpus, 'f', -1, 64), s.server); err != nil {
		return err
	}
	quota, err := docker(ctx, "inspect", "-f", "{{.HostConfig.NanoCpus}}", s.server)
	if err != nil {
		return err
	}
	if _, err := fmt.Sscan(quota, &s.NanoCPUs); err != nil {
		return fmt.Errorf("docker inspect quota %q: %w", quota, err)
	}
	return nil
}

type spent struct {
	cpu, wall time.Duration
	commands  int
}

func (s *Stack) spent(ctx context.Context, run func() (int, error)) (spent, error) {
	before, err := s.CPU(ctx)
	if err != nil {
		return spent{}, err
	}
	start := time.Now()
	n, err := run()
	wall := time.Since(start)
	after, cerr := s.CPU(ctx)
	return spent{cpu: after - before, wall: wall, commands: n}, errors.Join(err, cerr)
}

type hosts struct {
	c    *hub.Client
	head uint64
}

func newHosts(ctx context.Context, url, token string) (*hosts, error) {
	c, err := hub.NewClient(url, token)
	if err != nil {
		return nil, err
	}
	rep, err := c.Command(ctx, hub.Command{Op: factory.OpDriverClaim, Driver: &factory.DriverClaim{Host: "load-host"}})
	if err != nil {
		return nil, fmt.Errorf("claim the driver lease: %w", err)
	}
	return &hosts{c: c, head: rep.Position.Head.Seq}, nil
}

func (h *hosts) send(ctx context.Context, cmd hub.Command) error {
	rep, err := h.c.Command(ctx, cmd)
	if err != nil {
		return fmt.Errorf("%s: %w", cmd.Op, err)
	}
	if rep.Result != nil && rep.Result.Warning != "" {
		return fmt.Errorf("%s: %s", cmd.Op, rep.Result.Warning)
	}
	for head := rep.Position.Head.Seq; h.head < head; {
		page, err := h.c.EventsFold(ctx, h.head, 0, hub.FoldChanges)
		if err != nil {
			return fmt.Errorf("the pull after %s: %w", cmd.Op, err)
		}
		next := page.Position.Head.Seq
		if n := len(page.Events); n > 0 {
			next = page.Events[n-1].Seq
		}
		if next <= h.head {
			break
		}
		h.head = next
	}
	return nil
}

func hostName(i int) string { return fmt.Sprintf("load-host-%d", i+1) }

func hostClaim(i int) *factory.DriverClaim {
	limit := 2
	return &factory.DriverClaim{Host: hostName(i), MaxParallel: &limit, Ready: true, Seq: time.Now().UnixNano()}
}

var loadEvidence = json.RawMessage(`{"harness":"claude","rule":"no-lease","why":"a tool call outside the lease"}`)

func observation(i int) *factory.Observation {
	return &factory.Observation{ID: rand.Text(), Op: factory.OpWouldRefuse, Item: "sess-" + hostName(i), At: time.Now(), Evidence: loadEvidence}
}

func (m ReportMix) interval(i int) []hub.BatchEntry {
	origin := factory.Origin{Host: hostName(i)}
	var out []hub.BatchEntry
	k := 0
	for n := range m.Entries() {
		if k < m.Reports && n*m.Reports >= k*m.Entries() {
			out = append(out, hub.BatchEntry{Origin: origin, Report: hostClaim(i)})
			k++
			continue
		}
		out = append(out, hub.BatchEntry{Origin: origin, Observation: observation(i)})
	}
	return out
}

func (h *hosts) round(ctx context.Context, m ReportMix, batched bool) (int, error) {
	n := 0
	for i := range m.Hosts {
		origin := factory.Origin{Host: hostName(i)}
		entries := m.interval(i)
		if batched {
			n++
			if err := h.send(ctx, hub.Command{Op: hub.OpHostBatch, Origin: origin, Batch: entries}); err != nil {
				return n, err
			}
			continue
		}
		for _, e := range entries {
			cmd := hub.Command{Op: factory.OpDriverReport, Origin: origin, Driver: e.Report}
			if e.Observation != nil {
				cmd = hub.Command{Op: hub.OpObserveBatch, Origin: origin, Observations: []factory.LateObservation{{Origin: origin, Observation: *e.Observation}}}
			}
			n++
			if err := h.send(ctx, cmd); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

func followers(ctx context.Context, url string, tokens Tokens, head uint64, l Limits) (func(), error) {
	run, cancel := context.WithCancel(ctx)
	rec := &recorder{start: time.Now()}
	var wg sync.WaitGroup
	for i := range l.TUIs + 1 {
		token, who, from, pull := tokens.Owner, fmt.Sprintf("tui%d", i), uint64(0), true
		if i == 0 {
			token, who, from, pull = tokens.Driver, "driver", head, false
		}
		c, err := hub.NewClient(url, token)
		if err != nil {
			cancel()
			wg.Wait()
			return nil, err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			follower(run, run, rec, who, from, pull, l.Wait, func(ctx context.Context, head uint64, wait int) (hub.Reply, error) {
				return c.EventsFold(ctx, head, wait, hub.FoldActive)
			})
		}()
	}
	return func() { cancel(); wg.Wait() }, nil
}
