package pages

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const atTalk = "#talk"

var talkActs = []string{cloud.ActTalk, cloud.ActWording, cloud.ActRaise}

type talking struct {
	page
	Here   string
	Busy   bool
	Lines  []talkLine
	Sent   []sent
	Sees   bool
	Works  time.Time
	Agent  string
	Waits  time.Time
	Closed string
	Say    *form
	Drafts []talkDraft
}

type talkLine struct {
	engine.TalkLine
	Who string
}

type talkDraft struct {
	engine.Draft
	Raised bool
	Labels []chip
	Change *form
	Raise  *form
}

func (p page) Talk(it *engine.Item) *talking { return p.talk(it, "") }

func (o owned) Talk() *talking {
	if o.applied.Service(o.mine) {
		return nil
	}
	return o.talk(o.item, o.mine)
}

func (p page) talk(it *engine.Item, mine string) *talking {
	t := &talking{page: p, Here: p.Story(it.ID), Busy: it.Talk.Open != 0, Sees: p.may(engine.RightSee)}
	var refused cloud.Act
	for _, a := range p.of(it.ID) {
		if !slices.Contains(talkActs, a.What) {
			continue
		}
		s := p.sent(a)
		t.Busy = t.Busy || s.State == stateWaits
		if mine != "" {
			s = s.plain(p.kept, mine)
		}
		if s.State != stateWaits && s.State != stateRefused || mine != "" && !ownAct(a, mine) {
			continue
		}
		t.Sent = append(t.Sent, s)
		if s.State == stateRefused && ownAct(a, p.who.Name) {
			refused = a
		}
	}
	for _, l := range it.Talk.Lines {
		line := talkLine{l, l.By}
		if l.Agent && (!t.Sees || l.By == "") {
			line.Who = "the agent"
		}
		t.Lines = append(t.Lines, line)
	}
	switch turn := it.Talk.Turn; {
	case turn != nil:
		t.Works = turn.At
		if t.Sees {
			t.Agent = turn.Agent
		}
	case it.Talk.Open != 0:
		t.Waits = it.Talk.Lines[len(it.Talk.Lines)-1].At
	}
	talks := p.may(engine.RightAsk) && engine.Talkable(p.applied, p.state, it.ID, p.who) == nil
	if talks && !t.Busy {
		if err := engine.Sayable(p.applied, p.state, time.Now(), it.ID, p.who); err != nil {
			t.Closed = err.Error()
		} else {
			t.Say = p.formOf(cloud.Act{What: cloud.ActTalk, About: it.ID})
			if refused.What == cloud.ActTalk {
				t.Say.Reason = refused.Reason
			}
		}
	}
	open := !it.Ended && !t.Busy && it.Open[""].Raises == nil
	for _, d := range it.Talk.Drafts {
		shown := talkDraft{Draft: d, Raised: p.Known(d.ID), Labels: p.drafted(d)}
		if open && !shown.Raised {
			if talks {
				shown.Change = p.formOf(cloud.Act{What: cloud.ActWording, About: it.ID, To: d.ID, For: d.Worded})
				shown.Change.Story = &cloud.Story{Title: d.Title, Text: d.Text}
				if refused.What == cloud.ActWording && refused.To == d.ID && refused.Story != nil {
					shown.Change.Story = refused.Story
				}
			}
			if p.may(engine.RightChange) {
				shown.Raise = p.formOf(cloud.Act{What: cloud.ActRaise, About: it.ID, To: d.ID, For: d.Worded})
			}
		}
		t.Drafts = append(t.Drafts, shown)
	}
	if !talks && len(t.Lines) == 0 && len(t.Sent) == 0 {
		return nil
	}
	return t
}

func (p page) drafted(d engine.Draft) (all []chip) {
	add := func(f facet, values ...string) {
		for _, value := range values {
			switch {
			case value == "":
			case p.may(engine.RightSee):
				all = append(all, p.linked(&engine.Item{}, f, value))
			default:
				all = append(all, f.chip(value))
			}
		}
	}
	add(ofCategory, d.Category)
	add(ofRepository, d.Repository)
	add(ofTag, d.Tags...)
	return all
}

func (p page) formOf(a cloud.Act) *form {
	if p.Account == nil {
		return &form{Act: a}
	}
	f := p.form(a)
	return &f
}

func postedDraft(r *http.Request) *cloud.Story {
	s := tidy(cloud.Story{Title: r.PostFormValue("title"), Text: r.PostFormValue("text")})
	return &s
}

func plainLines(text string) string {
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
}

func (h *Pages) judgeTalk(ctx context.Context, factory string, a cloud.Act, access Access) error {
	_, err := h.read(ctx, factory, anyRight, func(_ Factory, k *kept) (Answer, error) {
		it := k.state.Items[a.About]
		own := it.RaisedBy(h.who(ctx, factory)) && access.May(engine.RightFollow)
		switch {
		case it == nil, !own && !access.May(engine.RightSee) && !access.May(engine.RightChange):
			return Answer{}, ErrNotFound
		case a.What != cloud.ActRaise && !access.May(engine.RightAsk):
			return Answer{}, lacks(engine.RightAsk)
		case !access.May(engine.RightChange) && (a.What == cloud.ActRaise || !own):
			return Answer{}, lacks(engine.RightChange)
		}
		return Answer{}, nil
	})
	return err
}
