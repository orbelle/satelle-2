package query

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const Version = 1

type Mark struct {
	Event uint64    `json:"event"`
	Hash  string    `json:"hash,omitempty"`
	At    time.Time `json:"at,omitzero"`
	Rest  string    `json:"rest,omitempty"`
}

type Line struct {
	Version int              `json:"version"`
	Anew    bool             `json:"anew,omitempty"`
	Last    Mark             `json:"last"`
	Parts   map[string]Given `json:"parts,omitempty"`
}

type Given struct {
	Whole bool              `json:"whole,omitempty"`
	Rows  []json.RawMessage `json:"rows"`
	Gone  []any             `json:"gone,omitempty"`
}

func (l Line) JSON() ([]byte, error) { return encoded(l) }

func encoded(v any) ([]byte, error) {
	var text bytes.Buffer
	e := json.NewEncoder(&text)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return text.Bytes(), err
}

type Question struct {
	After *Mark
	asks  []ask
	size  size
	said  map[string]json.RawMessage
}

type ask struct {
	part   *part
	where  []condition
	give   []int
	inner  [][]string
	chosen bool
	order  []sorting
	most   int
	skip   int
	from   int
}

type sorting struct {
	field int
	down  bool
}

type condition struct {
	field    int
	one      []any
	min, max any
	older    *time.Duration
	newer    *time.Duration
}

func (c condition) moves() bool { return c.older != nil || c.newer != nil }

func Read(data []byte) (*Question, error) {
	q, asked, err := opened(data, parts)
	if err != nil {
		return nil, err
	}
	return q, q.take(asked, parts, "where", "give", "order", "most")
}

func opened(data []byte, parts []part) (q *Question, asked map[string]json.RawMessage, err error) {
	version, err := versionOf(data)
	if err != nil {
		return nil, nil, err
	}
	if version != Version {
		return nil, nil, fmt.Errorf("this program answers questions of version %d, and this one has version %d", Version, version)
	}
	whole, err := object(data, "the question", "version", "parts", "after")
	if err != nil {
		return nil, nil, err
	}
	q = &Question{}
	if after, ok := whole["after"]; ok {
		if q.After, err = ReadMark(after); err != nil {
			return nil, nil, err
		}
	}
	names := namesOf(parts)
	if asked, err = object(whole["parts"], "parts"); err != nil {
		return nil, nil, err
	}
	for name := range asked {
		if !slices.Contains(names, name) {
			return nil, nil, NoPart(name, names)
		}
	}
	if len(asked) == 0 {
		return nil, nil, fmt.Errorf("the question names no part: the parts are %s", strings.Join(names, ", "))
	}
	q.said = asked
	return q, asked, nil
}

type OnePart struct {
	*Question
	Part    string
	Where   map[string]json.RawMessage
	Order   []string
	Most    int
	ByID    bool
	Span    ledger.Span
	Numbers []uint64
	Items   []string
}

func (q *Question) ByPart() (all []OnePart, err error) {
	for _, a := range q.asks {
		one := OnePart{Question: &Question{asks: []ask{a}}, Part: a.part.name, ByID: a.byID()}
		if err := json.Unmarshal(q.said[a.part.name], &one); err != nil {
			return nil, err
		}
		if a.part.stream {
			one.Span = a.span()
			for _, id := range a.namesOf("id") {
				one.Numbers = append(one.Numbers, uint64(max(id.(int64), 0)))
			}
		}
		for _, of := range []string{"item", a.part.needs} {
			for _, id := range a.namesOf(of) {
				one.Items = append(one.Items, id.(string))
			}
		}
		all = append(all, one)
	}
	return all, nil
}

func (q *Question) take(asked map[string]json.RawMessage, parts []part, keys ...string) error {
	for i := range parts {
		if choice, ok := asked[parts[i].name]; ok {
			a, err := parts[i].asked(choice, keys...)
			if err != nil {
				return err
			}
			q.asks = append(q.asks, a)
		}
	}
	return nil
}

