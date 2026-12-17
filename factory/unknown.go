package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
)

type member struct {
	key   []byte
	name  string
	value json.RawMessage
}

type unknownMember struct {
	path  []string
	prior []string
	key   []byte
	name  string
	value json.RawMessage
}

type unknownMembers []unknownMember

func jsonKind(b []byte) byte {
	b = bytes.TrimLeft(b, " \t\r\n")
	if len(b) == 0 {
		return 0
	}
	return b[0]
}

func objectMembers(b []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []member
	for dec.More() {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, _ := tok.(string)
		end := dec.InputOffset()
		key := b[start:end]
		key = key[bytes.IndexByte(key, '"'):]
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		out = append(out, member{key: key, name: name, value: value})
	}
	return out, nil
}

func arrayElements(b []byte) ([]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, errors.New("not a JSON array")
	}
	var out []json.RawMessage
	for dec.More() {
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, nil
}

func encodeObject(ms []member) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(m.key)
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func encodeArray(es []json.RawMessage) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, e := range es {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(e)
	}
	b.WriteByte(']')
	return b.Bytes()
}

func knownMember(ms []member, name string) (member, bool) {
	if i := slices.IndexFunc(ms, func(m member) bool { return m.name == name }); i >= 0 {
		return ms[i], true
	}
	if i := slices.IndexFunc(ms, func(m member) bool { return strings.EqualFold(m.name, name) }); i >= 0 {
		return ms[i], true
	}
	return member{}, false
}

func unknownIn(original, known []byte, skip ...string) (unknownMembers, error) {
	var out unknownMembers
	if err := collectUnknown(nil, original, known, skip, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func collectUnknown(path []string, original, known []byte, skip []string, out *unknownMembers) error {
	if bytes.Equal(original, known) {
		return nil
	}
	switch {
	case jsonKind(original) == '{' && jsonKind(known) == '{':
		om, err := objectMembers(original)
		if err != nil {
			return err
		}
		km, err := objectMembers(known)
		if err != nil {
			return err
		}
		var prior []string
		for _, m := range om {
			k, ok := knownMember(km, m.name)
			switch {
			case len(path) == 0 && slices.Contains(skip, m.name):
			case ok:
				if err := collectUnknown(append(slices.Clip(path), k.name), m.value, k.value, nil, out); err != nil {
					return err
				}
			default:
				*out = append(*out, unknownMember{path: slices.Clone(path), prior: slices.Clone(prior), key: m.key, name: m.name, value: m.value})
			}
			if ok {
				prior = append(prior, k.name)
			} else {
				prior = append(prior, m.name)
			}
		}
	case jsonKind(original) == '[' && jsonKind(known) == '[':
		oe, err := arrayElements(original)
		if err != nil {
			return err
		}
		ke, err := arrayElements(known)
		if err != nil {
			return err
		}
		if len(oe) != len(ke) {
			return nil
		}
		for i := range oe {
			if err := collectUnknown(append(slices.Clip(path), strconv.Itoa(i)), oe[i], ke[i], nil, out); err != nil {
				return err
			}
		}
	}
	return nil
}

func (u unknownMembers) splice(b []byte) ([]byte, error) {
	if len(u) == 0 {
		return b, nil
	}
	return spliceAt(0, b, u)
}

func spliceAt(depth int, raw []byte, u unknownMembers) ([]byte, error) {
	var here unknownMembers
	below := map[string]unknownMembers{}
	for _, m := range u {
		if len(m.path) == depth {
			here = append(here, m)
		} else {
			below[m.path[depth]] = append(below[m.path[depth]], m)
		}
	}
	switch jsonKind(raw) {
	case '{':
		ms, err := objectMembers(raw)
		if err != nil {
			return nil, err
		}
		for i := range ms {
			if sub := below[ms[i].name]; len(sub) > 0 {
				if ms[i].value, err = spliceAt(depth+1, ms[i].value, sub); err != nil {
					return nil, err
				}
			}
		}
		for _, m := range here {
			if _, taken := knownMember(ms, m.name); taken {
				continue
			}
			at := 0
			for _, p := range slices.Backward(m.prior) {
				if i := slices.IndexFunc(ms, func(x member) bool { return x.name == p }); i >= 0 {
					at = i + 1
					break
				}
			}
			ms = slices.Insert(ms, at, member{key: m.key, name: m.name, value: m.value})
		}
		return encodeObject(ms), nil
	case '[':
		es, err := arrayElements(raw)
		if err != nil {
			return nil, err
		}
		for i := range es {
			if sub := below[strconv.Itoa(i)]; len(sub) > 0 {
				if es[i], err = spliceAt(depth+1, es[i], sub); err != nil {
					return nil, err
				}
			}
		}
		return encodeArray(es), nil
	}
	return raw, nil
}

func schemaOf(b []byte) (int, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return 0, false
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return 0, false
		}
		if name, _ := tok.(string); name == "Schema" {
			var schema int
			if dec.Decode(&schema) != nil {
				return 0, false
			}
			return schema, true
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return 0, false
		}
	}
	return 0, false
}

var errTrailingData = errors.New("trailing data")

func decodeStrict(b []byte, v any) (bool, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		return false, nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return false, errTrailingData
	}
	return true, nil
}

type stateFields State

type itemFields Item

var unknownStateSkip = []string{"Items", "Manifest"}

func (s State) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(stateFields(s))
	if err != nil {
		return nil, err
	}
	return s.unknown.splice(b)
}

func (s *State) UnmarshalJSON(b []byte) error { return s.decode(b) }

func (s *State) decode(b []byte) error {
	var f stateFields
	if strict, err := decodeStrict(b, &f); err != nil {
		return err
	} else if strict {
		*s = State(f)
		return nil
	}
	f = stateFields{}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	bare := f
	bare.Items, bare.Manifest, bare.unknown = nil, nil, nil
	known, err := json.Marshal(bare)
	if err != nil {
		return err
	}
	unknown, err := unknownIn(b, known, unknownStateSkip...)
	if err != nil {
		return err
	}
	*s = State(f)
	s.unknown = unknown
	return nil
}

func (it *Item) storedJSON() ([]byte, error) {
	if len(it.unknown) == 0 {
		return json.Marshal((*itemFields)(it))
	}
	return json.Marshal(it)
}

func (it Item) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(itemFields(it))
	if err != nil {
		return nil, err
	}
	return it.unknown.splice(b)
}

func (it *Item) UnmarshalJSON(b []byte) error {
	var f itemFields
	if strict, err := decodeStrict(b, &f); err != nil {
		return err
	} else if strict {
		*it = Item(f)
		return nil
	}
	f = itemFields{}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	f.unknown = nil
	known, err := json.Marshal(f)
	if err != nil {
		return err
	}
	unknown, err := unknownIn(b, known)
	if err != nil {
		return err
	}
	*it = Item(f)
	it.unknown = unknown
	return nil
}
