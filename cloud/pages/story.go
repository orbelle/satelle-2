package pages

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type part struct {
	Count, Number, Newer, Older int
	name, at                    string
	query                       url.Values
}

func (p part) ID() string { return p.name }

func (p part) To(page int) string {
	q := maps.Clone(p.query)
	q.Set(p.name, strconv.Itoa(page))
	return "?" + q.Encode() + p.at
}

func cut[T any](list []T, size int, query url.Values, name string) ([]T, part) {
	from, to, p := cutAt(len(list), size, query, name)
	return list[from:to], p
}

func cutAt(count, size int, query url.Values, name string) (from, to int, p part) {
	page, _ := strconv.Atoi(query.Get(name))
	page = min(max(page, 1), max(1, (count+size-1)/size))
	p = part{Count: count, Number: page, Newer: page - 1, name: name, query: query}
	if page*size < count {
		p.Older = page + 1
	}
	return (page - 1) * size, min(page*size, count), p
}

func (t told) Stands(i int) bool { return i == len(t.Way)-1 }

func (t told) event(q url.Values, sequence uint64) string {
	if in := t.part.query.Get(inList); in != "" {
		q.Set(inList, in)
	}
	return "?" + q.Encode() + "#e" + strconv.FormatUint(sequence, 10)
}

func (t told) Opens(sequence uint64) string {
	return t.event(url.Values{"event": {strconv.FormatUint(sequence, 10)}}, sequence)
}

func (t told) Closes(sequence uint64) string {
	return t.event(url.Values{"page": {strconv.Itoa(t.Number)}}, sequence)
}

func (t told) Kind() string { return "This " + kindOf(t.Item) }

func (t told) Unanswered() (open int) {
	for _, w := range t.Item.Entries {
		if w.State == engine.EntryOpen {
			open++
		}
	}
	return open
}

func (told) Answerer(w engine.Written) string { return engine.As(w.By, w.ByRole) }

func (t told) about() []string {
	if t.Item.Process {
		return append(t.answer, t.Item.ID, cloud.AboutProcess)
	}
	return append(t.answer, t.Item.ID)
}

type told struct {
	Item     *engine.Item
	Row      query.Story
	Mark     string
	Way      []engine.Visited
	Last     string
	Person   []line
	Gates    []gate
	Criteria []engine.Judged
	Ledger   []entry
	part
	Carries []engine.Carried
	Carried part
	Asked   []*engine.Item
	Judged  bool
	Lacks   []string
	Spoken  []spoken
	typed   *draft
	answer  []string
}

type gate struct {
	Name    string
	Who     string
	Verdict string
	Reason  string
	At      time.Time
}

type entry struct {
	ledger.Event
	At     time.Time
	Did    string
	Reason string
	Detail string
}

func story(k *kept, r *http.Request) (string, any, bool) {
	it := k.item(r.PathValue("item"))
	if it == nil {
		return "", nil, false
	}
	k.follows(it, r.URL.Query())
	row := k.row(it)
	t := told{Item: it, Row: row, Mark: k.mark(it), Way: k.side(it.ID).Ways, Last: it.Last.Reason, Criteria: k.applied.Criteria(*it), typed: typed(r), answer: k.answer(it), Spoken: k.exchangeOf(it)}
	if t.Judged = aStory(it) && k.finished(it) && !k.unread; t.Judged {
		t.Lacks = missing(k.breaches(it))
	}
	for _, id := range row.From {
		if from := k.item(id); from != nil && k.applied.Inbox().Holds(from) {
			t.Asked = append(t.Asked, from)
		}
	}
	mine := func(l line) bool { return l.Item == it.ID }
	for _, l := range k.status.waiting() {
		if e := k.placed[it.ID]; mine(l) && e.listed() && k.turn(e) == engine.Operator {
			if question := k.station(it); question != nil {
				l.Ask = question.ID
			}
			t.Person = append(t.Person, l)
		}
	}
	moves := len(k.calls(k.placed[it.ID].it)) == 0 && engine.Mover(k.applied, k.state, it.ID) == engine.Orchestrator
	for _, l := range k.status.Person {
		if mine(l) && !(l.Aside && moves) {
			t.Person = append(t.Person, l)
		}
	}
	names := slices.Collect(maps.Keys(it.Results))
	for key := range it.Open {
		if key != "" {
			names = append(names, key)
		}
	}
	slices.Sort(names)
	for _, key := range slices.Compact(names) {
		j := k.side(it.ID).Judges[key]
		o := it.Results[key]
		g := gate{strings.TrimSuffix(key, "#0"), j.Who, string(o.Verdict), o.Says(), j.At}
		if open, ok := it.Open[key]; ok {
			g = gate{g.Name, cmp.Or(open.Person, open.Agent, open.Command), "under way", "", open.Started}
		}
		t.Gates = append(t.Gates, g)
	}
	log := slices.Clone(k.log(it.ID))
	slices.Reverse(log)
	q := r.URL.Query()
	t.Carries, t.Carried = cut(it.Carries, some, q, "carried")
	open, _ := strconv.ParseUint(q.Get("event"), 10, 64)
	q.Del("event")
	if i := slices.IndexFunc(log, func(at uint64) bool { return at == open }); i >= 0 {
		q.Set("page", strconv.Itoa(i/rows+1))
	}
	log, t.part = cut(log, rows, q, "page")
	t.at = "#ledger"
	var also []uint64
	events := k.events(it.ID, log...)
	for _, e := range events {
		also = append(also, refers(e)...)
	}
	k.events(it.ID, also...)
	for _, e := range events {
		t.Ledger = append(t.Ledger, k.entryOf(e, e.Sequence == open))
	}
	return cmp.Or(row.Title, row.ID), t, true
}

func (k *kept) entryOf(e ledger.Event, open bool) entry {
	s := read(e)
	did, reason := k.history(e)
	if did == "" {
		did, reason = didOf(e, s), k.facts(nil).EventOf(e).Reason()
	}
	if s.ForMessage != 0 {
		did += fmt.Sprintf(" for message %d", s.ForMessage)
	}
	out := entry{Event: e, At: moment(e), Did: did, Reason: reason}
	if open {
		var b bytes.Buffer
		if json.Indent(&b, []byte(e.Evidence), "", "  ") != nil {
			b.Reset()
			b.WriteString(e.Evidence)
		}
		out.Detail = b.String()
	} else if short := []rune(reason); len(short) > brief {
		out.Reason = string(short[:brief]) + "…"
	}
	return out
}

func didOf(e ledger.Event, s said) string {
	did := []string{strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(e.Operation, "engine."), "host."), "story.")}
	for _, v := range []string{s.Gate, s.Command, s.Agent, s.Verdict, s.Who} {
		if v != "" {
			did = append(did, v)
		}
	}
	if s.To != "" {
		did = append(did, "to", s.To)
	}
	return strings.Join(did, " ")
}
