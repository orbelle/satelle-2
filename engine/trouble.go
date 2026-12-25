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
}

type troubleEvent struct {
	Trouble
	Was string `json:",omitempty"`
}

func (t Trouble) same(o Trouble) bool {
	return t.Kind == o.Kind && t.For == o.For && t.Title == o.Title && slices.Equal(t.Machines, o.Machines) && slices.Equal(t.Items, o.Items) &&
		t.Until.Truncate(time.Minute).Equal(o.Until.Truncate(time.Minute))
}

func (t Trouble) Entry() Entry {
	return Entry{Title: t.Title, Asks: t.For, Stands: t.For, Since: t.Since, Trouble: &t}
}

func (t Trouble) noAnswer() error {
	return refuse("action %d is a %s that %s raised: it takes no answer, and ends by itself when its cause is gone", t.ID, t.Kind, t.By)
}

func (b *Book) Troubled(found []Trouble, stays func(Trouble) bool, by Actor) error {
	return b.recordAll(by, "", func() (entries []entry, err error) {
		add := func(op string, t Trouble, was string) {
			entries = append(entries, entry{op: op, item: strconv.FormatUint(t.ID, 10), payload: troubleEvent{t, was}})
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
			if t.ID, t.Since = was.ID, was.Since; !t.same(was) {
				add(OpTroubleChanged, t, was.Kind)
			}
		}
		for _, t := range open {
			if !slices.ContainsFunc(found, func(o Trouble) bool { return o.Key == t.Key }) && !stays(t) {
				t.Reason = "its cause is gone"
				add(OpTroubleEnded, t, "")
			}
		}
		return entries, nil
	})
}

func TroubleIn(e ledger.Event) (t Trouble, was string, ok bool) {
	if !slices.Contains([]string{OpTroubleRaised, OpTroubleChanged, OpTroubleEnded}, e.Operation) {
		return t, "", false
	}
	v, err := troubleOf(e)
	return v.Trouble, v.Was, err == nil
}

func troubleOf(e ledger.Event) (v troubleEvent, err error) {
	id, err := strconv.ParseUint(e.Subject, 10, 64)
	if err != nil {
		return v, err
	}
	err = with(e, func(said troubleEvent) { v = said })
	v.ID = id
	return v, err
}

func (f *folder) troubled(e ledger.Event) error {
	v, err := troubleOf(e)
	if err != nil {
		return err
	}
	t, all := v.Trouble, slices.Clone(f.state.Troubles)
	i := slices.IndexFunc(all, func(o Trouble) bool { return o.ID == t.ID })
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
