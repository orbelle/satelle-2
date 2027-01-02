package host

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

var ofMessages = []string{
	engine.OpWishTold, engine.OpWishAnswered, engine.OpWishDeclined,
	engine.OpMessageReceived, engine.OpMessageWritten, engine.OpMessageGiven, engine.OpMessageSent, engine.OpMessageDelivered, engine.OpMessageFailed,
	engine.OpMessageWaits, engine.OpMessageDelayed, engine.OpMessageBounced, engine.OpMessageSpam,
}

func queryPulled(ctx context.Context, root string, question *query.Question, tell func([]byte) error) error {
	f, err := Pull(ctx, root, nil)
	if err != nil {
		return err
	}
	defer f.Close()
	parts, err := question.ByPart()
	if err != nil {
		return err
	}
	last, err := f.pull.records([]uint64{f.pull.head})
	if err != nil {
		return err
	}
	f.pull.book.Head = last[0]
	q := &inquiry{ctx: ctx, f: f, store: &bounded{Store: f.store, to: f.pull.head}, at: time.Now(), rights: rights{f: f}, tell: tell}
	if err := q.meets(); err != nil {
		return err
	}
	all, err := q.rights.all(f.pull.book.Applied)
	if err != nil {
		return err
	}
	line := query.Line{Version: query.Version, Last: query.Mark{Event: last[0].Sequence, Hash: last[0].Hash, At: q.at.UTC()}, Parts: map[string]query.Given{}}
	for _, part := range parts {
		troubles, err := q.pulls(part, all)
		if err != nil {
			return err
		}
		f.rebuilds()
		q.book = f.Book
		if err := q.sees(); err != nil {
			return err
		}
		q.facts.Due, q.facts.Listed = nil, troubles
		q.facts.Sorted = sorted
		var text bytes.Buffer
		if err := part.Tell().Whole(&q.facts, false, &text); err != nil {
			return err
		}
		var said query.Line
		if err := json.Unmarshal(text.Bytes(), &said); err != nil {
			return err
		}
		line.Parts[part.Part] = said.Parts[part.Part]
		if said.Last.Rest != "" {
			line.Last.Rest = said.Last.Rest
		}
	}
	return q.says(line)
}

func (q *inquiry) pulls(part query.OnePart, all bool) (troubles []engine.Trouble, err error) {
	f := q.f
	what := "the " + part.Part + " of " + f.pull.name
	w := askedFor{Where: map[string]any{}, Order: part.Order}
	for name, value := range part.Where {
		w.Where[name] = value
	}
	if all {
		w.Most = part.Most
	}
	named := func(ids []string) error { return f.pullItems(ids, true) }
	switch part.Part {
	case "stories", "releases":
		return nil, f.pull.listed(what, part.Part, w, named)
	case "work":
		return nil, f.pullItems(part.Items, false)
	case "runs":
		return nil, q.pullsRuns(what)
	case "messages":
		return nil, q.pullsMessages(what, part.Items)
	case "events":
		return nil, q.pullsEvents(what, w, part, all)
	case "actions":
		served, err := f.servedStatus()
		if err != nil {
			return nil, err
		}
		return served.Troubles, f.pull.listed(what, "items", askedFor{Where: map[string]any{"ended": false}}, func(ids []string) error {
			if err := named(ids); err != nil {
				return err
			}
			more := slices.Clone(ids)
			for _, it := range f.pull.book.Items {
				for _, id := range it.Refers() {
					if anID.MatchString(id) && !slices.Contains(more, id) {
						more = append(more, id)
					}
				}
			}
			return f.pullItems(more, false)
		})
	}
	return nil, nil
}

func (q *inquiry) pullsRuns(what string) error {
	rows, err := q.f.pull.rows(what, "runs", askedFor{Give: []string{"id", "item", "machine"}})
	if err != nil {
		return err
	}
	at, ids := map[uint64]string{}, []string{}
	for _, row := range rows {
		var n noteRow
		data, err := json.Marshal(row)
		if err == nil {
			err = json.Unmarshal(data, &n)
		}
		if err != nil {
			return q.f.pull.lost(what, err)
		}
		if at[n.ID] = n.Machine; !slices.Contains(ids, n.Item) {
			ids = append(ids, n.Item)
		}
	}
	if err := q.f.pullItems(ids, true); err != nil {
		return err
	}
	for _, it := range q.f.pull.book.Items {
		for _, open := range it.Open {
			q.calls(open.Where(), at[open.Event()])
		}
	}
	return nil
}

func (q *inquiry) calls(worker, said string) {
	h, numbered := cloud.Recorded(worker)
	if numbered && said != "" && !slices.ContainsFunc(q.hosts, func(o cloud.Host) bool { return o.ID == h.ID }) && cloud.Called(worker, q.hosts) != said {
		q.f.pull.book.Removed[worker] = said
	}
}

func (q *inquiry) pullsMessages(what string, items []string) error {
	of := askedFor{Where: map[string]any{"id": items}}
	if len(items) == 0 {
		notes, err := q.f.pull.notes(what, askedFor{Where: map[string]any{"did": ofMessages}}, ledger.Span{To: math.MaxInt64}, 0)
		if err != nil {
			return err
		}
		for _, n := range notes {
			if !slices.Contains(items, n.Item) {
				items = append(items, n.Item)
			}
		}
		of.Where = nil
	}
	return q.f.pull.listed(what, "items", of, func(ids []string) error {
		ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !slices.Contains(items, id) })
		for _, id := range items {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		return q.f.pullItems(ids, false)
	})
}

func (q *inquiry) pullsEvents(what string, w askedFor, part query.OnePart, all bool) error {
	spans, most := []ledger.Span{part.Span}, 0
	if part.Numbers != nil {
		spans = nil
		for _, n := range part.Numbers {
			spans = append(spans, ledger.Span{From: n, To: n})
		}
	} else if all && part.ByID {
		most = part.Most
	}
	delete(w.Where, "id")
	said, numbers := map[uint64]string{}, []uint64(nil)
	for _, span := range spans {
		notes, err := q.f.pull.notes(what, w, span, most)
		if err != nil {
			return err
		}
		for _, n := range notes {
			said[n.ID], numbers = n.Machine, append(numbers, n.ID)
		}
	}
	events, err := q.f.pull.records(numbers)
	if err != nil {
		return err
	}
	var ids []string
	for _, e := range events {
		if q.calls(e.Host, said[e.Sequence]); !all && anID.MatchString(e.Subject) && !slices.Contains(ids, e.Subject) {
			ids = append(ids, e.Subject)
		}
	}
	if err := q.f.store.puts(events); err != nil {
		return err
	}
	return q.f.pullItems(ids, false)
}
