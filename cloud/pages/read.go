package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	farLook     = 5000
	fullShort   = 16 << 10
	fullLarge   = 48 << 10
	sizeOpening = 1500
	sizeGate    = 100
	tick        = time.Second
	unread      = "-"
)

var (
	ownParts = "stories"
	ownGives = []string{"id", "title", "step", "raised", "since", "ended", "process"}

	errLeftOut = refuse("It is left out, because this answer is full. Ask for this part alone.")
)

type View struct {
	Name  string
	Whole bool
	Lists bool
	Ask   func(ctx context.Context) (Answer, error)
}

type Reading struct {
	Factory  string
	Question *query.Question
	Views    []View
	After    *query.Mark
}

type ReadAnswer struct {
	Factory   string         `json:"factory"`
	Page      string         `json:"page,omitempty"`
	Last      *query.Mark    `json:"last,omitempty"`
	Anew      bool           `json:"anew,omitempty"`
	Parts     map[string]any `json:"parts,omitempty"`
	Unchanged []string       `json:"unchanged,omitempty"`
	Fault     string         `json:"fault,omitempty"`

	Changed bool      `json:"-"`
	Turn    time.Time `json:"-"`
	Err     error     `json:"-"`
}

type viewAnswer struct {
	Page string `json:"page"`
	Data any    `json:"data"`
}

type faultAnswer struct {
	Fault string `json:"fault"`
}

type reading struct {
	Reading
	ReadAnswer
	told   func(part string, err error) error
	was    map[string]string
	sums   map[string]string
	event  uint64
	serves bool
}

func (h *Pages) Names(ctx context.Context) (names []string, err error) {
	list, err := h.source.Factories(ctx)
	for _, f := range list {
		names = append(names, f.ID)
	}
	return names, err
}

func (h *Pages) Read(ctx context.Context, asked []Reading, detailed bool, told func(part string, err error) error) (all []ReadAnswer) {
	room, full, given := query.Room(detailed), fullShort, 0
	if detailed {
		full = fullLarge
	}
	for i, one := range asked {
		r := &reading{Reading: one, ReadAnswer: ReadAnswer{Factory: one.Factory, Parts: map[string]any{}}, told: told, was: map[string]string{}, sums: map[string]string{}}
		used, err := h.rowsOf(ctx, r, room/(len(asked)-i))
		if err != nil {
			err = told("read", err)
			all = append(all, ReadAnswer{Factory: one.Factory, Fault: err.Error(), Err: err, Changed: true})
			continue
		}
		room -= used
		given += used
		for _, v := range one.Views {
			given += r.view(ctx, v, given, full)
		}
		all = append(all, r.answer())
	}
	return all
}

func (h *Pages) rowsOf(ctx context.Context, r *reading, room int) (used int, err error) {
	at, err := h.read(ctx, r.Reading.Factory, anyRight, func(f Factory, k *kept) (Answer, error) {
		access := h.source.Access(ctx, f.ID)
		sees := access.May(engine.RightSee)
		var hash string
		r.event, hash = k.book.Head()
		if sees {
			r.Last = &query.Mark{Event: r.event, Hash: brand(hash)}
		} else {
			r.Last = &query.Mark{}
		}
		if err := h.goesOn(ctx, r, k, hash); err != nil {
			return Answer{}, err
		}
		if r.Question == nil {
			return Answer{}, nil
		}
		used, err = h.fills(ctx, r, k, access, hash, room)
		return Answer{}, err
	})
	r.Page = at.Page
	return used, err
}

func brand(hash string) string {
	hash = strings.TrimPrefix(hash, "sha256:")
	return hash[:min(len(hash), 12)]
}

func (h *Pages) goesOn(ctx context.Context, r *reading, k *kept, hash string) error {
	after := r.After
	if after == nil {
		return nil
	}
	if after.Hash != "" {
		if after.Event != r.event {
			hash = ""
			err := h.source.Ledger(ctx, k.id, query.Span{From: after.Event, To: after.Event}, 1, func(e ledger.Event) bool {
				hash = e.Hash
				return false
			})
			if err != nil {
				return err
			}
		}
		if hash == "" || brand(after.Hash) != brand(hash) {
			r.Anew, r.After = true, nil
			return nil
		}
	}
	if after.Event > r.event {
		return refuse("After goes on from event %d, and the last event of %s is %d.", after.Event, k.id, r.event)
	}
	for one := range strings.SplitSeq(after.Rest, " ") {
		if name, sum, ok := strings.Cut(one, ":"); ok {
			r.was[name] = sum
		}
	}
	return nil
}

