package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	atOnce  = 500
	rereads = 3
)

var errMoves = errors.New("the factory changed while it was read")

type asker struct {
	ctx  context.Context
	s    client.SignIn
	name string
	head uint64
	hash string
}

type askedFor struct {
	Where map[string]any `json:"where,omitempty"`
	Give  []string       `json:"give,omitempty"`
	Order []string       `json:"order,omitempty"`
	Skip  int            `json:"skip,omitempty"`
	From  int            `json:"from,omitempty"`
	Most  int            `json:"most,omitempty"`
}

type fields map[string]json.RawMessage

type page struct {
	query.Shown
	rows []fields
	sum  string
}

type notGot struct {
	what, server string
	why          error
}

func (n notGot) Error() string {
	return fmt.Sprintf("this machine does not hold %s, and did not get it from %s: %v", n.what, n.server, n.why)
}

func (n notGot) Unwrap() error { return n.why }

func (a *asker) lost(what string, why error) error {
	if errors.As(why, new(notGot)) {
		return why
	}
	return notGot{what, a.s.Server, why}
}

func lacksQuestions(ctx context.Context, s client.SignIn, name string, err error) bool {
	if status := client.Status(err); status != http.StatusBadRequest && status != http.StatusNotFound || client.Removed(err) {
		return false
	}
	_, err = s.Head(ctx, name)
	return err == nil
}

func (a *asker) page(what, part string, w askedFor) (p page, err error) {
	question, err := json.Marshal(map[string]any{"version": query.Version, "parts": map[string]askedFor{part: w}})
	if err != nil {
		return p, err
	}
	for began := time.Now(); ; wait(a.ctx, time.Second) {
		if err := Ended(a.ctx); err != nil {
			return p, a.lost(what, err)
		}
		answer, err := a.s.Query(a.ctx, a.name, question)
		if err != nil {
			return p, a.lost(what, err)
		}
		var said query.Said
		if err := json.Unmarshal(answer, &said); err != nil {
			return p, a.lost(what, err)
		}
		if said.Behind != "" && time.Since(began) < client.Longest {
			continue
		}
		if said.Behind != "" {
			return p, a.lost(what, errors.New(said.Behind))
		}
		given, there := said.Parts[part]
		if !there {
			return p, a.lost(what, fmt.Errorf("the answer has no %s", part))
		}
		if err := json.Unmarshal(given, &p.Shown); err != nil {
			return p, a.lost(what, err)
		}
		for _, row := range p.Rows {
			var f fields
			if err := json.Unmarshal(row, &f); err != nil {
				return p, a.lost(what, err)
			}
			p.rows = append(p.rows, f)
		}
		p.sum = said.Last.Rest
		if a.head == 0 {
			a.head, a.hash = said.Last.Event, said.Last.Hash
		}
		return p, nil
	}
}

func (a *asker) settled(what string, read func() (whole bool, err error)) error {
	for range rereads {
		if whole, err := read(); whole || err != nil {
			return err
		}
	}
	return a.lost(what, errMoves)
}

func (a *asker) rows(what, part string, w askedFor) (all []fields, err error) {
	most := w.Most
	err = a.settled(what, func() (bool, error) {
		all, w.Skip = nil, 0
		for sum := ""; ; {
			if most != 0 {
				w.Most = min(most-len(all), atOnce)
			}
			p, err := a.page(what, part, w)
			if err != nil {
				return false, err
			}
			if sum != "" && sum != p.sum {
				return false, nil
			}
			all, sum = append(all, p.rows...), p.sum
			if p.Next == 0 || most != 0 && len(all) >= most {
				return true, nil
			}
			w.Skip = p.Next
		}
	})
	return all, err
}

