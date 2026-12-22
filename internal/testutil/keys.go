package testutil

import (
	"encoding"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const substratePage = "docs/SUBSTRATE.md"

func SubstratePage(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", substratePage))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func Undocumented(page string, keys []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return strings.Contains(page, "\n| `"+key+"` | ") })
}

func Keys(of any) []string {
	keys := walk(reflect.TypeOf(of), "")
	slices.Sort(keys)
	return slices.Compact(keys)
}

func walk(t reflect.Type, at string) (keys []string) {
	if reflect.PointerTo(t).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
		return []string{at}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return walk(t.Elem(), at)
	case reflect.Map:
		return walk(t.Elem(), at+".NAME")
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Struct {
			return walk(t.Elem(), at)
		}
	case reflect.Struct:
		for _, f := range reflect.VisibleFields(t) {
			if len(f.Index) != 1 {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
			if name == "" {
				name = strings.ToLower(f.Name)
			}
			switch {
			case f.Anonymous:
				keys = append(keys, walk(f.Type, at)...)
			case name != "-":
				keys = append(keys, walk(f.Type, strings.TrimPrefix(at+"."+name, "."))...)
			}
		}
		return keys
	}
	return []string{at}
}
