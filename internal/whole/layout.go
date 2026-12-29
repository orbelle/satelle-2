package whole

import (
	"reflect"
	"sync"
)

type Layout struct {
	Types map[string]Shape

	mu   sync.Mutex
	ways map[pair]*way
}

type Shape struct {
	Kind   string
	Fields []Field `json:",omitempty"`
	Key    string  `json:",omitempty"`
	Elem   string  `json:",omitempty"`
}

type Field struct{ Name, Type string }

type pair struct {
	name string
	into reflect.Type
}

type way struct {
	kind      string
	set       bool
	fields    []step
	key, elem *way
}

type step struct {
	at int
	*way
}

const instant = "time"

func kindOf(t reflect.Type) string {
	if t == moment {
		return instant
	}
	return t.Kind().String()
}

func LayoutOf(values ...any) *Layout {
	l := &Layout{Types: map[string]Shape{}}
	for _, v := range values {
		l.adds(reflect.TypeOf(v))
	}
	return l
}

func (l *Layout) adds(t reflect.Type) string {
	name := t.String()
	if _, there := l.Types[name]; there {
		return name
	}
	s := Shape{Kind: kindOf(t)}
	l.Types[name] = s
	switch s.Kind {
	case "map":
		s.Key, s.Elem = l.adds(t.Key()), l.adds(t.Elem())
	case "ptr", "slice":
		s.Elem = l.adds(t.Elem())
	case "struct":
		for i := range t.NumField() {
			s.Fields = append(s.Fields, Field{t.Field(i).Name, l.adds(t.Field(i).Type)})
		}
	}
	l.Types[name] = s
	return name
}

func (l *Layout) Read(data []byte, into any) error {
	if l == nil {
		return Read(data, into)
	}
	v := reflect.ValueOf(into).Elem()
	l.mu.Lock()
	if l.ways == nil {
		l.ways = map[pair]*way{}
	}
	w := l.way(v.Type().String(), v.Type())
	l.mu.Unlock()
	return sound(data, func(r *reader) error { return w.read(r, v) })
}

func (l *Layout) fits(name string, t reflect.Type) bool {
	s := l.Types[name]
	if t == nil || s.Kind != kindOf(t) {
		return false
	}
	switch s.Kind {
	case "map":
		return l.fits(s.Key, t.Key()) && l.fits(s.Elem, t.Elem())
	case "ptr", "slice":
		return l.fits(s.Elem, t.Elem())
	}
	return true
}

func (l *Layout) way(name string, t reflect.Type) *way {
	if !l.fits(name, t) {
		t = nil
	}
	if w := l.ways[pair{name, t}]; w != nil {
		return w
	}
	s := l.Types[name]
	w := &way{kind: s.Kind, set: t != nil}
	l.ways[pair{name, t}] = w
	var key, elem reflect.Type
	switch s.Kind {
	case "map":
		if w.set {
			key, elem = t.Key(), t.Elem()
		}
		w.key, w.elem = l.way(s.Key, key), l.way(s.Elem, elem)
	case "ptr", "slice":
		if w.set {
			elem = t.Elem()
		}
		w.elem = l.way(s.Elem, elem)
	case "struct":
		for _, f := range s.Fields {
			at, of := 0, reflect.Type(nil)
			if w.set {
				if now, there := t.FieldByName(f.Name); there && len(now.Index) == 1 {
					at, of = now.Index[0], now.Type
				}
			}
			w.fields = append(w.fields, step{at, l.way(f.Type, of)})
		}
	}
	return w
}

func (w *way) read(r *reader, v reflect.Value) error {
	switch w.kind {
	case "ptr":
		is, err := r.take(1)
		if err != nil || is[0] == 0 {
			return err
		}
		if w.set {
			v.Set(reflect.New(v.Type().Elem()))
			v = v.Elem()
		}
		return w.elem.read(r, v)
	case "struct":
		for _, f := range w.fields {
			of := reflect.Value{}
			if f.set {
				of = field(v, f.at)
			}
			if err := f.read(r, of); err != nil {
				return err
			}
		}
		return nil
	case "slice", "map":
		n, err := r.number()
		if err != nil || n == 0 {
			return err
		}
		if n--; n > uint64(len(r.data)) {
			return ErrDamaged
		}
		if w.kind == "map" {
			return w.entries(r, v, n)
		}
		if w.set {
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		}
		for i := range int(n) {
			of := reflect.Value{}
			if w.set {
				v.Set(reflect.Append(v, reflect.Zero(v.Type().Elem())))
				of = v.Index(i)
			}
			if err := w.elem.read(r, of); err != nil {
				return err
			}
		}
		return nil
	}
	if w.set {
		return r.read(v)
	}
	return r.past(w.kind)
}

func (w *way) entries(r *reader, v reflect.Value, n uint64) error {
	if w.set {
		v.Set(reflect.MakeMap(v.Type()))
	}
	for range n {
		var key, value reflect.Value
		if w.set {
			key, value = reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		}
		if err := w.key.read(r, key); err != nil {
			return err
		}
		if err := w.elem.read(r, value); err != nil {
			return err
		}
		if w.set {
			v.SetMapIndex(key, value)
		}
	}
	return nil
}

func (r *reader) past(kind string) (err error) {
	switch kind {
	case "bool":
		_, err = r.take(1)
	case "float32", "float64":
		_, err = r.take(8)
	case "string", instant:
		_, err = r.text()
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64":
		_, err = r.number()
	default:
		err = ErrDamaged
	}
	return err
}
