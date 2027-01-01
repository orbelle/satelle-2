package whole

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var unread = reflect.TypeFor[json.RawMessage]()

var errText = errors.New("the kept text is damaged")

type Elsewhere struct {
	Of   reflect.Type
	Name func(v any) (name string, there bool)
	Find func(name string, into any) error
}

func (e *Elsewhere) holds(t reflect.Type) bool { return e != nil && e.Of == t }

func WriteText(v any, held *Elsewhere) ([]byte, error) {
	from := reflect.New(reflect.TypeOf(v)).Elem()
	from.Set(reflect.ValueOf(v))
	return (&texts{held}).write(nil, from)
}

func ReadText[T ~string | ~[]byte](data T, into any, held *Elsewhere) error {
	r := &textReader{data: string(data), texts: texts{held}}
	if err := r.read(reflect.ValueOf(into).Elem()); err != nil {
		return err
	}
	if r.peek() != 0 {
		return errText
	}
	return nil
}

func Parts(data []byte) (parts map[string]json.RawMessage, err error) {
	r := &textReader{data: string(data)}
	parts = map[string]json.RawMessage{}
	err = r.list('{', '}', func() error {
		name, err := r.text()
		if err != nil {
			return err
		}
		if err := r.takes(':'); err != nil {
			return err
		}
		said, err := r.raw()
		parts[name] = data[r.at-len(said) : r.at : r.at]
		return err
	})
	if err != nil || r.peek() != 0 {
		return nil, errText
	}
	return parts, nil
}

