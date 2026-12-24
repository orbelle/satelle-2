package engine

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	holeItem  = "{item}"
	holeTitle = "{title}"
	holeFiles = "{files}"
)

var (
	holes        = regexp.MustCompile(`\{[^{}]*\}`)
	nextSentence = regexp.MustCompile(`[.!?]\s+\p{Lu}`)
)

type Advice struct {
	By     string
	Answer string
	Reason string
}

type ClosedQuestion struct {
	ID   uint64
	Gate string
	Was  string
	Now  string
	Next uint64
}

func (v view) question(gate string) *Call {
	g := v.set.Gates[gate]
	if g.Question == "" {
		return nil
	}
	files := slices.DeleteFunc(slices.Clone(v.it.Revision.Paths), func(path string) bool {
		return len(g.When.Paths) != 0 && !touches(g.When.Paths, []string{path})
	})
	fill := strings.NewReplacer(holeItem, v.it.ID, holeTitle, v.it.Titled(), holeFiles, cmp.Or(strings.Join(files, ", "), "no file")).Replace
	reason := fmt.Sprintf("gate %s judges revision %s", gate, v.it.Revision.ID)
	for _, old := range slices.Backward(v.it.Closed) {
		if old.Gate == gate && old.Next == 0 {
			reason += fmt.Sprintf("; it takes the place of action %d, which was closed because revision %s was replaced by %s", old.ID, old.Was, old.Now)
			break
		}
	}
	return &Call{Kind: CallDecide, Title: fill(g.Question), Reason: reason, By: "gate " + gate, Gate: gate,
		Options: []Option{{Title: ReplyYes, Follows: fill(g.Yes)}, {Title: ReplyNo, Follows: fill(g.No)}}}
}

func (it *Item) opensQuestion(a Action, at time.Time) *OpenCall {
	if a.Question == nil {
		return nil
	}
	it.Closed = slices.Clone(it.Closed)
	for i, old := range it.Closed {
		if old.Gate == a.Gate && old.Next == 0 {
			it.Closed[i].Next = a.seq
		}
	}
	open := &OpenCall{Call: *a.Question, ID: a.seq, At: at, Step: it.Step, For: ForPerson, Revision: a.Revision.ID, First: a.First}
	if !a.First {
		open.Mark = verdictOf(a.Gate)
	}
	return open
}

func verdictOf(gate string) string { return "the verdict of gate " + gate }

func (it *Item) questions() (open []*OpenCall) {
	for _, a := range it.Open {
		if a.Call != nil {
			open = append(open, a.Call)
		}
	}
	slices.SortFunc(open, func(a, b *OpenCall) int { return cmp.Compare(a.ID, b.ID) })
	return open
}

func (it *Item) closesQuestions(was string) {
	it.Closed = slices.Clone(it.Closed)
	for _, open := range it.questions() {
		it.Closed = append(it.Closed, ClosedQuestion{ID: open.ID, Gate: open.Gate, Was: was, Now: it.Revision.ID})
	}
}

func (it *Item) advised(by string, v ruling) bool {
	for k, a := range it.Open {
		if a.Call == nil || a.Call.ID != v.ID {
			continue
		}
		open := *a.Call
		open.Options = slices.Clone(open.Options)
		for i, o := range open.Options {
			open.Options[i].Recommended = o.Title == v.Answer
		}
		open.Mark, open.Advice = verdictOf(open.Gate), &Advice{By: by, Answer: v.Answer, Reason: v.Reason}
		a.Call = &open
		it.Open[k] = a
		return true
	}
	return false
}

func (f *folder) question(action uint64) (*Item, *OpenCall, error) {
	for _, it := range f.state.Items {
		for _, open := range it.questions() {
			if open.ID == action {
				return it, open, nil
			}
		}
		for _, old := range it.Closed {
			if old.ID != action {
				continue
			}
			now := ""
			for _, open := range it.questions() {
				if open.Gate == old.Gate {
					now = fmt.Sprintf("; action %d asks now", open.ID)
				}
			}
			return it, nil, refuse("action %d is closed: it asked about revision %s of %s, which was replaced by %s%s", action, old.Was, it.ID, old.Now, now)
		}
	}
	return nil, nil, nil
}

func (b *Book) judges(it *Item, question *OpenCall, answer, note string, by Actor) (entry, error) {
	v, err := b.view(it.ID)
	if err != nil {
		return entry{}, err
	}
	verdict := Failed
	if answer == ReplyYes {
		verdict = Passed
	}
	n, _, err := b.finish(v, it.Open[key(question.Gate, 0)].Answer(verdict, note), by)
	switch {
	case err != nil:
		return entry{}, err
	case !slices.Contains(question.Answers(), answer):
		return entry{}, refuse("%q does not answer action %d: the answers are %s", answer, question.ID, strings.Join(question.Answers(), ", "))
	case strings.TrimSpace(note) == "":
		return entry{}, refuse("action %d is answered with a reason, and the note holds it", question.ID)
	}
	return n, nil
}

func (it *Item) passesOn(op string, question *OpenCall, text string) (entry, error) {
	text = strings.TrimSpace(text)
	answer, reason, _ := strings.Cut(text, " ")
	switch reason = strings.TrimSpace(reason); {
	case op == OpWithdrawn:
		return entry{}, refuse("action %d is not withdrawn: it is answered or passed on", question.ID)
	case !question.Unmarked():
		return entry{}, question.onlyOperator()
	case severalLines(text), !slices.Contains(question.Answers(), answer), reason == "", len(nextSentence.FindAllString(reason, 2)) > 1:
		return entry{}, refuse("action %d is passed on with a recommendation: %s, and then the reason for it, on one line and in one or two sentences", question.ID, strings.Join(question.Answers(), " or "))
	}
	return entry{op, it.ID, it.Step, ruling{ID: question.ID, Kind: question.Kind, Answer: answer, Reason: reason}}, nil
}
