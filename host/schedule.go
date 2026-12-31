package host

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) scheduling() func() (serving, kept []string, known bool) {
	served := map[int64]time.Time{}
	return func() (serving, kept []string, known bool) {
		j, err := f.joined()
		if err != nil {
			return nil, nil, false
		}
		if j == nil {
			return []string{f.me()}, []string{f.me()}, true
		}
		hosts, now, grace := f.role.known(), f.role.heard(), f.workGrace()
		for _, h := range hosts {
			if !h.TakesAny() {
				continue
			}
			if h.This || h.Serves {
				serving, served[h.ID] = append(serving, h.Worker()), now
			} else if served[h.ID].IsZero() {
				served[h.ID] = h.Seen
			}
			if now.Sub(served[h.ID]) <= grace {
				kept = append(kept, h.Worker())
			}
		}
		return serving, kept, !now.IsZero()
	}
}

func (f *Factory) runOf(id string) *engine.Run {
	it, err := f.item(id)
	if err != nil {
		return nil
	}
	return it.Run
}

func (f *Factory) unknownRun(id string) string {
	run := f.runOf(id)
	if run == nil {
		return ""
	}
	j, err := f.joined()
	if err != nil {
		return err.Error()
	}
	if j != nil && j.Sent < run.Event {
		return fmt.Sprintf("the server does not hold yet that %s was made, and another machine could make it too", id)
	}
	return ""
}

func (f *Factory) machineOfTask(id string) string {
	if run := f.runOf(id); run != nil {
		return run.Machine
	}
	return ""
}

func (f *Factory) bound(id, who string) string {
	of := f.machineOfTask(id)
	if of == "" || of == who {
		return ""
	}
	return "it is the task of " + f.nameOf(of)
}

func (f *Factory) recalled(worker string) string {
	f.Book.View(func(_ engine.Applied, state engine.State) { worker = state.Named(worker) })
	return worker
}

func (f *Factory) nameOf(worker string) string {
	return cloud.Short(f.recalled(worker), f.role.known())
}

func (f *Factory) fleet(j *Joined) (there, gone []string) {
	if j == nil {
		return []string{f.me()}, nil
	}
	return query.Fleet(j.Hosts)
}

func (j *Joined) left(state engine.State) []string {
	if j == nil {
		return nil
	}
	return query.LeftOf(j.Hosts, state)
}

func hostname() string {
	name, _ := os.Hostname()
	return name
}

func (f *Factory) StartSchedule(name, machine string, by engine.Actor) ([]string, error) {
	j, err := f.joined()
	if err != nil {
		return nil, err
	}
	serving := []string{f.me()}
	var hosts []cloud.Host
	if j != nil {
		serving, hosts = nil, j.Hosts
		for _, h := range j.Hosts {
			if !h.This && !h.Serves || !h.TakesAny() {
				continue
			}
			serving = append(serving, h.Worker())
			if machine == cloud.NameOf(j.Hosts, h.ID) {
				machine = h.Worker()
			}
		}
	} else if machine != "" && machine == hostname() {
		machine = f.me()
	}
	var able, lacks []string
	finds := false
	f.crew(false, func(c query.Crew) {
		if set := c.Applied.Sets[c.Applied.Current]; set != nil {
			finds = set.Schedules[name].WhenWaiting
		}
		for _, who := range serving {
			if why := c.LacksRoleOf(name, query.HostOf(who, c.Own.Worker, hosts)); why == "" {
				able = append(able, who)
			} else if machine == "" || machine == who {
				name := hostname()
				if j != nil {
					name = cloud.Called(who, hosts)
				}
				lacks = append(lacks, name+": "+why)
			}
		}
	})
	if len(lacks) != 0 && (machine != "" || len(able) == 0) {
		return nil, engine.Refusal(fmt.Sprintf("no run of schedule %s starts: %s", name, strings.Join(lacks, "; ")))
	}
	var seen []engine.Presence
	if finds {
		p, err := f.presence()
		if err != nil {
			return nil, err
		}
		seen = append(seen, p)
	}
	return f.Book.StartSchedule(name, machine, able, func() (string, error) { return f.NewID("tsk") }, by, seen...)
}

func (f *Factory) HoldSchedule(name, reason string, by engine.Actor) error {
	return f.Book.HoldSchedule(name, veil(reason), by)
}

func (f *Factory) UnholdSchedule(name string, by engine.Actor) error {
	return f.Book.UnholdSchedule(name, by)
}

func (f *Factory) actOnSchedule(a cloud.Act, by engine.Actor) error {
	switch a.To {
	case cloud.ScheduleStart:
		_, err := f.StartSchedule(a.About, a.At, by)
		return err
	case cloud.ScheduleHold:
		return f.HoldSchedule(a.About, a.Reason, by)
	case cloud.ScheduleUnhold:
		return f.UnholdSchedule(a.About, by)
	}
	return engine.Refusal("this version cannot " + a.To + " a schedule")
}

func ofThis(rows []engine.Scheduled, me string) []engine.Scheduled {
	return slices.DeleteFunc(rows, func(r engine.Scheduled) bool { return r.On == engine.OnMachine && r.Machine != me })
}