func versionOf(data []byte) (int, error) {
	var said map[string]json.RawMessage
	if err := decode(data, &said); err != nil || said == nil {
		return 0, fmt.Errorf("the question is not one JSON object: %w", orNull(err))
	}
	var version *int
	if err := json.Unmarshal(said["version"], &version); err != nil || version == nil {
		return 0, fmt.Errorf("the question gives no version as a number: this program answers version %d", Version)
	}
	return *version, nil
}

func orNull(err error) error {
	if err == nil {
		err = fmt.Errorf("it is null")
	}
	return err
}

func decode(data []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(into); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("something follows it")
	}
	return nil
}

func object(data json.RawMessage, what string, keys ...string) (map[string]json.RawMessage, error) {
	var said map[string]json.RawMessage
	if len(data) == 0 {
		return nil, nil
	}
	if err := decode(data, &said); err != nil || said == nil {
		return nil, fmt.Errorf("%s is not one JSON object: %w", what, orNull(err))
	}
	for name := range said {
		if len(keys) != 0 && !slices.Contains(keys, name) {
			return nil, unknown(what, name, keys)
		}
	}
	return said, nil
}

func unknown(what, name string, names []string) error {
	return fmt.Errorf("%s has no %q: there is %s", what, name, strings.Join(names, ", "))
}

func NoPart(name string, names []string) error {
	if name == "issues" {
		return fmt.Errorf("parts has no %q any more: what holds the factory back is in the part actions, with the kind blocker or limit: there is %s", name, strings.Join(names, ", "))
	}
	return unknown("parts", name, names)
}

func ReadMark(data json.RawMessage) (*Mark, error) {
	said, err := object(data, "after", "event", "hash", "at", "rest")
	if err != nil {
		return nil, err
	}
	if _, ok := said["event"]; !ok {
		return nil, fmt.Errorf("after gives no event: it is the last of an earlier answer")
	}
	m := &Mark{}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("after is not the last of an earlier answer: %w", err)
	}
	return m, nil
}

func (p *part) asked(data json.RawMessage, keys ...string) (a ask, err error) {
	a.part = p
	said, err := object(data, "part "+p.name, keys...)
	if err != nil {
		return a, err
	}
	names := p.names()
	where, err := object(said["where"], "where of "+p.name, names...)
	if err != nil {
		return a, err
	}
	for i, f := range p.fields {
		if value, ok := where[f.name]; ok {
			c, err := f.condition(value)
			if err != nil {
				return a, fmt.Errorf("where of %s: %s %w", p.name, f.name, err)
			}
			if c.field = i; p.stream && c.older != nil {
				return a, fmt.Errorf("where of %s: an event is given when it is recorded, so %s takes no older", p.name, f.name)
			}
			a.where = append(a.where, c)
		}
	}
	list := func(key string) (all []string, err error) {
		if text, ok := said[key]; ok {
			if err := decode(text, &all); err != nil || all == nil {
				return nil, fmt.Errorf("%s of %s is not a list of names of fields", key, p.name)
			}
		}
		return all, nil
	}
	give, err := list("give")
	if err != nil {
		return a, err
	}
	if _, a.chosen = said["give"]; !a.chosen {
		give = names
	}
	a.give = []int{0}
	for _, name := range give {
		path := strings.Split(name, ".")
		i := slices.Index(names, path[0])
		if i < 0 || len(path) > 1 && (path[0] != p.opens || slices.Contains(path, "")) {
			return a, unknown("give of "+p.name, name, names)
		}
		if path[0] == p.opens {
			a.inner = append(a.inner, path[1:])
		}
		if !slices.Contains(a.give, i) {
			a.give = append(a.give, i)
		}
	}
	order, err := list("order")
	if err != nil {
		return a, err
	}
	for _, name := range order {
		name, down := strings.CutPrefix(name, "-")
		i := slices.Index(names, name)
		if i < 0 {
			return a, unknown("order of "+p.name, name, names)
		}
		if k := p.fields[i].kind; k == texts || k == nested || k == made {
			return a, fmt.Errorf("order of %s: %s holds %s, and nothing is put in order by that", p.name, name, k)
		}
		a.order = append(a.order, sorting{i, down})
	}
	for _, n := range []struct {
		key   string
		into  *int
		least int
	}{{"most", &a.most, 1}, {"skip", &a.skip, 0}, {"from", &a.from, 0}} {
		if value, ok := said[n.key]; ok {
			if err := json.Unmarshal(value, n.into); err != nil || *n.into < n.least {
				return a, fmt.Errorf("%s of %s is not a number of %d or more", n.key, p.name, n.least)
			}
		}
	}
	if p.needs != "" && !a.names(p.needs) {
		return a, fmt.Errorf("%s needs where on %s, with the %s that it is read for", p.name, p.needs, p.needs)
	}
	return a, nil
}

