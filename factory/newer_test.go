package factory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	newerTop    = `"Horizon":{"since":"2027-01-01","steps":[1,2,3]}`
	newerItem   = `"Priority":{"level":"high","why":"raised by a newer build"}`
	newerPolicy = `"Signer":"key-7"`
	newerEvent  = `"Signature":{"key":"key-7","sig":"c2ln"}`
)

func membersOf(t *testing.T, b []byte) []member {
	t.Helper()
	ms, err := objectMembers(b)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func insertAfter(t *testing.T, ms []member, after, raw string) []member {
	t.Helper()
	added := membersOf(t, []byte("{"+raw+"}"))[0]
	i := slices.IndexFunc(ms, func(m member) bool { return m.name == after })
	if i < 0 {
		t.Fatalf("no member %s to insert %s after", after, raw)
	}
	return slices.Insert(ms, i+1, added)
}

func valueOf(t *testing.T, ms []member, name string) json.RawMessage {
	t.Helper()
	i := slices.IndexFunc(ms, func(m member) bool { return m.name == name })
	if i < 0 {
		t.Fatalf("no member %s", name)
	}
	return ms[i].value
}

func setValue(t *testing.T, ms []member, name string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ms, func(m member) bool { return m.name == name })
	if i < 0 {
		t.Fatalf("no member %s", name)
	}
	ms[i].value = b
}

func sealFromBytes(t *testing.T, top []member) (string, Manifest) {
	t.Helper()
	manifest := Manifest{}
	for _, m := range membersOf(t, valueOf(t, top, "Items")) {
		var it Item
		if err := json.Unmarshal(m.value, &it); err != nil {
			t.Fatal(err)
		}
		manifest[m.name] = ItemDigests{Item: hexSum(m.value), Stub: StubOf(&it).Digest()}
	}
	var events []Event
	if err := json.Unmarshal(valueOf(t, top, "Events"), &events); err != nil {
		t.Fatal(err)
	}
	header := encodeObject(slices.DeleteFunc(slices.Clone(top), func(m member) bool {
		return slices.Contains([]string{"Items", "Events", "Integrity", "Manifest"}, m.name)
	}))
	return sealOf(SealVersion, HeadOf(events).Hash, header, manifest), manifest
}