func (r *reading) news(name, sum string) bool {
	if r.After == nil {
		return true
	}
	if was, known := r.was[name]; known {
		return was != sum
	}
	return r.event > r.After.Event
}

func (r *reading) fails(part string, err error) {
	err = r.told(part, err)
	r.Parts[part], r.sums[part], r.Changed = faultAnswer{err.Error()}, unread, true
	if r.Err == nil {
		r.Err = err
	}
}

func (h *Pages) fills(ctx context.Context, r *reading, k *kept, access Access, hash string, room int) (used int, err error) {
	question, name := r.Question, h.who(ctx, k.id)
	sees := access.May(engine.RightSee)
	if sees {
		if err := h.meets(ctx, k); err != nil {
			return 0, err
		}
	} else {
		for _, part := range question.Asks() {
			if part != ownParts || !access.May(engine.RightFollow) {
				r.fails(part, lacks(engine.RightSee))
			}
		}
		if !access.May(engine.RightFollow) {
			return 0, nil
		}
		if question, err = question.Narrow(ownParts, ownGives...); err != nil {
			return 0, refuse("%v", err)
		}
	}
	stopped := uint64(0)
	facts := &query.Facts{Event: r.event, Hash: hash, At: time.Now(), Applied: k.applied, State: k.state, Hosts: k.hosts, Due: k.book.Due,
		Item: func(id string) (it engine.Item, found bool, err error) {
			if at := k.state.Items[id]; at != nil {
				it, found = *at, true
			}
			return it, found, nil
		},
		Reads: func(item string) error {
			if sees || k.state.Items[item].RaisedBy(name) {
				return nil
			}
			return lacks(engine.RightSee)
		},
		Worker: func(worker string) string { return cloud.Called(worker, k.hosts) },
		Events: func(span query.Span, each func(ledger.Event) bool) error {
			span.To = min(span.To, r.event)
			if k.state.Items[span.Item] != nil {
				k.recorded(span, each)
				return nil
			}
			looked, more, last := 0, true, uint64(0)
			err := h.source.Ledger(ctx, k.id, span, farLook, func(e ledger.Event) bool {
				looked, last, more = looked+1, e.Sequence, each(e)
				return more
			})
			if more && looked == farLook {
				stopped = last
			}
			return err
		},
	}
	after := uint64(0)
	if r.After != nil {
		after = r.After.Event
	}
	look, err := question.Look(facts, after)
	if err != nil {
		return 0, err
	}
	r.Turn = look.Turn
	var fresh []string
	for _, part := range question.Asks() {
		sum, stream := look.Digest(part)
		if !stream {
			r.sums[part] = sum
		}
		if !stream && r.news(part, sum) || stream && (after == 0 || look.Any(part) || stopped != 0) {
			fresh = append(fresh, part)
			continue
		}
		r.Unchanged, r.serves = append(r.Unchanged, part), true
	}
	given, err := look.Show(fresh, room)
	if err != nil {
		return 0, err
	}
	for part, rows := range given {
		if _, stream := look.Digest(part); stream {
			rows.Stopped = stopped
		}
		text, err := encoded(rows)
		if err != nil {
			return 0, err
		}
		used += len(text)
		r.Parts[part], r.Changed, r.serves = text, true, true
	}
	return used, nil
}

func (k *kept) recorded(span query.Span, each func(ledger.Event) bool) {
	log := slices.DeleteFunc(slices.Clone(k.log[span.Item]), func(e ledger.Event) bool {
		return e.Subject != span.Item || e.Sequence < span.From || e.Sequence > span.To
	})
	if span.Newest {
		slices.Reverse(log)
	}
	for _, e := range log {
		if !each(e) {
			return
		}
	}
}

