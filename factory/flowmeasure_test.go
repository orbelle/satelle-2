package factory_test

import (
	"slices"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/flowfixture"
)

var fixedNow = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

func day(d, h int) time.Time { return flowfixture.Day(fixedNow, d, h) }

func fixedLedger(window, stale string, limit int) *factory.State {
	return flowfixture.Ledger(fixedNow, window, stale, limit)
}

func TestAC4VelocityOpenWorkAndOldestFromAFixedLedger(t *testing.T) {
	s := fixedLedger("10d", "5d", 50)
	p := s.Period(fixedNow.Add(-10*24*time.Hour), fixedNow)
	if p.Raised != 4 || p.Done != 3 || p.RaisedPerDay != 0.4 || p.DonePerDay != 0.3 {
		t.Fatalf("AC4: velocity raised %d (%.2f/day), done %d (%.2f/day)", p.Raised, p.RaisedPerDay, p.Done, p.DonePerDay)
	}
	if p.MedianToDoneSeconds != (4*24*time.Hour).Seconds() || p.MedianToDone != "4d0h" {
		t.Fatalf("AC4: median raise to done %v %q", p.MedianToDoneSeconds, p.MedianToDone)
	}
	w := s.OpenWork(fixedNow)
	if w.Open != 1 || w.Limit != 50 || w.Active != 2 || w.Backlog != 1 {
		t.Fatalf("AC4: open work %+v", w)
	}
	if w.OldestActive == nil || w.OldestActive.ID != "sto_f" || w.OldestActive.Age != "14d0h" ||
		w.OldestBacklog == nil || w.OldestBacklog.ID != "sto_d" || w.OldestBacklog.Age != "6d0h" {
		t.Fatalf("AC4: oldest in progress %+v, in backlog %+v", w.OldestActive, w.OldestBacklog)
	}
}

func TestAC4StationDwellReturnsAndWaitingFromAFixedLedger(t *testing.T) {
	s := fixedLedger("10d", "", 0)
	p := s.Period(fixedNow.Add(-10*24*time.Hour), fixedNow)
	want := map[string]struct {
		visits int
		median string
	}{"backlog": {3, "18h0m"}, "code": {3, "24h0m"}, "unit": {4, "24h0m"}}
	if len(p.Stations) != 3 {
		t.Fatalf("AC4: stations %+v", p.Stations)
	}
	for _, sp := range p.Stations {
		w := want[sp.Station]
		if sp.Visits != w.visits || sp.MedianDwell != w.median {
			t.Fatalf("AC4: %s visits %d dwell %s, want %d %s", sp.Station, sp.Visits, sp.MedianDwell, w.visits, w.median)
		}
		if sp.Station == "unit" && (len(sp.Returns) != 1 || sp.Returns[0] != (factory.GateCount{Gate: "unit", Count: 1})) {
			t.Fatalf("AC4: returns from unit %+v", sp.Returns)
		}
	}
	now := s.StationsNow(fixedNow)
	if len(now) != 2 || now[0].Station != "backlog" || now[0].Waiting != 1 || now[0].OldestWait.ID != "sto_d" ||
		now[1].Station != "code" || now[1].Waiting != 2 || now[1].OldestWait.ID != "sto_f" || now[1].OldestWait.Age != "14d0h" {
		t.Fatalf("AC4: waiting now %+v", now)
	}
}

func TestAC4SinceSplitsEachMeasureAtAPointOrAnAppliedRevision(t *testing.T) {
	s := fixedLedger("10d", "", 0)
	for _, ref := range []string{"2026-12-15", flowfixture.Revision[:7]} {
		point, err := s.PointInTime(ref)
		if err != nil || !point.Equal(day(15, 0)) {
			t.Fatalf("AC4: %s is %v (%v)", ref, point, err)
		}
	}
	before, after := s.Period(day(5, 0), day(15, 0)), s.Period(day(15, 0), fixedNow)
	if before.Raised != 3 || before.Done != 2 || after.Raised != 1 || after.Done != 1 {
		t.Fatalf("AC4: before %d raised %d done, after %d raised %d done", before.Raised, before.Done, after.Raised, after.Done)
	}
	if _, err := s.PointInTime("not-a-point"); err == nil {
		t.Fatal("AC4: an unknown point was accepted")
	}
}

func TestAC7StaleItemsAndComplexityPerDoneStory(t *testing.T) {
	s := fixedLedger("10d", "5d", 0)
	stale := s.Stale(fixedNow)
	if len(stale) != 2 || stale[0].ID != "sto_f" || stale[0].Where != factory.WhereInProgress || stale[0].Age != "14d0h" ||
		stale[1].ID != "sto_d" || stale[1].Where != factory.WhereBacklog || stale[1].Age != "6d0h" {
		t.Fatalf("AC7: stale %+v", stale)
	}
	if stale[0].Recovery != "resume it (satelle resume sto_f --why REASON) or recover its session (satelle open sto_f)" ||
		stale[1].Recovery != "cancel it (satelle story cancel sto_d) or park it in backlog (satelle park sto_d)" {
		t.Fatalf("AC7: recoveries %q, %q", stale[0].Recovery, stale[1].Recovery)
	}
	p := s.Period(fixedNow.Add(-10*24*time.Hour), fixedNow)
	var ids []string
	for _, c := range p.Complexity {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"sto_c", "sto_a", "sto_b"}) {
		t.Fatalf("AC7: complexity rows %v", ids)
	}
	a := p.Complexity[1]
	if a.ReworkRounds != 1 || !slices.Equal(a.Revisited, []string{"code", "unit"}) || p.Complexity[0].ReworkRounds != 0 ||
		len(p.Complexity[2].Revisited) != 0 || p.MedianReworkRounds != 0 || p.StoriesWithRevisits != 1 {
		t.Fatalf("AC7: complexity %+v, median rework %v, revisits %d", p.Complexity, p.MedianReworkRounds, p.StoriesWithRevisits)
	}
}

