package frame

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

func registerSectionForTest(t *testing.T, sec Section) {
	t.Helper()
	RegisterSection(sec)
	t.Cleanup(func() {
		sections = slices.DeleteFunc(sections, func(o Section) bool { return o.Name == sec.Name })
	})
}

func sectionsState(t *testing.T) *factory.State {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "a<b&c", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func encodings(t *testing.T, v any) []string {
	t.Helper()
	plainJSON, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return []string{string(plainJSON), raw.String()}
}

func TestAC2AFrameWithNoSectionIsWrittenAsBefore(t *testing.T) {
	fr := Build(sectionsState(t), Settings{Now: time.Unix(1, 0), Host: "h"})
	type plain Frame
	if got, want := encodings(t, fr), encodings(t, plain(fr)); !slices.Equal(got, want) {
		t.Fatalf("frame\n%q\nwant\n%q", got, want)
	}
}

func TestAC2ARegisteredSectionIsBuiltAndWrittenAfterTheFramesKeys(t *testing.T) {
	registerSectionForTest(t, Section{Name: "test_z", Build: func(s *factory.State, set Settings) any {
		return map[string]string{"host": set.Host}
	}})
	registerSectionForTest(t, Section{Name: "test_a", Build: func(*factory.State, Settings) any { return []string{"x<y"} }})
	registerSectionForTest(t, Section{Name: "test_empty", Build: func(*factory.State, Settings) any { return []string(nil) }})
	fr := Build(sectionsState(t), Settings{Now: time.Unix(1, 0), Host: "h"})
	if v, ok := fr.Section("test_z"); !ok || v.(map[string]string)["host"] != "h" {
		t.Fatalf("section test_z: %v %v", v, ok)
	}
	if _, ok := fr.Section("test_empty"); ok {
		t.Fatal("an empty section is kept")
	}
	type plain Frame
	got, base := encodings(t, fr), encodings(t, plain(fr))
	escaped := strings.TrimSuffix(base[0], "}") + `,"test_a":["x\u003cy"],"test_z":{"host":"h"}}`
	raw := strings.TrimSuffix(base[1], "}\n") + `,"test_a":["x<y"],"test_z":{"host":"h"}}` + "\n"
	if got[0] != escaped || got[1] != raw {
		t.Fatalf("frame\n%q\nwant\n%q", got, []string{escaped, raw})
	}
	for _, name := range []string{"factory", "checks", "test_a"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("section %s registered over a key of the frame", name)
				}
			}()
			RegisterSection(Section{Name: name, Build: func(*factory.State, Settings) any { return 1 }})
		}()
	}
}