func (a ask) names(field string) bool {
	return slices.ContainsFunc(a.where, func(c condition) bool { return a.part.fields[c.field].name == field && c.one != nil })
}

func (f column) condition(data json.RawMessage) (c condition, err error) {
	if f.kind == nested || f.kind == made {
		return c, fmt.Errorf("holds %s, and no row is chosen by that", f.kind)
	}
	switch data = bytes.TrimSpace(data); data[0] {
	case '[':
		var all []json.RawMessage
		if err := json.Unmarshal(data, &all); err != nil {
			return c, err
		}
		c.one = []any{}
		for _, one := range all {
			v, err := f.value(one)
			if err != nil {
				return c, err
			}
			c.one = append(c.one, v)
		}
		return c, nil
	case '{':
		return f.within(data)
	}
	v, err := f.value(data)
	c.one = []any{v}
	return c, err
}

func (f column) within(data json.RawMessage) (c condition, err error) {
	keys := []string{"min", "max"}
	switch f.kind {
	case number:
	case instant:
		keys = append(keys, "older", "newer")
	default:
		return c, fmt.Errorf("is chosen by one value or a list of them, each %s", f.kind)
	}
	said, err := object(data, "it", keys...)
	if err != nil {
		return c, err
	}
	if len(said) == 0 {
		return c, fmt.Errorf("names none of %s", strings.Join(keys, ", "))
	}
	for key, value := range said {
		switch key {
		case "min":
			c.min, err = f.value(value)
		case "max":
			c.max, err = f.value(value)
		default:
			var text string
			var length engine.Duration
			if err = json.Unmarshal(value, &text); err == nil {
				err = length.UnmarshalText([]byte(text))
			}
			if d := time.Duration(length); key == "older" {
				c.older = &d
			} else {
				c.newer = &d
			}
		}
		if err != nil {
			return c, fmt.Errorf("has a wrong %s: %w", key, err)
		}
	}
	return c, nil
}

func (f column) value(data json.RawMessage) (v any, err error) {
	wrong := fmt.Errorf("is chosen by %s, and not by %s", f.kind, data)
	if string(data) == "null" {
		return nil, wrong
	}
	switch f.kind {
	case text, texts:
		v, err = as[string](data)
	case number:
		v, err = as[int64](data)
	case truth:
		v, err = as[bool](data)
	case instant:
		v, err = as[time.Time](data)
	}
	if err != nil {
		return nil, wrong
	}
	return v, nil
}

func as[T any](data []byte) (v T, err error) { return v, json.Unmarshal(data, &v) }

func (c condition) fits(v any, at time.Time) bool {
	if c.one != nil {
		if all, list := v.([]string); list {
			return slices.ContainsFunc(c.one, func(one any) bool { return slices.Contains(all, one.(string)) })
		}
		return slices.ContainsFunc(c.one, func(one any) bool { return compare(one, v) == 0 })
	}
	since, timed := v.(time.Time)
	switch {
	case timed && since.IsZero():
		return false
	case c.min != nil && compare(v, c.min) < 0, c.max != nil && compare(v, c.max) > 0:
		return false
	case c.older != nil && at.Sub(since) < *c.older, c.newer != nil && at.Sub(since) >= *c.newer:
		return false
	}
	return true
}

