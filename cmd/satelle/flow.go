package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func flowCommand(args []string, g globals) error {
	fs := flag.NewFlagSet("flow", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "print the flow report as JSON")
	since := fs.String("since", "", "show each measure before and after a time or an applied policy revision")
	window := fs.String("window", factory.DefaultPhaseWindowText, "the window time per station, the slowest stories and the returns are measured over")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errors.New("usage: satelle flow [--json] [--window DURATION] [--since REV_OR_TIME]")
	}
	span, err := kernel.ParseWindow(*window)
	if err != nil || span <= 0 {
		return fmt.Errorf("--window %q: use a positive duration such as 7d, 12h or 90m", *window)
	}
	dir, project, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	reader, err := openReader(dir)
	if err != nil {
		return err
	}
	s, err := reader.Snapshot()
	if err != nil {
		return err
	}
	now := time.Now()
	r, err := frame.FlowReportOf(s, now, *since)
	if err != nil {
		return err
	}
	phases := s.PhasesOf(now.Add(-span), now, *window)
	r.Phases = &phases
	slotHolders(context.Background(), &r, s, project, now)
	if *asJSON {
		return printJSON(r)
	}
	_, err = fmt.Println(strings.Join(r.Lines(), "\n"))
	return err
}

func slotHolders(ctx context.Context, r *frame.FlowReport, s *factory.State, project string, now time.Time) {
	capacity := map[string]int{"": 1}
	if pol := appliedProcess(s, project); pol != nil {
		for _, g := range pol.Gates {
			if g.Kind == "check" && g.Command != "" {
				capacity[g.Resource] = max(capacity[g.Resource], g.Slots())
			}
		}
	}
	for _, sl := range r.Slots {
		if _, ok := capacity[sl.Resource]; !ok {
			capacity[sl.Resource] = kernel.MaxCapacity
		}
	}
	at := map[string]int{}
	for i, sl := range r.Slots {
		at[sl.Resource] = i
	}
	for _, resource := range slices.Sorted(maps.Keys(capacity)) {
		held, err := gate.SlotHolders(ctx, resource, capacity[resource])
		if err != nil || len(held) == 0 {
			continue
		}
		i, ok := at[resource]
		if !ok {
			r.Slots = append(r.Slots, factory.SlotFlow{Resource: resource, Holders: []factory.SlotHolder{}, Waiters: []factory.SlotWaiter{}})
			i = len(r.Slots) - 1
			at[resource] = i
		}
		for _, h := range held {
			r.Slots[i].Holders = append(r.Slots[i].Holders, slotHolderOf(h, now))
		}
	}
}

func slotHolderOf(h gate.Holder, now time.Time) factory.SlotHolder {
	x := factory.SlotHolder{Key: h.Key, PID: h.PID}
	switch {
	case h.Priority >= gate.PriorityTrain:
		x.Class = "train"
	case h != gate.Holder{}:
		x.Class = "story"
	}
	if !h.Since.IsZero() {
		x.Since, x.Held = h.Since.UTC().Format(time.RFC3339), factory.FormatAge(now.Sub(h.Since))
	}
	return x
}

var processCache struct {
	sync.Mutex
	key string
	pol *policy.Policy
}

func appliedProcess(s *factory.State, project string) *policy.Policy {
	if project == "" || s == nil || s.Policy == nil || s.Policy.Revision == "" {
		return nil
	}
	control := filepath.Dir(project)
	key := control + " " + s.Policy.Revision
	processCache.Lock()
	defer processCache.Unlock()
	if processCache.key == key {
		return processCache.pol
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return nil
	}
	processCache.key, processCache.pol = key, pol
	return pol
}

func substrateBytes(s *factory.State, project string) map[string]int {
	pol := appliedProcess(s, project)
	if pol == nil {
		return nil
	}
	out := map[string]int{}
	for _, m := range slices.Sorted(maps.Keys(pol.Members)) {
		out[m] = len(pol.ConstitutionPrompt(m))
	}
	return out
}

var diffCache sync.Map

func diffStats(s *factory.State, project string, p *factory.Period) {
	if p == nil || project == "" {
		return
	}
	control := filepath.Dir(project)
	local, err := policy.LoadLocal(control)
	if err != nil {
		return
	}
	for i := range p.Complexity {
		c := &p.Complexity[i]
		it := s.Items[c.ID]
		if it == nil || c.Base == "" || c.Revision == "" {
			continue
		}
		checkout := local.Members[it.Member].Checkout
		if checkout == "" && it.Member == "self" {
			checkout = control
		}
		if checkout == "" {
			continue
		}
		files, lines, ok := numstat(checkout, c.Base, c.Revision)
		if ok {
			c.Files, c.Lines = &files, &lines
		}
	}
}

type stat struct{ files, lines int }

func numstat(checkout, base, rev string) (int, int, bool) {
	key := checkout + " " + base + " " + rev
	if v, ok := diffCache.Load(key); ok {
		x := v.(stat)
		return x.files, x.lines, true
	}
	cmd := exec.Command("git", "-C", checkout, "diff", "--numstat", base, rev)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, false
	}
	var x stat
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Fields(line)
		if len(parts) < 3 {
			continue
		}
		x.files++
		for _, n := range parts[:2] {
			if v, err := strconv.Atoi(n); err == nil {
				x.lines += v
			}
		}
	}
	diffCache.Store(key, x)
	return x.files, x.lines, true
}
