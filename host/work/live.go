package work

import (
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Live struct {
	Name     string
	Page     string
	Server   string
	Serving  bool
	Serves   string
	Machines []Taken
	Views    []engine.View
	Next     engine.View
	Inbox    *engine.View
	Wishes   *engine.View
	Latest   []Event
	Process  Process
	Hosts    []cloud.Host

	Away    time.Time
	Unsent  uint64
	Waits   time.Time
	Agents  []AgentAt
	Lacks   []LackAt
	Differs []RunsAt

	Schedules []engine.Scheduled

	Questions map[string][]engine.Call

	Does  map[uint64]Did
	Quiet time.Duration
}

type Taken struct {
	Machine string
	Items   int
	Places  int
	Of      string
	Does    string
}

type Event struct {
	ledger.Event
	Item bool
	Who  string
}

type Process struct {
	Commit  string
	Date    time.Time
	Link    string
	Newer   string
	Applies string
}

type AgentAt struct{ Agent, Machine, State string }

type LackAt struct{ Machine, What string }

type RunsAt struct{ Machine, Version string }

func (l *Live) Elsewhere() {
	for _, h := range l.Hosts {
		if h.This || h.Gone || !h.Serves {
			continue
		}
		l.Serving = true
		if p := h.Runs(); p != nil && (h.Prime || l.Serves == "") {
			l.Serves = p.String()
		}
	}
}

func (l *Live) Faults(h cloud.Host, machine string, lacks []cloud.Lack) {
	if h.Gone {
		return
	}
	for _, a := range h.Agents {
		if a.State != cloud.Working && a.State != cloud.Unchecked {
			l.Agents = append(l.Agents, AgentAt{a.Name, machine, a.State})
		}
	}
	for _, lack := range lacks {
		l.Lacks = append(l.Lacks, LackAt{machine, lack.What})
	}
	if at := h.Compared(l.Hosts); at.Differs {
		l.Differs = append(l.Differs, RunsAt{machine, at.Program})
	}
}
