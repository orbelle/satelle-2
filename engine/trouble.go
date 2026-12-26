package engine

import (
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
	Raised   []Raising `json:",omitempty"`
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
	return len(t.Raised) == len(o.Raised) && t.Kind == o.Kind && t.For == o.For && t.Title == o.Title && slices.Equal(t.Machines, o.Machines) && slices.Equal(t.Items, o.Items) &&
		t.Until.Truncate(time.Minute).Equal(o.Until.Truncate(time.Minute))
}

func (t Trouble) Entry() Entry {
	return Entry{Title: t.Title, Asks: t.For, Stands: t.For, Since: t.Since, Trouble: &t}
}

func (t Trouble) noAnswer() error {
	said := fmt.Sprintf("action %d is a %s that %s raised: it takes no answer", t.ID, t.Kind, t.By)
	switch {
	case !t.byHand():
		said += ", and ends by itself when its cause is gone"
	case !slices.ContainsFunc(t.Raised, func(r Raising) bool { return r.Item == "" }):
		said += ", and ends by itself when no story that it is about is open: " + strings.Join(t.Stories(), ", ")
	}
	return refuse("%s", said)
}

func (b *Book) Troubled(found []Trouble, stays func(Trouble) bool, by Actor) error {
	return b.recordAll(by, "", func() (entries []entry, err error) {
		add := func(op string, t Trouble, was string) {
			entries = append(entries, entry{op: op, item: strconv.FormatUint(t.ID, 10), payload: troubleEvent{Trouble: t, Was: was}})
		}
		open := b.f.state.Troubles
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
			t.ID, t.Since, t.Raised = was.ID, was.Since, b.f.state.stillRaised(was.Raised)
			if t = t.weighed(); !t.same(was) {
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
	return with(e, func(v troubleEvent) {
		t, all := v.Trouble, slices.Clone(f.state.Troubles)
		t.ID = id
		i := slices.IndexFunc(all, func(o Trouble) bool { return o.ID == id })
		switch {
		case e.Operation == OpTroubleRaised:
			all = append(all, t)
		case i < 0:
		case e.Operation == OpTroubleChanged:
			all[i] = t
		case e.Operation == OpTroubleEnded:
			all = slices.Delete(all, i, i+1)
		}
		f.state.Troubles = all
	})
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
