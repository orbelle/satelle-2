package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	KindBlocker = "blocker"
	KindLimit   = "limit"

	ForNobody = "nobody"

	RaisedByAgent        = "agent"
	RaisedByOrchestrator = Orchestrator

	OpTroubleRaised  = "trouble.raised"
	OpTroubleChanged = "trouble.changed"
	OpTroubleEnded   = "trouble.ended"

	OpTroubleResolved = "trouble.resolved"
	OpTroubleAsked    = "trouble.asked"
	OpTroubleAnswered = "trouble.answered"

	putOffMost = 3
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
	Still    []Still   `json:",omitempty"`
	PutOff   []PutOff  `json:",omitempty"`
	Rests    bool      `json:",omitempty"`
	By       string
	Raised   []Raising `json:",omitempty"`
	Told
}

type PutOff struct {
	ID     uint64
	By     string
	At     time.Time
	Reason string
	Until  time.Time
	Items  []string `json:",omitempty"`
}

type Raising struct {
	Kind  string
	By    string
	As    string `json:",omitempty"`
	Item  string `json:",omitempty"`
	Step  string `json:",omitempty"`
	At    time.Time
	Wrong string
	Mends string `json:",omitempty"`
}

type Told struct {
	Call     *OpenCall `json:",omitempty"`
	Answered *Replied  `json:",omitempty"`
	Done     *Handled  `json:",omitempty"`
	Came     time.Time `json:",omitzero"`
}

type Handled struct {
	By     string
	At     time.Time
	Reason string
	Until  time.Time `json:",omitzero"`
	Past   bool      `json:",omitempty"`
}

type TroubleAct struct {
	ID     uint64
	Kind   string
	Title  string
	Reason string    `json:",omitempty"`
	Until  time.Time `json:",omitzero"`
	Passes bool      `json:",omitempty"`
	Ends   bool      `json:",omitempty"`
	Call   *Call     `json:",omitempty"`
	Answer string    `json:",omitempty"`
	Note   string    `json:",omitempty"`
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
	Was   string   `json:",omitempty"`
	Added *Raising `json:",omitempty"`
}

func (r Raising) Words() (title, rest string) {
	title, rest, _ = strings.Cut(strings.TrimSpace(r.Wrong), "\n")
	return strings.TrimSpace(title), strings.TrimSpace(rest)
}

func (r Raising) Who() string {
	switch r.As {
	case RaisedByAgent:
		return r.By + " at step " + r.Step + " of " + r.Item
	case RaisedByOrchestrator:
		return "the orchestrator, " + r.By
	}
	return r.By
}

func (r Raising) fault() error {
	switch {
	case r.Kind != KindBlocker && r.Kind != KindLimit:
		return refuse("only a %s or a %s is raised, and %q is neither", KindBlocker, KindLimit, r.Kind)
	case blank(r.Wrong):
		return refuse("a %s is raised with what is wrong, and this says nothing", r.Kind)
	case !utf8.ValidString(r.Wrong+r.Mends) || strings.Contains(r.Wrong+r.Mends, "\x00"):
		return refuse("what is wrong and what would mend it are text in UTF-8 without a zero byte")
	case severalLines(r.Mends):
		return refuse("what would mend it is one line")
	}
	return nil
}

func (t Trouble) byHand() bool { return t.Key == "" }

func (t Trouble) Stories() []string {
	all := slices.Clone(t.Items)
	for _, r := range t.Raised {
		if r.Item != "" {
			all = append(all, r.Item)
		}
	}
	slices.Sort(all)
	return slices.Compact(all)
}

func (t Trouble) weighed() Trouble {
	if t.byHand() {
		t.Kind = KindLimit
	}
	for _, r := range t.Raised {
		t.For = ForOrchestrator
		if r.Kind == KindBlocker {
			t.Kind = KindBlocker
		}
	}
	return t
}

func (s State) stillRaised(all []Raising) []Raising {
	return slices.DeleteFunc(slices.Clone(all), func(r Raising) bool {
		it := s.Items[r.Item]
		return r.Item != "" && (it == nil || it.Ended)
	})
}

