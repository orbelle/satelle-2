package whole

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEveryFieldComesBackFromATextAlsoOneThatIsNotExported(t *testing.T) {
	sent := full()
	sent.Share, sent.Raw = 1.0/3, []byte{0, 255}
	want := sent
	want.Text = "aü"
	for sent, want := range map[*sample]sample{&sent: want, {}: {}} {
		data, err := WriteText(*sent, nil)
		if err != nil || !json.Valid(data) {
			t.Fatalf("it is written as %s: %v", data, err)
		}
		var got sample
		if err := ReadText(data, &got, nil); err != nil {
			t.Fatal(err)
		}
		if !got.At.Equal(want.At) {
			t.Errorf("the time is %s and not %s", got.At, want.At)
		}
		got.At = want.At
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%+v came back as %+v from\n%s", want, got, data)
		}
	}
}

func TestAStoredTextIsReadByATypeWhoseFieldsChanged(t *testing.T) {
	at := time.Date(2026, 12, 29, 7, 50, 39, 0, time.UTC)
	written := func() any {
		type part struct{ Name string }
		type story struct {
			Title string
			Gone  map[string][]part
			step  string
			At    time.Time
			Parts []part
		}
		return story{"Ode", map[string][]part{"a": {{"}"}, {"\"]"}}}, "plan", at, []part{{"one"}}}
	}()
	type part struct {
		Kind int
		Name string
	}
	type story struct {
		Parts []part
		step  string
		Added *part
		At    time.Time
		Title string
		Gone  json.RawMessage
	}
	data, err := WriteText(written, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got story
	if err := ReadText(data, &got, nil); err != nil {
		t.Fatal(err)
	}
	want := story{Title: "Ode", step: "plan", At: at, Parts: []part{{0, "one"}}, Gone: json.RawMessage(`{"a":[{"Name":"}"},{"Name":"\"]"}]}`)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s is read as %+v and not as %+v", data, got, want)
	}
	if again, err := WriteText(got, nil); err != nil || !strings.Contains(string(again), `"Gone":`+string(want.Gone)) {
		t.Errorf("what was not read is written back as %s: %v", again, err)
	}
	for _, damaged := range []string{"", "{", `{"Title":}`, `{"Title":"Ode"`, `{"Title":"Ode"} more`, `{"Parts":[{"Kind":"one"}]}`} {
		if err := ReadText([]byte(damaged), &story{}, nil); err == nil {
			t.Errorf("%q was read", damaged)
		}
	}
}

func TestAValueThatIsHeldElsewhereIsWrittenAsItsName(t *testing.T) {
	type page struct{ Text string }
	type book struct {
		First page
		More  map[string]*page
		Rest  []page
	}
	long := map[string]page{}
	held := &Elsewhere{Of: reflect.TypeFor[page](), Name: func(v any) (string, bool) {
		p := v.(page)
		if len(p.Text) < 5 {
			return "", false
		}
		long[p.Text[:1]] = p
		return p.Text[:1], true
	}, Find: func(name string, into any) error {
		*into.(*page) = long[name]
		return nil
	}}
	want := book{page{"a long page"}, map[string]*page{"b": {"beside it"}}, []page{{"no"}, {"a long page"}}}
	data, err := WriteText(want, held)
	if err != nil || strings.Contains(string(data), "long") || !strings.Contains(string(data), `"no"`) {
		t.Fatalf("it is written as %s: %v", data, err)
	}
	var got book
	if err := ReadText(data, &got, held); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v came back as %+v: %v", want, got, err)
	}
}

func TestOnlyTheFieldsThatDifferAreAChangeAndOneThatIsGoneIsNull(t *testing.T) {
	changed, err := Changes([]byte(`{"a":1,"b":[1],"c":"x"}`), []byte(`{"a":1,"b":[2],"d":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := json.Marshal(changed); err != nil || string(got) != `{"b":[2],"c":null,"d":{}}` {
		t.Errorf("the change is %s: %v", got, err)
	}
}
