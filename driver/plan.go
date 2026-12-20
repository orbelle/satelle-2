package driver

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/policy"
)

// DrySweep is one dry sweep (satelle serve --self-test): what a sweep of s
// under the applied policy pol would do at now, worked out the way Sweep
// and the train decide it (the select rule, agent selection, the station
// kinds) but reading only. It sends no command, claims, records or
// launches nothing, and starts no gate or review. Each line names an item
// (or a train workflow) and its plan. An error is a decision the driver
// could not make: the launchers or a select rule that cannot be read.
func DrySweep(s *factory.State, pol *policy.Policy, now time.Time) ([]string, error) {
	if s.Policy == nil {
		return []string{"no applied policy: a sweep does nothing"}, nil
	}
	if _, err := pol.LauncherSet(); err != nil {
		return nil, fmt.Errorf("the launchers cannot be read: %w", err)
	}
	host, _ := os.Hostname()
	cooling := s.Cooling(host, now)
	running := map[string]int{}
	var out []string
	t := &Train{Now: func() time.Time { return now }}
	for _, name := range slices.Sorted(maps.Keys(s.Policy.Workflows)) {
		flow := s.Policy.Workflows[name]
		if !factory.IsTrain(flow) {
			continue
		}
		for _, member := range t.waitingMembers(s, flow) {
			if c := t.candidate(s, name, member); c != nil {
				continue
			}
			if stories, why := t.pick(s, flow, flow.Start, member); len(stories) > 0 {
				out = append(out, fmt.Sprintf("train %s/%s: would open a candidate with %s", name, member, strings.Join(stories, ", ")))
			} else {
				out = append(out, fmt.Sprintf("train %s/%s: no candidate yet (%s)", name, member, why))
			}
		}
	}
	nowMs := now.UnixMilli()
	for _, it := range items(s) {
		if it.Station == "" || it.Done || it.Cancelled {
			continue
		}
		line := it.ID + " at " + it.Station + ": "
		flow, ok := pol.Workflows[it.Workflow]
		st, declared := flow.Stations[it.Station]
		switch {
		case it.Hold != nil:
			out = append(out, line+"held ("+it.Hold.Obligation+"); left alone")
			continue
		case !ok || !declared || st.Terminal:
			continue
		case it.Lease != nil && it.Lease.Until > nowMs:
			out = append(out, line+"leased to "+it.Lease.Owner+"; left to its holder")
			continue
		}
		_, presented := s.PresentedRevision(it.ID)
		switch {
		case factory.TrainStation(flow, st):
			switch {
			case it.Train != nil && it.Train.Upgrade != nil:
				out = append(out, fmt.Sprintf("%sawaits the upgrade to %.12s; not claimed", line, it.Train.Upgrade.Digest))
			case st.Action == "select":
				stories, why := t.pick(s, flow, it.Station, it.Member)
				if len(stories) == 0 {
					out = append(out, line+"train select: "+why)
				} else {
					out = append(out, line+"train select: would take "+strings.Join(stories, ", "))
				}
			default:
				out = append(out, fmt.Sprintf("%strain would claim it and %s", line, trainPlan(st.Action, len(st.Gates))))
			}
		case judgeStation(&pol.Process, st) && (presented || !st.Performed()):
			out = append(out, line+"would review it (judge or approval gates)")
		case presented || !st.Performed() && len(st.Gates) > 0 && st.Action == "" && st.Wait == "" && st.Command == "":
			out = append(out, line+"would run its check gates "+strings.Join(st.Gates, ", "))
		case st.Performed():
			sel := SelectCooling(&pol.Process, s, it.Station, st, running, Installed, cooling)
			if sel.Chosen == "" {
				out = append(out, line+"would wait: "+sel.Why)
			} else {
				running[sel.Chosen]++
				out = append(out, line+"would dispatch "+sel.Chosen+" ("+sel.Why+")")
			}
		case st.Action == "run" && st.Actions != "":
			out = append(out, line+"would dispatch GitHub Actions workflow "+st.Actions+" on "+short(factory.ItemCommit(it))+" and wait for its run")
		case st.Action == "update":
			out = append(out, line+"would wait for every joined worker to report "+short(factory.ItemCommit(it)))
		case st.Action != "":
			out = append(out, line+"would perform action "+st.Action)
		case st.Wait != "":
			out = append(out, line+"waits for "+st.Wait)
		}
	}
	return out, nil
}

func trainPlan(action string, gates int) string {
	switch {
	case action == "run":
		return "run its post-land command"
	case action != "" && action != "isolate":
		return "perform " + action
	case gates > 0:
		return fmt.Sprintf("run its %d check gate(s)", gates)
	}
	return "work it"
}
