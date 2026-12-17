package driver

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC2SelectionAndCoolingChooseTheSameOnTheActiveSetAndPinnedEvents(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	if a, b := lastSelected(full), lastSelected(reduced); !reflect.DeepEqual(a, b) || a["gemini"] == 0 || a["claude"] == 0 {
		t.Fatalf("AC2: last selections: full %v reduced %v", a, b)
	}
	p := &kernel.Process{}
	p.Agents = map[string]kernel.Agent{}
	for _, name := range historytest.Agents {
		p.Agents[name] = kernel.Agent{Family: name, Launch: []string{name}, SuitedTo: []string{"code"}}
	}
	p.Workflows = historytest.Process().Workflows
	st := p.Workflows["delivery"].Stations["code"]
	for _, pool := range [][]string{historytest.Agents, {"claude", "codex", "gemini"}, {"codex", "claude"}} {
		q := *p
		q.Agents = map[string]kernel.Agent{}
		for _, name := range pool {
			q.Agents[name] = p.Agents[name]
		}
		for _, host := range []string{"nuc", "elsewhere"} {
			for _, item := range []string{x.Active, x.Leased} {
				a, _ := SelectItem(&q, full, full.Items[item], st, nil, everything, full.Cooling(host, x.Now))
				b, _ := SelectItem(&q, reduced, reduced.Items[item], st, nil, everything, reduced.Cooling(host, x.Now))
				if !reflect.DeepEqual(a, b) {
					t.Fatalf("AC2: %v on %s for %s:\nfull    %+v\nreduced %+v", pool, host, item, a, b)
				}
				if a.Chosen == "" || a.Chosen == "codex" {
					t.Fatalf("AC2: %v chose %q while codex cools", pool, a.Chosen)
				}
			}
		}
	}
}

