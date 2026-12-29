package whole

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"
)

type part struct {
	Name   string `json:"-"`
	number uint64
}

type key struct{ a, b string }

type sample struct {
	Text   string
	hidden int
	Small  int8
	Yes    bool
	Share  float64
	At     time.Time
	near   *part
	None   *part
	Parts  []part
	Empty  []string
	Nil    []string
	byKey  map[key]*part
	Bare   map[string]int
	NoMap  map[string]int
	Took   time.Duration
	Raw    []byte
	part
}

func full() sample {
	return sample{Text: "a\x00ü", hidden: -7, Small: -3, Yes: true, Share: math.Inf(1), At: time.Date(2026, 12, 25, 1, 2, 3, 4, time.FixedZone("", 3600)),
		near: &part{"near", 1 << 60}, Parts: []part{{"one", 1}, {}}, Empty: []string{}, byKey: map[key]*part{{"a", "b"}: {"c", 3}, {}: nil},
		Bare: map[string]int{}, Took: time.Hour, Raw: []byte{0, 255}, part: part{"within", 9}}
}

func TestEveryFieldComesBackAlsoOneThatIsNotExported(t *testing.T) {
	for _, want := range []sample{full(), {}} {
		data, err := Write(want)
		if err != nil {
			t.Fatal(err)
		}
		var got sample
		if err := Read(data, &got); err != nil {
			t.Fatal(err)
		}
		if !got.At.Equal(want.At) || got.At.String() != want.At.String() {
			t.Errorf("the time is %s and not %s", got.At, want.At)
		}
		got.At = want.At
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%+v came back as %+v", want, got)
		}
	}
	for _, no := range []any{struct{ v any }{1}, struct{ f func() }{}, struct{ c chan int }{}} {
		if _, err := Write(no); err == nil {
			t.Errorf("%T was written, and cannot be read", no)
		}
	}
}

func TestTheSameValueIsWrittenAsTheSameBytes(t *testing.T) {
	many := func(names ...string) map[string]int {
		all := map[string]int{}
		for i, name := range names {
			all[name] = i % 2
		}
		return all
	}
	want, err := Write(sample{Bare: many("a", "b", "c", "d", "e", "f", "g", "h")})
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if got, err := Write(sample{Bare: many("a", "b", "c", "d", "e", "f", "g", "h")}); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("the same value was written as %x and as %x: %v", want, got, err)
		}
	}
}

func TestTheFormOfAValueChangesWithItsFields(t *testing.T) {
	type one struct{ Parts map[string][]*part }
	type two struct{ Pieces map[string][]*part }
	if Form(one{}) != Form(one{}) || Form(one{}) == Form(two{}) || Form(sample{}) == Form(full().Parts) {
		t.Errorf("the forms are %q, %q", Form(one{}), Form(two{}))
	}
}

func TestAValueOfAnotherFormIsReadByTheNamesOfItsFields(t *testing.T) {
	type key struct{ A, B string }
	at := time.Date(2026, 12, 29, 7, 50, 39, 0, time.UTC)
	was, is := func() (any, *Layout) {
		type story struct {
			Gone  map[string][]*key
			Title string
			Kind  int
			near  *story
			Step  string
			At    time.Time
			Last  float64
		}
		type list struct {
			Yes   bool
			Of    map[key]*story
			Kinds []int
			Every []story
			Raw   []byte
			None  *story
		}
		one := story{Gone: map[string][]*key{"a": {{"b", "c"}, nil}}, Title: "Ode", Kind: 7, near: &story{Title: "near", Step: "code", Last: 1}, Step: "plan", At: at, Last: 2.5}
		return list{true, map[key]*story{{"x", "y"}: &one, {}: nil}, []int{1, 2}, []story{one, {}}, []byte("raw"), nil}, LayoutOf(list{})
	}()
	type story struct {
		Step  string
		Fresh map[string]int
		At    time.Time
		Kind  string
		Title string
		near  *story
	}
	type list struct {
		Every []story
		Of    map[key]*story
		Kinds []string
		None  *story
		Raw   []byte
		Yes   bool
	}
	text, err := json.Marshal(is)
	if err != nil {
		t.Fatal(err)
	}
	layout := &Layout{}
	if err := json.Unmarshal(text, layout); err != nil {
		t.Fatal(err)
	}
	data, err := Write(was)
	if err != nil {
		t.Fatal(err)
	}
	one := story{Step: "plan", At: at, Title: "Ode", near: &story{Step: "code", Title: "near"}}
	want := list{[]story{one, {}}, map[key]*story{{"x", "y"}: &one, {}: nil}, nil, nil, []byte("raw"), true}
	var got list
	if err := layout.Read(data, &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v came back as %+v: %v", want, got, err)
	}
	for i := range data {
		bad := slices.Clone(data)
		bad[i] ^= 0x41
		for how, data := range map[string][]byte{"cut": data[:i], "changed": bad} {
			if layout.Read(data, &list{}) == nil {
				t.Errorf("a value of another form that was %s at byte %d is read", how, i)
			}
		}
	}
	if err := layout.Read(data, &sample{}); !errors.Is(err, ErrDamaged) {
		t.Errorf("a value that the other form does not know is read: %v", err)
	}
}

func TestAValueThatWasCutOrDamagedIsRefusedAndNotGuessed(t *testing.T) {
	data, err := Write(full())
	if err != nil {
		t.Fatal(err)
	}
	refused := func(what string, i int, data []byte) {
		t.Helper()
		var got sample
		if Read(data, &got) == nil {
			t.Errorf("a value that was %s at byte %d is read", what, i)
		}
	}
	for i := range data {
		refused("cut", i, data[:i])
		bad := append([]byte{}, data...)
		bad[i] ^= 0x41
		refused("changed", i, bad)
	}
	refused("made longer", len(data), append(append([]byte{}, data...), 0))
	other, err := Write([]uint64{math.MaxUint64, 5, math.MaxUint64})
	if err != nil {
		t.Fatal(err)
	}
	refused("of another type", 0, other)
}
