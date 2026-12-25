package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	KindBlocker = "blocker"
	KindLimit   = "limit"

	ForNobody = "nobody"

	OpTroubleRaised  = "trouble.raised"
	OpTroubleChanged = "trouble.changed"
	OpTroubleEnded   = "trouble.ended"

	OpTroubleResolved = "trouble.resolved"
	OpTroubleAsked    = "trouble.asked"
	OpTroubleAnswered = "trouble.answered"
)

type Trouble struct {
	ID       uint64
	Key      string
	Kind     string
	For      string
	Title    string
	Follows  string
	Reason   string
	Since    time.Time
	Until    time.Time `json:",omitzero"`
	Machines []string  `json:",omitempty"`
	Items    []string  `json:",omitempty"`
	Queue    string    `json:",omitempty"`
	By       string
	Told
}

type Told struct {
	ByHand   bool      `json:",omitempty"`
	Call     *OpenCall `json:",omitempty"`
	Answered *Replied  `json:",omitempty"`
	Done     *Handled  `json:",omitempty"`
}

type Handled struct {
	By     string
	At     time.Time
	Reason string
	Past   bool `json:",omitempty"`
}

type TroubleAct struct {
	ID     uint64
	Kind   string
	Title  string
	Reason string `json:",omitempty"`
	Ends   bool   `json:",omitempty"`
	Call   *Call  `json:",omitempty"`
	Answer string `json:",omitempty"`
	Note   string `json:",omitempty"`
}

func (a TroubleAct) Replied() Replied {
	r := Replied{ID: a.ID, Answer: a.Answer, Note: a.Note}
	if a.Call != nil {
		r.Call = *a.Call
	}
	return r
}

type troubleEvent struct {
	Trouble
	Was string `json:",omitempty"`
}

func (t Trouble) same(o Trouble) bool {
	return t.Kind == o.Kind && t.For == o.For && t.Title == o.Title && slices.Equal(t.Machines, o.Machines) && slices.Equal(t.Items, o.Items) &&
		t.Until.Truncate(time.Minute).Equal(o.Until.Truncate(time.Minute))
}

func (t Trouble) Asked() bool { return t.Call != nil && t.Call.For == ForPerson }

func (t Trouble) Whose() string {
	switch {
	case t.Asked():
		return ForPerson
	case t.Call != nil, t.Answered != nil:
		return ForOrchestrator
	case t.Done != nil && !t.Done.Past:
		return ForNobody
	}
	return t.For
}

func (t Trouble) Entry() Entry {
	whose := t.Whose()
	if whose == ForPerson {
		whose = Operator
	}
	e := Entry{Title: t.Title, Asks: whose, Stands: whose, Since: t.Since, Trouble: &t}
	if t.Asked() {
		e.Call = t.Call
	}
	return e
}

func (t Trouble) noAnswer() error {
	says := fmt.Sprintf("action %d is a %s that %s raised", t.ID, t.Kind, t.By)
	if t.Call != nil {
		return refuse("%s, and it %s", says, t.Call.awaits())
	}
	says += ", and is for " + map[string]string{ForOrchestrator: "the orchestrator", ForNobody: "nobody"}[t.Whose()]
	if t.Answered != nil {
		says += fmt.Sprintf(" since %s answered it with %s", t.Answered.By, t.Answered.Says())
	}
	return refuse("%s: satelle ask %d FILE puts a question about it to the operator, and satelle action resolve %d REASON says what became of it", says, t.ID, t.ID)
}

func (b *Book) openTrouble(action uint64, by Actor) (Trouble, error) {
	if !by.is(Orchestrator) {
		return Trouble{}, refuse("a blocker or a limit is dealt with by a person of the factory or the orchestrator, and %s is neither", by.Name)
	}
	if t, open := b.f.state.trouble(action); open {
		return t, nil
	}
	it, _, err := b.asking(action)
	if err != nil {
		return Trouble{}, err
	}
	return Trouble{}, refuse("action %d is about %s, and is no blocker or limit", action, it.ID)
}

func (t Trouble) act(op string, v TroubleAct) entry {
	v.ID, v.Kind, v.Title = t.ID, t.Kind, t.Title
	return entry{op: op, item: strconv.FormatUint(t.ID, 10), payload: v}
}

func (b *Book) Resolve(action uint64, reason string, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		t, err := b.openTrouble(action, by)
		switch {
		case err != nil:
			return entry{}, err
		case blank(reason):
			return entry{}, refuse("a %s is resolved with a reason that says what became of it", t.Kind)
		case t.Asked():
			return entry{}, refuse("action %d is not resolved while the operator is asked: %s", action, t.Call.Title)
		}
		return t.act(OpTroubleResolved, TroubleAct{Reason: strings.TrimSpace(reason), Ends: t.ByHand}), nil
	})
}

func (b *Book) AskAbout(action uint64, c Call, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		t, err := b.openTrouble(action, by)
		if err == nil {
			err = c.fault()
		}
		switch {
		case err != nil:
			return entry{}, err
		case c.Kind == CallAllow:
			return entry{}, wrong("a question about a %s is a %s or a %s", t.Kind, CallDo, CallDecide)
		case len(c.Moves) != 0:
			return entry{}, wrong("a %s has no item that an answer could move", t.Kind)
		case t.Call != nil:
			return entry{}, refuse("action %d has an open question already: %s", action, t.Call.Title)
		}
		c.By, c.Only = by.Name, strings.TrimSpace(c.Only)
		return t.act(OpTroubleAsked, TroubleAct{Call: &c}), nil
	})
}