func (c condition) turns(v any, at time.Time) (next time.Time) {
	since, _ := v.(time.Time)
	if since.IsZero() {
		return next
	}
	for _, d := range []*time.Duration{c.older, c.newer} {
		if d != nil {
			next = sooner(next, since.Add(*d), at)
		}
	}
	return next
}

func sooner(next, other, after time.Time) time.Time {
	if other.After(after) && (next.IsZero() || other.Before(next)) {
		return other
	}
	return next
}

type told struct {
	id   any
	text string
	row  row
}

type Telling struct {
	question *Question
	told     map[string]map[any]string
	last     Mark
	turn     time.Time
	restTurn time.Time
}

func (q *Question) Tell() *Telling { return &Telling{question: q, told: map[string]map[any]string{}} }

func (q *Question) AsksRest() bool {
	return slices.ContainsFunc(q.asks, func(a ask) bool { return a.part.rest })
}

func (t *Telling) Last() Mark { return t.last }

func (t *Telling) Turn() time.Time { return t.turn }

func (t *Telling) RestTurn() time.Time { return t.restTurn }

func (t *Telling) At(f *Facts) Line {
	t.last.Event, t.last.Hash, t.last.At = f.Event, f.Hash, f.At.UTC()
	return Line{Version: Version, Last: t.last}
}

func (t *Telling) Stands(f *Facts) (map[string]Given, error) {
	t.turn, t.restTurn = time.Time{}, time.Time{}
	given, all := map[string]Given{}, []told{}
	for _, a := range t.question.asks {
		if a.part.stream {
			continue
		}
		rows, err := t.rows(a, f, true)
		if err != nil {
			return nil, err
		}
		if given[a.part.name] = whole(rows); a.part.rest {
			all = append(all, rows...)
		}
	}
	t.digests(all)
	return given, nil
}

func (t *Telling) Whole(f *Facts, anew bool, out io.Writer) error {
	given, err := t.Stands(f)
	if err != nil {
		return err
	}
	line := t.At(f)
	line.Anew = anew
	head, err := line.JSON()
	if err != nil {
		return err
	}
	before := string(bytes.TrimSuffix(head, []byte("}\n"))) + `,"parts":{`
	asks := slices.SortedFunc(slices.Values(t.question.asks), func(a, b ask) int { return strings.Compare(a.part.name, b.part.name) })
	for _, a := range asks {
		if _, err := fmt.Fprintf(out, "%s%q:", before, a.part.name); err != nil {
			return err
		}
		if before = ","; a.part.stream {
			err = a.streams(f, out)
		} else {
			err = writes(out, given[a.part.name])
		}
		if err != nil {
			return err
		}
	}
	_, err = io.WriteString(out, "}}\n")
	return err
}

func writes(out io.Writer, g Given) error {
	text, err := encoded(g)
	if err == nil {
		_, err = out.Write(bytes.TrimSpace(text))
	}
	return err
}

func (a ask) streams(f *Facts, out io.Writer) error {
	if _, err := io.WriteString(out, `{"whole":true,"rows":[`); err != nil {
		return err
	}
	given, before := 0, ""
	write := func(r row) (more bool, err error) {
		text, err := a.text(r)
		if err == nil {
			_, err = io.WriteString(out, before+text)
		}
		given, before = given+1, ","
		return a.most == 0 || given < a.most, err
	}
	var err error
	if a.byID() {
		err = a.fitting(f, write)
	} else {
		err = a.sorted(f, write)
	}
	if err == nil {
		_, err = io.WriteString(out, "]}")
	}
	return err
}

func (a ask) fitting(f *Facts, see func(row) (more bool, err error)) (err error) {
	failed := a.part.each(f, looking{a, true, func(of any) bool {
		r, more := row{a.part, of}, true
		if fits, _ := a.fits(f, r); fits {
			more, err = see(r)
		}
		return more && err == nil
	}})
	return cmp.Or(err, failed)
}

