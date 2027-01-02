package engine

import (
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpTalkSaid     = "talk.said"
	OpTalkBegun    = "talk.begun"
	OpTalkLapsed   = "talk.lapsed"
	OpTalkAnswered = "talk.answered"
	OpTalkFailed   = "talk.failed"
	OpTalkWorded   = "talk.worded"

	talkDay = 24 * time.Hour
)

type Talked struct {
	Lines  []TalkLine
	Open   uint64
	Turn   *TalkTurn
	Drafts []Draft
}

type TalkLine struct {
	ID     uint64
	By     string
	Agent  bool
	Failed bool
	At     time.Time
	Text   string
	Drafts int
}

type TalkTurn struct {
	ID      uint64
	Agent   string
	Session string
	At      time.Time
	Worker  string `json:",omitempty"`
}

type Draft struct {
	NewStory
	Worded uint64
}

type talkWords struct{ Text string }

type talkBegun struct {
	Word    uint64
	Session string
	Agent   string
	Worker  string `json:",omitempty"`
}

type talkEnded struct {
	Turn   uint64
	Reason string `json:",omitempty"`
}

type talkAnswer struct {
	Turn   uint64
	Text   string
	Drafts []NewStory `json:",omitempty"`
}

type draftWords struct{ Draft, Title, Text string }

func (it *Item) Raiser() string { return it.Raised.person() }

func (it *Item) RaisedBy(name string) bool {
	return it != nil && !it.IsTask() && it.Trial == nil && name != "" && (it.Raised.For == name || it.Raised.person() == name)
}

func (s State) Drafts(it *Item) (open []Draft) {
	for _, d := range it.Talk.Drafts {
		if s.Items[d.ID] == nil {
			open = append(open, d)
		}
	}
	return open
}

func Talkable(applied Applied, state State, id string, by Actor) error {
	it, requests := state.Items[id], applied.set(applied.Current).Requests
	switch {
	case it == nil:
		return refuse("there is no item %s", id)
	case requests == nil || requests.Talk == nil:
		return refuse("this factory names no agent to talk with")
	case it.Workflow != requests.Workflow || it.IsTask() || it.Trial != nil:
		return refuse("%s is no request", id)
	case by.Kind != ledger.KindPerson:
		return refuse("only a person talks with the agent of a request, and %s is none", by.Name)
	case applied.Service(by.Name):
		return refuse("only a person talks with the agent of a request, and %s is a service", by.Name)
	case it.Process:
		return refuse("%s is a request about the process, which starts nothing by itself", id)
	case it.Ended:
		return refuse("%s ended at %s", id, it.Step)
	case !it.RaisedBy(by.Name) && applied.May(by, RightChange) != nil:
		return refuse("%s is talked through by whoever raised it and by those with the right %s, and %s is neither", id, RightChange, by.Name)
	}
	return nil
}

func Sayable(applied Applied, state State, now time.Time, id string, by Actor) error {
	if err := Talkable(applied, state, id, by); err != nil {
		return err
	}
	it, talk := state.Items[id], applied.set(applied.Current).Requests.Talk
	if it.Talk.Open != 0 {
		return refuse("the agent has not answered the last word about %s yet", id)
	}
	since := now.Add(-talkDay)
	var words []time.Time
	for _, l := range it.Talk.Lines {
		if !l.Agent && l.At.After(since) {
			words = append(words, l.At)
		}
	}
	if len(words) >= talk.Turns {
		return refuse("this talk had its %d words in 24 hours, and takes the next one at %s", talk.Turns, utc(words[len(words)-talk.Turns]))
	}
	last := map[string]time.Time{}
	for _, other := range state.Items {
		for _, l := range other.Talk.Lines {
			if !l.Agent && l.By == by.Name && l.At.After(since) {
				last[other.ID] = l.At
			}
		}
	}
	delete(last, id)
	if len(last) >= talk.Talks && !slices.ContainsFunc(it.Talk.Lines, func(l TalkLine) bool { return !l.Agent && l.By == by.Name && l.At.After(since) }) {
		at := slices.SortedFunc(maps.Values(last), time.Time.Compare)
		return refuse("%s talked about %d requests in 24 hours, and may begin with another at %s", by.Name, talk.Talks, utc(at[len(at)-talk.Talks]))
	}
	return nil
}

func utc(since time.Time) string {
	return since.Add(talkDay).UTC().Format("2006-01-02 15:04:05") + " UTC"
}

func (b *Book) Say(id, text string, by Actor) error {
	return b.record(by, RightAsk, func() (entry, error) {
		if err := Sayable(b.f.applied, b.f.state, b.now(), id, by); err != nil {
			return entry{}, err
		}
		return entry{OpTalkSaid, id, b.f.state.Items[id].Step, talkWords{text}}, textFault(text)
	})
}

func (b *Book) talks(id string, by Actor, build func(it *Item) (entry, error)) error {
	return b.record(by, "", func() (entry, error) {
		if by.Kind != ledger.KindSatelle {
			return entry{}, refuse("only Satelle gives the answers of an agent, and %s is not Satelle", by.Name)
		}
		it, err := b.held(id)
		if err != nil {
			return entry{}, err
		}
		return build(it)
	})
}

func (b *Book) TalkBegin(id string, word uint64, session, agent, worker string, by Actor) (turn uint64, err error) {
	err = b.talks(id, by, func(it *Item) (entry, error) {
		if it.Talk.Open != word || it.Talk.Turn != nil {
			return entry{}, refuse("word %d about %s does not wait for an answer", word, id)
		}
		turn = b.f.head.Sequence + 1
		return entry{OpTalkBegun, id, it.Step, talkBegun{word, session, agent, worker}}, nil
	})
	return turn, err
}

