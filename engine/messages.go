package engine

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	OpMessageReceived  = "message.received"
	OpMessageWritten   = staff.MessageWritten
	OpMessageGiven     = "message.given"
	OpMessageSent      = staff.MessageSent
	OpMessageDelivered = "message.delivered"
	OpMessageFailed    = "message.failed"

	MessageIn  = "in"
	MessageOut = "out"

	MessageWaits     = "waits"
	MessageSent      = "sent"
	MessageDelivered = "delivered"
	MessageFailed    = "failed"
)

var errSame = errors.New("the ledger says so already")

type Message struct {
	ID        uint64
	Direction string
	From      string
	To        string
	Way       string
	WayID     string `json:",omitempty"`
	At        time.Time
	Text      string
	State     string    `json:",omitempty"`
	Reason    string    `json:",omitempty"`
	Given     time.Time `json:",omitzero"`
	GivenOn   string    `json:",omitempty"`
}

type Taken struct {
	Item  string
	Event uint64 `json:"-"`
	Message
}

type wordsOfMessage struct {
	From, To, Way string
	WayID         string `json:",omitempty"`
	Text          string
}

type messageState struct {
	Message uint64
	WayID   string `json:",omitempty"`
	Reason  string `json:",omitempty"`
}

func (m Message) fault() error {
	for _, part := range []struct{ name, text string }{{"who wrote it", m.From}, {"to whom it goes", m.To}, {"its way", m.Way}, {"the ID that its way gives it", m.WayID}} {
		if !clean(part.text) {
			return refuse("a message needs one line without control characters for %s", part.name)
		}
	}
	return textFault(m.Text)
}

func clean(text string) bool {
	return strings.TrimSpace(text) != "" && utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)
	})
}

func textFault(text string) error {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) || strings.Contains(text, "\x00") {
		return refuse("a message needs a text in UTF-8 that is not blank and holds no zero byte")
	}
	return nil
}

func (it *Item) outside() (to, way string) {
	for _, m := range slices.Backward(it.Messages) {
		if m.Direction == MessageIn {
			return m.From, m.Way
		}
	}
	return strings.TrimSpace(it.Origin.Name), strings.TrimSpace(it.Origin.Source)
}

func (it *Item) New() (n int) {
	for _, m := range it.Messages {
		switch {
		case m.Direction == MessageOut:
			n = 0
		case m.ID > it.EnteredBy:
			n++
		}
	}
	return n
}

func (b *Book) held(id string) (*Item, error) {
	if it := b.f.state.Items[id]; it != nil {
		return it, nil
	}
	return nil, refuse("there is no item %s", id)
}

func (b *Book) WriteMessage(id, text string, by Actor) (message uint64, err error) {
	err = b.record(by, RightChange, func() (entry, error) {
		if !by.is(Orchestrator) || by.For != "" {
			return entry{}, refuse("a message to somebody outside is written by a person of the factory or the orchestrator, and %s is neither", by.Name)
		}
		it, err := b.held(id)
		if err != nil {
			return entry{}, err
		}
		to, way := it.outside()
		switch {
		case it.Trial != nil:
			return entry{}, refuse("%s is a trial, and a trial writes to nobody", id)
		case !clean(to) || !clean(way):
			return entry{}, refuse("%s names nobody outside to answer: no message came in, and it does not have both a source and a name there", id)
		}
		if err := textFault(text); err != nil {
			return entry{}, err
		}
		message = b.f.head.Sequence + 1
		return entry{OpMessageWritten, id, it.Step, wordsOfMessage{From: by.Name, To: to, Way: way, Text: text}}, nil
	})
	return message, err
}

func (b *Book) ReceiveMessage(id string, m Message, by Actor) (message uint64, err error) {
	return b.receive(id, m, by, func(*Item) error { return nil })
}

func (b *Book) Hear(id string, m Message, person, by Actor) error {
	m.From = person.Name
	head := uint64(0)
	message, err := b.receive(id, m, by, func(it *Item) error {
		head = b.f.head.Sequence
		if err := b.f.applied.May(person, RightAsk); err != nil || it.RaisedBy(person.Name) {
			return err
		}
		return b.f.applied.May(person, RightSee)
	})
	if err == nil && message <= head {
		return refuse("%s holds this message already", id)
	}
	return err
}

func (b *Book) receive(id string, m Message, by Actor, may func(*Item) error) (message uint64, err error) {
	err = b.recordAll(by, RightChange, func() ([]entry, error) {
		it, err := b.held(id)
		if err != nil {
			return nil, err
		}
		if err := may(it); err != nil {
			return nil, err
		}
		if err := m.fault(); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(it.Messages, func(o Message) bool { return o.Way == m.Way && o.WayID == m.WayID }); i >= 0 {
			message = it.Messages[i].ID
			return nil, nil
		}
		message = b.f.head.Sequence + 1
		all := []entry{{OpMessageReceived, id, it.Step, wordsOfMessage{m.From, m.To, m.Way, m.WayID, m.Text}}}
		if move, ok := b.reopens(it, m, by); ok {
			all = append(all, move)
		}
		return all, nil
	})
	return message, err
}

func (b *Book) reopens(it *Item, m Message, by Actor) (entry, bool) {
	flow := b.f.applied.set(b.f.applied.Current).Workflows[it.Workflow]
	if !it.Ended || it.Trial != nil || it.IsTask() || flow.Message == "" {
		return entry{}, false
	}
	v := deciding(b.f.applied, b.f.state, b.now()).view(it)
	a := v.base("", "a message from "+m.From+" by "+m.Way+" came in")
	a.To, a.Cause, a.By = flow.Message, CauseMessage, by.Name
	v.changes(&a, b.f.applied.Current)
	return entry{OpMoved, it.ID, it.Step, a}, true
}