func (r *reading) view(ctx context.Context, v View, given, full int) int {
	a, err := v.Ask(ctx)
	if err != nil {
		r.fails(v.Name, err)
		return 0
	}
	text, err := encoded(still(a.Data))
	if err != nil {
		r.fails(v.Name, err)
		return 0
	}
	sum := digest(text)[:12]
	if !r.news(v.Name, sum) {
		r.sums[v.Name], r.serves = sum, true
		r.Unchanged = append(r.Unchanged, v.Name)
		return 0
	}
	if !v.Whole {
		a.Data, err = short(a.Data, v.Lists)
	}
	if err == nil {
		text, err = encoded(viewAnswer{a.Page, a.Data})
	}
	if err == nil && given != 0 && given+len(text) > full {
		err = errLeftOut
	}
	if err != nil {
		r.fails(v.Name, err)
		return 0
	}
	r.Parts[v.Name], r.sums[v.Name], r.Changed, r.serves = text, sum, true, true
	return len(text)
}

func (r *reading) answer() ReadAnswer {
	var rest []string
	for _, name := range slices.Sorted(maps.Keys(r.sums)) {
		rest = append(rest, name+":"+r.sums[name])
	}
	r.Last.Rest = strings.Join(rest, " ")
	if r.serves {
		r.Err = nil
	}
	return r.ReadAnswer
}

func encoded(v any) (json.RawMessage, error) {
	var text bytes.Buffer
	e := json.NewEncoder(&text)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSpace(text.Bytes()), err
}

func still(data any) any {
	a, ok := data.(MachinesAnswer)
	if !ok {
		return data
	}
	a.Machines.Items, a.Agents.Items = slices.Clone(a.Machines.Items), slices.Clone(a.Agents.Items)
	for i := range a.Machines.Items {
		m := &a.Machines.Items[i]
		m.Seen, m.Load, m.Remote, m.More = time.Time{}, "", m.still, nil
	}
	for i := range a.Agents.Items {
		a.Agents.Items[i].Checked = time.Time{}
	}
	return a
}

func (h *Pages) Looks(ctx context.Context, factories []string) (seen string, ok bool) {
	var all []string
	for _, factory := range factories {
		at, err := h.seen(ctx, factory)
		switch {
		case errors.Is(err, cloud.ErrNotFound):
			all = append(all, "")
		case err != nil:
			return "", false
		default:
			all = append(all, mark(at, false, true, nil, time.Now()))
		}
	}
	return fmt.Sprint(all), true
}

func (h *Pages) Await(ctx context.Context, factories []string, seen string, turn time.Time, acts bool) {
	began, each := time.Now(), time.NewTicker(tick)
	defer each.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-each.C:
		}
		if now, ok := h.Looks(ctx, factories); ok && now != seen {
			return
		}
		if !turn.IsZero() && !time.Now().Before(turn) || acts && time.Since(began) >= pause {
			return
		}
	}
}

func short(data any, lists bool) (any, error) {
	switch a := data.(type) {
	case OverviewAnswer:
		return filled(a)
	case StoryAnswer:
		a.Text = a.brief("text", a.Text, sizeOpening)
		if !lists {
			a.Gates.Items = slices.Clone(a.Gates.Items)
			for i := range a.Gates.Items {
				if g := &a.Gates.Items[i]; len(fit(g.Reason, sizeGate)) < len(g.Reason) {
					g.More = slices.Clone(g.More)
					g.Reason = g.More.part(g.Reason, sizeGate, "gate "+g.Gate)
				}
			}
			if a.Ledger.Total != 0 {
				a.Ledger = List[EventAnswer]{Total: a.Ledger.Total, Next: 1, Items: []EventAnswer{}}
			}
		}
		return filled(a)
	}
	return data, nil
}

func (a *RowAnswer) brief(of, words string, size int) string {
	piece := fit(words, size)
	if len(piece) < len(words) {
		a.More = append(slices.DeleteFunc(slices.Clone(a.More), func(r Rest) bool { return r.Of == of }), Rest{of, len(piece)})
	}
	return piece
}

func filled(data any) (map[string]json.RawMessage, error) {
	text, err := encoded(data)
	if err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(text, &all); err != nil {
		return nil, err
	}
	maps.DeleteFunc(all, func(_ string, value json.RawMessage) bool {
		var list struct{ Total *int }
		return json.Unmarshal(value, &list) == nil && list.Total != nil && *list.Total == 0
	})
	return all, nil
}
