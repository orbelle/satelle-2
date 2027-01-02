package query

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	mostRows  = 200
	wholeRows = 500
	leastText = 300
	leastRoom = 1 << 10
)

type size struct {
	rows, text, bytes int
	halves            bool
}

var (
	short   = size{20, leastText, 8 << 10, false}
	large   = size{50, 6000, 32 << 10, false}
	machine = size{wholeRows, 1 << 20, 4 << 20, true}
)

func Room(detailed bool) int {
	if detailed {
		return large.bytes
	}
	return short.bytes
}

func ReadShort(asked map[string]json.RawMessage, detailed bool) (*Question, error) {
	q := &Question{size: short}
	if detailed {
		q.size = large
	}
	if err := q.pieces(asked, parts, mostRows); err != nil {
		return nil, err
	}
	for i := range q.asks {
		if a := &q.asks[i]; !a.chosen && !detailed {
			a.give = a.part.brief()
		}
	}
	return q, nil
}

func (q *Question) pieces(asked map[string]json.RawMessage, parts []part, most int) error {
	if err := q.take(asked, parts, "where", "give", "order", "most", "skip", "from"); err != nil {
		return err
	}
	for _, a := range q.asks {
		for _, path := range a.inner {
			if len(path) != 0 {
				return unknown("give of "+a.part.name, a.part.opens+"."+strings.Join(path, "."), a.part.names())
			}
		}
		if a.most > most {
			return fmt.Errorf("most of %s is at most %d here: the answer gives under next the skip that goes on", a.part.name, most)
		}
	}
	return nil
}

func (p *part) brief() (fields []int) {
	names := p.names()
	for _, name := range strings.Fields(p.short) {
		fields = append(fields, slices.Index(names, name))
	}
	return fields
}

func (q *Question) Asks() (names []string) {
	for _, a := range q.asks {
		names = append(names, a.part.name)
	}
	return names
}

func (q *Question) Narrow(name, fields string) (*Question, error) {
	allowed, some := strings.Fields(fields), &Question{size: q.size}
	for _, a := range q.asks {
		if a.part.name != name {
			continue
		}
		names := a.part.names()
		may := func(what string, field int) error {
			if slices.Contains(allowed, names[field]) {
				return nil
			}
			return fmt.Errorf("%s of %s may not hold %s for you: there is %s", what, name, names[field], strings.Join(allowed, ", "))
		}
		if !a.chosen {
			a.give = []int{0}
			for _, field := range allowed {
				if i := slices.Index(names, field); i > 0 {
					a.give = append(a.give, i)
				}
			}
		}
		for _, field := range a.give {
			if err := may("give", field); err != nil {
				return nil, err
			}
		}
		for _, c := range a.where {
			if err := may("where", c.field); err != nil {
				return nil, err
			}
		}
		for _, by := range a.order {
			if err := may("order", by.field); err != nil {
				return nil, err
			}
		}
		some.asks = append(some.asks, a)
	}
	return some, nil
}

type Shown struct {
	Rows    []json.RawMessage `json:"rows"`
	Total   *int              `json:"total,omitempty"`
	Next    int               `json:"next,omitempty"`
	Stopped uint64            `json:"stopped_at,omitempty"`
}

type Look struct {
	Turn  time.Time
	size  size
	asks  []ask
	found map[string]looked
}

type looked struct {
	rows    []row
	total   int
	digest  string
	stopped uint64
}

func (q *Question) Look(f *Facts, after uint64) (*Look, error) {
	tells, l := q.Tell(), &Look{size: q.size, found: map[string]looked{}}
	for _, a := range q.asks {
		a.where, a.order = slices.Clone(a.where), slices.Clone(a.order)
		if a.part.stream {
			if after != 0 {
				a.where = append(a.where, condition{field: 0, min: int64(after) + 1})
			} else if len(a.order) == 0 {
				a.order = []sorting{{0, true}}
			}
		}
		l.asks = append(l.asks, a)
		if f.Find != nil && slices.Contains(foundParts, a.part.name) {
			found, err := f.Find(a.asked(l.rows(a), f.At))
			if err != nil {
				return nil, err
			}
			of := looked{total: found.Total, digest: found.Digest, stopped: found.Stopped}
			from := *f
			from.Applied.Sets = found.Sets
			for _, one := range found.Rows {
				switch had := one.(type) {
				case ledger.Event:
					one = f.EventOf(had)
				case *engine.Item:
					if a.part.name == "releases" {
						one, _ = from.Release(had)
					} else {
						one, _ = from.Story(had)
					}
				}
				of.rows = append(of.rows, row{a.part, one})
			}
			if a.part.stream {
				of.total = a.skip + len(of.rows)
			}
			l.found[a.part.name], l.Turn = of, sooner(l.Turn, found.Turn, f.At)
			continue
		}
		all := a
		all.most = 0
		if a.part.stream {
			all.most = a.skip + l.rows(a) + 1
		}
		rows, err := tells.rows(all, f, true)
		if err != nil {
			return nil, err
		}
		of := looked{total: len(rows)}
		for _, r := range rows[min(a.skip, len(rows)):] {
			of.rows = append(of.rows, r.row)
		}
		if a.part.stream {
			of.stopped = f.Stopped
		} else {
			of.digest = digest(rows)
		}
		l.found[a.part.name] = of
	}
	for _, turn := range []time.Time{tells.Turn(), tells.RestTurn()} {
		l.Turn = sooner(l.Turn, turn, f.At)
	}
	return l, nil
}

