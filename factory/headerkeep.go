package factory

import (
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
