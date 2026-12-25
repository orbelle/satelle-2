package store_test

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
)

func (d *desk) noting() (open []cloud.Issue, turn int64) {
	d.t.Helper()
	open, turn, err := d.server.Noting(d.t.Context(), d.ann.ID, "trial")
	must(d.t, err)
	return open, turn
}

func (d *desk) notes(begun, changed, ended []cloud.Issue) {
	d.t.Helper()
	_, turn := d.noting()
	noted, err := d.server.Note(d.t.Context(), d.ann.ID, "trial", turn, begun, changed, ended)
	must(d.t, err)
	if !noted {
		d.t.Fatal("what one copy alone looked at is not noted")
	}
}

func (d *desk) becomes(i cloud.Issue, what string, level int) {
	d.t.Helper()
	i.Level, i.Entries = level, []cloud.IssueEntry{{What: what, Level: level}}
	d.notes(nil, []cloud.Issue{i}, nil)
}

func (d *desk) seenBy(name string) []cloud.Issue {
	d.t.Helper()
	who, _ := d.signedIn(name)
	return who.In("trial").Issues
}

func (d *desk) issue(id string) cloud.Issue {
	d.t.Helper()
	i, err := d.server.Issue(d.t.Context(), d.ann.ID, "trial", id)
	must(d.t, err)
	return i
}

func inShort(i cloud.Issue) (all []string) {
	for _, e := range i.Entries {
		all = append(all, fmt.Sprintf("%s %d %s", e.What, e.Level, e.Who))
	}
	return all
}

var room = cloud.Issue{Key: "room", Kind: "room", Place: "room", Words: "short of room"}

func TestAnOlderLookNeitherEndsNorDoublesAnIssue(t *testing.T) {
	t.Parallel()
	d := manned(t)
	note := func(turn int64, begun, ended []cloud.Issue) bool {
		t.Helper()
		noted, err := d.server.Note(t.Context(), d.ann.ID, "trial", turn, begun, nil, ended)
		must(t, err)
		return noted
	}
	_, turn := d.noting()
	if first, second := note(turn, []cloud.Issue{room}, nil), note(turn, []cloud.Issue{room}, nil); !first || second {
		t.Errorf("of two copies that saw one trouble begin the first noted it: %t, and the second: %t", first, second)
	}
	open, turn := d.noting()
	if len(open) != 1 {
		t.Fatalf("one trouble has the issues %+v", open)
	}
	other := cloud.Issue{Key: "full", Kind: "full", Place: "idea", Words: "full"}
	if !note(turn, []cloud.Issue{other}, nil) || note(turn, nil, open) {
		t.Error("an older look ended an issue")
	}
	if now, _ := d.noting(); len(now) != 2 || !slices.ContainsFunc(now, func(i cloud.Issue) bool { return i.ID == open[0].ID }) {
		t.Errorf("after an older look the issues are %+v", now)
	}
}

