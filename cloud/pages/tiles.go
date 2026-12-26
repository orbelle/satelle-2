package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	day      = 24 * time.Hour
	metInDay = "done in 24 hours"
	allInDay = "ended in 24 hours"

	toneQuiet = "quiet"
)

type tile struct {
	Name    string
	Href    string
	Fault   bool
	Bare    bool
	Serving int
	Last    time.Time
	Rows    []measure
	Waits   int
	Word    string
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
	now := time.Now()
	var tiles []tile
	for _, f := range list {
		tiles = append(tiles, h.tile(r.Context(), f, now))
	}
	p := page{Layout: h.layout(r, "Factories"), Content: tiles, Ask: Root + "changes"}
	faulty := slices.ContainsFunc(tiles, func(t tile) bool { return t.Fault })
	if faulty {
		p.Ask += "?again=1"
	}
	if unseen == nil {
		p.Mark = markOfList(said, faulty, now)
	}
	body, err := render("factories", p)
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	answer(w, r, body, untimed(body, p.Mark))
}

func (h *Pages) tile(ctx context.Context, f Factory, now time.Time) tile {
	access := h.source.Access(ctx, f.ID)
	t := tile{Name: f.Name, Href: access.opens(f), Bare: !access.May(engine.RightSee)}
	if t.Bare {
		return t
	}
	k := h.keep(f)
	defer h.release(k)
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(ctx, h.source, h.grow(k)); err != nil {
		t.Fault = true
		return t
	}
	hosts, err := h.source.Hosts(ctx, f.ID)
	if err != nil {
		t.Fault = true
		return t
	}
	k.meet(hosts)
	if _, _, err := h.hear(ctx, k); err != nil {
		t.Fault = true
		return t
	}
	t.Waits = k.persons(k.demands().entries)
	t.Serving, t.Last, t.Rows = serving(hosts), k.last, k.measures(t.Waits)
	t.ends, t.Word = k.ended(now)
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

func serving(hosts []cloud.Host) (n int) {
	for _, h := range hosts {
		if h.Serves && !h.Gone {
			n++
		}
	}
	return n
}

func (k *kept) measures(needs int) []measure {
	at := func(label string, size int, tone, path string) measure {
		if size == 0 {
			tone = toneQuiet
		}
		return measure{Label: label, Size: size, Tone: tone, Href: k.to(path)}
	}
	running, backlog := k.view(engine.InRunning), k.backlog()
	inbox := measure{Label: "Inbox", Tone: toneQuiet, Lacks: true}
	if asked := engine.NewRequests(k.applied, k.state); asked != nil {
		inbox = at(inbox.Label, len(asked.Entries), "", atInbox)
	}
	return []measure{
		at("Actions", needs, toneSome, atActions),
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
	for _, id := range k.state.Order {
		it := k.state.Items[id]
		if it.Ended && !it.IsTask() && it.Trial == nil && now.Sub(it.Entered) < day && (len(met) == 0 || slices.Contains(met, it.Step)) {
			ends = append(ends, it.Entered)
		}
	}
	if len(met) == 0 {
		return ends, allInDay
	}
	return ends, metInDay
}

func (h *Pages) glance(ctx context.Context) (said []any, err error) {
	all, err := h.look(ctx, "", h.source.LookAll(ctx))
	if err != nil {
		return nil, err
	}
	for _, f := range all.Factories {
		access := h.source.Access(ctx, f.ID)
		if len(access.Rights) == 0 {
			continue
		}
		said = append(said, f.ID, f.Name)
		if !access.May(engine.RightSee) {
			continue
		}
		if seen, err := h.seen(ctx, f.ID); err == nil {
			said = append(said, seen.Head, seen.Cleared)
			for _, h := range seen.Hosts {
				said = append(said, shownOf(h))
			}
		}
	}
	return said, nil
}

func markOfList(said []any, again bool, now time.Time) string {
	if again {
		said = append(said, now.Truncate(time.Minute).Unix())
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
	tell(w, markOfList(said, r.URL.Query().Has("again"), time.Now()), map[string]time.Time{})
}
