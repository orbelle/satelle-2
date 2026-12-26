package pages

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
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

func (k *kept) hasSchedule(key string) bool {
	name, ok := strings.CutPrefix(key, scheduleKey(""))
	_, there := k.rules().Schedules[name]
	return ok && there
}

func (k *kept) ranOf(name string) (ended []*engine.Item) {
	for _, id := range slices.Backward(k.state.Order) {
		if it := k.state.Items[id]; it.Run != nil && it.Run.Schedule == name && !it.Run.Ended.IsZero() {
			ended = append(ended, it)
		}
	}
	return ended
}

func scheduleKey(name string) string { return kindSchedule + "-" + name }

func (p page) Timetable() table {
	t := p.table("schedules", "This factory has no schedule.", "Schedule", "State", "When", "Next")
	t.Class = "schedules"
	for _, s := range p.Schedules() {
		r, next, due := p.row(scheduleKey(s.Name), viewAt(atSchedules, scheduleKey(s.Name)), s.Name), time.Time{}, false
		for _, of := range s.Rows {
			due = due || of.Due
			if next.IsZero() || !of.Next.IsZero() && of.Next.Before(next) {
				next = of.Next
			}
		}
		state := s.state()
		state.Class, state.Label = "state", "state"
		at := cell{Class: "next", Text: none}
		switch {
		case due:
			at.Text = "is due"
		case !next.IsZero():
			at.Text = utc(next)
		}
		r.Cells = append(r.Cells, state, cell{Class: "when", Text: s.When}, at)
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (s timetable) state() cell {
	switch {
	case s.Held != nil:
		return badge(toneSome, "on hold")
	case slices.ContainsFunc(s.Rows, func(of timed) bool { return of.Running != nil }):
		return badge(toneGood, "runs")
	}
	return badge(toneOff, stateWaits)
}

func (p page) showSchedule(v *item, s timetable) {
	v.Title, v.Sent = s.Name, s.Sent
	v.Fields = append([]field{{Label: "State", Text: s.state().Badge.Text}, {Label: "When", Text: s.When}}, p.scheduled(s)...)
	for _, of := range s.Rows {
		v.Do = append(v.Do, of.Do...)
	}
	v.Do = append(v.Do, s.Do...)
	t := p.ranBefore(s.Name)
	v.Within = &t
}

func (p page) ranBefore(name string) table {
	t, all := p.table("page", "No run has ended.", "Task", "Began", "Ended", "Result", "Reason", "Machine"), p.kept.ranOf(name)
	if i := pointed(p.query, all, func(it *engine.Item) string { return it.ID }); i >= 0 {
		t.query.Set("page", fmt.Sprint(i/some+1))
	}
	all, t.part = cut(all, some, t.query, "page")
	t.Name, t.Class, t.part.query = "The runs of "+name, "runs", p.keptIn()
	for _, it := range all {
		r, on := p.row("s-"+it.ID, cloud.StoryAt(it.ID), it.ID), none
		if r.Value = it.ID; it.Run.Machine != "" {
			on = p.On(it.Run.Machine)
		}
		r.Cells = append(r.Cells, cell{Class: "began", Label: "began", Text: utc(it.Run.Began)}, cell{Class: "ended", Label: "ended", Text: utc(it.Run.Ended)},
			cell{Class: "result", Label: "result", Text: it.Run.Result()}, cell{Class: "reason", Label: "reason", Text: cmp.Or(p.Short(it.Run.Reason), none)}, cell{Class: "machine", Label: "machine", Text: on})
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) scheduled(s timetable) []field {
	once := "the factory"
	if s.On == engine.OnMachine {
		once = "each machine"
	}
	fields := []field{{Label: "Workflow", Text: s.Workflow}, {Label: "Once for", Text: once}}
	if s.Held != nil {
		fields = append(fields, field{Label: "On hold", Text: "by " + s.Held.By + ": " + s.Held.Reason + ", since ", At: s.Held.At})
	}
	for _, of := range s.Rows {
		f := field{Label: "The factory"}
		if of.Machine != "" {
			f.Label = p.On(of.Machine)
		}
		if run := of.Running; run != nil {
			f.List = append(f.List, point{Href: p.Story(run.Item), Text: run.Item, Note: "goes since " + utc(run.Began)})
		}
		switch {
		case of.Due:
			f.List = append(f.List, point{Text: "the next is due"})
		case !of.Next.IsZero():
			f.List = append(f.List, point{Text: "the next at " + utc(of.Next)})
		}
		fields = append(fields, f)
	}
	return filledIn(fields...)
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
		a.Machine = k.called(s.Machine)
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
