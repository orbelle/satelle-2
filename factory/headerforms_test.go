package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestAC4OneHeaderEncodingGivesTheHeaderAtItsHeadAtZeroAndItsCoreByteForByte(t *testing.T) {
	s, _ := sealFixture()
	s.Manifest = ManifestOf(s.Items)
	s.Integrity = "sha256:" + string(bytes.Repeat([]byte("cd"), 32))
	s.Accepted = map[string]Acceptance{"load@a.md:1": {}}
	s.DriverLease = &DriverLease{Epoch: 3, Holder: "driver", Host: "host-a", Since: 10, Until: 20}
	s.Drivers = map[string]*DriverReport{"host-a": {Host: "host-a", Holder: "driver", MaxParallel: 2}}
	var withUnknown State
	if err := json.Unmarshal([]byte(`{"Schema":3,"Sequence":9,"Seal":2,"Config":{},"Authority":{},"Items":{},"Requests":{},"Candidates":{},"Goals":{},"Events":null,"DriverLease":{"Epoch":1,"Holder":"d","Host":"h","Since":1,"Until":2},"Later":{"kept":true}}`), &withUnknown); err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]*State{"fixture": s, "unknown members": &withUnknown} {
		header, ms := headerJSON(st), headerMembers(st)
		atZero, core := zeroAndCore(st, ms)
		if !bytes.Equal(coreOf(st, ms), core) {
			t.Errorf("AC4 %s: the core alone differs from the core beside the header at zero", name)
		}
		c := *st
		c.Sequence, c.DriverLease, c.Drivers = 0, nil, nil
		if want := encodeObject(ms); !bytes.Equal(header, want) {
			t.Errorf("AC4 %s: header\n%s\nwant\n%s", name, header, want)
		}
		if want := headerAt(st, 0); !bytes.Equal(atZero, want) {
			t.Errorf("AC4 %s: header at zero\n%s\nwant\n%s", name, atZero, want)
		}
		if want := headerJSON(&c); !bytes.Equal(core, want) {
			t.Errorf("AC4 %s: core\n%s\nwant\n%s", name, core, want)
		}
		if bytes.Equal(core, atZero) {
			t.Errorf("AC4 %s: the core still holds the driver lease: %s", name, core)
		}
	}
}

func TestAC4TheStoredHeaderRowAndTheSealedHeaderComeFromOneEncodingByteForByte(t *testing.T) {
	s, _ := sealFixture()
	s.Manifest = ManifestOf(s.Items)
	s.Integrity = "sha256:" + string(bytes.Repeat([]byte("cd"), 32))
	s.DriverLease = &DriverLease{Epoch: 3, Holder: "driver", Host: "host-a", Since: 10, Until: 20}
	var withUnknown State
	if err := json.Unmarshal([]byte(`{"Schema":3,"Sequence":9,"Seal":2,"Config":{},"Authority":{},"Items":{},"Requests":{},"Candidates":{},"Goals":{},"Events":null,"Integrity":"sha256:ee","Later":{"kept":true}}`), &withUnknown); err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]*State{"fixture": s, "unknown members": &withUnknown} {
		row, sealed, err := headerRowAndSealed(st)
		if err != nil {
			t.Fatal(err)
		}
		want, err := headerRow(st)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(row, want) {
			t.Errorf("AC4 %s: row\n%s\nwant\n%s", name, row, want)
		}
		if want := headerJSON(st); !bytes.Equal(sealed, want) {
			t.Errorf("AC4 %s: sealed header\n%s\nwant\n%s", name, sealed, want)
		}
	}
}

func TestAC4AHeadKeepsTheHeaderDigestsItsSealComputedAndACopyResealedComputesItsOwn(t *testing.T) {
	s, _ := sealFixture()
	s.Integrity = "sha256:" + string(bytes.Repeat([]byte("cd"), 32))
	fresh := HeaderDigests(s)
	s.sums = &headerSums{integrity: s.Integrity, of: fresh}
	if got := HeaderDigests(s); len(got) != len(fresh) || got["Sequence"] != fresh["Sequence"] {
		t.Fatalf("AC4: the head's digests %v, want %v", got, fresh)
	}
	c := *s
	c.Accepted = map[string]Acceptance{"load@a.md:1": {}}
	c.Integrity = "sha256:" + string(bytes.Repeat([]byte("ef"), 32))
	got := HeaderDigests(&c)
	if got["Accepted"] == "" || got["Accepted"] == fresh["Accepted"] {
		t.Errorf("AC4: a resealed copy served its source's digests: Accepted %q, source %q", got["Accepted"], fresh["Accepted"])
	}
	if want := memberSums(headerMembers(&c)); len(got) != len(want) || got["Accepted"] != want["Accepted"] {
		t.Errorf("AC4: the copy's digests %v, want %v", got, want)
	}
}

