package query

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

type Reply struct {
	Event     uint64
	Hash      string
	Anew      bool
	Parts     map[string]json.RawMessage
	Unchanged []string
	Sums      map[string]string
	Turn      time.Time

	after *Mark
	was   map[string]string
}

type Said struct {
	Version   int                        `json:"version"`
	Anew      bool                       `json:"anew,omitempty"`
	Last      Mark                       `json:"last"`
	Parts     map[string]json.RawMessage `json:"parts,omitempty"`
	Unchanged []string                   `json:"unchanged,omitempty"`
	Behind    string                     `json:"behind,omitempty"`
}

func (s Said) JSON() ([]byte, error) { return encoded(s) }

func ReadAsked(data []byte) (*Question, error) {
	q, asked, err := opened(data, everyPart)
	if err != nil {
		return nil, err
	}
	q.size = machine
	if err := q.pieces(asked, everyPart, wholeRows); err != nil {
		return nil, err
	}
	if _, rest := q.Splits(); rest != nil {
		lacks := strings.Join(rest.Asks(), " and ")
		lacks = strings.Replace(lacks, "messages", "messages without where on item", 1)
		return nil, fmt.Errorf("the server does not answer %s for a machine yet: ask satelle query without --server", lacks)
	}
	return q, nil
}

func (q *Question) Splits() (some, rest *Question) {
	for _, a := range q.asks {
		into := &some
		if a.part.name == "actions" || a.part.name == "messages" && !a.names("item") {
			into = &rest
		}
		if *into == nil {
			*into = &Question{After: q.After, size: q.size}
		}
		(*into).asks = append((*into).asks, a)
	}
	return some, rest
}

func (q *Question) Key() string {
	if q == nil {
		return ""
	}
	type where struct {
		Field        string
		One          []any
		Min, Max     any
		Older, Newer *time.Duration
	}
	type asked struct {
		Part             string
		Where            []where
		Give             []int
		Inner            [][]string
		Chosen           bool
		Order            []string
		Most, Skip, From int
	}
	var all []asked
	for _, a := range q.asks {
		of := asked{a.part.name, nil, a.give, a.inner, a.chosen, nil, a.most, a.skip, a.from}
		for _, c := range a.where {
			of.Where = append(of.Where, where{a.part.fields[c.field].name, c.one, c.min, c.max, c.older, c.newer})
		}
		for _, o := range a.order {
			of.Order = append(of.Order, fmt.Sprint(o.field, o.down))
		}
		all = append(all, of)
	}
	key, _ := json.Marshal([]any{all, fmt.Sprint(q.size), q.After})
	return string(key)
}

var ofNoItem = []string{"machines", "applied", Versions, "record"}

func (q *Question) Items(parts ...string) (ids []string, all bool) {
	for _, a := range q.asks {
		if len(parts) != 0 && !slices.Contains(parts, a.part.name) || slices.Contains(ofNoItem, a.part.name) {
			continue
		}
		about := "item"
		if slices.Contains(a.part.names(), "id") && !slices.Contains(a.part.names(), "item") {
			about = "id"
		}
		all = all || !a.names(about)
		for _, c := range a.where {
			if a.part.fields[c.field].name == about {
				for _, id := range c.one {
					ids = append(ids, id.(string))
				}
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), all
}

func Brand(hash string) string {
	hash = strings.TrimPrefix(hash, "sha256:")
	return hash[:min(len(hash), 12)]
}

func Begin(factory string, after *Mark, event uint64, hash string, hashOf func(event uint64) (string, error)) (*Reply, error) {
	r := &Reply{Event: event, Hash: hash, Parts: map[string]json.RawMessage{}, Sums: map[string]string{}, after: after, was: map[string]string{}}
	if after == nil {
		return r, nil
	}
	if after.Hash != "" {
		if after.Event != event {
			var err error
			if hash, err = hashOf(after.Event); err != nil {
				return nil, err
			}
		}
		if hash == "" || Brand(after.Hash) != Brand(hash) {
			r.Anew, r.after = true, nil
			return r, nil
		}
	}
	if after.Event > event {
		return nil, cloud.Refuse(http.StatusBadRequest, "After goes on from event %d, and the last event of %s is %d.", after.Event, factory, event)
	}
	for one := range strings.SplitSeq(after.Rest, " ") {
		if name, sum, ok := strings.Cut(one, ":"); ok {
			r.was[name] = sum
		}
	}
	return r, nil
}

func (r *Reply) Clone() *Reply {
	of := *r
	of.Parts, of.Sums = maps.Clone(r.Parts), maps.Clone(r.Sums)
	of.Unchanged = slices.Clone(r.Unchanged)
	return &of
}

func (r *Reply) News(name, sum string) bool {
	if r.after == nil {
		return true
	}
	if was, known := r.was[name]; known {
		return was != sum
	}
	return r.Event > r.after.Event
}

func (r *Reply) Answers(q *Question, f *Facts, room int) (used int, err error) {
	after := uint64(0)
	if r.after != nil {
		after = r.after.Event
	}
	look, err := q.Look(f, after)
	if err != nil {
		return 0, err
	}
	r.Turn = sooner(r.Turn, look.Turn, time.Time{})
	var fresh []string
	for _, a := range q.asks {
		part, found := a.part.name, look.found[a.part.name]
		if !a.part.stream {
			r.Sums[part] = found.digest
		}
		if !a.part.stream && r.News(part, found.digest) || a.part.stream && (after == 0 || len(found.rows) != 0 || found.stopped != 0) {
			fresh = append(fresh, part)
			continue
		}
		r.Unchanged = append(r.Unchanged, part)
	}
	given, err := look.Show(fresh, room)
	if err != nil {
		return 0, err
	}
	for part, rows := range given {
		text, err := encoded(rows)
		if err != nil {
			return 0, err
		}
		text = text[:len(text)-1]
		used += len(text)
		r.Parts[part] = text
	}
	return used, nil
}

func (r *Reply) Rest() string {
	var rest []string
	for _, name := range slices.Sorted(maps.Keys(r.Sums)) {
		rest = append(rest, name+":"+r.Sums[name])
	}
	return strings.Join(rest, " ")
}

func (r *Reply) Says(behind string) Said {
	return Said{Version: Version, Anew: r.Anew, Last: Mark{Event: r.Event, Hash: Brand(r.Hash), Rest: r.Rest()}, Parts: r.Parts, Unchanged: r.Unchanged, Behind: behind}
}

func (q *Question) Room() int { return q.size.bytes }