func cleanupControl(t *testing.T) string {
	t.Helper()
	control := testutil.TempDir(t)
	gitIn(t, control, "init", "-q", "-b", "main")
	gitIn(t, control, "commit", "-q", "--allow-empty", "-m", "landed")
	wt := filepath.Join(testutil.TempDir(t), "wt")
	if err := os.MkdirAll(filepath.Join(control, ".satelle"), 0o700); err != nil {
		t.Fatal(err)
	}
	local := fmt.Sprintf("[members.self]\ncheckout = %q\nworktrees = %q\n", control, wt)
	if err := os.WriteFile(filepath.Join(control, ".satelle", "members.local.toml"), []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	return control
}

func cleanedRows(t *testing.T, f *factory.Factory, id string) int {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range s.IndexByOperation(factory.OpTrainCleaned) {
		if r.Item == id {
			n++
		}
	}
	return n
}

func TestAC3CleanupRecordsTrainCleanedAndANewDriverDoesNotCleanAgain(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	control := cleanupControl(t)
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !factory.ActiveSet(s)[x.Landed] || cleanedRows(t, x.Factory, x.Landed) != 0 {
		t.Fatal("AC3: the landed candidate is cleaned or inactive before cleanup")
	}
	var first bytes.Buffer
	(&Train{Ledger: x.Factory, Actor: "m1", Control: control, Log: &first}).cleanup(s, &policy.Policy{}, s.Items[x.Landed])
	if !strings.Contains(first.String(), x.Landed+": cleaned the landed stories' worktrees and branches") || strings.Contains(first.String(), "not recorded") {
		t.Fatalf("AC3: the cleanup:\n%s", first.String())
	}
	if cleanedRows(t, x.Factory, x.Landed) != 1 {
		t.Fatal("AC3: cleanup recorded no train.cleaned")
	}
	if err := os.RemoveAll(filepath.Join(control, ".satelle", "runtime", "trains")); err != nil {
		t.Fatal(err)
	}
	s, _ = x.Factory.Snapshot()
	var again bytes.Buffer
	(&Train{Ledger: x.Factory, Actor: "m1", Control: control, Log: &again}).cleanup(s, &policy.Policy{}, s.Items[x.Landed])
	if again.Len() != 0 || cleanedRows(t, x.Factory, x.Landed) != 1 {
		t.Fatalf("AC3: a new driver cleaned a candidate already cleaned:\n%s", again.String())
	}
}

func TestAC3ACandidateLandedBeforeTrainCleanedIsCleanedOnceByTheFirstSweep(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	control := cleanupControl(t)
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	marked := &Train{Control: control}
	marked.markCleaned(x.Landed, marked.cleanedMark(x.Landed))
	var upgraded bytes.Buffer
	(&Train{Ledger: x.Factory, Actor: "m1", Control: control, Log: &upgraded}).cleanup(s, &policy.Policy{}, s.Items[x.Landed])
	if strings.Contains(upgraded.String(), "cleaned the landed stories") || cleanedRows(t, x.Factory, x.Landed) != 1 {
		t.Fatalf("AC3: a candidate the old driver cleaned was cleaned again or not recorded:\n%s", upgraded.String())
	}

	y := historytest.Build(t, testutil.TempDir(t))
	control = cleanupControl(t)
	s, _ = y.Factory.Snapshot()
	var fresh bytes.Buffer
	sweep := &Train{Ledger: y.Factory, Actor: "m1", Control: control, Log: &fresh}
	sweep.cleanup(s, &policy.Policy{}, s.Items[y.Landed])
	sweep.cleanup(s, &policy.Policy{}, s.Items[y.Landed])
	if strings.Count(fresh.String(), "cleaned the landed stories") != 1 || cleanedRows(t, y.Factory, y.Landed) != 1 {
		t.Fatalf("AC3: an uncleaned landed candidate is cleaned once and recorded:\n%s", fresh.String())
	}
}

type flakyCleaned struct {
	*factory.Factory
	fails int
}

func (l *flakyCleaned) TrainCleaned(actor, id string) error {
	if l.fails > 0 {
		l.fails--
		return errors.New("hub unreachable")
	}
	return l.Factory.TrainCleaned(actor, id)
}

func TestAC3ATrainCleanedTheLedgerRefusedIsRecordedByTheNextSweepWithoutCleaningAgain(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	control := cleanupControl(t)
	s, err := x.Factory.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	sweep := &Train{Ledger: &flakyCleaned{Factory: x.Factory, fails: 1}, Actor: "m1", Control: control, Log: &log}
	sweep.cleanup(s, &policy.Policy{}, s.Items[x.Landed])
	if !strings.Contains(log.String(), "train.cleaned not recorded: hub unreachable") || cleanedRows(t, x.Factory, x.Landed) != 0 {
		t.Fatalf("AC3: the refused record:\n%s", log.String())
	}
	sweep.cleanup(s, &policy.Policy{}, s.Items[x.Landed])
	if strings.Count(log.String(), "cleaned the landed stories") != 1 || cleanedRows(t, x.Factory, x.Landed) != 1 {
		t.Fatalf("AC3: the next sweep cleaned again or did not record train.cleaned:\n%s", log.String())
	}
	s, _ = x.Factory.Snapshot()
	if !s.Items[x.Landed].Train.Cleaned {
		t.Fatal("AC3: the candidate is not marked cleaned")
	}
}

func TestAC4DriverItemReadersAnswerOnTheActiveSetAsOnTheFullChain(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	historytest.Extend(t, &x)
	full, reduced := historytest.Snapshot(t, x)
	ids := func(list []*factory.Item) []string {
		var out []string
		for _, it := range list {
			out = append(out, it.ID)
		}
		return out
	}
	if a, b := ids(items(full)), ids(items(reduced)); !reflect.DeepEqual(a, b) || !slices.Contains(a, x.Done) || !slices.Contains(a, x.Candidate) {
		t.Fatalf("AC4: items: full %v reduced %v", a, b)
	}
	a, aerr := DrySweep(full, &policy.Policy{}, x.Now)
	b, berr := DrySweep(reduced, &policy.Policy{}, x.Now)
	if aerr != nil || berr != nil || !reflect.DeepEqual(a, b) || len(a) == 0 {
		t.Fatalf("AC4: DrySweep: full %q %v\nreduced %q %v", a, aerr, b, berr)
	}
	if got := fateOf(full, x.Returned, x.ReturnedEpoch); got != fateTaken {
		t.Fatalf("AC4: the lapsed session's fate on the full chain: %v", got)
	}
	if got := launchedAgent(full, x.Returned, x.ReturnedEpoch, "dev"); got != "gemini" {
		t.Fatalf("AC4: the launched agent on the full chain: %q", got)
	}
	if got := lastReturn(full, x.Factory, x.Returned); len(got) != 1 || got[0].Gate != "unit" {
		t.Fatalf("AC4: the last return on the full chain: %+v", got)
	}
	failure := func(s *factory.State) failing { return (&step{s: s, it: s.Items[x.Candidate]}).failure() }
	if got := failure(full); !slices.Equal(got.Gates, []string{"unit"}) {
		t.Fatalf("AC4: the candidate's failure on the full chain: %+v", got)
	}
	if a, b := failure(full), failure(reduced); !reflect.DeepEqual(a, b) {
		t.Fatalf("AC4: step.failure: full %+v reduced %+v", a, b)
	}
	for _, id := range slices.Sorted(maps.Keys(full.Items)) {
		it := full.Items[id]
		if it.Done || it.Cancelled {
			continue
		}
		for epoch := uint64(0); epoch <= it.Epoch+1; epoch++ {
			if a, b := fateOf(full, id, epoch), fateOf(reduced, id, epoch); a != b {
				t.Fatalf("AC4: fate of %s epoch %d: full %v reduced %v", id, epoch, a, b)
			}
			if a, b := launchedAgent(full, id, epoch, "agent:claude"), launchedAgent(reduced, id, epoch, "agent:claude"); a != b {
				t.Fatalf("AC4: launched agent of %s epoch %d: full %q reduced %q", id, epoch, a, b)
			}
		}
		if a, b := lastReturn(full, x.Factory, id), lastReturn(reduced, x.Factory, id); !reflect.DeepEqual(a, b) {
			t.Fatalf("AC4: last return of %s: full %+v reduced %+v", id, a, b)
		}
	}
}