func TestAC4TheHeldHeadAfterACommitServesTheDigestsOfItsOwnHeader(t *testing.T) {
	f, _, ids := rowLedger(t)
	if _, err := View(f).Current(); err != nil {
		t.Fatal(err)
	}
	if err := renewItem(f, ids[1], 0); err != nil {
		t.Fatal(err)
	}
	head, err := View(f).Current()
	if err != nil {
		t.Fatal(err)
	}
	if head.sums == nil {
		t.Fatal("AC4: the held head carries no digests from its seal")
	}
	got, want := HeaderDigests(head), memberSums(headerMembers(head))
	if len(got) != len(want) {
		t.Fatalf("AC4: %d digests, want %d", len(got), len(want))
	}
	for name, sum := range want {
		if got[name] != sum {
			t.Errorf("AC4: header member %s digest %s, want %s", name, got[name], sum)
		}
	}
}

func TestAC4TheWholeStateAuditChecksWhatEncodeCommitChecksWithoutWritingTheState(t *testing.T) {
	_, store, ids := flatLedgerIn(t, 600)
	s := storedState(t, store)
	next := Sealed(s)
	expected, events := HeadOf(s.Events[:len(s.Events)-1]), s.Events[len(s.Events)-1:]
	if err := AuditCommit(expected, events, next); err != nil {
		t.Fatalf("AC4: the audit refused a sealed state: %v", err)
	}
	next.vouch = &vouch{integrity: next.Integrity}
	next.Items[ids[3]].Fields["title"] = "written without an event or a mark"
	var mismatch *ItemMismatch
	if err := AuditCommit(expected, events, next); !errors.As(err, &mismatch) || mismatch.Item != ids[3] {
		t.Fatalf("AC4: the audit passed an item that does not match its manifest entry: %v", err)
	}
	next.Items[ids[3]].Fields["title"] = s.Items[ids[3]].Fields["title"]
	next.Accepted = map[string]Acceptance{"load@a.md:1": {}}
	_, encodeErr := EncodeCommit(expected, events, next)
	if err := AuditCommit(expected, events, next); err == nil || encodeErr == nil || err.Error() != encodeErr.Error() {
		t.Fatalf("AC4: a header the seal does not cover: audit %v, encode %v", err, encodeErr)
	}
}

func TestAC4TheSealedRowAndTheMembersAHeadDecodesMatchTheWholeEncodingAndDecoding(t *testing.T) {
	s, _ := sealFixture()
	s.Manifest = ManifestOf(s.Items)
	s.Integrity = "sha256:" + string(bytes.Repeat([]byte("cd"), 32))
	s.Accepted = map[string]Acceptance{"load@a.md:1": {}}
	s.DriverLease = &DriverLease{Epoch: 3, Holder: "driver", Host: "host-a", Since: 10, Until: 20}
	ms, row, err := headerAndRow(s)
	if err != nil {
		t.Fatal(err)
	}
	if want := headerJSON(s); !bytes.Equal(encodeObject(ms), want) {
		t.Fatalf("AC4: header\n%s\nwant\n%s", encodeObject(ms), want)
	}
	next := *s
	next.Integrity = "sha256:" + string(bytes.Repeat([]byte("ef"), 32))
	want, err := headerRow(&next)
	if err != nil {
		t.Fatal(err)
	}
	if got := sealedRow(row, next.Integrity); !bytes.Equal(got, want) {
		t.Fatalf("AC4: sealed row\n%s\nwant\n%s", got, want)
	}
	var prev State
	if err := prev.decode(encodeObject(ms)); err != nil {
		t.Fatal(err)
	}
	prev.Integrity = s.Integrity
	prev.sums = &headerSums{integrity: s.Integrity, members: ms}
	moved := *s
	moved.Sequence++
	moved.Accepted = map[string]Acceptance{"load@a.md:1": {}, "load@b.md:2": {}}
	moved.DriverLease = &DriverLease{Epoch: 4, Holder: "driver", Host: "host-b", Since: 20, Until: 30}
	movedMs := headerMembers(&moved)
	var got, whole State
	if err := got.decodeHeader(&prev, &vouch{header: encodeObject(movedMs), members: movedMs}); err != nil {
		t.Fatal(err)
	}
	if err := whole.decode(encodeObject(movedMs)); err != nil {
		t.Fatal(err)
	}
	if a, b := headerJSON(&got), headerJSON(&whole); !bytes.Equal(a, b) {
		t.Fatalf("AC4: the header decoded by member\n%s\nwant\n%s", a, b)
	}
	if len(got.Accepted) != 2 || got.DriverLease.Epoch != 4 {
		t.Fatalf("AC4: the members decoded by member differ: %+v", got)
	}
}