func (a ask) sorted(f *Facts, see func(row) (more bool, err error)) error {
	var down []bool
	for _, by := range a.order {
		down = append(down, by.down)
	}
	return f.Sorted(down, func(add func(id int64, by []any) error) error {
		return a.fitting(f, func(r row) (bool, error) { return true, add(r.value(0).(int64), a.by(r)) })
	}, func(id int64) (more bool, err error) {
		found := false
		one := ask{part: a.part, where: []condition{{one: []any{id}}}}
		err = one.fitting(f, func(r row) (bool, error) {
			found = true
			more, err = see(r)
			return false, err
		})
		if err == nil && !found {
			err = fmt.Errorf("entry %d of the ledger was there, and is gone", id)
		}
		return more, err
	})
}

func (t *Telling) From(f *Facts, rest string) error {
	t.turn, t.restTurn = time.Time{}, time.Time{}
	for _, a := range t.question.asks {
		if !a.part.rest && !a.part.stream {
			if _, err := t.rows(a, f, true); err != nil {
				return err
			}
		}
	}
	t.last.Rest = rest
	t.At(f)
	return nil
}

func (t *Telling) Changes(f *Facts) (Line, bool, error) {
	t.turn = time.Time{}
	return t.changes(f, false)
}

func (t *Telling) Rest(f *Facts) (Line, bool, error) {
	if !t.question.AsksRest() {
		return Line{}, false, nil
	}
	t.restTurn = time.Time{}
	if t.knowsRest() {
		return t.changes(f, true)
	}
	given, all, was := map[string]Given{}, []told{}, t.last.Rest
	for _, a := range t.question.asks {
		if a.part.rest {
			rows, err := t.rows(a, f, true)
			if err != nil {
				return Line{}, false, err
			}
			all, given[a.part.name] = append(all, rows...), whole(rows)
		}
	}
	if t.digests(all); t.last.Rest == was {
		return Line{}, false, nil
	}
	line := t.At(f)
	line.Parts = given
	return line, true, nil
}

func (t *Telling) knowsRest() bool {
	return !slices.ContainsFunc(t.question.asks, func(a ask) bool { return a.part.rest && t.told[a.part.name] == nil })
}

func (t *Telling) changes(f *Facts, rest bool) (Line, bool, error) {
	given, all := map[string]Given{}, []told{}
	for _, a := range t.question.asks {
		if a.part.rest != rest {
			continue
		}
		was := t.told[a.part.name]
		rows, err := t.rows(a, f, false)
		if err != nil {
			return Line{}, false, err
		}
		g := Given{Rows: []json.RawMessage{}}
		now := t.told[a.part.name]
		for _, r := range rows {
			if before, known := was[r.id]; !known || before != r.text {
				g.Rows = append(g.Rows, json.RawMessage(r.text))
			}
		}
		for id := range was {
			if _, still := now[id]; !still {
				g.Gone = append(g.Gone, id)
			}
		}
		slices.SortFunc(g.Gone, compare)
		if all = append(all, rows...); len(g.Rows)+len(g.Gone) != 0 {
			given[a.part.name] = g
		}
	}
	if rest {
		t.digests(all)
	}
	if len(given) == 0 {
		return Line{}, false, nil
	}
	line := t.At(f)
	line.Parts = given
	return line, true, nil
}

func whole(rows []told) Given {
	g := Given{Whole: true, Rows: []json.RawMessage{}}
	for _, r := range rows {
		g.Rows = append(g.Rows, json.RawMessage(r.text))
	}
	return g
}

func (t *Telling) digests(rows []told) {
	if !t.question.AsksRest() {
		return
	}
	sum := sha256.New()
	texts := []string{}
	for _, r := range rows {
		texts = append(texts, r.text)
	}
	slices.Sort(texts)
	for _, text := range texts {
		fmt.Fprintln(sum, text)
	}
	t.last.Rest = hex.EncodeToString(sum.Sum(nil)[:8])
}