func (t Trouble) same(o Trouble) bool {
	return len(t.Raised) == len(o.Raised) && t.Kind == o.Kind && t.For == o.For && t.Title == o.Title && slices.Equal(t.Machines, o.Machines) && slices.Equal(t.Items, o.Items) && slices.EqualFunc(t.Still, o.Still, Still.same) &&
		t.Until.Truncate(time.Minute).Equal(o.Until.Truncate(time.Minute))
}

func (t Trouble) isLate(id string) bool {
	return slices.ContainsFunc(t.Still, func(s Still) bool { return s.ID == id && s.Late })
}

func (t Trouble) laterThan(o Trouble) bool {
	return slices.ContainsFunc(t.Still, func(s Still) bool { return s.Late && !o.isLate(s.ID) })
}

func (t Trouble) Asked() bool { return t.Call != nil && t.Call.For == ForPerson }

func (t Trouble) Closed() bool { return t.Done != nil && !t.Done.Past }

func (t Trouble) PutOffOut() bool {
	return slices.ContainsFunc(t.Still, func(s Still) bool {
		answers := 0
		for _, p := range t.PutOff {
			if slices.Contains(p.Items, s.ID) {
				answers++
			}
		}
		return answers >= putOffMost
	})
}

func (t Trouble) Passed() bool { return t.Asked() || t.PutOffOut() && !t.Closed() }

func (t Trouble) samePutOff(o Trouble) bool {
	return slices.EqualFunc(t.PutOff, o.PutOff, func(a, b PutOff) bool { return a.ID == b.ID })
}

func (t Trouble) standing() (ids []string) {
	for _, s := range t.Still {
		ids = append(ids, s.ID)
	}
	return ids
}

func (h *Handled) over(now time.Time) bool {
	return h != nil && !h.Past && !h.Until.IsZero() && !h.Until.After(now)
}

func (f *folder) putOff(still []Still) (all []PutOff) {
	for _, s := range still {
		it := f.item(s.ID)
		if it == nil {
			continue
		}
		for _, p := range it.PutOff {
			i := slices.IndexFunc(all, func(o PutOff) bool { return o.ID == p.ID })
			if i < 0 {
				i = len(all)
				all = append(all, p)
			}
			all[i].Items = append(all[i].Items, s.ID)
		}
	}
	slices.SortFunc(all, func(a, b PutOff) int { return cmp.Compare(a.ID, b.ID) })
	return all
}

func (f *folder) putsOff(t *Trouble, p PutOff) {
	for _, id := range t.standing() {
		if it := f.item(id); it != nil {
			it.PutOff = append(slices.Clone(it.PutOff), p)
		}
	}
	p.Items = t.standing()
	t.PutOff = append(slices.Clone(t.PutOff), p)
}

func (f *folder) trouble(action uint64) (Trouble, bool) {
	t, open := f.state.trouble(action)
	if open {
		t.PutOff = f.putOff(t.Still)
	}
	return t, open
}

