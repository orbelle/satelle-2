package factory

import (
	"fmt"
	"os"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

func (f *Factory) Fleet(j *Joined) (there, gone []string) {
	if j == nil {
		return []string{f.Me()}, nil
	}
	return query.Fleet(j.Hosts)
}

func (j *Joined) Left(state engine.State) []string {
	if j == nil {
		return nil
	}
	return query.LeftOf(j.Hosts, state)
}

func Hostname() string {
	name, _ := os.Hostname()
	return name
}

func (f *Factory) StartSchedule(name, machine string, by engine.Actor) ([]string, error) {
	j, err := f.Membership()
	if err != nil {
		return nil, err
	}
	serving := []string{f.Me()}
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
	} else if machine != "" && machine == Hostname() {
		machine = f.Me()
	}
	var able, lacks []string
	finds := false
	f.Crew(false, func(c query.Crew) {
		if set := c.Applied.Sets[c.Applied.Current]; set != nil {
			finds = set.Schedules[name].WhenWaiting
		}
		for _, who := range serving {
			if why := c.LacksRoleOf(name, query.HostOf(who, c.Own.Worker, hosts)); why == "" {
				able = append(able, who)
			} else if machine == "" || machine == who {
				name := Hostname()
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
		p, err := f.Presence()
		if err != nil {
			return nil, err
		}
		seen = append(seen, p)
	}
	return f.Book.StartSchedule(name, machine, able, func() (string, error) { return f.NewID("tsk") }, by, seen...)
}

func (f *Factory) HoldSchedule(name, reason string, by engine.Actor) error {
	return f.Book.HoldSchedule(name, Veil(reason), by)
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
