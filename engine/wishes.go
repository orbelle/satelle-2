package engine

import (
	"cmp"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpWishTold     = "message.told"
	OpWishAnswered = "message.answered"
	OpWishDeclined = "message.declined"
	OpNoteGiven    = "note.given"

	InWishes = "wishes"

	WishOpen     = "open"
	WishAnswered = "answered"
	WishDeclined = "declined"
	WishNote     = "note"
)

type Wish struct {
	ID       uint64
	From     string
	Role     string `json:",omitempty"`
	At       time.Time
	Text     string
	State    string
	AnswerID uint64    `json:",omitempty"`
	By       string    `json:",omitempty"`
	ByRole   string    `json:",omitempty"`
	Answered time.Time `json:",omitzero"`
	Answer   string    `json:",omitempty"`
	Affects  string    `json:",omitempty"`
	Given    time.Time `json:",omitzero"`
}

type givenNote struct {
	Message uint64
	Session string
	At      time.Time
}

type Unanswered struct {
	Item  string
	Title string `json:",omitempty"`
	Step  string
	Wish
}

type wordsOfWish struct {
	Message uint64 `json:",omitempty"`
	Text    string
	Affects string `json:",omitempty"`
	ByRole  string `json:",omitempty"`
	Note    bool   `json:",omitempty"`

	Attachments []ledger.Attachment `json:",omitempty"`
}

func As(name, role string) string {
	if role == "" {
		return name
	}
	return name + " as " + role
}

func UnansweredWishes(state State) (all []Unanswered) {
	for _, id := range state.Order {
		it := state.Items[id]
		for _, w := range it.Wishes {
			if w.State == WishOpen {
				all = append(all, Unanswered{id, it.Title, it.Step, w})
			}
		}
	}
	slices.SortFunc(all, func(a, b Unanswered) int { return cmp.Compare(a.ID, b.ID) })
	return all
}

func IsNote(e ledger.Event) bool {
	_, is := NoteOf(e)
	return is
}

func NoteOf(e ledger.Event) (Wish, bool) {
	var v wordsOfWish
	if e.Operation != OpWishTold || with(e, func(of wordsOfWish) { v = of }) != nil || !v.note() {
		return Wish{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	return v.told(e, at), err == nil
}

func (v wordsOfWish) told(e ledger.Event, at time.Time) Wish {
	state := WishOpen
	if v.note() {
		state = WishNote
	}
	return Wish{ID: e.Sequence, From: e.Actor, Role: v.ByRole, At: at, Text: v.Text, State: state}
}

func (v wordsOfWish) note() bool { return v.Note || v.ByRole == Orchestrator }

func (a Actor) leavesNotes() bool {
	return a.Kind == ledger.KindAgent && a.For == "" && a.is(Orchestrator)
}

func (it *Item) wish(id uint64) *Wish {
	if i := slices.IndexFunc(it.Wishes, func(w Wish) bool { return w.ID == id }); i >= 0 {
		return &it.Wishes[i]
	}
	return nil
}

func (s State) wish(id uint64) (*Item, *Wish) {
	for _, it := range s.Items {
		if w := it.wish(id); w != nil {
			return it, w
		}
	}
	return nil, nil
}

func (b *Book) Tell(id, text string, by Actor) (message uint64, err error) {
	return b.TellWith(id, text, nil, by)
}

func (b *Book) TellWith(id, text string, with []ledger.Attachment, by Actor) (message uint64, err error) {
	if err := attachable(with); err != nil {
		return 0, err
	}
	err = b.record(by, RightAsk, func() (entry, error) {
		it, err := b.held(id)
		if err != nil {
			return entry{}, err
		}
		if err := textFault(text); err != nil {
			return entry{}, err
		}
		message = b.f.head.Sequence + 1
		return entry{OpWishTold, id, it.Step, wordsOfWish{Text: text, Note: by.leavesNotes(), Attachments: with}}, nil
	})
	return message, err
}

func (b *Book) AnswerWish(message uint64, text string, by Actor) error {
	return b.settles(OpWishAnswered, wordsOfWish{Message: message, Text: text}, by)
}

func (b *Book) DeclineWish(message uint64, affects, reason string, by Actor) error {
	return b.settles(OpWishDeclined, wordsOfWish{Message: message, Text: reason, Affects: affects}, by)
}

func (b *Book) GiveNote(id string, message uint64, session string, at time.Time, by Actor) error {
	return b.record(by, "", func() (entry, error) {
		it, err := b.held(id)
		if err != nil {
			return entry{}, err
		}
		if w := it.wish(message); w == nil || w.State != WishNote {
			return entry{}, refuse("%s has no note %d of the orchestrator", id, message)
		}
		return entry{OpNoteGiven, it.ID, it.Step, givenNote{message, session, at}}, nil
	})
}

func (b *Book) settles(op string, v wordsOfWish, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		it, w, err := b.f.wishFor(v.Message, by)
		switch {
		case err != nil:
			return entry{}, err
		case w.State == WishNote:
			return entry{}, refuse("message %d is a note of the orchestrator for the agent that works on the item, and nobody answers it", w.ID)
		case w.State != WishOpen:
			return entry{}, refuse("message %d was %s by %s, and a new message can follow it", w.ID, w.State, w.By)
		case op == OpWishDeclined && !clean(v.Affects):
			return entry{}, refuse("a message is declined with one line that names what else would be affected")
		}
		if err := textFault(v.Text); err != nil {
			return entry{}, err
		}
		return entry{op, it.ID, it.Step, v}, nil
	})
}

