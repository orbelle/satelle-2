package v1x

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCanonicalMatchesThe1xProtoExampleAC5(t *testing.T) {
	e := Event{ID: "e1", Item: "sto_1a2b3c4d", Kind: "item.created", Actor: "ada",
		At: time.Date(2026, 11, 5, 9, 23, 0, 0, time.UTC), Payload: []byte(`{"b":[true, null],"a":1}`)}
	got, err := Canonical(e)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"actor":"ada","at":"2026-11-05T09:23:00Z","id":"e1","item":"sto_1a2b3c4d","kind":"item.created","payload":{"a":1,"b":[true,null]},"prev":""}`
	if string(got) != want {
		t.Fatalf("canonical\n got %s\nwant %s", got, want)
	}
}

func TestCanonicalFollowsThe1xRulesAC5(t *testing.T) {
	at := time.Date(2026, 11, 5, 9, 23, 0, 500_000_000, time.FixedZone("x", 3600))
	cases := []struct {
		name    string
		e       Event
		contain string
	}{
		{"fraction trimmed, UTC", Event{At: at}, `"at":"2026-11-05T08:23:00.5Z"`},
		{"empty payload is null", Event{Payload: []byte("  \n")}, `"payload":null`},
		{"numbers as written", Event{Payload: []byte(`{"n":1.50,"m":1e3}`)}, `"payload":{"m":1e3,"n":1.50}`},
		{"no HTML escaping", Event{Actor: `<a&b>`}, `"actor":"<a&b>"`},
		{"control and separators escaped", Event{Actor: "a\nb\u2028"}, "\"actor\":\"a\\nb\\u2028\""},
		{"nested keys sorted", Event{Payload: []byte(`{"z":{"b":1,"a":2}}`)}, `{"z":{"a":2,"b":1}}`},
	}
	for _, c := range cases {
		got, err := Canonical(c.e)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !strings.Contains(string(got), c.contain) {
			t.Errorf("%s: %s does not contain %s", c.name, got, c.contain)
		}
	}
	if _, err := Canonical(Event{Payload: []byte(`{"a":`)}); err == nil {
		t.Error("a malformed payload canonicalised")
	}
	if _, err := Canonical(Event{Payload: []byte(`1 2`)}); err == nil {
		t.Error("two JSON values canonicalised")
	}
}

func sealed(t *testing.T) Item {
	t.Helper()
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	it := Item{Summary: Summary{ID: "PRJ-7", Kind: "story", Title: "Seven", Status: "done"},
		Events: []Event{
			{Seq: 1, ID: "ev1", Kind: "item.created", Actor: "ada", At: at, Payload: json.RawMessage(`{"title":"Seven"}`)},
			{Seq: 2, ID: "ev2", Kind: "item.updated", Actor: "ada", At: at.Add(time.Hour), Payload: json.RawMessage(`{"status":"done"}`)},
		}}
	if err := it.Seal(); err != nil {
		t.Fatal(err)
	}
	return it
}

func TestVerifyChecksThe1xChainAC5(t *testing.T) {
	it := sealed(t)
	if err := it.Verify(); err != nil {
		t.Fatalf("a sealed chain: %v", err)
	}
	asServed := it
	asServed.Events = append([]Event(nil), it.Events...)
	for i := range asServed.Events {
		asServed.Events[i].Item, asServed.Events[i].Prev = "", ""
	}
	if err := asServed.Verify(); err != nil {
		t.Fatalf("events as 1.x get_item serves them (no item, no prev): %v", err)
	}
	tamper := func(name string, change func(*Item)) {
		t.Helper()
		bad := it
		bad.Events = append([]Event(nil), it.Events...)
		change(&bad)
		if err := bad.Verify(); !errors.Is(err, ErrChain) {
			t.Errorf("%s verified: %v", name, err)
		}
	}
	tamper("an edited payload", func(b *Item) { b.Events[1].Payload = json.RawMessage(`{"status":"cancelled"}`) })
	tamper("reordered events", func(b *Item) { b.Events[0], b.Events[1] = b.Events[1], b.Events[0] })
	tamper("a dropped event", func(b *Item) { b.Events = b.Events[1:] })
	tamper("another item's event", func(b *Item) { b.Events[0].Item = "PRJ-8" })
	tamper("a wrong head", func(b *Item) { b.Summary.HeadHash = strings.Repeat("0", 64) })
	tamper("no events", func(b *Item) { b.Events = nil })
}

func TestReadExportLinesAC1(t *testing.T) {
	it := sealed(t)
	line, err := it.JSONLine()
	if err != nil {
		t.Fatal(err)
	}
	other := sealed(t)
	other.Summary.ID = "PRJ-8"
	if err := other.Seal(); err != nil {
		t.Fatal(err)
	}
	second, _ := other.JSONLine()
	items, err := Read(bytes.NewReader([]byte(string(line) + "\n\n" + string(second) + "\n")))
	if err != nil || len(items) != 2 || items[0].Summary.ID != "PRJ-7" || items[1].Line != 3 {
		t.Fatalf("read %+v: %v", items, err)
	}
	if err := items[0].Verify(); err != nil {
		t.Fatalf("a read item does not verify: %v", err)
	}
	if _, err := Read(strings.NewReader(string(line) + "\n" + string(line) + "\n")); err == nil {
		t.Fatal("an item given twice was read")
	}
	if _, err := Read(strings.NewReader(`{"summary":{"id":"x"},"surprise":1}`)); err == nil {
		t.Fatal("an unknown key was read")
	}
	if _, err := Read(strings.NewReader(`{"summary":{"title":"no id"}}`)); err == nil {
		t.Fatal("an item without an id was read")
	}
}

func TestBodyAndCriteriaFromSummaryOrRecordAC2(t *testing.T) {
	it := Item{Summary: Summary{ID: "x", Record: json.RawMessage(`{"description":"from the record","acceptance_criteria":["one","two"]}`)}}
	if it.Body() != "from the record" || strings.Join(it.Criteria(), "|") != "one|two" || it.Title() != "x" {
		t.Fatalf("body %q criteria %v title %q", it.Body(), it.Criteria(), it.Title())
	}
	it.Summary.Body, it.Summary.Criteria, it.Summary.Title = "own", []string{"c"}, "T"
	if it.Body() != "own" || strings.Join(it.Criteria(), "|") != "c" || it.Title() != "T" {
		t.Fatalf("summary fields not preferred: %q %v %q", it.Body(), it.Criteria(), it.Title())
	}
}

func TestHistoryRoundTripsAC6(t *testing.T) {
	it := sealed(t)
	data, err := it.History(true)
	if err != nil {
		t.Fatal(err)
	}
	h, err := ReadHistory(data)
	if err != nil || h.V1ID != "PRJ-7" || !h.Verified || len(h.Events) != 2 || h.Events[1].Hash != it.Events[1].Hash {
		t.Fatalf("history %+v: %v", h, err)
	}
	if _, err := ReadHistory([]byte(`{"format":9}`)); err == nil {
		t.Fatal("an unknown history format was read")
	}
}
