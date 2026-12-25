package pages

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type trouble struct {
	engine.Trouble
	since uint64
	turns []turned
	ended time.Time
}

type turned struct {
	kind string
	at   time.Time
}

func (k *kept) troubled(e ledger.Event) {
	now, was, ok := engine.TroubleIn(e)
	if !ok {
		return
	}
	t := k.troubles[now.ID]
	switch {
	case e.Operation == engine.OpTroubleRaised:
		k.troubles[now.ID] = &trouble{Trouble: now, since: e.Sequence}
	case t == nil:
	case e.Operation == engine.OpTroubleEnded:
		t.ended = moment(e)
	default:
		if t.Trouble = now; now.Kind != was {
			t.since, t.turns = e.Sequence, append(t.turns, turned{now.Kind, moment(e)})
		}
	}
}

func (k *kept) clears(t *trouble) bool {
	return t.Kind == engine.KindLimit && slices.Contains(k.cleared, t.since)
}

func (k *kept) turnedInto(issue string, began time.Time) string {
	for _, id := range slices.Sorted(maps.Keys(k.troubles)) {
		if t := k.troubles[id]; (t.ended.IsZero() || t.ended.After(began)) && query.Was(issue, t.Trouble) {
			return demandAt(id)
		}
	}
	return ""
}

func demandAt(id uint64) string { return viewAt(atActions, strconv.FormatUint(id, 10)) }

func troubleKey(id uint64) string { return fmt.Sprintf("%s-%d", kindTrouble, id) }

func (k *kept) demands() folder {
	f := *k.view(engine.InActions)
	f.entries = slices.Clone(f.entries)
	silent := query.Unanswered(k.hosts, k.state)
	for i := range silent {
		f.entries = append(f.entries, placed{kind: f.kind, silent: &silent[i]})
	}
	for _, t := range k.stops {
		if slices.ContainsFunc(silent, func(i query.Issue) bool { return query.Was(i.Key, t) }) {
			continue
		}
		e := placed{kind: f.kind, trouble: k.troubles[t.ID]}
		if k.clears(e.trouble) {
			f.cleared = append(f.cleared, e)
			continue
		}
		f.entries = append(f.entries, e)
	}
	place := func(e placed) int {
		switch {
		case k.turn(e) == engine.Operator:
			return 0
		case e.trouble == nil:
			return 2
		case e.trouble.Kind == engine.KindBlocker:
			return 1
		}
		return 3
	}
	slices.SortStableFunc(f.entries, func(a, b placed) int { return place(a) - place(b) })
	return f
}

func (k *kept) demanded(q url.Values, answers bool) folder {
	f := k.demands()
	if answers {
		for i, a := range k.backs {
			f.quiet = append(f.quiet, placed{it: k.state.Items[a.About], answer: &k.backs[i]})
		}
	}
	if q.Get("cleared") != "" {
		f.quiet = append(f.quiet, f.cleared...)
	}
	return f
}

func mender(who string) string {
	if who == engine.ForPerson {
		return engine.Operator
	}
	return who
}

func (p page) held(e placed) row {
	id, state, who, title, since := cell{}, chip{}, "", "", time.Time{}
	if i := e.silent; i != nil {
		id, state.Text = cell{Href: p.link(p.kept.viewAt(e)), Text: "Machine"}, i.Trouble
		who, title, since = i.For, i.Name+": "+i.Follows, i.Since
	} else {
		t := e.trouble
		id, state.Text = cell{ID: fmt.Sprint(t.ID)}, t.Kind
		who, title, since = t.For, t.Title, t.Since
	}
	r := p.row(e.key(), p.kept.viewAt(e), title)
	stands := plain(state)
	if e.trouble != nil && p.kept.clears(e.trouble) {
		r.Quiet, stands.Cue = true, "cleared"
	}
	r.Cells = inPlaces(id, stands, cell{Names: [][]chip{named(mender(who))}}, r.Cells[0], p.age(since))
	return r
}

func (h *Pages) demand(w http.ResponseWriter, r *http.Request) {
	if _, err := strconv.ParseUint(r.PathValue("item"), 10, 64); err == nil {
		h.page("item", troubleView)(w, r)
		return
	}
	h.page("asking", asks)(w, r)
}

