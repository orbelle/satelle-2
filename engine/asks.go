package engine

import (
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpQuestionAsked    = "question.asked"
	OpQuestionStands   = "question.stands"
	OpQuestionAnswered = "question.answered"
	OpQuestionRead     = "question.read"
	OpQuestionClosed   = "question.closed"
)

type Asked struct {
	ID      uint64
	Mark    string
	Factory string
	Title   string
	Text    string
	By      string
	ByRole  string `json:",omitempty"`
	At      time.Time
	Stance
	Answers []Heard `json:",omitempty"`
}

type Stance struct {
	Request string    `json:",omitempty"`
	State   string    `json:",omitempty"`
	Reason  string    `json:",omitempty"`
	Until   time.Time `json:",omitzero"`
}

type Heard struct {
	ID   uint64
	Text string
	At   time.Time
	Came time.Time
	Read bool `json:",omitempty"`
}

type AskedOther struct {
	Factory, Title, Text string

	ByRole string `json:",omitempty"`
}

type AnswerOfOther struct {
	Question              uint64
	Factory, Title, Asker string
	Text                  string
	At                    time.Time
}

type ReadOfOther struct {
	Question uint64
	Answer   uint64 `json:",omitempty"`
	Factory  string
}

func (s Stance) same(o Stance) bool {
	return s.Request == o.Request && s.State == o.State && s.Reason == o.Reason && s.Until.Equal(o.Until)
}

func Unread(state State) (all []Asked) {
	for _, a := range state.Asks {
		a.Answers = slices.DeleteFunc(slices.Clone(a.Answers), func(h Heard) bool { return h.Read })
		all = append(all, a)
	}
	return all
}

func (s State) ask(is func(Asked) bool) *Asked {
	if i := slices.IndexFunc(s.Asks, is); i >= 0 {
		return &s.Asks[i]
	}
	return nil
}

func mayAsk(by Actor) error {
	if !by.is(Orchestrator) || by.For != "" {
		return refuse("another factory is asked by a person of the factory or the orchestrator, and %s is neither", by.Name)
	}
	return nil
}

func (b *Book) AskFactory(mark string, q AskedOther, by Actor) (question uint64, err error) {
	err = b.record(by, RightChange, func() (entry, error) {
		if err := mayAsk(by); err != nil {
			return entry{}, err
		}
		if err := textFault(q.Text); err != nil {
			return entry{}, err
		}
		question = b.f.head.Sequence + 1
		return entry{op: OpQuestionAsked, item: mark, payload: q}, nil
	})
	return question, err
}

func (b *Book) AskStands(question uint64, now Stance, by Actor) error {
	return same(b.record(by, "", func() (entry, error) {
		a := b.f.state.ask(func(a Asked) bool { return a.ID == question })
		if a == nil || a.Stance.same(now) {
			return entry{}, errSame
		}
		return entry{op: OpQuestionStands, item: a.Mark, payload: now}, nil
	}))
}

func (b *Book) HearAnswers(question uint64, all []Heard, by Actor) error {
	return b.recordAll(by, "", func() (found []entry, err error) {
		a := b.f.state.ask(func(a Asked) bool { return a.ID == question })
		if a == nil {
			return nil, nil
		}
		for _, h := range all[min(len(a.Answers), len(all)):] {
			found = append(found, entry{op: OpQuestionAnswered, item: a.Mark,
				payload: AnswerOfOther{Question: a.ID, Factory: a.Factory, Title: a.Title, Asker: As(a.By, a.ByRole), Text: h.Text, At: h.At}})
		}
		return found, nil
	})
}

func (b *Book) ReadAnswer(number uint64, by Actor) error {
	return same(b.record(by, RightChange, func() (entry, error) {
		if err := mayAsk(by); err != nil {
			return entry{}, err
		}
		if a := b.f.state.ask(func(a Asked) bool { return a.ID == number }); a != nil {
			if i := slices.IndexFunc(a.Answers, func(h Heard) bool { return !h.Read }); i >= 0 {
				return entry{}, refuse("question %d has answer %d, which is not marked as read yet", number, a.Answers[i].ID)
			}
			return entry{op: OpQuestionClosed, item: a.Mark, payload: ReadOfOther{Question: a.ID, Factory: a.Factory}}, nil
		}
		a := b.f.state.ask(func(a Asked) bool { return a.answer(number) != nil })
		if a == nil {
			return entry{}, refuse("there is no open question to another factory and no answer to one with the number %d", number)
		}
		if a.answer(number).Read {
			return entry{}, errSame
		}
		return entry{op: OpQuestionRead, item: a.Mark, payload: ReadOfOther{Question: a.ID, Answer: number, Factory: a.Factory}}, nil
	}))
}

func (a Asked) answer(id uint64) *Heard {
	if i := slices.IndexFunc(a.Answers, func(h Heard) bool { return h.ID == id }); i >= 0 {
		return &a.Answers[i]
	}
	return nil
}

func (f *folder) asks(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	all := slices.Clone(f.state.Asks)
	if e.Operation == OpQuestionAsked {
		return with(e, func(v AskedOther) {
			f.state.Asks = append(all, Asked{ID: e.Sequence, Mark: e.Subject, Factory: v.Factory, Title: v.Title, Text: v.Text, By: e.Actor, ByRole: v.ByRole, At: at})
		})
	}
	i := slices.IndexFunc(all, func(a Asked) bool { return a.Mark == e.Subject })
	if i < 0 {
		return refuse("there is no question %s to another factory", e.Subject)
	}
	a := &all[i]
	a.Answers = slices.Clone(a.Answers)
	switch e.Operation {
	case OpQuestionStands:
		err = with(e, func(v Stance) { a.Stance = v })
	case OpQuestionAnswered:
		err = with(e, func(v AnswerOfOther) {
			a.Answers = append(a.Answers, Heard{ID: e.Sequence, Text: v.Text, At: v.At, Came: at})
		})
	case OpQuestionRead:
		err = with(e, func(v ReadOfOther) {
			if h := a.answer(v.Answer); h != nil {
				h.Read = true
			}
		})
	case OpQuestionClosed:
		all = slices.Delete(all, i, i+1)
	}
	f.state.Asks = all
	return err
}

func (a Asked) Stands() string {
	switch {
	case a.Reason != "":
		return strings.TrimPrefix(a.State+": "+a.Reason, ": ")
	case a.State != "":
		return a.State
	case a.Request != "":
		return "sent"
	}
	return "not sent yet"
}
