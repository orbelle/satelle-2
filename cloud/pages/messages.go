package pages

import (
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	atMessages  = "#messages"
	messageOpen = "a message waits for the orchestrator"
)

type messages struct {
	All  []message
	Form *form
}

type message struct {
	From     string
	At       time.Time
	Text     string
	Href     string
	Open     bool
	Back     bool
	Beyond   bool
	Refused  string
	By       string
	Answered time.Time
	Answer   string
	Affects  string
}

func unanswered(it *engine.Item) bool {
	return it != nil && slices.ContainsFunc(it.Wishes, func(w engine.Wish) bool { return w.State == engine.WishOpen })
}

func (p page) Messages(it *engine.Item, all bool) *messages {
	m := &messages{}
	for _, w := range it.Wishes {
		m.All = append(m.All, message{From: engine.As(w.From, w.Role), At: w.At, Text: w.Text, Open: w.State == engine.WishOpen,
			By: engine.As(w.By, w.ByRole), Answered: w.Answered, Answer: w.Answer, Affects: w.Affects})
	}
	for _, a := range p.of(it.ID) {
		if a.What != cloud.ActTell {
			continue
		}
		s := p.sent(a)
		shown := message{From: a.By, At: a.Made, Text: a.Reason, Href: s.Href, Back: s.Back, Beyond: s.Beyond}
		switch s.State {
		case stateWaits:
			shown.Open = true
		case stateRefused:
			shown.Refused = s.Why
		default:
			continue
		}
		m.All = append(m.All, shown)
	}
	slices.SortStableFunc(m.All, func(a, b message) int { return a.At.Compare(b.At) })
	if !all {
		newest := -1
		for i, one := range m.All {
			if !one.Open {
				newest = i
			}
		}
		var shown []message
		for i, one := range m.All {
			if one.Open || i == newest {
				shown = append(shown, one)
			}
		}
		m.All = shown
	}
	if p.may(engine.RightAsk) {
		m.Form = p.formOf(cloud.Act{What: cloud.ActTell, About: it.ID})
	}
	if len(m.All) == 0 && m.Form == nil {
		return nil
	}
	return m
}
