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
	ownGives = "id title step raised since ended process"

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

	Behind  string    `json:"behind,omitempty"`
	Changed bool      `json:"-"`
	Turn    time.Time `json:"-"`
	Err     error     `json:"-"`
}

type viewAnswer struct {
	Page string `json:"page,omitempty"`
	Data any    `json:"data"`
}

type faultAnswer struct {
	Fault string `json:"fault"`
}

type reading struct {
	Reading
	ReadAnswer
	told   func(part string, err error) error
	sums   map[string]string
	reply  *query.Reply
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
		r := &reading{Reading: one, ReadAnswer: ReadAnswer{Factory: one.Factory, Parts: map[string]any{}}, told: told, sums: map[string]string{}}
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
	f, err := h.find(ctx, r.Reading.Factory, anyRight)
	if err != nil {
		return 0, err
	}
	access := h.source.Access(ctx, f.ID)
	own, err := r.narrows(access, h.who(ctx, f.ID))
	if err != nil {
		return 0, err
	}
	stand := access.Stand
	if r.Question == nil || !slices.Contains(r.Question.Asks(), toolMachines) {
		stand.Seen = ""
	}
	v, err := h.shares.get(ctx, keyOf(access, f.ID, r.Question.Key(), r.Reading.After, own, room), stand, func(ctx context.Context) (made, error) {
		return h.replies(ctx, f, r.Question, r.Reading.After, own, room)
	})
	if err != nil {
		return 0, err
	}
	given := v.(replied)
	r.reply, r.Behind, used = given.reply.Clone(), given.behind, given.used
	r.Page, r.Last = h.site.Base+Address(f.ID), &query.Mark{}
	if access.May(engine.RightSee) {
		r.Last = &query.Mark{Event: r.reply.Event, Hash: query.Brand(r.reply.Hash)}
	}
	r.Anew, r.Turn, r.Unchanged = r.reply.Anew, r.reply.Turn, r.reply.Unchanged
	for part, text := range r.reply.Parts {
		r.Parts[part], r.Changed = text, true
	}
	r.serves = len(r.reply.Parts)+len(r.Unchanged) != 0
	return used, nil
}

type replied struct {
	reply  *query.Reply
	behind string
	used   int
}

func (h *Pages) replies(ctx context.Context, f Factory, question *query.Question, after *query.Mark, own *string, room int) (m made, err error) {
	r, used := &reading{Reading: Reading{After: after}}, 0
	if m.stays = true; question != nil {
		some, rest := question.Splits()
		if some != nil {
			share := room
			if rest != nil {
				share = room * len(some.Asks()) / len(question.Asks())
			}
			if used, m.turn, err = h.asks(ctx, r, f, some, own, share); err != nil {
				return m, err
			}
			m.stays = r.Behind == ""
		}
		question = rest
	}
	if question != nil || r.reply == nil {
		at, err := h.of(ctx, f, false, func(f Factory, k *kept) (Answer, error) {
			given, err := h.fills(r, k, question, own, room-used)
			used += given
			m.turn, m.stays = sooner(m.turn, k.turns(nil, time.Now()), time.Time{}), m.stays && k.steady()
			return Answer{}, err
		})
		if err != nil {
			return m, err
		}
		r.Behind = strings.TrimSpace(r.Behind + " " + at.Behind)
	}
	m.turn, m.value = sooner(m.turn, r.reply.Turn, time.Time{}), replied{r.reply, r.Behind, used}
	return m, nil
}

func (r *reading) narrows(access Access, name string) (own *string, err error) {
	if access.May(engine.RightSee) {
		return nil, nil
	}
	question := r.Question
	r.Question = nil
	if question == nil {
		return &name, nil
	}
	for _, part := range question.Asks() {
		if part != ownParts || !access.May(engine.RightFollow) {
			r.fails(part, lacks(engine.RightSee))
		}
	}
	if !access.May(engine.RightFollow) || !slices.Contains(question.Asks(), ownParts) {
		return &name, nil
	}
	if r.Question, err = question.Narrow(ownParts, ownGives); err != nil {
		return nil, refuse("%v", err)
	}
	return &name, nil
}

func (h *Pages) asks(ctx context.Context, r *reading, f Factory, q *query.Question, own *string, room int) (used int, turn time.Time, err error) {
	l, err := h.source.Asked(ctx, f.ID, q, own)
	if err != nil {
		return 0, turn, unfilled(err)
	}
	defer l.Close()
	hosts, err := h.source.HostsIn(l)
	if err != nil {
		return 0, turn, err
	}
	if r.reply, err = query.Begin(f.ID, r.After, l.Sequence, l.Hash, l.HashOf); err != nil {
		return 0, turn, err
	}
	now := time.Now()
	facts, err := l.Facts(q, hosts, own, now)
	if err != nil {
		return 0, turn, err
	}
	used, err = r.reply.Answers(q, facts, room)
	r.Behind = l.Lags("This list")
	return used, rested(hosts, now), err
}

func (r *reading) fails(part string, err error) {
	err = r.told(part, err)
	r.Parts[part], r.sums[part], r.Changed = faultAnswer{err.Error()}, unread, true
	if r.Err == nil {
		r.Err = err
	}
}

func (h *Pages) fills(r *reading, k *kept, question *query.Question, own *string, room int) (used int, err error) {
	event, hash := k.book.Head()
	if r.reply == nil {
		if r.reply, err = query.Begin(k.id, r.After, event, hash, k.live.HashOf); err != nil {
			return 0, err
		}
	}
	if question == nil {
		return 0, nil
	}
	k.worded(slices.Collect(maps.Keys(k.state.Items))...)
	facts := &query.Facts{Event: event, Hash: hash, At: time.Now(), Applied: k.applied, State: k.state, Hosts: k.hosts, Due: k.book.Due, Worker: k.called,
		Item: func(id string) (it engine.Item, found bool, err error) {
			if k.worded(id); k.state.Items[id] != nil {
				it, found = *k.state.Items[id], true
			}
			return it, found, k.broke
		},
		Reads: func(item string) error {
			if own == nil || k.item(item).RaisedBy(*own) {
				return nil
			}
			return lacks(engine.RightSee)
		},
	}
	facts.Ended = func(bool) error {
		ids, err := k.live.Talking()
		k.fails(err)
		k.worded(ids...)
		facts.State = k.state
		return k.broke
	}
	return r.reply.Answers(question, facts, room)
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
	if !r.reply.News(v.Name, sum) {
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
	maps.Copy(r.reply.Sums, r.sums)
	r.Last.Rest = r.reply.Rest()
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
	if a, ok := data.(cloud.Services); ok {
		a.Copies = slices.Clone(a.Copies)
		for i := range a.Copies {
			a.Copies[i].Heard, a.Copies[i].DatabaseMS = time.Time{}, nil
		}
		a.Hub.MS = nil
		return a
	}
	a, ok := data.(MachinesAnswer)
	if !ok {
		return data
	}
	a.Machines.Items, a.Agents.Items = slices.Clone(a.Machines.Items), slices.Clone(a.Agents.Items)
	for i := range a.Machines.Items {
		m := &a.Machines.Items[i]
		m.Seen, m.Load, m.More = time.Time{}, "", nil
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
			all = append(all, mark(at, false, true, false, time.Now()))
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