func (t Trouble) Whose() string {
	switch {
	case t.Passed():
		return ForPerson
	case t.Call != nil, t.Answered != nil:
		return ForOrchestrator
	case t.Closed():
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
	says += ", and is for " + map[string]string{ForOrchestrator: "the orchestrator", ForPerson: "the operator", ForNobody: "nobody"}[t.Whose()]
	if t.Answered != nil {
		says += fmt.Sprintf(" since %s answered it with %s", t.Answered.By, t.Answered.Says())
	}
	says += ": "
	if !t.PutOffOut() {
		says += fmt.Sprintf("satelle ask %d FILE puts a question about it to the operator, and ", t.ID)
	}
	if len(t.Still) != 0 {
		says += t.PutsOff() + " says why it still waits and until when"
	} else {
		says += fmt.Sprintf("satelle action resolve %d REASON says what became of it", t.ID)
	}
	if t.byHand() && !slices.ContainsFunc(t.Raised, func(r Raising) bool { return r.Item == "" }) {
		says += "; it ends by itself when no story that it is about is open: " + strings.Join(t.Stories(), ", ")
	}
	return refuse("%s", says)
}

func (t Trouble) PutsOff() string {
	return fmt.Sprintf("satelle action resolve %d --until TIME REASON", t.ID)
}

func (b *Book) openTrouble(action uint64, by Actor) (Trouble, error) {
	if !by.is(Orchestrator) {
		return Trouble{}, refuse("a blocker or a limit is dealt with by a person of the factory or the orchestrator, and %s is neither", by.Name)
	}
	if t, open := b.f.trouble(action); open {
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

func (b *Book) Resolve(action uint64, reason string, until time.Time, by Actor) error {
	may := func() (string, error) {
		if t, open := b.f.trouble(action); !open || !t.PutOffOut() {
			return b.f.applied.role(by, RightChange)
		}
		if _, err := b.f.mayAnswer(fmt.Sprintf("action %d was put off %d times, and is answered", action, putOffMost), false, by); err != nil {
			return "", err
		}
		return b.f.applied.role(by, RightAnswer)
	}
	return b.judged(by, may, one(func() (entry, error) {
		t, err := b.openTrouble(action, by)
		switch {
		case err != nil:
			return entry{}, err
		case blank(reason):
			return entry{}, refuse("a %s is resolved with a reason that says what became of it", t.Kind)
		case t.Asked():
			return entry{}, refuse("action %d is not resolved while the operator is asked: %s", action, t.Call.Title)
		case len(t.Still) == 0 && !until.IsZero():
			return entry{}, refuse("action %d takes no time: only one about an item that stands still is closed until a time", action)
		case len(t.Still) != 0 && until.IsZero():
			ways := strings.Trim(fmt.Sprintf("%s; %s", NextMoves(t.Still), t.PutsOff()), "; ")
			return entry{}, refuse("action %d is about an item that stands still, and is closed only by a move, an end, or an answer with a reason and a time: %s", action, ways)
		case !until.IsZero() && !until.After(b.now()):
			return entry{}, refuse("%s has already passed", until.UTC().Format(time.RFC3339))
		}
		v := TroubleAct{Reason: strings.TrimSpace(reason), Ends: t.byHand()}
		if !until.IsZero() {
			v.Until = until.UTC()
			before := t.PutOffOut()
			t.PutOff = append(t.PutOff, PutOff{Items: t.standing()})
			v.Passes = !before && t.PutOffOut()
		}
		return t.act(OpTroubleResolved, v), nil
	}))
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
		case t.PutOffOut():
			return entry{}, refuse("action %d was put off %d times and is with the operator already: %s", action, putOffMost, t.PutsOff())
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
			t.Told = Told{}
			entries = append(entries, entry{op: op, item: strconv.FormatUint(t.ID, 10), payload: troubleEvent{Trouble: t, Was: was}})
		}
		open := b.f.state.Troubles
		for _, t := range found {
			t.By, t.PutOff = by.Name, b.f.putOff(t.Still)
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
			t.ID, t.Since, t.Raised = was.ID, was.Since, b.f.state.stillRaised(was.Raised)
			if t = t.weighed(); !t.same(was) || !t.samePutOff(was) || was.Done.over(b.now()) {
				add(OpTroubleChanged, t, was.Kind)
			}
		}
		for _, t := range open {
			if slices.ContainsFunc(found, func(o Trouble) bool { return o.Key == t.Key }) {
				continue
			}
			now := t
			now.Raised = b.f.state.stillRaised(t.Raised)
			switch {
			case t.byHand() && len(now.Raised) == 0:
				t.Reason = strings.Join(t.Stories(), ", ") + " ended"
				add(OpTroubleEnded, t, "")
			case !t.byHand() && !stays(t):
				t.Reason = "its cause is gone"
				add(OpTroubleEnded, t, "")
			case len(now.Raised) != len(t.Raised):
				add(OpTroubleChanged, now.weighed(), t.Kind)
			}
		}
		return entries, nil
	})
}

