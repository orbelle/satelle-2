package pages

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	alertWaits   = "waits for a machine"
	alertRefused = "refused"
	alertOpen    = "open"
	alertEnded   = "ended"
)

var (
	errNoAlert   = cloud.Refuse(http.StatusNotFound, "%v", engine.ErrNoAlert)
	errTakesNone = cloud.Refuse(http.StatusConflict, "%v", engine.NoRequests)
	errNotYours  = cloud.Refuse(http.StatusNotFound, "this service has no such request")
)

type Became struct {
	Request  string    `json:"request"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Step     string    `json:"step,omitempty"`
	Asked    time.Time `json:"asked"`
	Moved    time.Time `json:"moved,omitzero"`
	Ended    bool      `json:"ended,omitempty"`
	Mark     string    `json:"mark,omitempty"`
	Count    int       `json:"count,omitempty"`
	Last     time.Time `json:"last_alert,omitzero"`
	Resolved time.Time `json:"resolved,omitzero"`
	Earlier  string    `json:"earlier,omitempty"`

	Messages []Answered `json:"messages,omitempty"`
}

type Answered struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

func (k *kept) place(name string, p cloud.Post, held []cloud.Act, notice bool) (cloud.Act, error) {
	var id [16]byte
	rand.Read(id[:])
	a := cloud.Act{ID: "act_" + hex.EncodeToString(id[:]), What: cloud.ActAlert, Alert: &cloud.Alert{Kind: cloud.KindAlert, Mark: p.Mark, Count: 1},
		Story: &cloud.Story{Title: p.Title, Text: p.Text, Link: p.Link}}
	if notice {
		a.Alert.Mark, a.Alert.Notice = "", true
		a.Story = &cloud.Story{Title: name + " posts too much",
			Text: "The service " + name + " started as many requests in an hour as a service may. What it posted above that is counted here, and its words were not kept."}
	} else if p.Kind == cloud.KindResolved {
		a.Alert.Kind, a.Alert.Count = cloud.KindResolved, 0
	} else if p.Kind == cloud.KindQuestion {
		if before := k.posed(name, p.Mark, held); before != "" {
			return cloud.Act{About: before}, nil
		}
		if !k.applied.TakesRequests() {
			return a, errTakesNone
		}
		a.Alert.Kind, a.Alert.Count = cloud.KindQuestion, 0
		err := k.newID(&a, held)
		return a, err
	}
	over, err := k.stock.AlertOf(alertKey(name, a.Alert.Mark, notice))
	k.fails(err)
	k.items(over...)
	open, closed := k.state.Alerted(name, a.Alert.Mark, notice)
	waits := slices.IndexFunc(held, func(o cloud.Act) bool {
		return o.Alert != nil && o.Alert.Kind == cloud.KindAlert && o.Alert.Mark == a.Alert.Mark && o.Alert.Notice == notice && (notice || a.Alert.Mark != "")
	})
	switch {
	case open != nil:
		a.About = open.ID
	case waits >= 0:
		a.About = held[waits].Placed()
	case a.Alert.Kind == cloud.KindResolved && closed == nil:
		return a, errNoAlert
	case a.Alert.Kind == cloud.KindResolved:
		a.About = closed.ID
	}
	if a.Alert.Kind == cloud.KindResolved {
		return a, nil
	}
	err = k.newID(&a, held)
	return a, err
}

func (k *kept) newID(a *cloud.Act, held []cloud.Act) error {
	fresh, err := ledger.NewID("sto", func(id string) bool {
		return k.item(id) != nil || slices.ContainsFunc(held, func(o cloud.Act) bool { return o.About == id || o.Alert != nil && o.Alert.Fresh == id })
	})
	a.Alert.Fresh = fresh
	if a.About == "" {
		a.About = fresh
	}
	return err
}

func (k *kept) posed(name, mark string, held []cloud.Act) string {
	if before := k.state.Question(name, mark); before != "" {
		return before
	}
	for _, o := range held {
		if o.Alert != nil && o.Alert.Kind == cloud.KindQuestion && o.Alert.Mark == mark {
			return o.Placed()
		}
	}
	return ""
}

func (h *Pages) Post(ctx context.Context, factory string, p cloud.Post) (request string, wait time.Duration, err error) {
	_, err = h.read(ctx, factory, engine.RightAsk, func(f Factory, k *kept) (Answer, error) {
		if p.Kind != cloud.KindResolved && p.Kind != cloud.KindQuestion && !k.applied.TakesRequests() {
			return Answer{}, errTakesNone
		}
		name := h.who(ctx, f.ID)
		request, wait, err = h.source.Post(ctx, k.head, func(held []cloud.Act, notice bool) (cloud.Act, error) { return k.place(name, p, held, notice) })
		return Answer{}, err
	})
	return request, wait, err
}

func (h *Pages) Became(ctx context.Context, factory, id string) (b Became, err error) {
	_, err = h.read(ctx, factory, engine.RightFollow, func(f Factory, k *kept) (Answer, error) {
		posts, err := h.source.Posts(ctx, id)
		if err != nil {
			return Answer{}, err
		}
		if later(posts, k.head) {
			if err := h.refresh(ctx, k); err != nil {
				return Answer{}, err
			}
		}
		b, err = k.became(h.who(ctx, f.ID), id, posts)
		return Answer{}, err
	})
	return b, err
}

func (k *kept) became(name, id string, posts []cloud.Act) (Became, error) {
	k.knows(posts)
	it, waits, reason := k.item(id), false, ""
	for _, a := range posts {
		e, settled := k.acts[a.ID]
		switch {
		case !settled:
			waits = true
		case e.Operation == cloud.OpRefused:
			said := read(e)
			if reason = said.Reason; said.Full {
				reason = cloud.NoRoom
			}
		case k.item(e.Subject) != nil:
			it = k.item(e.Subject)
		}
	}
	if it.AlertOf(name) {
		b := Became{Request: it.ID, State: alertOpen, Step: it.Step, Asked: it.Raised.At.UTC(), Moved: it.Entered.UTC(), Ended: it.Ended,
			Mark: it.Alerts.Mark, Count: it.Alerts.Count, Last: it.Alerts.Last.At.UTC(), Resolved: it.Alerts.Resolved.UTC(), Earlier: it.Alerts.Earlier}
		if it.Ended {
			b.State = alertEnded
		}
		if it.Alerts.Question {
			b.Last = time.Time{}
		}
		for _, m := range it.Messages {
			if m.Direction == engine.MessageOut && m.Way == engine.WayService && m.To == name {
				b.Messages = append(b.Messages, Answered{m.Text, m.At.UTC()})
			}
		}
		return b, nil
	}
	if len(posts) == 0 {
		return Became{}, errNotYours
	}
	b := Became{Request: id, State: alertRefused, Reason: reason, Asked: posts[0].Made.UTC(), Mark: posts[0].Alert.Mark}
	if waits {
		b.State, b.Reason = alertWaits, ""
	}
	return b, nil
}

func (p page) through(it *engine.Item) string {
	if it.Alerts != nil {
		return "with the key of a service"
	}
	return "through " + p.Means(it.Raised)
}

func (p page) Alerted(it *engine.Item) (fields []field) {
	a := it.Alerts
	if a == nil {
		return nil
	}
	if a.Question {
		return []field{{Label: "Question", Text: "with the mark " + a.Mark}}
	}
	fields = []field{{Label: "Alerted", Text: times(a.Count) + ", last at ", At: a.Last.At}}
	if a.Count > 1 && !a.Notice {
		fields = append(fields, field{Label: "Last alert", Class: "text", Text: a.Last.Title + "\n" + a.Last.Text})
	}
	if !a.Resolved.IsZero() {
		fields = append(fields, field{Label: "Resolved", At: a.Resolved})
	}
	if a.Earlier != "" {
		fields = append(fields, field{Label: "Earlier", List: []point{{Href: p.Story(a.Earlier), Text: p.Title(a.Earlier)}}})
	}
	return fields
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}
