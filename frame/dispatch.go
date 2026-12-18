package frame

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

type Pool struct {
	Limit      int
	Performers func(kernel.Station) []string
	Host       string
}

const (
	QueueNoSlot  = "no performer slot"
	QueueCooling = "agent cooling"
	QueueSweep   = "waiting for the sweep"
)

func Dispatch(f *Frame, s *factory.State, p Pool, now time.Time) {
	if s.Policy == nil {
		return
	}
	limit := max(p.Limit, 1)
	holders := slotHolders(s, now)
	cooling := s.Cooling(p.Host, now)
	for i := range f.Stories {
		row := &f.Stories[i]
		it := s.Items[row.ID]
		if row.State != "queued" || it == nil {
			continue
		}
		st, ok := agentStation(s, it)
		if !ok {
			continue
		}
		switch performers := performersOf(p, st); {
		case len(holders) >= limit:
			row.Queue = fmt.Sprintf("%s: max_parallel %d, held by %s", QueueNoSlot, limit, strings.Join(holders, ", "))
		case len(performers) > 0 && allCooling(performers, cooling):
			var agents []string
			for _, a := range performers {
				agents = append(agents, a+" until "+cooling[a].Until)
			}
			row.Queue = QueueCooling + ": " + strings.Join(agents, ", ")
		default:
			row.Queue = QueueSweep
		}
	}
}

func performersOf(p Pool, st kernel.Station) []string {
	if p.Performers == nil {
		return nil
	}
	return p.Performers(st)
}

func allCooling(agents []string, cooling map[string]factory.Unavailable) bool {
	return !slices.ContainsFunc(agents, func(a string) bool { _, ok := cooling[a]; return !ok })
}

func agentStation(s *factory.State, it *factory.Item) (kernel.Station, bool) {
	if it.Station == "" || it.Done || it.Cancelled || it.Hold != nil || it.CheckWait != nil {
		return kernel.Station{}, false
	}
	if _, presented := s.PresentedRevision(it.ID); presented {
		return kernel.Station{}, false
	}
	flow, ok := s.Policy.Workflows[it.Workflow]
	st, declared := flow.Stations[it.Station]
	if !ok || !declared || st.Terminal || !st.Performed() || !st.Worktree || factory.TrainStation(flow, st) {
		return kernel.Station{}, false
	}
	return st, true
}

func slotHolders(s *factory.State, now time.Time) []string {
	var out []string
	for _, it := range s.Stories() {
		l, r := it.Lease, it.Run
		switch {
		case it.Finished() != "":
		case l != nil && !l.Interactive && !l.Train && l.Until > now.UnixMilli():
			out = append(out, fmt.Sprintf("%s (%s)", it.ID, strings.TrimPrefix(l.Owner, "agent:")))
		case (l == nil || l.Until <= now.UnixMilli()) && r != nil && !r.Interactive &&
			(r.State == factory.RunLive || r.State == factory.RunStarting || r.State == factory.RunStopping):
			out = append(out, fmt.Sprintf("%s (session %s still running)", it.ID, r.Session))
		}
	}
	return out
}
