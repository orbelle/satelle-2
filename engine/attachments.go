package engine

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpAttachmentRemoved = "attachment.removed"

	WithAnswer  = "answer"
	WithMessage = "message"
	WithRequest = "request"
)

type Attached struct {
	ledger.Attachment
	Event uint64
	By    string
	At    time.Time
	With  string
	Words string   `json:",omitempty"`
	Away  *Removed `json:",omitempty"`
}

type Removed struct {
	By string
	At time.Time
}

type detached struct {
	Event uint64
	Name  string
}

func attachable(all []ledger.Attachment) error {
	if err := ledger.AttachmentsFault(all); err != nil {
		return refuse("%v", err)
	}
	return nil
}

func attaching(with []ledger.Attachment, build func() (entry, error)) func() (entry, error) {
	return func() (entry, error) {
		n, err := build()
		if err != nil || len(with) == 0 {
			return n, err
		}
		switch v := n.payload.(type) {
		case reply:
			v.Attachments = with
			n.payload = v
		case Result:
			v.Attachments = with
			n.payload = v
		case Action:
			said := *v.Answered
			said.Attachments = with
			v.Answered = &said
			n.payload = v
		}
		return n, nil
	}
}

func AttachedIn(e ledger.Event) (all []Attached, err error) {
	if !strings.Contains(e.Evidence, `"Attachments":[`) {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return nil, err
	}
	came := WithAnswer
	switch {
	case e.Operation == OpWishTold:
		came = WithMessage
	case !slices.Contains([]string{OpReplied, OpMoved, OpRequested, OpFinished}, e.Operation):
		came = WithRequest
	}
	err = with(e, func(v struct {
		Attachments        []ledger.Attachment
		Text, Note, Reason string
		Answered           Answered
	}) {
		words := cmp.Or(v.Answered.Note, v.Note, v.Text)
		if e.Operation == OpFinished {
			words = v.Reason
		}
		for _, a := range append(v.Attachments, v.Answered.Attachments...) {
			all = append(all, Attached{Attachment: a, Event: e.Sequence, By: e.Actor, At: at, With: came, Words: words})
		}
	})
	return all, err
}

func (f *folder) attaches(e ledger.Event) error {
	if e.Operation == OpAttachmentRemoved {
		return f.detaches(e)
	}
	all, err := AttachedIn(e)
	if err != nil || len(all) == 0 {
		return err
	}
	if it := f.item(e.Subject); it != nil {
		it.Attached = append(slices.Clone(it.Attached), all...)
	}
	return nil
}

func (f *folder) detaches(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	var v detached
	if err := with(e, func(of detached) { v = of }); err != nil {
		return err
	}
	it := f.item(e.Subject)
	if it == nil {
		return refuse("there is no item %s", e.Subject)
	}
	i := it.attached(v.Event, v.Name)
	if i < 0 {
		return refuse("no attachment %q came to %s with %d", v.Name, it.ID, v.Event)
	}
	it.Attached = slices.Clone(it.Attached)
	it.Attached[i].Away = &Removed{By: e.Actor, At: at}
	return nil
}

func (it *Item) attached(event uint64, name string) int {
	return slices.IndexFunc(it.Attached, func(a Attached) bool { return a.Event == event && a.Name == name })
}

func (it *Item) Attachment(event uint64, name string) (a Attached, found bool) {
	if i := it.attached(event, name); i >= 0 {
		return it.Attached[i], true
	}
	return a, false
}

func (it *Item) ForWork() (all []Attached) {
	for _, a := range it.Attached {
		i := it.given(a.Event)
		if a.Away == nil && (i < 0 || !it.Given[i].undone) {
			all = append(all, a)
		}
	}
	return all
}

func (b *Book) Detach(id string, event uint64, name string, by Actor) error {
	may := func() (string, error) {
		role, lacks := b.f.applied.role(by, RightChange)
		if it := b.f.item(id); lacks != nil && it != nil && by.Kind == ledger.KindPerson {
			a, found := it.Attachment(event, name)
			if _, named := b.f.applied.PersonOf(by.Name, by.Maker); named && found && a.By == by.Name {
				return "", nil
			}
		}
		return role, lacks
	}
	return b.judged(by, may, one(func() (entry, error) {
		it := b.f.item(id)
		if it == nil {
			return entry{}, refuse("there is no item %s", id)
		}
		switch a, found := it.Attachment(event, name); {
		case !found:
			return entry{}, refuse("no attachment %q came to %s with %d", name, id, event)
		case a.Away != nil:
			return entry{}, refuse("the attachment %q of %d was taken away by %s at %s", name, event, a.Away.By, a.Away.At.UTC().Format(time.RFC3339))
		}
		return entry{OpAttachmentRemoved, id, it.Step, detached{event, name}}, nil
	}))
}
