package frame

import (
	"reflect"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func rowsByID(stories []Story) map[string]Story {
	out := map[string]Story{}
	for _, st := range stories {
		out[st.ID] = st
	}
	return out
}

func TestAC4TheFrameOnTheActiveSetDiffersOnlyInFinishedRowsFields(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	set := Settings{Now: x.Now, Host: "nuc"}
	a, b := Build(full, set), Build(reduced, set)
	if !reflect.DeepEqual(a.Ledger, b.Ledger) || !reflect.DeepEqual(a.Counts, b.Counts) || !reflect.DeepEqual(a.Candidates, b.Candidates) ||
		!reflect.DeepEqual(a.Approvals, b.Approvals) || !reflect.DeepEqual(a.Agents, b.Agents) || !reflect.DeepEqual(a.Backups, b.Backups) ||
		!reflect.DeepEqual(a.Flow, b.Flow) || len(a.Stories) != len(b.Stories) {
		t.Fatalf("AC4: frames differ beyond finished rows:\nfull    %+v\nreduced %+v", a, b)
	}
	for i := range a.Stories {
		if a.Stories[i].ID != b.Stories[i].ID {
			t.Fatalf("AC4: row order differs at %d: %s %s", i, a.Stories[i].ID, b.Stories[i].ID)
		}
	}
	fullRows, reducedRows := rowsByID(a.Stories), rowsByID(b.Stories)
	finished := []string{x.Done, x.Cancelled, x.CleanedStories[0], x.CleanedStories[1]}
	for _, id := range finished {
		f, r := fullRows[id], reducedRows[id]
		if f.ID != r.ID || f.Title != r.Title || f.State != r.State || f.Station != r.Station || f.Progress != r.Progress ||
			f.WouldRefuse != r.WouldRefuse || f.Candidate != r.Candidate || !reflect.DeepEqual(f.Who, r.Who) || !reflect.DeepEqual(f.Hold, r.Hold) {
			t.Fatalf("AC4: finished row %s:\nfull    %+v\nreduced %+v", id, f, r)
		}
		if r.Member != "" || len(r.Tags) != 0 || r.Category != "" || r.Criteria != 0 || r.Round != 0 || r.Rejections != 0 ||
			len(r.Route) != 0 || len(r.Events) != 0 {
			t.Fatalf("AC4: finished row %s keeps fields held at the hub: %+v", id, r)
		}
		if f.Member == "" || f.Category == "" || len(f.Tags) == 0 {
			t.Fatalf("AC4: the full row of %s lacks the fields the difference names: %+v", id, f)
		}
	}
	if r := reducedRows[x.Done]; r.State != "done" || r.Station != "done" || r.Progress != 1 {
		t.Fatalf("AC4: done row %+v", r)
	}
	if r := reducedRows[x.Cancelled]; r.State != "cancelled" || r.Station != "code" || len(fullRows[x.Cancelled].Events) == 0 {
		t.Fatalf("AC4: cancelled row %+v, full %+v", r, fullRows[x.Cancelled])
	}
	for _, id := range append([]string{x.Leased, x.Active}, x.LandedStories...) {
		if !reflect.DeepEqual(fullRows[id], reducedRows[id]) {
			t.Fatalf("AC4: active-set row %s differs:\nfull    %+v\nreduced %+v", id, fullRows[id], reducedRows[id])
		}
	}
	leased := reducedRows[x.Leased]
	if leased.State != "running" || leased.Who == nil || leased.Who.Host != "nuc" || leased.Who.Session != "s-fixture" ||
		leased.Who.Agent != "dev" || leased.Who.InsteadOf != "codex" || len(leased.Events) == 0 {
		t.Fatalf("AC4: the leased row's who is read from its held claim: %+v %+v", leased, leased.Who)
	}
	mineFull, mineReduced := Build(full, Settings{Now: x.Now, Host: "nuc", Mine: "bob"}), Build(reduced, Settings{Now: x.Now, Host: "nuc", Mine: "bob"})
	if len(mineFull.Stories) != len(a.Stories) || len(mineFull.Stories) != len(mineReduced.Stories) {
		t.Fatalf("AC4: --mine lists %d on the full chain and %d reduced", len(mineFull.Stories), len(mineReduced.Stories))
	}
	for i := range mineFull.Stories {
		if mineFull.Stories[i].ID != mineReduced.Stories[i].ID {
			t.Fatalf("AC4: --mine differs at %d", i)
		}
	}
	if other := Build(reduced, Settings{Now: x.Now, Host: "nuc", Mine: "dev"}); len(other.Stories) != 0 {
		t.Fatalf("AC4: --mine for a principal who raised nothing: %+v", other.Stories)
	}
}

func TestAC5TheWouldRefuseCountReadsTheChainOnlyAtTheHubAndOnTheActiveSet(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	obs, err := full.Observations(factory.OpWouldRefuse)
	if err != nil {
		t.Fatal(err)
	}
	inChain, inLog := 0, 0
	for _, o := range obs {
		if o.Subject != x.Leased {
			continue
		}
		if o.Sequence != 0 {
			inChain++
		} else {
			inLog++
		}
	}
	if inChain != 1 || inLog != 1 {
		t.Fatalf("AC5: the fixture names the leased story in %d chain events and %d log lines", inChain, inLog)
	}
	set := Settings{Now: x.Now, Host: "nuc"}
	hub, replica := rowsByID(Build(full, set).Stories), rowsByID(Build(reduced, set).Stories)
	if hub[x.Leased].WouldRefuse != 1 || replica[x.Leased].WouldRefuse != 1 {
		t.Fatalf("AC5: would-refuse counts: hub %d, reduced %d", hub[x.Leased].WouldRefuse, replica[x.Leased].WouldRefuse)
	}
	if hub[x.Cancelled].WouldRefuse != 1 || replica[x.Cancelled].WouldRefuse != 1 {
		t.Fatalf("AC5: a finished story's chain would-refuse: hub %d, reduced %d", hub[x.Cancelled].WouldRefuse, replica[x.Cancelled].WouldRefuse)
	}
}

func TestAC4CandidatesAndApprovalsOnTheActiveSetAreAsOnTheFullChain(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	historytest.Extend(t, &x)
	full, reduced := historytest.Snapshot(t, x)
	a, b := candidates(full, x.Now), candidates(reduced, x.Now)
	if len(a) != 1 || a[0].ID != x.Candidate || !reflect.DeepEqual(a[0].Stories, x.Carried) || !reflect.DeepEqual(a, b) {
		t.Fatalf("AC4: candidates:\nfull    %+v\nreduced %+v", a, b)
	}
	p, q := approvals(full), approvals(reduced)
	if len(p) != 1 || p[0].ID != x.Request || len(p[0].Options) != 2 || !reflect.DeepEqual(p, q) {
		t.Fatalf("AC4: approvals:\nfull    %+v\nreduced %+v", p, q)
	}
	set := Settings{Now: x.Now, Host: "nuc"}
	if f, r := Build(full, set), Build(reduced, set); !reflect.DeepEqual(f.Candidates, r.Candidates) || !reflect.DeepEqual(f.Approvals, r.Approvals) ||
		len(f.Candidates) != 1 || len(f.Approvals) != 1 {
		t.Fatalf("AC4: the frame's candidates and approvals:\nfull    %+v %+v\nreduced %+v %+v", f.Candidates, f.Approvals, r.Candidates, r.Approvals)
	}
}
