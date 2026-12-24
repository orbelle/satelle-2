package pages

import (
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

type timetable struct {
	engine.Scheduled
	Rows []timed
	Sent []sent
	Do   []form
}

type timed struct {
	engine.Scheduled
	Due bool
	Do  []form
}

func (k *kept) schedules() []engine.Scheduled {
	var there []string
	for _, h := range k.hosts {
		if !h.Gone && h.TakesAny() {
			there = append(there, h.Worker())
		}
	}
	return engine.Schedules(k.applied, k.state, time.Now(), there, k.gone)
}

func goneOf(hosts []cloud.Host) (gone []string) {
	for _, h := range hosts {
		if h.Gone {
			gone = append(gone, h.Worker())
		}
	}
	return gone
}

func (p page) Schedules() (all []timetable) {
	may := p.may(engine.RightChange) && engine.MaySchedule(p.who) == nil
	act := func(name, to, at string) form {
		return p.form(cloud.Act{What: cloud.ActSchedule, About: name, To: to, At: at})
	}
	for _, s := range p.kept.schedules() {
		if len(all) == 0 || all[len(all)-1].Name != s.Name {
			t := timetable{Scheduled: s}
			t.Sent = slices.DeleteFunc(p.Sent(s.Name), func(s sent) bool { return s.What != cloud.ActSchedule })
			switch {
			case !may:
			case s.Held != nil:
				t.Do = []form{act(s.Name, cloud.ScheduleUnhold, "")}
			default:
				t.Do = []form{act(s.Name, cloud.ScheduleHold, "")}
			}
			all = append(all, t)
		}
		if s.On == engine.OnMachine && s.Machine == "" {
			continue
		}
		row := timed{Scheduled: s, Due: s.Due(p.now)}
		at := ""
		if s.Machine != "" {
			at = p.On(s.Machine)
		}
		serves := s.Machine == "" || slices.ContainsFunc(p.Hosts, func(h cloud.Host) bool { return h.Worker() == s.Machine && h.Serves && !h.Gone })
		if may && s.Running == nil && serves {
			row.Do = []form{act(s.Name, cloud.ScheduleStart, at)}
		}
		t := &all[len(all)-1]
		t.Rows = append(t.Rows, row)
	}
	return all
}

func scheduleAct(a cloud.Act) string {
	text := a.To + " schedule " + a.About
	if a.At != "" {
		text += " on " + a.At
	}
	return text
}

type ScheduleAnswer struct {
	Schedule string    `json:"schedule"`
	When     string    `json:"when"`
	Workflow string    `json:"workflow"`
	Machine  string    `json:"machine,omitempty"`
	Running  string    `json:"running,omitempty"`
	Last     string    `json:"last_run,omitempty"`
	Ended    time.Time `json:"last_ended,omitzero"`
	Result   string    `json:"last_result,omitempty"`
	Reason   string    `json:"last_reason,omitempty"`
	Next     time.Time `json:"next,omitzero"`
	Held     string    `json:"on_hold,omitempty"`
	More     more      `json:"more,omitempty"`
}

func (k *kept) scheduleOf(s engine.Scheduled) ScheduleAnswer {
	a := ScheduleAnswer{Schedule: s.Name, When: s.When, Workflow: s.Workflow, Next: s.Next.UTC()}
	if s.Next.IsZero() {
		a.Next = s.Next
	}
	if s.Machine != "" {
		a.Machine = cloud.Called(s.Machine, k.hosts)
	}
	if s.Running != nil {
		a.Running = s.Running.Item
	}
	if s.Last != nil {
		a.Last, a.Ended, a.Result = s.Last.Item, s.Last.Ended.UTC(), s.Last.Result()
		a.Reason = fit(s.Last.Reason, sizeBrief)
	}
	if s.Held != nil {
		a.Held = fit("by "+s.Held.By+": "+s.Held.Reason, sizeBrief)
	}
	return a
}

func (page) Short(text string) string {
	short, _ := shorten(engine.Opening(text), why)
	return short
}