func TestAC8NoFlowKeysListNothingStale(t *testing.T) {
	s := fixedLedger("", "", 0)
	if stale := s.Stale(fixedNow); stale != nil {
		t.Fatalf("AC8: stale listed with no stale_age: %+v", stale)
	}
	if d, text := s.FlowWindow(); d != 0 || text != "" {
		t.Fatalf("AC8: a window with none declared: %v %q", d, text)
	}
	if s.OpenLimit() != 0 {
		t.Fatalf("AC8: a limit with none declared: %d", s.OpenLimit())
	}
}

func addEvent(s *factory.State, at time.Time, op, id, station string) {
	s.Events = append(s.Events, factory.Event{Sequence: uint64(len(s.Events) + 1), At: at.UTC().Format(time.RFC3339Nano),
		Actor: "owner", Operation: op, Subject: id, Station: station, Evidence: "{}"})
	s.Sequence = uint64(len(s.Events))
}

func TestAC4StoriesClosedOrRecordedDoneCountAtTheEventThatFinishedThem(t *testing.T) {
	s := fixedLedger("10d", "", 0)
	s.Items["sto_g"] = &factory.Item{ID: "sto_g", Kind: "story", Member: "self", Workflow: "delivery", Station: "code", Done: true, Revision: "r"}
	addEvent(s, day(12, 0), "story.new", "sto_g", "")
	addEvent(s, day(12, 0), "item.place", "sto_g", "backlog")
	addEvent(s, day(13, 0), factory.OpAdvance, "sto_g", "code")
	addEvent(s, day(17, 0), factory.OpStoryClose, "sto_g", "code")
	s.Items["sto_h"] = &factory.Item{ID: "sto_h", Kind: "story", Member: "self", Workflow: "delivery", Done: true, Revision: "r"}
	addEvent(s, day(13, 0), "story.new", "sto_h", "")
	addEvent(s, day(14, 0), factory.OpStoryDone, "sto_h", "")
	p := s.Period(fixedNow.Add(-10*24*time.Hour), fixedNow)
	if p.Raised != 6 || p.Done != 5 || p.DonePerDay != 0.5 {
		t.Fatalf("AC4: velocity raised %d done %d (%.2f/day), want 6 raised and 5 done", p.Raised, p.Done, p.DonePerDay)
	}
	done := map[string]string{}
	for _, c := range p.Complexity {
		done[c.ID] = c.Done
	}
	if done["sto_g"] != day(17, 0).Format(time.RFC3339) || done["sto_h"] != day(14, 0).Format(time.RFC3339) {
		t.Fatalf("AC4: done times %v, want sto_g at its close and sto_h at its story done", done)
	}
	before := s.Period(day(5, 0), day(15, 0))
	if before.Done != 3 {
		t.Fatalf("AC4: sto_g closed on day 17 was counted done before day 15: %d done", before.Done)
	}
}

func TestAC4InboxStoriesWaitAsTheirOwnRow(t *testing.T) {
	s := fixedLedger("10d", "", 0)
	s.Items["sto_i"] = &factory.Item{ID: "sto_i", Kind: "story", Member: "self", Workflow: "delivery"}
	addEvent(s, day(17, 0), "story.new", "sto_i", "")
	var inbox *factory.StationNow
	for _, sn := range s.StationsNow(fixedNow) {
		if sn.Station == factory.InboxStation {
			inbox = &sn
		}
	}
	if inbox == nil || inbox.Waiting != 1 || inbox.OldestWait == nil || inbox.OldestWait.ID != "sto_i" || inbox.OldestWait.Age != "3d0h" {
		t.Fatalf("AC4: inbox row %+v", inbox)
	}
}

func TestAC1OpenWorkCountsTheLimitInForceAtTheGivenTime(t *testing.T) {
	s := fixedLedger("10d", "", 1)
	s.Policy.OpenDays = 7
	at := day(17, 0)
	if got := s.OpenLimitAt(at); got.Done != 3 || got.Limit != 3 {
		t.Fatalf("AC1: limit in force at day 17 %+v", got)
	}
	if w := s.OpenWork(at); w.Limit != 3 {
		t.Fatalf("AC1: open work at day 17 counts limit %d, not the limit in force at that time", w.Limit)
	}
	if w := s.OpenWork(fixedNow.AddDate(1, 0, 0)); w.Limit != 1 {
		t.Fatalf("AC1: open work a year on counts limit %d, want the floor 1", w.Limit)
	}
}