func (t Trouble) answers(answer, note string) (entry, error) {
	switch {
	case !slices.Contains(t.Call.Answers(), answer):
		return entry{}, refuse("%q does not answer action %d: the answers are %s", answer, t.ID, strings.Join(t.Call.Answers(), ", "))
	case answer == ReplyBack && blank(note):
		return entry{}, refuse("an action is sent back with a note that says what is asked")
	}
	return t.act(OpTroubleAnswered, TroubleAct{Call: &t.Call.Call, Answer: answer, Note: note}), nil
}

func over(events []ledger.Event) (why string, err error) {
	for _, e := range events {
		if e.Subject != events[0].Subject || err != nil {
			continue
		}
		switch e.Operation {
		case OpTroubleEnded:
			err = with(e, func(v Trouble) { why = v.Reason })
		case OpTroubleResolved:
			err = with(e, func(v TroubleAct) {
				if v.Ends {
					why = e.Actor + " resolved it: " + v.Reason
				}
			})
		}
	}
	return why, err
}

func (b *Book) Troubled(found []Trouble, stays func(Trouble) bool, by Actor) error {
	return b.recordAll(by, "", func() (entries []entry, err error) {
		add := func(op string, t Trouble, was string) {
			entries = append(entries, entry{op: op, item: strconv.FormatUint(t.ID, 10), payload: troubleEvent{t, was}})
		}
		open := slices.DeleteFunc(slices.Clone(b.f.state.Troubles), func(t Trouble) bool { return t.ByHand })
		for _, t := range found {
			t.By = by.Name
			i := slices.IndexFunc(open, func(o Trouble) bool { return o.Key == t.Key })
			if i < 0 {
				t.ID = b.f.head.Sequence + 1 + uint64(len(entries))
				if t.Since.IsZero() {
					t.Since = b.now().UTC()
				}
				add(OpTroubleRaised, t, "")
				continue
			}
			was := open[i]
			if t.ID, t.Since = was.ID, was.Since; !t.same(was) {
				add(OpTroubleChanged, t, was.Kind)
			}
		}
		for _, t := range open {
			if !slices.ContainsFunc(found, func(o Trouble) bool { return o.Key == t.Key }) && !stays(t) {
				t.Reason, t.Told = "its cause is gone", Told{}
				add(OpTroubleEnded, t, "")
			}
		}
		return entries, nil
	})
}

func (f *folder) troubled(e ledger.Event) error {
	id, err := strconv.ParseUint(e.Subject, 10, 64)
	if err != nil {
		return err
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	all := slices.Clone(f.state.Troubles)
	i := slices.IndexFunc(all, func(o Trouble) bool { return o.ID == id })
	switch {
	case e.Operation == OpTroubleRaised:
		err = with(e, func(v troubleEvent) {
			v.ID, v.Told = id, Told{ByHand: e.ActorKind != ledger.KindSatelle}
			all = append(all, v.Trouble)
		})
	case i < 0:
	case e.Operation == OpTroubleChanged:
		err = with(e, func(v troubleEvent) {
			was := all[i]
			v.ID, v.Told = id, was.Told
			if was.Done != nil && was.Kind == KindLimit && v.Kind == KindBlocker {
				done := *was.Done
				done.Past = true
				v.Done = &done
			}
			all[i] = v.Trouble
		})
	case e.Operation == OpTroubleEnded:
		all = slices.Delete(all, i, i+1)
	default:
		err = with(e, func(v TroubleAct) {
			t := &all[i]
			switch {
			case e.Operation == OpTroubleResolved && t.ByHand:
				all = slices.Delete(all, i, i+1)
			case e.Operation == OpTroubleResolved:
				t.Call, t.Answered, t.Done = nil, nil, &Handled{By: e.Actor, At: at, Reason: v.Reason}
			case e.Operation == OpTroubleAsked && v.Call != nil:
				t.Call, t.Answered = &OpenCall{Call: *v.Call, ID: id, At: at, For: ForOrchestrator, Added: true, Waits: e.Sequence, Mark: v.Call.Only}, nil
			case e.Operation == OpTroubleAnswered:
				r := v.Replied()
				r.By, r.At = e.Actor, at
				t.Call, t.Answered = nil, &r
			}
		})
	}
	if err != nil {
		return err
	}
	f.state.Troubles = all
	f.opens(at)
	return nil
}

func (s State) trouble(id uint64) (Trouble, bool) {
	i := slices.IndexFunc(s.Troubles, func(t Trouble) bool { return t.ID == id })
	if i < 0 {
		return Trouble{}, false
	}
	return s.Troubles[i], true
}

func (t Trouble) Named(called func(string) string) (machines string) {
	var names []string
	for _, m := range t.Machines {
		names = append(names, called(m))
	}
	return strings.Join(names, ", ")
}

func (t Trouble) Heading() string { return fmt.Sprintf("%s: %s", t.Kind, t.Title) }