func Changes(was, now []byte) (changed map[string]json.RawMessage, err error) {
	var before map[string]json.RawMessage
	if len(was) != 0 {
		if err := json.Unmarshal(was, &before); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(now, &changed); err != nil {
		return nil, err
	}
	for name := range before {
		if _, stays := changed[name]; !stays {
			changed[name] = json.RawMessage("null")
		}
	}
	maps.DeleteFunc(changed, func(name string, value json.RawMessage) bool { return bytes.Equal(before[name], value) })
	return changed, nil
}

type texts struct{ held *Elsewhere }

func quoted(to []byte, s string) []byte {
	text, _ := json.Marshal(strings.ReplaceAll(s, "\x00", ""))
	return append(to, text...)
}

func (w *texts) write(to []byte, v reflect.Value) ([]byte, error) {
	if v.Type() == moment {
		return quoted(to, v.Interface().(time.Time).Format(time.RFC3339Nano)), nil
	}
	if v.Type() == unread && v.Len() != 0 {
		return append(to, v.Bytes()...), nil
	}
	if w.held.holds(v.Type()) {
		if name, there := w.held.Name(v.Interface()); there {
			return quoted(to, name), nil
		}
	}
	var err error
	switch v.Kind() {
	case reflect.Bool:
		return strconv.AppendBool(to, v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.AppendInt(to, v.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.AppendUint(to, v.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		if math.IsInf(v.Float(), 0) || math.IsNaN(v.Float()) {
			return nil, fmt.Errorf("%v is no number that a text can hold", v.Float())
		}
		return strconv.AppendFloat(to, v.Float(), 'g', -1, 64), nil
	case reflect.String:
		return quoted(to, v.String()), nil
	case reflect.Pointer:
		if v.IsNil() {
			return append(to, "null"...), nil
		}
		return w.write(to, v.Elem())
	case reflect.Struct:
		to = append(to, '{')
		first := true
		for i := range v.NumField() {
			f := field(v, i)
			if f.IsZero() || f.Type() == moment && f.Interface().(time.Time).IsZero() {
				continue
			}
			if !first {
				to = append(to, ',')
			}
			first = false
			to = append(quoted(to, v.Type().Field(i).Name), ':')
			if to, err = w.write(to, f); err != nil {
				return nil, err
			}
		}
		return append(to, '}'), nil
	case reflect.Slice:
		if v.IsNil() {
			return append(to, "null"...), nil
		}
		to = append(to, '[')
		for i := range v.Len() {
			if i != 0 {
				to = append(to, ',')
			}
			if to, err = w.write(to, v.Index(i)); err != nil {
				return nil, err
			}
		}
		return append(to, ']'), nil
	case reflect.Map:
		return w.entries(to, v)
	}
	return nil, fmt.Errorf("a %s cannot be kept", v.Type())
}

func (w *texts) entries(to []byte, v reflect.Value) ([]byte, error) {
	if v.IsNil() {
		return append(to, "null"...), nil
	}
	named := v.Type().Key().Kind() == reflect.String
	open, between, end := "[", ",", "]"
	if named {
		open, between, end = "{", ":", "}"
	}
	var all [][]byte
	for entries := v.MapRange(); entries.Next(); {
		var entry []byte
		if !named {
			entry = append(entry, '[')
		}
		for i, part := range []reflect.Value{entries.Key(), entries.Value()} {
			if i != 0 {
				entry = append(entry, between...)
			}
			at := reflect.New(part.Type()).Elem()
			at.Set(part)
			var err error
			if entry, err = w.write(entry, at); err != nil {
				return nil, err
			}
		}
		if !named {
			entry = append(entry, ']')
		}
		all = append(all, entry)
	}
	slices.SortFunc(all, bytes.Compare)
	return append(append(append(to, open...), bytes.Join(all, []byte(","))...), end...), nil
}

var fieldsOf sync.Map

func fieldsByName(t reflect.Type) map[string]int {
	if known, there := fieldsOf.Load(t); there {
		return known.(map[string]int)
	}
	names := map[string]int{}
	for i := range t.NumField() {
		names[t.Field(i).Name] = i
	}
	fieldsOf.Store(t, names)
	return names
}

type textReader struct {
	texts
	data string
	at   int
}

func (r *textReader) peek() byte {
	for ; r.at < len(r.data); r.at++ {
		if c := r.data[r.at]; c != ' ' && c != '\n' && c != '\t' && c != '\r' {
			return c
		}
	}
	return 0
}

func (r *textReader) takes(c byte) error {
	if r.peek() != c {
		return errText
	}
	r.at++
	return nil
}

func (r *textReader) list(open, end byte, each func() error) error {
	if err := r.takes(open); err != nil {
		return err
	}
	if r.peek() == end {
		r.at++
		return nil
	}
	for {
		if err := each(); err != nil {
			return err
		}
		if r.peek() == end {
			r.at++
			return nil
		}
		if err := r.takes(','); err != nil {
			return err
		}
	}
}

func (r *textReader) quoted() (string, error) {
	if err := r.takes('"'); err != nil {
		return "", err
	}
	for from := r.at; ; r.at++ {
		end := strings.IndexByte(r.data[r.at:], '"')
		if end < 0 {
			return "", errText
		}
		r.at += end
		slashes := 0
		for r.at-slashes > from && r.data[r.at-slashes-1] == '\\' {
			slashes++
		}
		if slashes%2 == 0 {
			r.at++
			return r.data[from : r.at-1], nil
		}
	}
}

func (r *textReader) text() (string, error) {
	raw, err := r.quoted()
	if err != nil {
		return "", err
	}
	if said, plain := unescaped(raw); plain {
		return said, nil
	}
	var said string
	err = json.Unmarshal([]byte(r.data[r.at-len(raw)-2:r.at]), &said)
	return said, err
}

var escapes = map[byte]byte{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

func unescaped(raw string) (said string, plain bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	if strings.IndexByte(raw, '\\') < 0 {
		return raw, true
	}
	var text strings.Builder
	text.Grow(len(raw))
	for {
		at := strings.IndexByte(raw, '\\')
		if at < 0 {
			text.WriteString(raw)
			return text.String(), true
		}
		means, there := escapes[raw[at+1]]
		if !there {
			return "", false
		}
		text.WriteString(raw[:at])
		text.WriteByte(means)
		raw = raw[at+2:]
	}
}

func (r *textReader) word() string {
	r.peek()
	from := r.at
	for r.at < len(r.data) && !strings.ContainsRune(" \n\t\r,:]}", rune(r.data[r.at])) {
		r.at++
	}
	return r.data[from:r.at]
}

func (r *textReader) past() error {
	switch r.peek() {
	case '{':
		return r.list('{', '}', func() error {
			if _, err := r.quoted(); err != nil {
				return err
			}
			if err := r.takes(':'); err != nil {
				return err
			}
			return r.past()
		})
	case '[':
		return r.list('[', ']', r.past)
	case '"':
		_, err := r.quoted()
		return err
	case 0:
		return errText
	}
	r.word()
	return nil
}

func (r *textReader) raw() (string, error) {
	r.peek()
	from := r.at
	err := r.past()
	return r.data[from:r.at], err
}

func (r *textReader) read(v reflect.Value) error {
	if v.Type() == unread {
		said, err := r.raw()
		v.SetBytes([]byte(said))
		return err
	}
	first := r.peek()
	if first == 'n' {
		r.word()
		v.SetZero()
		return nil
	}
	if v.Type() == moment {
		said, err := r.text()
		if err != nil {
			return err
		}
		at, err := time.Parse(time.RFC3339Nano, said)
		v.Set(reflect.ValueOf(at))
		return err
	}
	if first == '"' && r.held.holds(v.Type()) {
		name, err := r.text()
		if err != nil {
			return err
		}
		return r.held.Find(name, v.Addr().Interface())
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		return r.read(v.Elem())
	case reflect.String:
		said, err := r.text()
		v.SetString(said)
		return err
	case reflect.Struct:
		known := fieldsByName(v.Type())
		return r.list('{', '}', func() error {
			name, err := r.quoted()
			if err != nil {
				return err
			}
			if err := r.takes(':'); err != nil {
				return err
			}
			if i, there := known[name]; there {
				return r.read(field(v, i))
			}
			return r.past()
		})
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		return r.list('[', ']', func() error {
			n := v.Len()
			v.Grow(1)
			v.SetLen(n + 1)
			return r.read(v.Index(n))
		})
	case reflect.Map:
		return r.entries(v)
	}
	return number(v, r.word())
}

func (r *textReader) entries(v reflect.Value) error {
	v.Set(reflect.MakeMap(v.Type()))
	puts := func(between byte) error {
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		if err := r.read(key); err != nil {
			return err
		}
		if err := r.takes(between); err != nil {
			return err
		}
		if err := r.read(value); err != nil {
			return err
		}
		v.SetMapIndex(key, value)
		return nil
	}
	if v.Type().Key().Kind() == reflect.String {
		return r.list('{', '}', func() error { return puts(':') })
	}
	return r.list('[', ']', func() error {
		if err := r.takes('['); err != nil {
			return err
		}
		if err := puts(','); err != nil {
			return err
		}
		return r.takes(']')
	})
}

func number(v reflect.Value, said string) (err error) {
	switch v.Kind() {
	case reflect.Bool:
		var yes bool
		yes, err = strconv.ParseBool(said)
		v.SetBool(yes)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var n int64
		n, err = strconv.ParseInt(said, 10, v.Type().Bits())
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		var n uint64
		n, err = strconv.ParseUint(said, 10, v.Type().Bits())
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		var n float64
		n, err = strconv.ParseFloat(said, 64)
		v.SetFloat(n)
	default:
		err = fmt.Errorf("a %s cannot be read", v.Type())
	}
	return err
}