func (b *Book) turn(op, id string, turn uint64, payload any, by Actor) error {
	return b.talks(id, by, func(it *Item) (entry, error) {
		if it.Talk.Turn == nil || it.Talk.Turn.ID != turn {
			return entry{}, refuse("turn %d about %s is over", turn, id)
		}
		return entry{op, id, it.Step, payload}, nil
	})
}

func (b *Book) TalkLapse(id string, turn uint64, reason string, by Actor) error {
	return b.turn(OpTalkLapsed, id, turn, talkEnded{turn, reason}, by)
}

func (b *Book) TalkFail(id string, turn uint64, reason string, by Actor) error {
	return b.turn(OpTalkFailed, id, turn, talkEnded{turn, reason}, by)
}

func (b *Book) TalkAnswer(id string, turn uint64, text string, drafts []NewStory, by Actor) error {
	if err := textFault(text); err != nil {
		return err
	}
	return b.turn(OpTalkAnswered, id, turn, talkAnswer{turn, text, drafts}, by)
}

func (b *Book) draft(id, draft string, worded uint64) (Draft, error) {
	it, err := b.held(id)
	if err != nil {
		return Draft{}, err
	}
	i := slices.IndexFunc(it.Talk.Drafts, func(d Draft) bool { return d.ID == draft })
	switch {
	case i < 0:
		return Draft{}, refuse("%s is none of the drafts of %s", draft, id)
	case b.f.state.Items[draft] != nil:
		return Draft{}, refuse("%s was raised from the drafts already", draft)
	case it.Ended:
		return Draft{}, refuse("%s ended at %s", id, it.Step)
	case it.Talk.Open != 0:
		return Draft{}, refuse("the agent has not answered the last word about %s yet", id)
	case it.Open[""].Raises != nil:
		return Draft{}, refuse("step %s of %s raises its stories now", it.Step, id)
	case it.Talk.Drafts[i].Worded != worded:
		return Draft{}, refuse("%s was changed in the drafts since this was asked", draft)
	}
	return it.Talk.Drafts[i], nil
}

func (b *Book) WordDraft(id, draft string, worded uint64, title, text string, by Actor) error {
	return b.record(by, RightAsk, func() (entry, error) {
		if err := Talkable(b.f.applied, b.f.state, id, by); err != nil {
			return entry{}, err
		}
		if _, err := b.draft(id, draft, worded); err != nil {
			return entry{}, err
		}
		if strings.TrimSpace(title) == "" || !utf8.ValidString(title+text) || strings.Contains(title+text, "\x00") {
			return entry{}, refuse("a story in the drafts needs a title, and both title and text in UTF-8 without a zero byte")
		}
		return entry{OpTalkWorded, id, b.f.state.Items[id].Step, draftWords{draft, title, text}}, nil
	})
}

func (b *Book) RaiseDraft(id, draft string, worded uint64, by Actor) error {
	return b.record(by, RightChange, func() (entry, error) {
		d, err := b.draft(id, draft, worded)
		if err != nil {
			return entry{}, err
		}
		set := b.f.applied.set(b.f.applied.Current)
		if err := d.Fault(func(name string) bool { return len(set.Repositories) == 0 || slices.Contains(set.Repositories, name) }); err != nil {
			return entry{}, err
		}
		d.From = id
		return b.raise(d.ID, d.Created, by, by.For, 0)
	})
}

func (f *folder) talks(e ledger.Event) error {
	it := f.item(e.Subject)
	if it == nil {
		return refuse("there is no item %s", e.Subject)
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	t := &it.Talk
	agent := ""
	if t.Turn != nil {
		agent = t.Turn.Agent
	}
	says := func(l TalkLine) {
		l.ID, l.At = e.Sequence, at
		t.Lines = append(slices.Clone(t.Lines), l)
	}
	switch e.Operation {
	case OpTalkSaid:
		return with(e, func(v talkWords) {
			says(TalkLine{By: e.Actor, Text: v.Text})
			t.Open = e.Sequence
		})
	case OpTalkBegun:
		return with(e, func(v talkBegun) { t.Turn = &TalkTurn{e.Sequence, v.Agent, v.Session, at, v.Worker} })
	case OpTalkLapsed:
		t.Turn = nil
	case OpTalkFailed:
		return with(e, func(v talkEnded) {
			says(TalkLine{By: agent, Agent: true, Failed: true, Text: v.Reason})
			t.Open, t.Turn = 0, nil
		})
	case OpTalkAnswered:
		return with(e, func(v talkAnswer) {
			says(TalkLine{By: agent, Agent: true, Text: v.Text, Drafts: len(v.Drafts)})
			t.Open, t.Turn = 0, nil
			if len(v.Drafts) == 0 {
				return
			}
			f.closeDrafts(it)
			for _, d := range v.Drafts {
				t.Drafts = append(t.Drafts, Draft{d, e.Sequence})
			}
		})
	case OpTalkWorded:
		return with(e, func(v draftWords) {
			t.Drafts = slices.Clone(t.Drafts)
			for i := range t.Drafts {
				if d := &t.Drafts[i]; d.ID == v.Draft {
					d.Title, d.Text, d.Worded = v.Title, v.Text, e.Sequence
				}
			}
		})
	}
	return nil
}

func (f *folder) closeDrafts(it *Item) {
	it.Talk.Drafts = slices.DeleteFunc(slices.Clone(it.Talk.Drafts), func(d Draft) bool { return f.item(d.ID) == nil })
}
