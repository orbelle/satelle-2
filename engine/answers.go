package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

type StepAnswer struct {
	Title   string
	Follows string
	To      string
}

type Answered struct {
	ID       uint64
	Answer   string
	Note     string `json:",omitempty"`
	Question Call

	Attachments []ledger.Attachment `json:",omitempty"`
}

func Opening(text string) string {
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	for i, r := range text {
		if strings.ContainsRune(".!?", r) && strings.HasPrefix(text[i+1:], " ") {
			return text[:i+1]
		}
	}
	return strings.TrimSpace(text)
}

func Question(applied Applied, state State, id string) *OpenCall {
	it := state.Items[id]
	if it == nil {
		return nil
	}
	return deciding(applied, state, time.Time{}).view(it).asked()
}

func (v view) asked() *OpenCall {
	it := v.it
	if len(v.step.Answers) == 0 || it.Ended || it.Trial != nil || it.Call != nil || v.step.For != "" && v.step.For != ForPerson {
		return nil
	}
	awaits, asks := v.awaits()
	if !asks || v.mover() != Operator {
		return nil
	}
	why := strings.TrimSpace(cmp.Or(it.Stay, it.Last.Reason, awaits))
	c := Call{Kind: CallDecide, Title: Opening(why), By: cmp.Or(it.Last.By, "step "+it.Step), Station: it.Step}
	if c.Title != why {
		c.Reason = why
	}
	if it.Declined != "" {
		c.Reason = strings.TrimSpace(c.Reason + "\nThe last move was declined: " + it.Declined)
	}
	for _, a := range v.step.Answers {
		c.Options = append(c.Options, Option{Title: a.Title, Follows: a.Follows})
	}
	return &OpenCall{Call: c, ID: it.EnteredBy, At: it.Entered, Step: it.Step, For: ForPerson, Revision: it.Revision.ID}
}

func MayAnswer(applied Applied, state State, id string, n int, by Actor) error {
	v, err := deciding(applied, state, time.Time{}).open(id)
	if err != nil {
		return err
	}
	_, err = v.answers(n, "", by)
	return err
}

func (v view) answers(n int, reason string, by Actor) (entry, error) {
	if n < 1 || n > len(v.step.Answers) {
		return entry{}, refuse("step %s has no answer %d", v.it.Step, n)
	}
	if _, named := v.applied.PersonOf(by.account(), by.Maker); !named || by.Kind != ledger.KindPerson {
		return entry{}, refuse("step %s is answered by the operator, who is a person of this factory, and %s is not one", v.it.Step, by.Name)
	}
	if err := cmp.Or(v.applied.May(by, RightAnswer), v.applied.MayLead(by, v.it)); err != nil {
		return entry{}, err
	}
	return v.take(v.step.Answers[n-1].To, "", reason, by)
}

func (f *folder) station(action uint64) (*Item, *OpenCall) {
	for id, it := range f.state.Items {
		if it.EnteredBy != action {
			continue
		}
		if open := Question(f.applied, f.state, id); open != nil {
			return it, open
		}
	}
	return nil, nil
}

func (b *Book) decides(it *Item, question *OpenCall, answer, note string, by Actor) (entry, error) {
	v, err := b.view(it.ID)
	if err != nil {
		return entry{}, err
	}
	n := slices.Index(question.Answers(), answer)
	if n < 0 {
		return entry{}, refuse("%q does not answer action %d: the answers are %s", answer, question.ID, strings.Join(question.Answers(), ", "))
	}
	note = strings.TrimSpace(note)
	reason := strings.TrimSuffix(fmt.Sprintf("answered %q with %s: %s", question.Title, question.Options[n].Title, note), ": ")
	e, err := v.admit(v.answers(n+1, reason, by))
	return e.answering(question, answer, note, err)
}

func (e entry) answering(question *OpenCall, answer, note string, err error) (entry, error) {
	if err != nil {
		return entry{}, err
	}
	a := e.payload.(Action)
	a.Answered = &Answered{ID: question.ID, Answer: answer, Note: note, Question: question.Call}
	e.payload = a
	return e, nil
}