func (f *folder) wishFor(message uint64, by Actor) (*Item, *Wish, error) {
	if !by.is(Orchestrator) || by.For != "" {
		return nil, nil, refuse("a message to the orchestrator is dealt with by a person of the factory or the orchestrator, and %s is neither", by.Name)
	}
	it, _ := f.state.wish(message)
	if it == nil {
		return nil, nil, refuse("there is no message %d to the orchestrator", message)
	}
	it = f.item(it.ID)
	return it, it.wish(message), nil
}

func (f *folder) causes(by Actor) error {
	if by.Wish == 0 {
		return nil
	}
	if err := f.applied.May(by, RightChange); err != nil {
		return err
	}
	_, w, err := f.wishFor(by.Wish, by)
	if err == nil && w.State == WishDeclined {
		err = refuse("message %d was declined by %s, and causes nothing", w.ID, w.By)
	}
	return err
}

func (it *Item) wishes(e ledger.Event, at time.Time) error {
	var v wordsOfWish
	if err := with(e, func(of wordsOfWish) { v = of }); err != nil {
		return err
	}
	it.Wishes = slices.Clone(it.Wishes)
	if e.Operation == OpWishTold {
		it.Wishes = append(it.Wishes, v.told(e, at))
		return nil
	}
	w := it.wish(v.Message)
	if w == nil {
		return refuse("%s has no message %d to the orchestrator", it.ID, v.Message)
	}
	w.State, w.AnswerID, w.By, w.ByRole, w.Answered, w.Answer, w.Affects = WishAnswered, e.Sequence, e.Actor, v.ByRole, at, v.Text, v.Affects
	if e.Operation == OpWishDeclined {
		w.State = WishDeclined
	}
	return nil
}

func (f *folder) noteGiven(e ledger.Event) error {
	var v givenNote
	if err := with(e, func(of givenNote) { v = of }); err != nil {
		return err
	}
	it := f.item(e.Subject)
	if it == nil || it.wish(v.Message) == nil {
		return refuse("%s has no note %d of the orchestrator", e.Subject, v.Message)
	}
	it.Wishes = slices.Clone(it.Wishes)
	if w := it.wish(v.Message); w.Given.IsZero() {
		w.Given = v.At
	}
	return nil
}
