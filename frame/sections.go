package frame

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

type Section struct {
	Name  string
	Build func(s *factory.State, set Settings) any
}

var sections []Section

func RegisterSection(sec Section) bool {
	if sec.Name == "" || sec.Build == nil {
		panic("frame: a section is registered with a name and a Build")
	}
	if slices.Contains(frameKeys(), sec.Name) || slices.ContainsFunc(sections, func(o Section) bool { return o.Name == sec.Name }) {
		panic(fmt.Sprintf("frame: section %s is already a key of the frame", sec.Name))
	}
	sections = append(sections, sec)
	slices.SortFunc(sections, func(a, b Section) int { return cmp.Compare(a.Name, b.Name) })
	return true
}

func frameKeys() []string {
	t := reflect.TypeFor[Frame]()
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

func buildSections(s *factory.State, set Settings) map[string]any {
	var out map[string]any
	for _, sec := range sections {
		v := sec.Build(s, set)
		if empty(v) {
			continue
		}
		if out == nil {
			out = map[string]any{}
		}
		out[sec.Name] = v
	}
	return out
}

func empty(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Interface:
		return r.IsNil()
	case reflect.Map, reflect.Slice:
		return r.Len() == 0
	}
	return false
}

func (f Frame) Section(name string) (any, bool) {
	v, ok := f.Sections[name]
	return v, ok
}

func (f Frame) MarshalJSON() ([]byte, error) {
	type plain Frame
	data, err := marshalRaw(plain(f))
	if err != nil || len(f.Sections) == 0 {
		return data, err
	}
	var b bytes.Buffer
	b.Write(bytes.TrimSuffix(data, []byte("}")))
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for name := range f.Sections {
			if !yield(name) {
				return
			}
		}
	}) {
		value, err := marshalRaw(f.Sections[name])
		if err != nil {
			return nil, fmt.Errorf("frame section %s: %w", name, err)
		}
		key, _ := marshalRaw(name)
		b.WriteByte(',')
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func marshalRaw(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