func (a ask) fits(f *Facts, r row) (fits bool, next time.Time) {
	for _, c := range a.where {
		if !c.moves() && !c.fits(r.value(c.field), f.At) {
			return false, next
		}
	}
	fits = true
	for _, c := range a.where {
		if c.moves() {
			next = sooner(next, c.turns(r.value(c.field), f.At), f.At)
			fits = fits && c.fits(r.value(c.field), f.At)
		}
	}
	return fits, next
}

func (a ask) by(r row) (values []any) {
	for _, by := range a.order {
		values = append(values, r.value(by.field))
	}
	return values
}

func (t *Telling) rows(a ask, f *Facts, whole bool) (given []told, err error) {
	turn := &t.turn
	if a.part.rest {
		turn = &t.restTurn
		if err := f.Reads(""); err != nil {
			return nil, err
		}
	}
	type chosen struct {
		row row
		by  []any
	}
	var fit []chosen
	see := func(of any) bool {
		r := row{a.part, of}
		fits, next := a.fits(f, r)
		if !a.part.stream {
			*turn = sooner(*turn, next, f.At)
		}
		if fits {
			fit = append(fit, chosen{r, a.by(r)})
		}
		return !a.part.stream || !whole || a.most == 0 || !a.byID() || len(fit) < a.most
	}
	if err := a.part.each(f, looking{a, whole, see}); err != nil {
		return nil, err
	}
	slices.SortStableFunc(fit, func(x, y chosen) int {
		for i, by := range a.order {
			if c := compare(x.by[i], y.by[i]); c != 0 {
				if by.down {
					return -c
				}
				return c
			}
		}
		return 0
	})
	if a.most != 0 && len(fit) > a.most && (whole || !a.part.stream) {
		fit = fit[:a.most]
	}
	known := map[any]string{}
	for _, c := range fit {
		text, err := a.text(c.row)
		if err != nil {
			return nil, err
		}
		one := told{c.row.value(0), text, c.row}
		given = append(given, one)
		known[one.id] = one.text
	}
	if !a.part.stream {
		t.told[a.part.name] = known
	}
	return given, nil
}

func (a ask) byID() bool { return len(a.order) == 0 || a.order[0].field == 0 }

func (a ask) newest() bool { return len(a.order) != 0 && a.order[0].field == 0 && a.order[0].down }

func (a ask) text(r row) (string, error) {
	var text bytes.Buffer
	text.WriteByte('{')
	for i, field := range a.give {
		if i != 0 {
			text.WriteByte(',')
		}
		name, v := a.part.fields[field].name, r.plain(field)
		if name == a.part.opens && !namesWhole(a.inner) {
			v = within(v, a.inner)
		}
		value, err := encoded(v)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&text, "%q:%s", name, bytes.TrimSpace(value))
	}
	text.WriteByte('}')
	return text.String(), nil
}

func namesWhole(paths [][]string) bool {
	return slices.ContainsFunc(paths, func(path []string) bool { return len(path) == 0 })
}

func within(v any, paths [][]string) map[string]any {
	var all map[string]json.RawMessage
	if text, ok := v.(json.RawMessage); !ok || json.Unmarshal(text, &all) != nil {
		return map[string]any{}
	}
	below, some := map[string][][]string{}, map[string]any{}
	for _, path := range paths {
		below[path[0]] = append(below[path[0]], path[1:])
	}
	for name, paths := range below {
		value, has := all[name]
		if !has {
			continue
		}
		if namesWhole(paths) {
			some[name] = value
		} else if inner := within(value, paths); len(inner) != 0 {
			some[name] = inner
		}
	}
	return some
}

func (r row) plain(field int) any {
	v := r.value(field)
	switch at := v.(type) {
	case time.Time:
		if at.IsZero() {
			return nil
		}
		return at.UTC()
	case []string:
		if at == nil {
			return []string{}
		}
	}
	return v
}