func (b *Book) TakeMessage(way string, by Actor) (taken Taken, err error) {
	err = b.record(by, RightChange, func() (entry, error) {
		var it *Item
		taken = Taken{}
		for _, id := range b.f.state.Order {
			of := b.f.state.Items[id]
			for _, m := range of.Messages {
				if m.Way == way && m.State == MessageWaits && m.Given.IsZero() && (it == nil || m.ID < taken.ID) {
					it, taken = of, Taken{id, b.f.head.Sequence + 1, m}
				}
			}
		}
		if it == nil {
			return entry{}, errSame
		}
		return entry{OpMessageGiven, it.ID, it.Step, messageState{Message: taken.ID}}, nil
	})
	return taken, same(err)
}

func same(err error) error {
	if errors.Is(err, errSame) {
		return nil
	}
	return err
}

func (b *Book) MessageSent(message uint64, wayID string, by Actor) error {
	return b.becomes(message, MessageSent, messageState{WayID: wayID}, by, func(m Message) error {
		switch {
		case wayID != "" && !clean(wayID):
			return refuse("the ID that a way gives a message is one line without control characters")
		case m.Given.IsZero():
			return refuse("message %d was not given out yet, so it cannot be sent", message)
		case m.State != MessageWaits:
			return m.stays(MessageSent)
		}
		return nil
	})
}

func (b *Book) MessageDelivered(message uint64, by Actor) error {
	return b.becomes(message, MessageDelivered, messageState{}, by, func(m Message) error {
		if m.State != MessageSent {
			return m.stays(MessageDelivered)
		}
		return nil
	})
}

func (b *Book) MessageFailed(message uint64, reason string, by Actor) error {
	return b.becomes(message, MessageFailed, messageState{Reason: reason}, by, func(m Message) error {
		switch {
		case strings.TrimSpace(reason) == "":
			return refuse("a message that failed needs a reason")
		case m.State != MessageWaits && m.State != MessageSent:
			return m.stays(MessageFailed)
		}
		return nil
	})
}

func (b *Book) MessageCarried(message uint64, wayID, reason string, by Actor) error {
	return b.recordAll(by, RightChange, func() ([]entry, error) {
		for _, it := range b.f.state.Items {
			m := it.message(message)
			switch {
			case m == nil:
				continue
			case m.Direction != MessageOut:
				return nil, refuse("message %d came in, and only one that goes out is carried", message)
			case m.State != MessageWaits || !m.Given.IsZero():
				return nil, refuse("message %d was given out or settled before", message)
			case reason != "":
				return []entry{{OpMessageFailed, it.ID, it.Step, messageState{Message: message, Reason: reason}}}, nil
			case !clean(wayID):
				return nil, refuse("the ID that a way gives a message is one line without control characters")
			}
			return []entry{{OpMessageGiven, it.ID, it.Step, messageState{Message: message}}, {OpMessageSent, it.ID, it.Step, messageState{Message: message, WayID: wayID}}}, nil
		}
		return nil, refuse("there is no message %d", message)
	})
}

func (m Message) stays(state string) error {
	return refuse("message %d is %s, and cannot become %s", m.ID, m.State, state)
}

func (b *Book) becomes(message uint64, state string, v messageState, by Actor, may func(Message) error) error {
	op := map[string]string{MessageSent: OpMessageSent, MessageDelivered: OpMessageDelivered, MessageFailed: OpMessageFailed}[state]
	v.Message = message
	return same(b.record(by, RightChange, func() (entry, error) {
		for _, it := range b.f.state.Items {
			m := it.message(message)
			switch {
			case m == nil:
				continue
			case m.Direction != MessageOut:
				return entry{}, refuse("message %d came in, and only one that goes out has a state", message)
			case m.State == state:
				return entry{}, errSame
			}
			return entry{op, it.ID, it.Step, v}, may(*m)
		}
		return entry{}, refuse("there is no message %d", message)
	}))
}

func (it *Item) message(id uint64) *Message {
	if i := slices.IndexFunc(it.Messages, func(m Message) bool { return m.ID == id }); i >= 0 {
		return &it.Messages[i]
	}
	return nil
}

func (f *folder) messages(e ledger.Event) error {
	it := f.state.Items[e.Subject]
	if it == nil {
		return refuse("there is no item %s", e.Subject)
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	if slices.Contains([]string{OpWishTold, OpWishAnswered, OpWishDeclined}, e.Operation) {
		return it.wishes(e, at)
	}
	it.Messages = slices.Clone(it.Messages)
	if e.Operation == OpMessageReceived || e.Operation == OpMessageWritten {
		return with(e, func(v wordsOfMessage) {
			m := Message{ID: e.Sequence, Direction: MessageIn, From: v.From, To: v.To, Way: v.Way, WayID: v.WayID, At: at, Text: v.Text}
			if e.Operation == OpMessageWritten {
				m.Direction, m.State = MessageOut, MessageWaits
			}
			it.Messages = append(it.Messages, m)
		})
	}
	var v messageState
	if err := with(e, func(of messageState) { v = of }); err != nil {
		return err
	}
	m := it.message(v.Message)
	if m == nil {
		return refuse("%s has no message %d", it.ID, v.Message)
	}
	switch e.Operation {
	case OpMessageGiven:
		m.Given, m.GivenOn = at, e.Host
	case OpMessageSent:
		m.State = MessageSent
		if v.WayID != "" {
			m.WayID = v.WayID
		}
	case OpMessageDelivered:
		m.State = MessageDelivered
	case OpMessageFailed:
		m.State, m.Reason = MessageFailed, v.Reason
	}
	return nil
}
