package whole

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
	"unsafe"
)

var ErrDamaged = errors.New("the kept value is damaged")

var moment = reflect.TypeFor[time.Time]()

func Write(v any) ([]byte, error) {
	from := reflect.New(reflect.TypeOf(v)).Elem()
	from.Set(reflect.ValueOf(v))
	data, err := write(make([]byte, crc32.Size), from)
	if err != nil {
		return nil, err
	}
	binary.LittleEndian.PutUint32(data, crc32.ChecksumIEEE(data[crc32.Size:]))
	return data, nil
}

func Read(data []byte, into any) error {
	return sound(data, func(r *reader) error { return r.read(reflect.ValueOf(into).Elem()) })
}

func Sound(data []byte) bool {
	return len(data) >= crc32.Size && binary.LittleEndian.Uint32(data) == crc32.ChecksumIEEE(data[crc32.Size:])
}

func sound(data []byte, read func(*reader) error) error {
	if !Sound(data) {
		return ErrDamaged
	}
	r := &reader{data[crc32.Size:]}
	if err := read(r); err != nil {
		return err
	}
	if len(r.data) != 0 {
		return ErrDamaged
	}
	return nil
}

func field(v reflect.Value, i int) reflect.Value {
	f := v.Field(i)
	return reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
}

func write(to []byte, v reflect.Value) ([]byte, error) {
	if v.Type() == moment {
		text, err := v.Interface().(time.Time).MarshalBinary()
		return append(binary.AppendUvarint(to, uint64(len(text))), text...), err
	}
	var err error
	switch v.Kind() {
	case reflect.Bool:
		if v.Bool() {
			return append(to, 1), nil
		}
		return append(to, 0), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return binary.AppendVarint(to, v.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return binary.AppendUvarint(to, v.Uint()), nil
	case reflect.Float32, reflect.Float64:
		return binary.LittleEndian.AppendUint64(to, math.Float64bits(v.Float())), nil
	case reflect.String:
		return append(binary.AppendUvarint(to, uint64(v.Len())), v.String()...), nil
	case reflect.Pointer:
		if v.IsNil() {
			return append(to, 0), nil
		}
		return write(append(to, 1), v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if to, err = write(to, field(v, i)); err != nil {
				return nil, err
			}
		}
		return to, nil
	case reflect.Slice:
		if v.IsNil() {
			return append(to, 0), nil
		}
		to = binary.AppendUvarint(to, uint64(v.Len())+1)
		for i := range v.Len() {
			if to, err = write(to, v.Index(i)); err != nil {
				return nil, err
			}
		}
		return to, nil
	case reflect.Map:
		if v.IsNil() {
			return append(to, 0), nil
		}
		to = binary.AppendUvarint(to, uint64(v.Len())+1)
		entries := make([][]byte, 0, v.Len())
		for all := v.MapRange(); all.Next(); {
			var entry []byte
			for _, part := range []reflect.Value{all.Key(), all.Value()} {
				at := reflect.New(part.Type()).Elem()
				at.Set(part)
				if entry, err = write(entry, at); err != nil {
					return nil, err
				}
			}
			entries = append(entries, entry)
		}
		slices.SortFunc(entries, bytes.Compare)
		for _, entry := range entries {
			to = append(to, entry...)
		}
		return to, nil
	}
	return nil, fmt.Errorf("a %s cannot be kept", v.Type())
}

func Form(v any) string {
	var form strings.Builder
	forms(&form, reflect.TypeOf(v), map[reflect.Type]bool{})
	return form.String()
}

func forms(to *strings.Builder, t reflect.Type, seen map[reflect.Type]bool) {
	fmt.Fprintf(to, "%s %s;", t, t.Kind())
	if seen[t] || t == moment {
		return
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Map:
		forms(to, t.Key(), seen)
		forms(to, t.Elem(), seen)
	case reflect.Pointer, reflect.Slice:
		forms(to, t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			to.WriteString(t.Field(i).Name + " ")
			forms(to, t.Field(i).Type, seen)
		}
	}
}

type reader struct{ data []byte }

func (r *reader) number() (uint64, error) {
	n, size := binary.Uvarint(r.data)
	if size <= 0 {
		return 0, ErrDamaged
	}
	r.data = r.data[size:]
	return n, nil
}

func (r *reader) take(n uint64) ([]byte, error) {
	if n > uint64(len(r.data)) {
		return nil, ErrDamaged
	}
	text := r.data[:n]
	r.data = r.data[n:]
	return text, nil
}

func (r *reader) text() ([]byte, error) {
	n, err := r.number()
	if err != nil {
		return nil, err
	}
	return r.take(n)
}

func (r *reader) read(v reflect.Value) error {
	if v.Type() == moment {
		text, err := r.text()
		if err != nil {
			return err
		}
		return v.Addr().Interface().(*time.Time).UnmarshalBinary(text)
	}
	switch v.Kind() {
	case reflect.Bool:
		is, err := r.take(1)
		if err == nil {
			v.SetBool(is[0] != 0)
		}
		return err
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, size := binary.Varint(r.data)
		if size <= 0 || v.OverflowInt(n) {
			return ErrDamaged
		}
		r.data = r.data[size:]
		v.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := r.number()
		if err != nil || v.OverflowUint(n) {
			return ErrDamaged
		}
		v.SetUint(n)
		return nil
	case reflect.Float32, reflect.Float64:
		bits, err := r.take(8)
		if err == nil {
			v.SetFloat(math.Float64frombits(binary.LittleEndian.Uint64(bits)))
		}
		return err
	case reflect.String:
		text, err := r.text()
		v.SetString(string(text))
		return err
	case reflect.Pointer:
		is, err := r.take(1)
		if err != nil || is[0] == 0 {
			return err
		}
		v.Set(reflect.New(v.Type().Elem()))
		return r.read(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if err := r.read(field(v, i)); err != nil {
				return err
			}
		}
		return nil
	case reflect.Slice, reflect.Map:
		n, err := r.number()
		if err != nil || n == 0 {
			return err
		}
		if n--; n > uint64(len(r.data)) {
			return ErrDamaged
		}
		if v.Kind() == reflect.Map {
			return r.entries(v, n)
		}
		v.Set(reflect.MakeSlice(v.Type(), 0, 0))
		for i := range int(n) {
			v.Set(reflect.Append(v, reflect.Zero(v.Type().Elem())))
			if err := r.read(v.Index(i)); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("a %s cannot be kept", v.Type())
}

func (r *reader) entries(v reflect.Value, n uint64) error {
	v.Set(reflect.MakeMap(v.Type()))
	for range n {
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		if err := r.read(key); err != nil {
			return err
		}
		if err := r.read(value); err != nil {
			return err
		}
		v.SetMapIndex(key, value)
	}
	return nil
}