func TestTheRecordOfAnIssueSaysWhatHappenedToItAndWho(t *testing.T) {
	t.Parallel()
	d := manned(t)
	d.joins("bo", "developer")
	bo, _ := d.signedIn("bo")
	clears := func(account int64, id string, level int) {
		t.Helper()
		must(t, d.server.Clear(t.Context(), account, "trial", id, level))
	}
	d.notes([]cloud.Issue{room}, nil, nil)
	first := d.seenBy("bo")[0]
	if !regexp.MustCompile(`^iss_[0-9a-f]{8}$`).MatchString(first.ID) {
		t.Errorf("the ID is %q", first.ID)
	}
	worse := first
	worse.Words = "three wait"
	d.becomes(worse, cloud.IssueWorse, 1)
	clears(bo.ID, first.ID, 0)
	if d.seenBy("bo")[0].Cleared {
		t.Error("a clear of what was less when it was seen hides what got worse since")
	}
	clears(bo.ID, first.ID, 1)
	clears(bo.ID, first.ID, 1)
	if !d.seenBy("bo")[0].Cleared || d.seenBy("ann")[0].Cleared {
		t.Error("a clear does not hold for the one who made it, or holds for another")
	}
	d.becomes(worse, cloud.IssueBetter, 0)
	if !d.seenBy("bo")[0].Cleared {
		t.Error("a clear does not hold once the trouble costs less")
	}
	d.becomes(worse, cloud.IssueWorse, 1)
	if d.seenBy("bo")[0].Cleared {
		t.Error("a clear still holds once the trouble got worse")
	}
	want := []string{"worse 1 ", "cleared 1 bo", "better 0 ", "worse 1 "}
	if seen := d.seenBy("ann")[0]; !slices.Equal(inShort(seen), want) || seen.Words != "three wait" {
		t.Errorf("while it is open a member sees %+v", seen)
	}
	d.notes(nil, nil, d.seenBy("ann"))
	i := d.issue(first.ID)
	if i.Kind != "room" || i.Place != "room" || i.Words != "three wait" || i.Level != 1 || !i.Began.Equal(first.Began) || !slices.Equal(inShort(i), want) {
		t.Errorf("the record is %+v", i)
	}
	last := i.Began
	for _, e := range append(i.Entries, cloud.IssueEntry{At: i.Ended}) {
		if last.IsZero() || !e.At.After(last) {
			t.Errorf("the times of the record are not in order: %+v", i)
		}
		last = e.At
	}
	clears(bo.ID, first.ID, 1)
	if again := d.issue(first.ID); len(again.Entries) != len(want) {
		t.Errorf("one that ended was cleared: %+v", again)
	}
	d.notes([]cloud.Issue{room}, nil, nil)
	if next := d.seenBy("bo"); len(next) != 1 || next[0].ID == first.ID || next[0].Cleared {
		t.Errorf("the same trouble later is %+v", next)
	}
}

func TestWhoIsTakenOutLeavesNoClearedIssue(t *testing.T) {
	t.Parallel()
	d := manned(t)
	bo, _ := d.joins("bo", "developer")
	d.notes([]cloud.Issue{room}, nil, nil)
	id := d.seenBy("ann")[0].ID
	for _, account := range []int64{d.ann.ID, bo.ID} {
		must(t, d.server.Clear(t.Context(), account, "trial", id, 1))
	}
	must(t, d.server.TakeOut(t.Context(), d.ann.ID, "trial", "bo"))
	d.joins("bo", "developer")
	if d.seenBy("bo")[0].Cleared || !d.seenBy("ann")[0].Cleared {
		t.Error("who joins again has the clear of before, or another member lost theirs")
	}
	if got := inShort(d.issue(id)); !slices.Equal(got, []string{"cleared 0 ann", "cleared 0 bo"}) {
		t.Errorf("the record says %q", got)
	}
}

func TestAnEndedIssueIsKeptForNinetyDays(t *testing.T) {
	t.Parallel()
	d := manned(t)
	other := cloud.Issue{Key: "full", Kind: "full", Place: "idea", Words: "full"}
	d.notes([]cloud.Issue{room, other}, nil, nil)
	open, _ := d.noting()
	must(t, d.server.Clear(t.Context(), d.ann.ID, "trial", open[0].ID, 1))
	d.notes(nil, nil, open)
	for i, days := range []int{91, 89} {
		cloudtest.Exec(t, d.Owner, fmt.Sprintf("UPDATE cloud.issues SET ended = clock_timestamp() - interval '%d days' WHERE id = '%s'", days, open[i].ID))
	}
	old, young := open[0].ID, open[1].ID
	if _, err := d.server.Issue(t.Context(), d.ann.ID, "trial", old); !errors.Is(err, cloud.ErrNotFound) {
		t.Errorf("after 91 days it is found: %v", err)
	}
	if i := d.issue(young); i.Ended.After(time.Now().AddDate(0, 0, -88)) {
		t.Errorf("after 89 days it is %+v", i)
	}
	ended, err := d.server.Ended(t.Context(), d.ann.ID, "trial", 0, 10)
	if must(t, err); len(ended) != 1 || ended[0].ID != young {
		t.Errorf("the ended ones are %+v", ended)
	}
	d.notes([]cloud.Issue{room}, nil, nil)
	if left := column(t, connect(t, d.Owner), "SELECT id FROM cloud.issues WHERE ended IS NOT NULL"); strings.Join(left, " ") != young {
		t.Errorf("after the next write the database holds %q", left)
	}
}
