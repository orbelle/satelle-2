package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpFinding        = "finding.new"
	OpFindingSettled = "finding.settled"

	FindingFound     = "found"
	FindingUnchecked = "unchecked"

	EntryOpen     = "open"
	EntryAnswered = "answered"
)

type Finding struct{ Kind, Text, Agent, Gate, Session, Revision string }

type Settling struct {
	Entry uint64
	Text  string
}

type Written struct {
	ID uint64
	Finding
	At       time.Time
	State    string    `json:",omitempty"`
	By       string    `json:",omitempty"`
	ByRole   string    `json:",omitempty"`
	Answered time.Time `json:",omitzero"`
	Answer   string    `json:",omitempty"`
}

func (f Finding) fault() error {
	switch {
	case !slices.Contains([]string{FindingFound, FindingUnchecked}, f.Kind):
		return refuse("an entry is %s or %s, and %q is neither", FindingFound, FindingUnchecked, f.Kind)
	case blank(f.Text):
		return refuse("an entry needs a text, and this says nothing")
	case !utf8.ValidString(f.Text) || strings.Contains(f.Text, "\x00"):
		return refuse("an entry is text in UTF-8 without a zero byte")
	}
	return nil
}

func (b *Book) Found(item string, f Finding, by Actor) error {
	return b.record(by, "", b.opened(item, func(v view) (entry, error) {
		if err := f.fault(); err != nil {
			return entry{}, err
		}
		for _, open := range v.it.Open {
			if open.Kind == KindCold && open.Session == f.Session && open.Agent == by.Name && v.set.Gates[open.Gate].Satelle {
				f.Agent, f.Gate, f.Revision, f.Text = by.Name, open.Gate, open.Revision.ID, strings.TrimSpace(f.Text)
				return entry{OpFinding, item, v.it.Step, f}, nil
			}
		}
		return entry{}, refuse("session %s of agent %s does not judge %s now, or its gate lets nobody write what was found", f.Session, by.Name, item)
	}))
}

func (it *Item) entry(number uint64) *Written {
	if i := slices.IndexFunc(it.Entries, func(w Written) bool { return w.ID == number }); i >= 0 {
		return &it.Entries[i]
	}
	return nil
}

func (s State) written(number uint64) *Item {
	for _, it := range s.Items {
		if it.entry(number) != nil {
			return it
		}
	}
	return nil
}

func (b *Book) Settle(number uint64, text string, by Actor) error {
	var it *Item
	return b.judged(by, func() (role string, err error) {
		if it = b.f.state.written(number); it == nil {
			return "", refuse("there is no entry %d of what was found or could not be checked", number)
		}
		if it, err = b.loaded(it.ID); err != nil {
			return "", err
		}
		return b.f.applied.works(by, it)
	}, one(func() (entry, error) {
		w := it.entry(number)
		switch {
		case w.Kind != FindingUnchecked:
			return entry{}, refuse("entry %d says what was found, and only one that could not be checked is answered", number)
		case w.State != EntryOpen:
			return entry{}, refuse("entry %d was answered by %s", number, w.By)
		}
		if err := (Finding{Kind: w.Kind, Text: text}).fault(); err != nil {
			return entry{}, err
		}
		return entry{OpFindingSettled, it.ID, it.Step, Settling{number, strings.TrimSpace(text)}}, nil
	}))
}

func (f *folder) findings(e ledger.Event) error {
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	it := f.item(e.Subject)
	if it == nil {
		return refuse("there is no item %s", e.Subject)
	}
	it.Entries = slices.Clone(it.Entries)
	if e.Operation == OpFinding {
		w := Written{ID: e.Sequence, At: at}
		err := with(e, func(n Finding) { w.Finding = n })
		if w.Kind == FindingUnchecked {
			w.State = EntryOpen
		}
		it.Entries = append(it.Entries, w)
		return err
	}
	var v struct {
		Settling
		ByRole string
	}
	if err := json.Unmarshal([]byte(e.Evidence), &v); err != nil {
		return err
	}
	w := it.entry(v.Entry)
	if w == nil {
		return refuse("%s has no entry %d", it.ID, v.Entry)
	}
	w.State, w.By, w.ByRole, w.Answered, w.Answer = EntryAnswered, e.Actor, v.ByRole, at, v.Text
	return nil
}
