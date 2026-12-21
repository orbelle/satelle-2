package frame

import (
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

const FieldOrchestrators = "orchestrators"

type Orchestrator struct {
	Principal string `json:"principal"`
	Host      string `json:"host"`
	Person    string `json:"person,omitempty"`
	Worker    string `json:"worker,omitempty"`
	Session   string `json:"session,omitempty"`
	Opened    string `json:"opened"`
	Until     string `json:"until"`
}

type Allocation struct {
	Host   string `json:"host"`
	Worker string `json:"worker"`
	At     string `json:"at"`
}

func OrchestratorsOf(s *factory.State, now time.Time) ([]Orchestrator, *Allocation) {
	var out []Orchestrator
	for _, o := range s.OrchestratorSessions(now.UnixMilli()) {
		out = append(out, Orchestrator{Principal: o.Principal, Host: o.Host, Person: o.Person, Worker: o.Worker, Session: o.Session,
			Opened: time.UnixMilli(o.Opened).UTC().Format(time.RFC3339), Until: time.UnixMilli(o.Until).UTC().Format(time.RFC3339)})
	}
	var a *Allocation
	if host := s.AllocatedHost(now.UnixMilli()); host != "" {
		x := s.OrchestratorAllocation
		a = &Allocation{Host: x.Host, Worker: x.Worker, At: time.UnixMilli(x.At).UTC().Format(time.RFC3339)}
	}
	return out, a
}

func (o Orchestrator) AuthorisedBy() string {
	if o.Person != "" {
		return "person " + o.Person
	}
	return "worker " + o.Worker + ", allocated by the hub"
}

func (o Orchestrator) Line() string {
	return fmt.Sprintf("%s on %s, authorised by %s", o.Principal, o.Host, o.AuthorisedBy())
}

func (a Allocation) Line() string {
	return fmt.Sprintf("orchestrator role allocated to worker %s on %s since %s, while no person-signed-in session is live", a.Worker, a.Host, a.At)
}

func OrchestratorsValue(os []Orchestrator, a *Allocation) string {
	var parts []string
	for _, o := range os {
		parts = append(parts, o.Line())
	}
	if a != nil {
		parts = append(parts, a.Line())
	}
	return strings.Join(parts, "; ")
}