func writeAsNewerBuild(t *testing.T, dir, id string) {
	t.Helper()
	path := filepath.Join(dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	top := insertAfter(t, membersOf(t, b), "Seal", newerTop)
	items := membersOf(t, valueOf(t, top, "Items"))
	i := slices.IndexFunc(items, func(m member) bool { return m.name == id })
	items[i].value = encodeObject(insertAfter(t, membersOf(t, items[i].value), "Station", newerItem))
	top[slices.IndexFunc(top, func(m member) bool { return m.name == "Items" })].value = encodeObject(items)
	policy := insertAfter(t, membersOf(t, valueOf(t, top, "Policy")), "Revision", newerPolicy)
	top[slices.IndexFunc(top, func(m member) bool { return m.name == "Policy" })].value = encodeObject(policy)
	events, err := arrayElements(valueOf(t, top, "Events"))
	if err != nil {
		t.Fatal(err)
	}
	events[0] = encodeObject(insertAfter(t, membersOf(t, events[0]), "Evidence", newerEvent))
	top[slices.IndexFunc(top, func(m member) bool { return m.name == "Events" })].value = encodeArray(events)
	integrity, manifest := sealFromBytes(t, top)
	setValue(t, top, "Manifest", manifest)
	setValue(t, top, "Integrity", integrity)
	if err := os.WriteFile(path, encodeObject(top), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertKeptForTheNewerBuild(t *testing.T, f *Factory, id string) {
	t.Helper()
	b := []byte(ledgerBytes(t, f))
	top := membersOf(t, b)
	if !strings.Contains(string(b), `"Seal":`+strconv.Itoa(SealVersion)+`,`+newerTop+`,"Manifest":`) {
		t.Fatalf("the newer top-level field is not kept in place:\n%.600s", b)
	}
	item := valueOf(t, membersOf(t, valueOf(t, top, "Items")), id)
	if !strings.Contains(string(item), `"Station":`) || !strings.Contains(string(item), ","+newerItem+",") {
		t.Fatalf("the newer item field is not kept: %s", item)
	}
	if !strings.Contains(string(valueOf(t, top, "Policy")), `"Revision":"`+revA+`",`+newerPolicy+",") {
		t.Fatalf("the newer policy field is not kept in place: %s", valueOf(t, top, "Policy"))
	}
	events, err := arrayElements(valueOf(t, top, "Events"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(events[0]), ","+newerEvent+",") {
		t.Fatalf("the newer event field is not kept in place: %s", events[0])
	}
	if strings.Contains(string(events[len(events)-1]), newerEvent) {
		t.Fatalf("the newer event field was copied onto another event: %s", events[len(events)-1])
	}
	integrity, manifest := sealFromBytes(t, top)
	var stored Manifest
	if err := json.Unmarshal(valueOf(t, top, "Manifest"), &stored); err != nil {
		t.Fatal(err)
	}
	if string(valueOf(t, top, "Integrity")) != strconv.Quote(integrity) || len(stored) != len(manifest) {
		t.Fatalf("a newer reader computing the seal from the bytes refuses this build's write: %s, want %q", valueOf(t, top, "Integrity"), integrity)
	}
	for k, v := range manifest {
		if stored[k] != v {
			t.Fatalf("manifest entry %s: %+v, a newer reader computes %+v", k, stored[k], v)
		}
	}
}

func TestAC1UnknownFieldsAreReadAndKeptByteForByteOnWrite(t *testing.T) {
	f, id := appliedLedger(t)
	writeAsNewerBuild(t, f.Dir, id)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatalf("reading a ledger with fields this build does not know: %v", err)
	}
	if s.Items[id] == nil || s.Items[id].Station != "backlog" {
		t.Fatalf("the item was not read: %+v", s.Items[id])
	}
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "after the newer build"}); err != nil {
		t.Fatalf("a write by this build: %v", err)
	}
	assertKeptForTheNewerBuild(t, f, id)
	if err := f.CancelStory("bob", id, "superseded", ""); err != nil {
		t.Fatalf("a write by this build that changes the item: %v", err)
	}
	assertKeptForTheNewerBuild(t, f, id)
	if s := mustState(t, f); !s.Items[id].Cancelled {
		t.Fatalf("the change to the item was not written: %+v", s.Items[id])
	}
}

func TestAC1UnknownMembersAreSplicedBackWhereTheyWere(t *testing.T) {
	original := []byte(`{"A":1,"X":{"k":[1,{"deep":true,"Y":"y"}]},"B":{"C":[{"D":1,"Z":"z"}]},"W":"last"}`)
	known := []byte(`{"A":1,"X":{"k":[1,{"deep":true}]},"B":{"C":[{"D":1}]}}`)
	u, err := unknownIn(original, []byte(`{"A":1,"B":{"C":[{"D":1}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := u.splice([]byte(`{"A":1,"B":{"C":[{"D":1}]}}`))
	if err != nil || string(got) != string(original) {
		t.Fatalf("splice: %s, %v; want %s", got, err, original)
	}
	u, err = unknownIn(original, known)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := u.splice(known); err != nil || string(got) != string(original) {
		t.Fatalf("nested splice: %s, %v; want %s", got, err, original)
	}
	if got, err := u.splice([]byte(`{"B":{"C":[{"D":2}]}}`)); err != nil || string(got) != `{"B":{"C":[{"D":2,"Z":"z"}]},"W":"last"}` {
		t.Fatalf("splice onto a changed value: %s, %v", got, err)
	}
	u, err = unknownIn(original, []byte(`{"A":1,"B":{"C":[{"D":1}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := u.splice([]byte(`{"B":{"C":[{"D":2}]}}`)); err != nil || string(got) != `{"X":{"k":[1,{"deep":true,"Y":"y"}]},"B":{"C":[{"D":2,"Z":"z"}]},"W":"last"}` {
		t.Fatalf("splice after an omitted anchor: %s, %v", got, err)
	}
}

func TestAC2ANewerSchemaIsRefusedWithBothNumbersAndNothingIsRecorded(t *testing.T) {
	f, id := appliedLedger(t)
	before := mustState(t, f)
	path := filepath.Join(f.Dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	newer := strings.Replace(string(b), `{"Schema":3,`, `{"Schema":4,`, 1)
	if newer == string(b) {
		t.Fatalf("the fixture does not start with schema 3: %.40s", b)
	}
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	writes := map[string]func() error{
		"a failed check": func() error {
			return f.RecordChecks(before, id, []CheckResult{{Gate: "unit", Kind: "check", Result: "fail", Revision: "r"}})
		},
		"a rejecting review": func() error {
			return f.RecordReviews(before, id, []CheckResult{{Gate: "review", Kind: "judge", Result: "reject", Revision: "r"}})
		},
		"a judge wait": func() error {
			_, err := f.RecordVerdict(id, "backlog", Verdict{Gate: "review", Result: "wait", Cause: "quota"})
			return err
		},
		"a new story": func() error { _, err := raiseConfirmed(f, "bob", StoryFile{Title: "x"}); return err },
		"a read":      func() error { _, err := f.Snapshot(); return err },
	}
	for name, write := range writes {
		err := write()
		var newerErr *NewerSchemaError
		if !errors.As(err, &newerErr) || newerErr.Ledger != 4 || newerErr.Build != Schema {
			t.Fatalf("%s: %v, want a newer-schema refusal", name, err)
		}
		msg := err.Error()
		for _, want := range []string{"schema 4", "schema 3", "the driver reloads onto the new build", "records no gate result"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("%s: the diagnostic %q does not say %q", name, msg, want)
			}
		}
		if ledgerBytes(t, f) != newer {
			t.Fatalf("%s: the ledger changed under a newer schema", name)
		}
	}
}

func TestAC3AnOldSchemaReaderReadsANewSchemaWritersFile(t *testing.T) {
	f, id := appliedLedger(t)
	if _, err := raiseConfirmed(f, "bob", StoryFile{Title: "a command of the newer binary"}); err != nil {
		t.Fatal(err)
	}
	writeAsNewerBuild(t, f.Dir, id)
	running, err := Open(f.Dir)
	if err != nil {
		t.Fatalf("the running driver opening the newer writer's ledger: %v", err)
	}
	s, err := running.Snapshot()
	if err != nil {
		t.Fatalf("the running driver reading the newer writer's ledger: %v", err)
	}
	if len(s.Items) != 2 || s.Policy == nil || s.Policy.Revision != revA {
		t.Fatalf("the newer writer's state was not read whole: %d items, policy %+v", len(s.Items), s.Policy)
	}
	if _, err := Load(NewCachedLedger(NewFileStore(f.Dir))); err != nil {
		t.Fatalf("a cached load of the newer writer's ledger: %v", err)
	}
	if _, err := raiseConfirmed(running, "bob", StoryFile{Title: "the running driver writes"}); err != nil {
		t.Fatalf("the running driver writing after the newer writer: %v", err)
	}
	assertKeptForTheNewerBuild(t, running, id)
}

func TestAC2ANewerSchemaThatReshapesAKnownFieldIsRefusedByItsNumber(t *testing.T) {
	f, id := appliedLedger(t)
	before := mustState(t, f)
	path := filepath.Join(f.Dir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	top := membersOf(t, b)
	setValue(t, top, "Schema", 4)
	setValue(t, top, "Items", []string{id})
	setValue(t, top, "Policy", "a revision by name")
	newer := encodeObject(top)
	var probe State
	if err := json.Unmarshal(newer, &probe); err == nil {
		t.Fatal("the fixture does not reshape a known field")
	}
	if err := os.WriteFile(path, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, op := range map[string]func() error{
		"a read":  func() error { _, err := f.Snapshot(); return err },
		"a write": func() error { _, err := raiseConfirmed(f, "bob", StoryFile{Title: "x"}); return err },
		"a failed check": func() error {
			return f.RecordChecks(before, id, []CheckResult{{Gate: "unit", Kind: "check", Result: "fail", Revision: "r"}})
		},
	} {
		err := op()
		var newerErr *NewerSchemaError
		if !errors.As(err, &newerErr) || newerErr.Ledger != 4 || newerErr.Build != Schema {
			t.Fatalf("%s: %v, want a newer-schema refusal naming schemas 4 and %d", name, err, Schema)
		}
		if !strings.Contains(err.Error(), "the driver reloads onto the new build") {
			t.Fatalf("%s: the diagnostic %q does not tell the operator the driver reloads", name, err)
		}
		if ledgerBytes(t, f) != string(newer) {
			t.Fatalf("%s: the ledger changed under a newer schema", name)
		}
	}
}
