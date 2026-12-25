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
)

const (
	mostRows  = 200
	leastText = 300
	leastRoom = 1 << 10
)

type size struct{ rows, text, bytes int }

var (
	short = size{20, leastText, 8 << 10}
	large = size{50, 6000, 32 << 10}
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
	if err := q.take(asked, "where", "give", "order", "most", "skip", "from"); err != nil {
		return nil, err
	}
	for i := range q.asks {
		a := &q.asks[i]
		if a.most > mostRows {
			return nil, fmt.Errorf("most of %s is at most %d here: the answer gives under next the skip that goes on", a.part.name, mostRows)
		}
		if !a.chosen && !detailed {
			a.give = a.part.brief()
		}
	}
	return q, nil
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
	found map[string][]told
	heads map[string]string
}

func (q *Question) Look(f *Facts, after uint64) (*Look, error) {
	tells, l := q.Tell(), &Look{size: q.size, found: map[string][]told{}, heads: map[string]string{}}
	for _, a := range q.asks {
		a.where, a.order = slices.Clone(a.where), slices.Clone(a.order)
		if a.part.stream {
			if after != 0 {
				a.where = append(a.where, condition{field: 0, min: int64(after) + 1})
			} else if len(a.order) == 0 {
				a.order = []sorting{{0, true}}
			}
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
		l.asks, l.found[a.part.name] = append(l.asks, a), rows
		if !a.part.stream {
			l.heads[a.part.name] = digest(rows)
		}
	}
	for _, turn := range []time.Time{tells.Turn(), tells.RestTurn()} {
		l.Turn = sooner(l.Turn, turn, f.At)
	}
	return l, nil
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

func (l *Look) Digest(name string) (sum string, stream bool) {
	sum, known := l.heads[name]
	return sum, !known
}

func (l *Look) Any(name string) bool { return len(l.found[name]) != 0 }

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
	s.Rows = []json.RawMessage{}
	if total := len(found); !a.part.stream {
		s.Total = &total
	}
	for i := a.skip; i < len(found); i++ {
		if len(s.Rows) == l.rows(a) {
			s.Next = i
			break
		}
		row, err := a.cut(found[i].row, l.size.text)
		if err != nil {
			return s, 0, err
		}
		if used+len(row) > room && len(s.Rows) != 0 {
			s.Next = i
			break
		}
		if len(row) > room {
			if row, err = a.cut(found[i].row, leastText); err != nil {
				return s, 0, err
			}
		}
		s.Rows = append(s.Rows, row)
		used += len(row)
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
