package engine

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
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

	By     string
	Role   string
	Answer string
}

func (c ClosedQuestion) refusal() error {
	return refuse("action %d is closed: %s answered it first, with %s", c.ID, As(c.By, c.Role), c.Answer)
}

func answerOf(v Verdict) string {
	if v == Passed {
		return ReplyYes
	}
	return ReplyNo
}

func (it *Item) AnsweredFirst(gate string, question uint64) error {
	for _, old := range slices.Backward(it.Closed) {
		switch {
		case old.ID != question && (gate == "" || old.Gate != gate):
		case old.By == "":
			return nil
		default:
			return old.refusal()
		}
	}
	return nil
}

func (it *Item) late(r Result) error {
	if it == nil || r.Gate == "" {
		return nil
	}
	if open, ok := it.Open[key(r.Gate, r.Part)]; ok && open.Visit == r.Visit && open.Attempt == r.Attempt {
		return nil
	}
	return it.AnsweredFirst(r.Gate, 0)
}

type LastYes struct {
	Yes
	Otherwise []string
	More      []string
	Fewer     []string
	Unknown   []string
}

func (l LastYes) Paths() []string {
	return slices.Sorted(slices.Values(slices.Concat(l.Otherwise, l.More, l.Fewer, l.Unknown)))
}

func (l LastYes) String() string {
	if l.Event == 0 {
		return ""
	}
	var said []string
	for _, of := range []struct {
		what  string
		files []string
	}{{"changed otherwise", l.Otherwise}, {"changed now and not then", l.More}, {"changed then and not now", l.Fewer}, {"not known to be changed in the same way", l.Unknown}} {
		if len(of.files) != 0 {
			said = append(said, of.what+": "+strings.Join(of.files, ", "))
		}
	}
	return fmt.Sprintf("%s last said yes to revision %s at %s; since then: %s", l.By, l.Revision.ID, l.At.UTC().Format(time.RFC3339),
		cmp.Or(strings.Join(said, "; "), "these files are changed in the same way"))
}

func (g Gate) matches(path string) bool {
	return len(g.When.Paths) == 0 || touches(g.When.Paths, []string{path})
}

func (g Gate) last(yes Yes, now Revision) *LastYes {
	l := &LastYes{Yes: yes}
	if yes.Event == 0 || yes.Revision.ID == now.ID {
		return l
	}
	was := yes.Revision
	known := len(was.Files) == len(was.Paths) && len(now.Files) == len(now.Paths)
	for i, path := range now.Paths {
		switch then := slices.Index(was.Paths, path); {
		case !g.matches(path):
		case then < 0:
			l.More = append(l.More, path)
		case !known:
			l.Unknown = append(l.Unknown, path)
		case !was.Files[then].same(now.Files[i]):
			l.Otherwise = append(l.Otherwise, path)
		}
	}
	for _, path := range was.Paths {
		if g.matches(path) && !slices.Contains(now.Paths, path) {
			l.Fewer = append(l.Fewer, path)
		}
	}
	return l
}

func (g Gate) alike(was, now Revision) bool {
	return was.ID == now.ID || slices.ContainsFunc(now.Paths, g.matches) && len(g.last(Yes{Outcome: Outcome{Revision: was}, Event: 1}, now).Paths()) == 0
}

func (v view) question(gate, unlike string) *Call {
	g, by := v.set.Gates[gate], "gate "+gate
	reason := fmt.Sprintf("%s judges revision %s", by, v.it.Revision.ID)
	if gate == "" {
		g, by = Gate{Question: v.step.Question, Yes: v.step.Yes, No: v.step.No, When: v.step.When}, "step "+v.it.Step
		reason = fmt.Sprintf("%s asks about revision %s", by, v.it.Revision.ID)
	}
	if g.Question == "" {
		return nil
	}
	files := slices.DeleteFunc(slices.Clone(v.it.Revision.Paths), func(path string) bool { return !g.matches(path) })
	fill := strings.NewReplacer(holeItem, v.it.ID, holeTitle, v.it.Titled(), holeFiles, cmp.Or(strings.Join(files, ", "), "no file")).Replace
	for _, old := range slices.Backward(v.it.Closed) {
		if old.Gate == gate && old.Next == 0 && old.By == "" {
			reason += fmt.Sprintf("; it takes the place of action %d, which was closed because revision %s was replaced by %s", old.ID, old.Was, old.Now)
			break
		}
	}
	if g.Orchestrator {
		reason += "; the orchestrator may answer it too, until it passes it on"
	}
	if unlike != "" {
		reason += "\n" + unlike
	}
	return &Call{Kind: CallDecide, Title: fill(g.Question), Reason: reason, By: by, Gate: gate, Work: gate == "",
		Options: []Option{{Title: ReplyYes, Follows: fill(g.Yes)}, {Title: ReplyNo, Follows: fill(g.No)}}}
}

func (it *Item) opensQuestion(a Action, at time.Time) *OpenCall {
	if a.Question == nil {
		return nil
	}
	it.Closed = slices.Clone(it.Closed)
	for i, old := range it.Closed {
		if old.Gate == a.Gate && old.Next == 0 && old.By == "" {
			it.Closed[i].Next = a.seq
		}
	}
	open := &OpenCall{Call: *a.Question, ID: a.seq, At: at, Step: it.Step, For: ForPerson, Revision: a.Revision.ID, First: a.First}
	if !a.First {
		open.Mark = verdictOf(open.Call, it.Step)
	}
	return open
}

func verdictOf(c Call, step string) string {
	if c.Work {
		return "the work of step " + step
	}
	return "the verdict of gate " + c.Gate
}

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

func (it *Item) advised(e ledger.Event, at time.Time, v ruling) bool {
	for k, a := range it.Open {
		if a.Call == nil || a.Call.ID != v.ID {
			continue
		}
		open := *a.Call
		open.Options = slices.Clone(open.Options)
		for i, o := range open.Options {
			open.Options[i].Recommended = o.Title == v.Answer
		}
		open.Mark, open.Advice = verdictOf(open.Call, open.Step), &Advice{By: e.Actor, Answer: v.Answer, Reason: v.Reason}
		open.Passed = passedBy(e, at)
		a.Call = &open
		it.Open[k] = a
		return true
	}
	return false
}

func (it *Item) recallsQuestion(action uint64) bool {
	for k, a := range it.Open {
		if a.Call == nil || a.Call.ID != action {
			continue
		}
		open := *a.Call
		open.Options = slices.Clone(open.Options)
		for i := range open.Options {
			open.Options[i].Recommended = false
		}
		open.Mark, open.Advice, open.Passed = "", nil, nil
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
		if slices.ContainsFunc(it.Closed, func(old ClosedQuestion) bool { return old.ID == action }) {
			it = f.item(it.ID)
		}
		for _, old := range it.Closed {
			switch {
			case old.ID != action:
				continue
			case old.By != "":
				return it, nil, old.refusal()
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
