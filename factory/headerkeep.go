package factory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

var sentHeaderMembers = []string{"Schema", "HubID", "Sequence", "Seal"}

type headerSums struct {
	integrity string
	of        map[string]string
	members   []member
}

func heldMembers(s *State) []member {
	if s.sums != nil && s.sums.members != nil && s.Integrity != "" && s.sums.integrity == s.Integrity && len(s.unknown) == 0 {
		return s.sums.members
	}
	return headerMembers(s)
}

func HeaderDigests(s *State) map[string]string {
	if s.sums != nil && s.Integrity != "" && s.sums.integrity == s.Integrity {
		return s.sums.of
	}
	return memberSums(headerMembers(s))
}

func memberSums(ms []member) map[string]string {
	out := make(map[string]string, len(ms))
	for _, m := range ms {
		sum := sha256.Sum256(m.value)
		out[m.name] = hex.EncodeToString(sum[:])
	}
	return out
}

func KeepableMember(name string) bool {
	if slices.Contains(sentHeaderMembers, name) || slices.Contains(unsealedMembers, name) {
		return false
	}
	f, ok := reflect.TypeFor[State]().FieldByName(name)
	return ok && f.IsExported() && len(f.Index) == 1
}

func OmitHeader(s *State, names []string) *State {
	c := *s
	v := reflect.ValueOf(&c).Elem()
	for _, name := range names {
		if KeepableMember(name) {
			v.FieldByName(name).SetZero()
		}
	}
	return &c
}

func KeepHeader(next, old *State, names []string) (*State, error) {
	c := *next
	v, was := reflect.ValueOf(&c).Elem(), reflect.ValueOf(old).Elem()
	for _, name := range names {
		if !KeepableMember(name) {
			return nil, fmt.Errorf("header member %q is not one a replica keeps", name)
		}
		b, err := json.Marshal(was.FieldByName(name).Interface())
		if err != nil {
			return nil, err
		}
		f := v.FieldByName(name)
		p := reflect.New(f.Type())
		if err := json.Unmarshal(b, p.Interface()); err != nil {
			return nil, err
		}
		f.Set(p.Elem())
	}
	return &c, nil
}

func (s *State) decodeHeader(prev *State, v *vouch) error {
	if prev == nil || v.members == nil || prev.sums == nil || prev.sums.members == nil || prev.Integrity == "" || prev.sums.integrity != prev.Integrity || len(prev.unknown) > 0 {
		return s.decode(v.header)
	}
	was := make(map[string]json.RawMessage, len(prev.sums.members))
	for _, m := range prev.sums.members {
		was[m.name] = m.value
	}
	var c State
	t := reflect.TypeFor[State]()
	cv, pv := reflect.ValueOf(&c).Elem(), reflect.ValueOf(prev).Elem()
	for _, m := range v.members {
		f, ok := t.FieldByName(m.name)
		if !ok || !f.IsExported() || len(f.Index) != 1 || slices.Contains(unsealedMembers, m.name) {
			return s.decode(v.header)
		}
		if old, held := was[m.name]; held && bytes.Equal(old, m.value) {
			cv.Field(f.Index[0]).Set(pv.Field(f.Index[0]))
			continue
		}
		p := reflect.New(f.Type)
		dec := json.NewDecoder(bytes.NewReader(m.value))
		dec.DisallowUnknownFields()
		if err := dec.Decode(p.Interface()); err != nil {
			return s.decode(v.header)
		}
		cv.Field(f.Index[0]).Set(p.Elem())
	}
	*s = c
	return nil
}