func troubleView(k *kept, r *http.Request) (string, any, bool) {
	id, _ := strconv.ParseUint(r.PathValue("item"), 10, 64)
	t := k.troubles[id]
	if t == nil {
		return "", nil, false
	}
	return t.Title, thing{kind: kindTrouble, name: fmt.Sprint(id), key: troubleKey(id), at: atActions, title: t.Title}, true
}

func (p page) showTrouble(v *item, t *trouble) {
	v.Fields = []field{{Label: "ID", Copy: fmt.Sprint(t.ID)}, {Label: "Kind", Text: t.Kind}, {Label: "Who", Names: [][]chip{named(mender(t.For))}},
		{Label: "What follows", Text: t.Follows}, {Label: "Why", Text: t.Reason}, {Label: "Raised by", Text: t.By}, {Label: "Since", At: t.Since}, {Label: "Until", At: t.Until}}
	machines := field{Label: "Machines"}
	for _, name := range t.Machines {
		at := point{Text: cloud.Called(name, p.Hosts)}
		if h, ok := cloud.Recorded(name); ok && slices.ContainsFunc(p.Hosts, func(o cloud.Host) bool { return o.ID == h.ID }) {
			at.Href = p.Base + viewAt(atMachines, fmt.Sprintf("%s-%d", kindMachine, h.ID))
		}
		machines.List = append(machines.List, at)
	}
	queue := field{Label: "Queue"}
	if t.Queue != "" {
		queue.List = []point{{Href: p.Base + viewAt(atQueues, t.Queue), Text: t.Queue}}
	}
	turns := field{Label: "Since then"}
	for _, o := range t.turns {
		turns.List = append(turns.List, point{Text: "became a " + o.kind, Note: utc(o.at)})
	}
	v.Fields = filledIn(append(v.Fields, machines, p.inLine("Stories", t.Items), queue, turns, field{Label: "Ended", At: t.ended})...)
	if !t.ended.IsZero() {
		v.Over = "This action is over, since " + utc(t.ended) + "."
		return
	}
	if p.kept.clears(t) {
		return
	}
	if p.query.Has("stays") {
		v.Over = "This action stays: it became a blocker after the page was shown."
	}
	if t.Kind == engine.KindLimit && p.Account != nil {
		v.Deeds = []deed{{Action: p.Base + demandAt(t.ID) + "/clear", Token: p.Account.Form, Fields: []chip{{Name: "event", Value: fmt.Sprint(t.since)}},
			Button: "Clear", Label: "Clear " + t.Title,
			Follows: "It is then gone for you, on each of your devices, and stays for the other members. It comes back when it becomes a blocker, or when it ends and begins again."}}
	}
}

func (h *Pages) clear(w http.ResponseWriter, r *http.Request) {
	id, unknown := strconv.ParseUint(r.PathValue("item"), 10, 64)
	event, unread := strconv.ParseUint(r.PostFormValue("event"), 10, 64)
	stays := false
	_, err := h.read(r.Context(), r.PathValue("factory"), engine.RightSee, func(f Factory, k *kept) (Answer, error) {
		t := k.troubles[id]
		switch {
		case unknown != nil || t == nil:
			return Answer{}, ErrNotFound
		case unread != nil:
			return Answer{}, errNotWhole
		case !t.ended.IsZero():
			return Answer{}, nil
		case t.Kind == engine.KindLimit && t.since == event:
			return Answer{}, h.source.Clear(r.Context(), f.ID, event)
		}
		stays = true
		return Answer{}, nil
	})
	if err != nil {
		h.site.Fault(w, r, err)
		return
	}
	base := Address(r.PathValue("factory"))
	to := base + atNow
	if stays {
		at, _ := url.Parse(sameView(r, base+demandAt(id)))
		q := at.Query()
		q.Set("stays", "1")
		at.RawQuery = q.Encode()
		to = at.String()
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (p page) inLine(label string, ids []string) field {
	f := field{Label: label}
	for _, id := range ids[:min(some, len(ids))] {
		f.List = append(f.List, point{Href: p.Story(id), Text: p.Title(id)})
	}
	if more := len(ids) - len(f.List); more != 0 {
		f.List = append(f.List, point{Text: fmt.Sprintf("and %d more", more)})
	}
	return f
}
