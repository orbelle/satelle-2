package pages

import (
	"fmt"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
)

type tool struct{ Icon, Name, Href string }

type tools struct{ Row, More []tool }

var ofSchedules = map[string]tool{
	cloud.ScheduleStart:  {Icon: "start", Name: "Start"},
	cloud.ScheduleHold:   {Icon: "hold", Name: "Put on hold"},
	cloud.ScheduleUnhold: {Icon: "unhold", Name: "Take off hold"},
}

func (t *tools) row(there bool, icon, name, id string) {
	if there {
		t.Row = append(t.Row, tool{icon, name, "#" + id})
	}
}

func (t *tools) more(there bool, name, href string) {
	if there {
		t.More = append(t.More, tool{Name: name, Href: href})
	}
}

func (t *tools) answer(all ...*action) {
	if i := slices.IndexFunc(all, func(a *action) bool { return a != nil && a.Form != nil }); i >= 0 {
		t.row(true, "answer", "Answer", fmt.Sprint("answer-", all[i].ID))
	}
}

func (p page) Tools() (t tools) {
	switch c := p.Content.(type) {
	case told:
		called := p.Called(c.Item)
		asks := []*action{called}
		for _, l := range c.Person {
			if !l.Aside || called == nil {
				asks = append(asks, p.Question(l))
			}
		}
		t.answer(asks...)
		m, d := p.Messages(c.Item), p.Change(c)
		t.row(m != nil && m.Form != nil, "message", "Message the orchestrator", "message")
		t.row(len(p.Writes(c.Item)) != 0, "write", "Write to whoever asked", "write")
		for _, f := range p.Declines(c.Item) {
			t.row(true, "decline", "Decline", f.ID)
		}
		t.more(d != nil && d.Why == "", "Change it", "#change")
		t.more(len(p.Contributors(c.Item.ID).Add) != 0, "Contributors", "#contributors")
	case question:
		t.answer(append([]*action{p.Inquiry.First}, p.Inquiry.More...)...)
	case asked:
		s := p.Asked()
		t.row(replies(s.Act) && s.Takes != nil, "back", "Take back", "back")
	case thing:
		t.of(c.kind, p.Item)
	}
	return t
}

func (t *tools) of(kind string, v *item) {
	switch kind {
	case kindTrouble:
		t.row(len(v.Deeds) != 0, "clear", "Clear", "deed")
	case kindChannel:
		t.row(len(v.Deeds) != 0, "stop", "Stop listening", "deed")
	case kindQueue:
		if len(v.Do) != 0 {
			t.row(true, "start", "Start", v.Do[0].ID)
		}
	case kindWorkflow:
		for _, s := range v.Schedules {
			of := ""
			if len(v.Schedules) > 1 {
				of = ": " + s.Name
			}
			for i, f := range s.Do {
				first := slices.IndexFunc(s.Do, func(o form) bool { return o.To == f.To }) == i
				t.row(first, ofSchedules[f.To].Icon, ofSchedules[f.To].Name+of, f.ID)
			}
		}
	case kindMachine:
		t.row(slices.ContainsFunc(v.Settings, func(b settings) bool { return b.Form != nil }), "settings", "Change the settings", "settings")
		if r := v.Remove; r != nil && r.Deed != nil {
			t.more(true, "Remove", "#remove")
		} else if r != nil {
			t.more(true, "Remove", r.Href+"#remove")
		}
	}
}