var foundParts = []string{"stories", "releases", "events", "items"}

func (a ask) asked(most int, at time.Time) Asked {
	of := Asked{Part: a.part.name, Skip: a.skip, Most: most, At: at}
	if a.part.stream {
		of.Span = a.span()
	}
	for _, c := range a.where {
		f := a.part.fields[c.field]
		of.Where = append(of.Where, Condition{f.name, string(f.kind), c.one, c.min, c.max, c.older, c.newer})
	}
	for _, i := range a.give {
		of.Give = append(of.Give, a.part.fields[i].name)
	}
	for _, by := range a.order {
		of.Order = append(of.Order, Sorting{a.part.fields[by.field].name, by.down})
	}
	return of
}

func digest(rows []told) string {
	texts := make([]string, 0, len(rows))
	for _, r := range rows {
		texts = append(texts, r.text)
	}
	slices.Sort(texts)
	sum := sha256.New()
	for _, text := range texts {
		fmt.Fprintln(sum, text)
	}
	return hex.EncodeToString(sum.Sum(nil)[:6])
}

func (l *Look) rows(a ask) int {
	if a.most != 0 {
		return a.most
	}
	return l.size.rows
}

func (l *Look) Show(names []string, room int) (map[string]Shown, error) {
	given := map[string]Shown{}
	for _, a := range l.asks {
		if !slices.Contains(names, a.part.name) {
			continue
		}
		s, used, err := l.show(a, max(room/(len(names)-len(given)), leastRoom))
		if err != nil {
			return nil, err
		}
		given[a.part.name] = s
		room -= used
	}
	return given, nil
}

func (l *Look) show(a ask, room int) (s Shown, used int, err error) {
	found := l.found[a.part.name]
	s.Rows, s.Stopped = []json.RawMessage{}, found.stopped
	if !a.part.stream {
		s.Total = &found.total
	}
	for i, r := range found.rows {
		if len(s.Rows) == l.rows(a) {
			break
		}
		row, err := a.cut(r, l.size.text)
		if err != nil {
			return s, 0, err
		}
		if used+len(row) > room && i != 0 {
			break
		}
		for most := l.size.text; len(row) > room && most > leastText; {
			before := most
			if most = leastText; l.size.halves {
				most = max(before/2, leastText)
			}
			if row, err = a.cut(r, most); err != nil {
				return s, 0, err
			}
		}
		s.Rows = append(s.Rows, row)
		used += len(row)
	}
	if next := a.skip + len(s.Rows); next < found.total && len(s.Rows) != 0 {
		s.Next = next
	}
	return s, used, nil
}

func (a ask) cut(r row, most int) (json.RawMessage, error) {
	var out bytes.Buffer
	rest := map[string]int{}
	for i, field := range a.give {
		f := a.part.fields[field]
		v := r.plain(field)
		if at, ok := v.(time.Time); ok {
			v = at.Truncate(time.Second)
		}
		value, err := encoded(v)
		if err != nil {
			return nil, err
		}
		value = bytes.TrimSpace(value)
		if i != 0 && slices.Contains([]string{`null`, `""`, `[]`}, string(value)) {
			continue
		}
		words, long := v.(string)
		if (f.kind == texts || f.kind == nested) && (len(value) > most || a.from != 0) {
			words, long = string(value), true
		}
		if long && i != 0 {
			piece, next := Piece(words, a.from, most)
			if a.from != 0 && piece == "" {
				continue
			}
			if next != 0 {
				rest[f.name] = next
			}
			if value, err = encoded(piece); err != nil {
				return nil, err
			}
		}
		fmt.Fprintf(&out, ",%q:%s", f.name, bytes.TrimSpace(value))
	}
	if len(rest) != 0 {
		value, err := encoded(rest)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&out, `,"cut":%s`, bytes.TrimSpace(value))
	}
	out.WriteByte('}')
	row := out.Bytes()
	row[0] = '{'
	return row, nil
}

func Piece(words string, from, most int) (piece string, next int) {
	from = runeAt(words, from)
	end := runeAt(words, from+most)
	if end < len(words) {
		next = end
	}
	return words[from:end], next
}

func runeAt(words string, at int) int {
	if at >= len(words) {
		return len(words)
	}
	for at > 0 && !utf8.RuneStart(words[at]) {
		at--
	}
	return at
}
