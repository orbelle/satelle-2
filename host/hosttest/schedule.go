package hosttest

import (
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Tidy     = "name = \"tidy\"\nstart = \"clean\"\n[steps.clean]\ncommand = \"tidy\"\npass = \"cleaned\"\n[steps.cleaned]\nend = true\n[schedules.tidy]\nworkflow = \"tidy\"\nevery = \"24h\"\nrepository = \"child\"\n"
	Tidies   = "echo $SATELLE_ITEM >> $stage/tidied\n"
	Somebody = "[people]\nann = []\n"
)

func (s *Site) Tidying(n int, on string) *Fleet {
	s.T.Helper()
	fl := s.Fleet(n, Somebody, map[string]string{"small.toml": TwoSteps, "rules.toml": Seen, "tidy.toml": Tidy + "on = \"" + on + "\"\n"}, map[string]string{"hold": Hold, "look": "true\n", "tidy": Tidies})
	if n > 1 {
		fl.Ready()
		fl.Hosts[0].Until("the machines that serve are written down", func() bool {
			j, err := fl.Hosts[0].Joined()
			Must(s.T, err)
			return len(j.Hosts) == n && !slices.ContainsFunc(j.Hosts, func(h cloud.Host) bool { return !h.Serves })
		})
	}
	return fl
}

func (m *Member) Begins(name, machine string) (ids []string) {
	m.T.Helper()
	ids, err := m.StartSchedule(name, machine, engine.Actor{Name: "session", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	Must(m.T, err)
	return ids
}

func (w *Trial) AllSent() {
	w.T.Helper()
	last, err := w.Store.Last()
	Must(w.T, err)
	Must(w.T, w.SetJoined(func(now *factory.Membership) *factory.Membership {
		now.Sent = last
		return now
	}))
}

func (m *Member) StartedBy(id string) (who []string) {
	m.T.Helper()
	for _, a := range m.Did(id, engine.OpStarted) {
		who = append(who, a.Worker)
	}
	return who
}

func (m *Member) WaitsSince(id string, long time.Duration) bool {
	found, ok := m.ObstacleOf(id)
	return ok && found.Why != "" && found.Since.Add(long).Before(time.Now())
}