func (a *Answered) toAction() bool { return a != nil && a.Question.Station == "" }

func (it *Item) hears(e ledger.Event, at time.Time, v Action) {
	if a := v.Answered; a != nil {
		if a.toAction() && it.Call != nil && it.Call.ID == a.ID {
			it.gives(e, at, reply{ID: a.ID, Answer: a.Answer, Note: a.Note})
			if e.Operation == OpRequested {
				it.settlesAnswer(it.ID+" asked for the move to "+a.Question.MoveOf(a.Answer), at)
			}
			return
		}
		it.Replied = &Replied{Call: a.Question, ID: a.ID, Step: it.Step, Answer: a.Answer, Note: a.Note, By: e.Actor, At: at}
		return
	}
	if e.ActorKind != ledger.KindSatelle || e.Operation == OpDeclined {
		it.unsays()
	}
}

func (it *Item) unsays() {
	if it.Request == nil || it.Request.Answered == nil {
		return
	}
	i := it.given(it.Request.seq)
	if i < 0 {
		it.Replied = nil
		return
	}
	g := it.Given[i]
	it.Call, it.Replied, it.Refused = g.call, g.replied, g.refused
	it.changesLast(func(g *GivenAnswer) { g.undone = true })
}

func (a Applied) Who(may func(Actor) bool) []string {
	return slices.DeleteFunc(a.staff().Names(), func(name string) bool {
		by, _ := a.Person(name)
		return !may(by)
	})
}

func (s *Set) asksPerson(workflow, name string) bool {
	flow := s.Workflows[workflow]
	step := flow.Steps[name]
	switch {
	case step.Park && step.For != "":
		return step.For == ForPerson
	case step.End, step.leaves(), s.onlyScheduled(workflow):
		return false
	}
	ways := slices.DeleteFunc(slices.Clone(flow.Routes), func(r Route) bool { return !flow.covers(r, name) })
	onward := slices.DeleteFunc(slices.Clone(ways), func(r Route) bool { return flow.Steps[r.To].End || flow.Steps[r.To].Park })
	if len(onward) != 0 {
		ways = onward
	}
	by := Client(Orchestrator, "")
	leads := s.Applies == nil || !s.Applies.Manage || s.Applies.Workflow != workflow || s.Applies.Orchestrator
	return len(ways) != 0 && !(leads && slices.ContainsFunc(ways, func(r Route) bool { return len(r.By) == 0 || slices.ContainsFunc(r.By, by.is) }))
}

func (s Step) leaves() bool { return s.works() || s.Pass != "" || s.Queue != "" || s.Stories != nil }

func (c *checker) answers(at, workflow string, w Workflow, name string, s Step) {
	if len(s.Answers) == 0 {
		if c.set.asksPerson(workflow, name) {
			c.notes.add("%s: its items wait for a person and it has no answers: nobody can answer them on their page, and satelle move decides", at)
		}
		return
	}
	switch {
	case s.End, s.leaves():
		c.faults.add("%s: it has answers, and its items do not wait there for a person to move them", at)
	case s.For != "" && s.For != ForPerson:
		c.faults.add("%s: it has answers, and for = %q asks no person", at, s.For)
	}
	titles := map[string]bool{}
	for i, a := range s.Answers {
		for _, text := range [][2]string{{"title", a.Title}, {"follows", a.Follows}} {
			if !oneLine(text[1]) {
				c.faults.add("%s, answer %d: %s is not one line of text", at, i+1, text[0])
			}
		}
		if titles[a.Title] {
			c.faults.add("%s, answer %d: the title %q is there twice", at, i+1, a.Title)
		}
		titles[a.Title] = true
		if !slices.ContainsFunc(w.Routes, func(r Route) bool { return w.covers(r, name) && r.To == a.To }) {
			c.faults.add("%s, answer %d: to is %q, and no route leads there from this step", at, i+1, a.To)
		}
	}
}