func (b *Book) Raise(r Raising, same uint64, by Actor) (action uint64, err error) {
	orchestrates := slices.Contains(by.Roles, Orchestrator)
	agent := by.Kind == ledger.KindAgent && !orchestrates
	may := func() (string, error) {
		if agent {
			return "", nil
		}
		return b.f.applied.role(by, RightChange)
	}
	err = b.judged(by, may, one(func() (entry, error) {
		if !agent && !by.is(Orchestrator) {
			return entry{}, refuse("a %s or %s is raised by an agent at its work, a person of the factory or the orchestrator, and %s is none", KindBlocker, KindLimit, by.Name)
		}
		if agent || r.Item != "" {
			v, err := b.view(r.Item)
			if err != nil {
				return entry{}, err
			}
			if agent && !v.it.workedOnBy(by.Name) {
				return entry{}, refuse("agent %s does no work on %s now, and raises nothing about it", by.Name, r.Item)
			}
			if agent && same != 0 && v.step.Orchestrates && v.it.Trial != nil {
				return entry{}, refuse("%s is a trial, and its agent joins nothing outside of it: raise one of its own", r.Item)
			}
			if r.Step = ""; agent {
				r.Step = v.it.Step
			}
		}
		if err := r.fault(); err != nil {
			return entry{}, err
		}
		r.By, r.As, r.At, r.Mends = by.Name, "", b.now().UTC(), strings.TrimSpace(r.Mends)
		if agent {
			r.As = RaisedByAgent
		} else if by.Kind == ledger.KindAgent {
			r.As = RaisedByOrchestrator
		}
		op, was := OpTroubleRaised, ""
		t := Trouble{ID: b.f.head.Sequence + 1, By: r.By, Since: r.At}
		if t.Title, t.Reason = r.Words(); same != 0 {
			open, is := b.f.state.trouble(same)
			if !is {
				return entry{}, refuse("there is no open %s or %s %d to join: raise one of its own", KindBlocker, KindLimit, same)
			}
			op, was, t = OpTroubleChanged, open.Kind, open
			t.Told = Told{}
		}
		t.Raised = append(slices.Clone(t.Raised), r)
		action = t.ID
		return entry{op: op, item: strconv.FormatUint(t.ID, 10), payload: troubleEvent{t.weighed(), was, &r}}, nil
	}))
	return action, err
}

func (it *Item) workedOnBy(agent string) bool {
	for _, open := range it.Open {
		if (open.Kind == KindAgent || open.Kind == KindCold) && open.Agent == agent {
			return true
		}
	}
	return false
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
			v.ID, v.Told = id, Told{}
			all = append(all, v.Trouble)
		})
	case i < 0:
	case e.Operation == OpTroubleChanged:
		err = with(e, func(v troubleEvent) {
			was := all[i]
			v.ID, v.Told = id, was.Told
			if was.Done != nil && (v.Added != nil || was.Done.Until.IsZero() && v.laterThan(was) || was.Done.over(at) || was.Kind == KindLimit && v.Kind == KindBlocker) {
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
			case e.Operation == OpTroubleResolved && t.byHand():
				all = slices.Delete(all, i, i+1)
			case e.Operation == OpTroubleResolved:
				t.Call, t.Answered, t.Done = nil, nil, nil
				if !v.Passes {
					t.Done = &Handled{By: e.Actor, At: at, Reason: v.Reason, Until: v.Until}
				}
				if !v.Until.IsZero() {
					f.putsOff(t, PutOff{ID: e.Sequence, By: e.Actor, At: at, Reason: v.Reason, Until: v.Until})
				}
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
	if i = slices.IndexFunc(all, func(o Trouble) bool { return o.ID == id }); i >= 0 && all[i].Whose() == ForOrchestrator {
		if was, open := f.state.trouble(id); !open || was.Whose() != ForOrchestrator {
			all[i].Came = at
		}
	}
	was := f.state.Troubles
	f.state.Troubles = all
	f.restsNow(was, at)
	f.opens(at)
	return nil
}

func resting(troubles []Trouble) (items []string) {
	for _, t := range troubles {
		if t.Rests {
			items = append(items, t.Items...)
		}
	}
	slices.Sort(items)
	return slices.Compact(items)
}

func (f *folder) restsNow(was []Trouble, at time.Time) {
	before, now := resting(was), resting(f.state.Troubles)
	f.meets(slices.Concat(before, now)...)
	for _, id := range before {
		if !slices.Contains(now, id) {
			f.rests(id, false, at)
		}
	}
	for _, id := range now {
		if !slices.Contains(before, id) {
			f.rests(id, true, at)
		}
	}
}

func (f *folder) rests(id string, rests bool, at time.Time) {
	it := f.item(id)
	if it == nil {
		return
	}
	if !it.Rests {
		it.Away = at
	}
	f.passesBy(it, at)
	it.Rests = rests
}

func (f *folder) passesBy(it *Item, at time.Time) {
	if it.Ended {
		return
	}
	from := it.Away
	it.tally(from, f.applied.set(it.Version).Workflows[it.Workflow].asks(it))
	it.away(from, at)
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