func (a *asker) whole(what, part string, rows []fields) error {
	for _, row := range rows {
		cut := map[string]int{}
		if said := row["cut"]; said != nil {
			if err := json.Unmarshal(said, &cut); err != nil {
				return a.lost(what, err)
			}
		}
		for field := range cut {
			if err := a.uncut(what, part, row, field); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *asker) uncut(what, part string, row fields, field string) error {
	return a.settled(what, func() (bool, error) {
		w, text, sum := askedFor{Give: []string{field}}, "", ""
		if id := row["id"]; id != nil {
			w.Where = map[string]any{"id": id}
		}
		for {
			p, err := a.page(what, part, w)
			if err != nil {
				return false, err
			}
			if len(p.rows) != 1 || sum != "" && sum != p.sum {
				return false, nil
			}
			var piece string
			cut := map[string]int{}
			if given := p.rows[0]["cut"]; given != nil {
				if err := json.Unmarshal(given, &cut); err != nil {
					return false, a.lost(what, err)
				}
			}
			given, sums := p.rows[0][field], p.sum
			if w.From == 0 && cut[field] == 0 {
				row[field] = given
				return true, nil
			}
			if err := json.Unmarshal(given, &piece); err != nil {
				return false, a.lost(what, err)
			}
			if text, sum, w.From = text+piece, sums, cut[field]; w.From == 0 {
				break
			}
		}
		if query.Nested(part, field) {
			row[field] = json.RawMessage(text)
			return true, nil
		}
		var err error
		row[field], err = json.Marshal(text)
		return true, err
	})
}

func (a *asker) each(what, part string, ids []string) (all []fields, err error) {
	for some := range slices.Chunk(ids, atOnce) {
		rows, err := a.rows(what, part, askedFor{Where: map[string]any{"id": some}})
		if err == nil {
			err = a.whole(what, part, rows)
		}
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	return all, nil
}

func (a *asker) listed(what, part string, w askedFor, read func(ids []string) error) error {
	list := func() (ids []string, err error) {
		rows, err := a.rows(what, part, w)
		for _, row := range rows {
			var id string
			if err := json.Unmarshal(row["id"], &id); err != nil {
				return nil, a.lost(what, err)
			}
			ids = append(ids, id)
		}
		return ids, err
	}
	w.Give = []string{"id"}
	return a.settled(what, func() (bool, error) {
		ids, err := list()
		if err == nil {
			err = read(ids)
		}
		if err != nil {
			return false, err
		}
		now, err := list()
		return slices.Equal(ids, now), err
	})
}

type noteRow struct {
	ID      uint64
	Item    string
	Machine string
}

func (a *asker) notes(what string, w askedFor, span ledger.Span, most int) (all []noteRow, err error) {
	where := map[string]any{}
	maps.Copy(where, w.Where)
	w.Where, w.Order, w.Give, w.Most = where, []string{"id"}, []string{"id", "item", "machine"}, min(most, atOnce)
	if span.Newest {
		w.Order = []string{"-id"}
	}
	from, to := max(span.From, 1), min(span.To, a.head)
	for from <= to && (most == 0 || len(all) < most) {
		where["id"] = map[string]uint64{"min": from, "max": to}
		p, err := a.page(what, "events", w)
		if err != nil {
			return nil, err
		}
		last := p.Stopped
		for _, row := range p.Rows {
			var n noteRow
			if err := json.Unmarshal(row, &n); err != nil {
				return nil, a.lost(what, err)
			}
			if all = append(all, n); p.Next != 0 {
				last = n.ID
			}
		}
		switch {
		case last == 0:
			from = to + 1
		case span.Newest:
			to = last - 1
		default:
			from = last + 1
		}
	}
	if most != 0 && len(all) > most {
		all = all[:most]
	}
	return all, nil
}

func (a *asker) records(numbers []uint64) (events []ledger.Event, err error) {
	for some := range slices.Chunk(numbers, atOnce) {
		what := fmt.Sprintf("the events %d to %d of %s", some[0], some[len(some)-1], a.name)
		if len(some) == 1 {
			what = fmt.Sprintf("the event %d of %s", some[0], a.name)
		}
		rows, err := a.rows(what, "record", askedFor{Where: map[string]any{"id": some}})
		if err == nil {
			err = a.whole(what, "record", rows)
		}
		if err != nil {
			return nil, err
		}
		had := map[uint64]ledger.Event{}
		for _, row := range rows {
			var e ledger.Event
			if err := json.Unmarshal(row["event"], &e); err != nil {
				return nil, a.lost(what, err)
			}
			had[e.Sequence] = e
		}
		var missing []string
		for _, number := range some {
			e, there := had[number]
			if !there {
				missing = append(missing, fmt.Sprint(number))
			} else if e.Hash != ledger.HashOf(e) {
				return nil, a.lost(what, fmt.Errorf("event %d: hash does not match its content", number))
			}
			events = append(events, e)
		}
		if len(missing) != 0 {
			return nil, a.lost(what, errors.New("the answer lacks "+strings.Join(missing, ", ")))
		}
	}
	return events, nil
}
