package engine

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpAlertAdded    = "alert.added"
	OpAlertResolved = "alert.resolved"
)

var ErrNoAlert error = Refusal("no request has this mark, so there is nothing to note as resolved")

type FirstAlert struct {
	Mark     string `json:",omitempty"`
	Question bool   `json:",omitempty"`
	Notice   bool   `json:",omitempty"`
	Count    int
	Earlier  string `json:",omitempty"`
}

type Posed struct{ Service, Mark string }

type Alerts struct {
	FirstAlert
	Title     string
	Text      string
	Link      string `json:",omitempty"`
	At        time.Time
	Last      Words
	Resolved  time.Time `json:",omitzero"`
	Resolving Words     `json:",omitzero"`
}

type Words struct {
	Title string    `json:",omitempty"`
	Text  string    `json:",omitempty"`
	Link  string    `json:",omitempty"`
	At    time.Time `json:",omitzero"`
}

type Alert struct {
	Title, Text, Link, Mark string
	Resolved, Notice        bool
	Question                bool
	Count                   int
}

type alertAdded struct {
	Count int    `json:",omitempty"`
	Title string `json:",omitempty"`
	Text  string `json:",omitempty"`
	Link  string `json:",omitempty"`
}

func (s State) Alerted(service, mark string, notice bool) (open, closed *Item) {
	if mark == "" && !notice {
		return nil, nil
	}
	for _, id := range slices.Backward(s.Order) {
		it := s.Items[id]
		if !it.AlertOf(service) || it.Trial != nil || it.Alerts.Question || it.Alerts.Notice != notice || it.Alerts.Mark != mark {
			continue
		}
		if !it.Ended {
			return it, closed
		}
		if closed == nil {
			closed = it
		}
	}
	return nil, closed
}

func (s State) Question(service, mark string) string { return s.Questions[Posed{service, mark}] }

func (it *Item) AlertOf(service string) bool {
	return it != nil && it.Alerts != nil && it.Raised.By == service
}

func (it *Item) TitleFromOutside() bool {
	return it.Alerts != nil && sameWords(it.Title, it.Alerts.Title)
}

func (it *Item) TextFromOutside() bool {
	return it.Alerts != nil && sameWords(it.Text, it.Alerts.Text)
}

func (it *Item) Titled() string {
	if it.TitleFromOutside() {
		return fmt.Sprintf("title from outside %q", it.Title)
	}
	return it.Title
}

func sameWords(a, b string) bool { return slices.Equal(strings.Fields(a), strings.Fields(b)) }

func (b *Book) Alert(fresh string, a Alert, by Actor) error {
	return b.record(by, RightAsk, func() (entry, error) {
		var open, closed *Item
		if !a.Question {
			open, closed = b.f.state.Alerted(by.Name, a.Mark, a.Notice)
		} else if before := b.f.state.Question(by.Name, a.Mark); before != "" {
			return entry{}, refuse("%s asked this question before, in %s", by.Name, before)
		}
		words := alertAdded{a.Count, a.Title, a.Text, a.Link}
		if a.Resolved {
			if open == nil {
				open = closed
			}
			if open == nil {
				return entry{}, ErrNoAlert
			}
			words.Count = 0
			return entry{OpAlertResolved, open.ID, open.Step, words}, nil
		}
		if !b.f.applied.TakesRequests() {
			return entry{}, NoRequests
		}
		if open != nil {
			return entry{OpAlertAdded, open.ID, open.Step, words}, nil
		}
		first := &FirstAlert{Mark: a.Mark, Question: a.Question, Notice: a.Notice, Count: a.Count}
		if closed != nil {
			first.Earlier = closed.ID
		}
		return b.raise(fresh, Created{Workflow: b.f.applied.set(b.f.applied.Current).Requests.Workflow, Title: a.Title, Text: a.Text,
			Origin: Origin{Source: by.Name, Link: a.Link}, Alert: first}, by, "", 0)
	})
}

func (it *Item) alerted(v Created, at time.Time) {
	if v.Alert != nil {
		it.Alerts = &Alerts{FirstAlert: *v.Alert, Title: v.Title, Text: v.Text, Link: v.Origin.Link, At: at, Last: Words{v.Title, v.Text, v.Origin.Link, at}}
	}
}

func (f *folder) posed(it *Item) {
	if it.Alerts == nil || !it.Alerts.Question {
		return
	}
	all := maps.Clone(f.state.Questions)
	if all == nil {
		all = map[Posed]string{}
	}
	all[Posed{it.Raised.By, it.Alerts.Mark}] = it.ID
	f.state.Questions = all
}

func (f *folder) alerts(e ledger.Event) error {
	it := f.item(e.Subject)
	if it == nil || it.Alerts == nil {
		return errors.New("there is no such request of a service")
	}
	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil {
		return err
	}
	return with(e, func(v alertAdded) {
		now := *it.Alerts
		said := Words{v.Title, v.Text, v.Link, at}
		switch e.Operation {
		case OpAlertAdded:
			now.Count += v.Count
			now.Last = said
		case OpAlertResolved:
			now.Resolved, now.Resolving = at, said
		}
		it.Alerts = &now
	})
}
