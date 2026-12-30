package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	day      = 24 * time.Hour
	metInDay = "done in 24 hours"
	allInDay = "ended in 24 hours"

	needsPerson = "Actions"

	toneQuiet = "quiet"
)

type tile struct {
	Name    string
	Href    string
	Fault   bool
	Reading bool
	Bare    bool
	Serving int
	Last    time.Time
	Rows    []measure
	Waits   int
	Word    string
	Behind  uint64
	ends    []time.Time
}

type count struct {
	Label string
	Size  int
	Tone  string
}

type measure struct {
	Label string
	Href  string
	Size  int
	Tone  string
	Lacks bool
}

func (m measure) None() string { return none }

func (t tile) Ended() int { return len(t.ends) }

func (t tile) Ends() string {
	all := make([]string, len(t.ends))
	for i, at := range t.ends {
		all[i] = fmt.Sprint(at.Unix())
	}
	return strings.Join(all, " ")
}

func (t tile) Machines() string {
	if t.Serving == 1 {
		return "1 machine"
	}
	return fmt.Sprintf("%d machines", t.Serving)
}

func (h *Pages) factories(w http.ResponseWriter, r *http.Request) {
	said, unseen := h.glance(r.Context())
	list, err := h.source.Factories(r.Context())
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	of, err := h.numbers(r.Context())
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	now := time.Now()
	var tiles []tile
	for _, f := range list {
		tiles = append(tiles, h.tile(r.Context(), f, of, now))
	}
	p := page{Layout: h.layout(r, "Factories"), Content: tiles, Ask: Root + "changes"}
	asks := url.Values{}
	if slices.ContainsFunc(tiles, func(t tile) bool { return t.Fault }) {
		asks.Set("again", "1")
	}
	if turn := turnOf(of); !turn.IsZero() {
		asks.Set("turn", fmt.Sprint(turn.Unix()+1))
	}
	if len(asks) != 0 {
		p.Ask += "?" + asks.Encode()
	}
	if unseen == nil {
		p.Mark = markOfList(said, asks, now)
	}
	body, err := render("factories", p)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	answer(w, r, body, untimed(body, p.Mark))
}

func turnOf(of map[string]counted) (turn time.Time) {
	for _, c := range of {
		if !c.Turn.IsZero() && (turn.IsZero() || c.Turn.Before(turn)) {
			turn = c.Turn
		}
	}
	return turn
}

func (h *Pages) tile(ctx context.Context, f Factory, of map[string]counted, now time.Time) tile {
	access := h.source.Access(ctx, f.ID)
	t := tile{Name: f.Name, Href: access.opens(f), Bare: !access.May(engine.RightSee)}
	n := of[f.ID]
	switch {
	case t.Bare:
	case n.Fault:
		t.Fault = true
	case !n.Made:
		t.Reading = true
	default:
		t.Waits, t.Serving, t.Last, t.Rows, t.Word, t.Behind = n.Waits, n.Serving, n.Last, n.Rows, n.Word, n.Behind
		t.ends = slices.DeleteFunc(slices.Clone(n.Ends), func(at time.Time) bool { return now.Sub(at) >= day })
	}
	return t
}

func (a Access) opens(f Factory) string {
	switch {
	case a.onlyManages():
		return Address(f.ID) + atMembers
	case !a.May(engine.RightSee) && !a.May(engine.RightFollow):
		return ""
	}
	return Address(f.ID)
}

func measured(label string, size int, tone, path string) measure {
	if size == 0 {
		tone = toneQuiet
	}
	return measure{Label: label, Size: size, Tone: tone, Href: path}
}

func needing(path string, size int) measure { return measured(needsPerson, size, toneSome, path) }

func (k *kept) measures(needs int) []measure {
	at := func(label string, size int, tone, path string) measure {
		return measured(label, size, tone, k.to(path))
	}
	running, backlog := k.view(engine.InRunning), k.backlog()
	inbox := measure{Label: "Inbox", Tone: toneQuiet, Lacks: true}
	if asked := engine.NewRequests(k.applied, k.state); asked != nil {
		inbox = at(inbox.Label, len(asked.Entries), "", atInbox)
	}
	return []measure{
		needing(k.to(atActions), needs),
		at("Running", running.number(), "", running.at),
		at("Next", k.next.number(), "", "#list-coming"),
		at(backlog.Label, backlog.number(), "", backlog.at),
		inbox,
	}
}

func (k *kept) ended(now time.Time) (ends []time.Time, word string) {
	var met []string
	if set := k.applied.Sets[k.applied.Current]; set != nil {
		met = set.Depends.MetBy
	}
	add := func(story, over bool, step string, at time.Time) {
		if over && story && now.Sub(at) < day && (len(met) == 0 || slices.Contains(met, step)) {
			ends = append(ends, at)
		}
	}
	if k.live != nil {
		all, err := k.live.Ends(now.Add(-day))
		k.fails(err)
		for _, e := range all {
			add(true, true, e.Stands, e.Entered)
		}
	} else {
		for id := range k.stock.held {
			it := k.item(id)
			add(aStory(it), it.Ended, it.Step, it.Entered)
		}
		for _, r := range k.recent(now) {
			add(r.Work, r.Ended, r.Stands, r.Entered)
		}
	}
	slices.SortFunc(ends, time.Time.Compare)
	if len(met) == 0 {
		return ends, allInDay
	}
	return ends, metInDay
}

func (h *Pages) glance(ctx context.Context) (said []any, err error) {
	all, err := h.look(ctx, "", h.source.LookAll(ctx, h.form()))
	if err != nil {
		return nil, err
	}
	of, at := h.counted(ctx, all.Numbers), map[string]store.Stamp{}
	for _, s := range all.Stamps {
		at[s.Factory] = s
	}
	for _, f := range all.Factories {
		access := h.source.Access(ctx, f.ID)
		if len(access.Rights) == 0 {
			continue
		}
		said = append(said, f.ID, f.Name)
		switch s := at[f.ID]; {
		case !access.May(engine.RightSee):
		case s.Ready:
			said = append(said, s, access.Cleared)
		default:
			said = append(said, of[f.ID].mark())
		}
	}
	return said, nil
}

func markOfList(said []any, asks url.Values, now time.Time) string {
	if asks.Has("again") {
		said = append(said, now.Truncate(time.Minute).Unix())
	}
	if turn, err := strconv.ParseInt(asks.Get("turn"), 10, 64); err == nil && now.Unix() >= turn {
		said = append(said, turn)
	}
	data, _ := json.Marshal(said)
	return digest(data)
}

func (h *Pages) changesOfList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	said, err := h.glance(r.Context())
	if err != nil {
		h.site.Fault(w, r, errUnlisted)
		return
	}
	tell(w, markOfList(said, r.URL.Query(), time.Now()), map[string]time.Time{})
}
