package factory

import (
	"encoding"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type streamedMember struct {
	name  string
	key   []byte
	field int
	value json.RawMessage
}

var (
	jsonMarshaler = reflect.TypeFor[json.Marshaler]()
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
)

func (s *State) WriteJSON(w io.Writer) error {
	v := reflect.ValueOf((*stateFields)(s)).Elem()
	t := v.Type()
	var here unknownMembers
	below := map[string]unknownMembers{}
	for _, m := range s.unknown {
		if len(m.path) == 0 {
			here = append(here, m)
		} else {
			below[m.path[0]] = append(below[m.path[0]], m)
		}
	}
	var ms []streamedMember
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, omit := jsonField(f)
		if name == "" || omit && emptyJSON(v.Field(i)) {
			continue
		}
		key, err := json.Marshal(name)
		if err != nil {
			return err
		}
		ms = append(ms, streamedMember{name: name, key: key, field: i})
	}
	for _, m := range here {
		if slices.ContainsFunc(ms, func(x streamedMember) bool { return strings.EqualFold(x.name, m.name) }) {
			continue
		}
		at := 0
		for _, p := range slices.Backward(m.prior) {
			if i := slices.IndexFunc(ms, func(x streamedMember) bool { return x.name == p }); i >= 0 {
				at = i + 1
				break
			}
		}
		ms = slices.Insert(ms, at, streamedMember{name: m.name, key: m.key, field: -1, value: m.value})
	}
	if _, err := io.WriteString(w, "{"); err != nil {
		return err
	}
	for i, m := range ms {
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if _, err := w.Write(m.key); err != nil {
			return err
		}
		if _, err := io.WriteString(w, ":"); err != nil {
			return err
		}
		var err error
		if m.field < 0 {
			_, err = w.Write(m.value)
		} else {
			err = writeValue(w, v.Field(m.field), below[m.name])
		}
		if err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "}")
	return err
}

func jsonField(f reflect.StructField) (string, bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false
	}
	name, opts, _ := strings.Cut(tag, ",")
	if name == "" {
		name = f.Name
	}
	return name, slices.Contains(strings.Split(opts, ","), "omitempty")
}

func emptyJSON(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

func marshalsItself(t reflect.Type) bool {
	return t.Implements(jsonMarshaler) || reflect.PointerTo(t).Implements(jsonMarshaler) || t.Implements(textMarshaler) || reflect.PointerTo(t).Implements(textMarshaler)
}

func writeValue(w io.Writer, v reflect.Value, u unknownMembers) error {
	t := v.Type()
	switch {
	case marshalsItself(t):
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String && !marshalsItself(t.Key()):
		return writeMap(w, v, u)
	case t.Kind() == reflect.Slice && t.Elem().Kind() != reflect.Uint8:
		return writeSlice(w, v, u)
	}
	return writeWhole(w, v.Interface(), 1, u)
}

func writeWhole(w io.Writer, v any, depth int, u unknownMembers) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(u) > 0 {
		if b, err = spliceAt(depth, b, u); err != nil {
			return err
		}
	}
	_, err = w.Write(b)
	return err
}

func under(u unknownMembers, at string) unknownMembers {
	var out unknownMembers
	for _, m := range u {
		if len(m.path) > 1 && m.path[1] == at {
			out = append(out, m)
		}
	}
	return out
}

func writeMap(w io.Writer, v reflect.Value, u unknownMembers) error {
	if v.IsNil() {
		_, err := io.WriteString(w, "null")
		return err
	}
	keys := make([]string, 0, v.Len())
	for _, k := range v.MapKeys() {
		keys = append(keys, k.String())
	}
	slices.Sort(keys)
	if _, err := io.WriteString(w, "{"); err != nil {
		return err
	}
	for i, k := range keys {
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		key, err := json.Marshal(k)
		if err != nil {
			return err
		}
		if _, err := w.Write(key); err != nil {
			return err
		}
		if _, err := io.WriteString(w, ":"); err != nil {
			return err
		}
		if err := writeWhole(w, v.MapIndex(reflect.ValueOf(k).Convert(v.Type().Key())).Interface(), 2, under(u, k)); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "}")
	return err
}

func writeSlice(w io.Writer, v reflect.Value, u unknownMembers) error {
	if v.IsNil() {
		_, err := io.WriteString(w, "null")
		return err
	}
	if _, err := io.WriteString(w, "["); err != nil {
		return err
	}
	for i := range v.Len() {
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if err := writeWhole(w, v.Index(i).Interface(), 2, under(u, strconv.Itoa(i))); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "]")
	return err
}
