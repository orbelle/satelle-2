package store_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/store"
)

func recorded(t *testing.T, id string, minutes int, with ...func(*cloud.SessionRecord)) json.RawMessage {
	t.Helper()
	began := time.Now().Add(-time.Hour).Truncate(time.Second)
	s := cloud.SessionRecord{ID: id, Program: "quill", Started: began, Last: began.Add(time.Duration(minutes) * time.Minute), Until: began.Add(24 * time.Hour)}
	for _, one := range with {
		one(&s)
	}
	raw, err := json.Marshal(s)
	must(t, err)
	return raw
}

func logged(at string) func(*cloud.SessionRecord) {
	return func(s *cloud.SessionRecord) { s.Log = at }
}

func (d *desk) recordsOf(t *testing.T) (all []string) {
	t.Helper()
	list, err := d.hub.Sessions(t.Context(), d.prime, "trial", "")
	must(t, err)
	for _, s := range list.Sessions {
		all = append(all, fmt.Sprintf("%s of %s on %s: %s", s.ID, s.Person, s.Machine, s.Log))
	}
	slices.Sort(all)
	return all
}

func TestALaterRecordOfASessionTakesThePlaceOfTheEarlierOne(t *testing.T) {
	t.Parallel()
	d := manned(t)
	gives := func(who store.Machine, records ...json.RawMessage) {
		t.Helper()
		answers := d.with(t, who, cloud.Beat{Sessions: records}).Sessions
		if len(answers) != len(records) || slices.ContainsFunc(answers, func(a cloud.SessionAnswer) bool { return !a.Kept }) {
			t.Errorf("of %d records %+v are kept", len(records), answers)
		}
	}
	holds := func(when string, want ...string) {
		t.Helper()
		if got := d.recordsOf(t); !slices.Equal(got, want) {
			t.Errorf("%s the records are\n%q\nand not\n%q", when, got, want)
		}
	}
	gives(d.prime, recorded(t, "one", 1, logged("first")))
	gives(d.prime, recorded(t, "one", 2, logged("second")))
	holds("after a later call", "one of ann on nut: second")
	gives(d.prime, recorded(t, "one", 4, logged("fourth")), recorded(t, "one", 3, logged("third")))
	holds("after a call with two of one session", "one of ann on nut: fourth")
	gives(d.prime, recorded(t, "one", 1, logged("first")))
	holds("after an old one that comes again", "one of ann on nut: fourth")
	gives(d.joined(t, d.ann.ID, cloud.ByPerson), recorded(t, "one", 5, logged("fifth")))
	holds("after the machine signed in anew", "one of ann on nut: fifth")

	bo, _ := d.joins("bo", "developer")
	gives(d.joined(t, bo.ID, cloud.ByPerson), recorded(t, "one", 6, logged("of bo")))
	other := d.joined(t, d.ann.ID, cloud.ByPerson)
	cloudtest.Exec(t, d.Owner, fmt.Sprintf("UPDATE cloud.credentials SET machine = 'attic' WHERE id = %d", other.Host))
	gives(other, recorded(t, "one", 7, logged("of the attic")))
	holds("with the same ID from another person and another machine", "one of ann on attic: of the attic", "one of ann on nut: fifth", "one of bo on nut: of bo")
}

func TestARefusedRecordLeavesTheRestOfTheCallAsItIs(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	d.with(t, d.prime, cloud.Beat{Term: d.term, Gives: []cloud.Lease{{Event: 7, Host: d.prime.Host}}})
	lease := d.with(t, d.prime, cloud.Beat{Term: d.term}).Leases[0].ID
	cloudtest.Exec(t, d.Owner, "UPDATE cloud.leases SET until = clock_timestamp()")
	large := recorded(t, "large", 1, logged(strings.Repeat("x", cloud.SessionMost)))
	n := d.with(t, d.prime, cloud.Beat{Term: d.term, Holds: []cloud.Lease{{ID: lease}}, Sessions: []json.RawMessage{
		recorded(t, "one", 1), large, json.RawMessage(`{"id":"odd","prompt":"Write an ode"}`), recorded(t, "nul", 1, logged("a\x00b"))}})
	if !n.Prime || len(n.Leases) != 1 || n.Leases[0].Milliseconds <= 0 {
		t.Errorf("beside records that are refused the lease is not renewed: %+v", n)
	}
	var said []string
	for _, a := range n.Sessions {
		said = append(said, fmt.Sprint(a.N, " ", a.ID, " ", a.Kept, " ", a.Why != ""))
	}
	if want := []string{"0 one true false", "1 large false true", "2 odd false true", "3 nul true false"}; !slices.Equal(said, want) {
		t.Errorf("the records are answered %q, and not %q", said, want)
	}
	if got, want := d.recordsOf(t), []string{"nul of ann on nut: a\x00b", "one of ann on nut: "}; !slices.Equal(got, want) {
		t.Errorf("the records are %q, and not %q", got, want)
	}
}
