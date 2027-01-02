package host

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

func (m *member) holdsAll() bool {
	m.t.Helper()
	whole, err := m.store.whole()
	must(m.t, err)
	return whole
}

func TestOnlyAMachineThatLeadsReadsTheWholeLedger(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	t.Setenv("PATH", os.Getenv("PATH"))
	w := newSmall(t)
	w.put(map[string]string{"workflows/rules.toml": roleList + onlyRule})
	a := s.member(w, false)
	_, err := a.Join(t.Context(), a.server, "")
	must(t, err)
	a.events(700)
	must(t, a.send(t.Context()))
	joins := func(as string) func(m *member) error {
		return func(m *member) error {
			_, err := m.Join(t.Context(), m.server, as)
			return err
		}
	}
	starts := func(roles ...string) func(m *member) error {
		return func(m *member) error {
			must(t, m.Close())
			err := Start{Server: m.server, Root: m.Root, CanRun: roles}.join(t.Context())
			must(t, err)
			m.Factory, err = OpenToJoin(m.Root)
			return err
		}
	}
	for name, c := range map[string]struct {
		do    func(m *member) error
		whole bool
	}{
		"joined to work":                        {joins(staff.Work), false},
		"joined to watch":                       {joins(staff.Watch), false},
		"joined without a word":                 {joins(""), false},
		"joined to lead":                        {joins(staff.Lead), true},
		"started to work":                       {starts("worker"), false},
		"started with no role":                  {starts(), false},
		"started to lead":                       {starts(staff.Lead), true},
		"started to lead by the name of before": {starts("worker", engine.Orchestrator), true},
	} {
		m := s.member(w.clone(), false)
		calls := m.countsCalls()
		must(t, c.do(m))
		_, _, paths := calls.sofar()
		if read := paths[cloud.EventsPath] != 0; read != c.whole || m.holdsAll() != c.whole {
			t.Errorf("a machine %s called for %v and holds all: %v", name, paths, m.holdsAll())
		}
		if c.whole && !slices.Equal(m.events0(), a.events0()) {
			t.Errorf("a machine %s holds another ledger", name)
		}
		if now, err := m.Joined(); err != nil || now.Whole != c.whole || now.Unsent != 0 {
			t.Errorf("a machine %s says %+v, %v", name, now, err)
		}
	}
}

func TestAMachineNamedPrimeDecidesNothingUntilItHasReadTheLedger(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	a, b, lead, goesOn := s.takingOver("")
	b.actsAtNoTimeFor(pastTheLease)
	s.stillLeads(lead, b)
	if b.holdsAll() || len(b.events0()) != 0 {
		t.Errorf("before it has read it holds %d events", len(b.events0()))
	}
	before := a.events0()
	goesOn(false)
	b.until("it has taken over", b.mayAct)
	if now := b.events0(); !b.holdsAll() || len(now) < len(before) || !slices.Equal(now[:len(before)], before) {
		t.Errorf("it took over with %d events of %d", len(now), len(before))
	}
	b.raise("sto_2")
	b.until("it leads the work", func() bool { return b.ended("sto_2") })
	s.stillLeads(lead, b)
	b.sentAll()
	b.stop()
	other, err := engine.Open(b.store, "another", time.Now)
	must(t, err)
	var mine, its engine.State
	b.Book.View(func(_ engine.Applied, state engine.State) { mine = state })
	other.View(func(_ engine.Applied, state engine.State) { its = state })
	if !reflect.DeepEqual(asText(t, mine), asText(t, its)) {
		t.Error("what it knows is not what the ledger says")
	}
}

func asText(t *testing.T, state engine.State) (items []string) {
	t.Helper()
	for _, id := range state.Order {
		text, err := json.Marshal(state.Items[id])
		must(t, err)
		items = append(items, string(text))
	}
	return items
}

func TestReadingTheLedgerGoesOnWhereItBrokeOffAndTheRoleGoesBack(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	w := newSmall(t)
	w.apply()
	w.events(1100)
	a, b := s.member(w, false), s.member(w.clone(), false)
	_, err := a.Join(t.Context(), a.server, "")
	must(t, err)
	a.serve()
	a.says("this machine is prime under number")
	a.sentAll()
	a.stop()
	_, err = b.Join(t.Context(), b.server, "")
	must(t, err)
	var mu sync.Mutex
	var froms []string
	breaks := true
	asked := func(r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != cloud.EventsPath {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if froms = append(froms, r.URL.Query().Get("after")); breaks && len(froms) > 1 {
			panic(http.ErrAbortHandler)
		}
	}
	b.asked.Store(&asked)
	b.serve()
	b.until("its reading breaks off", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(froms) > 1
	})
	a.serve()
	b.until("the role goes to the other machine", func() bool {
		if b.mayAct() {
			t.Fatal("it acts as prime with a part of the ledger")
		}
		return strings.Contains(b.said.String(), "(machine 1) is prime under number")
	})
	kept := b.events0()
	if b.holdsAll() || len(kept) == 0 || len(kept) >= 1100 {
		t.Fatalf("it kept %d events, and holds all: %v", len(kept), b.holdsAll())
	}
	mu.Lock()
	breaks = false
	froms = nil
	mu.Unlock()
	a.stop()
	b.until("it has taken over", b.mayAct)
	mu.Lock()
	defer mu.Unlock()
	if want := kept[len(kept)-1].Sequence; len(froms) == 0 || froms[0] != fmt.Sprint(want) {
		t.Errorf("it went on from %q and not from %d", froms, want)
	}
	if !b.holdsAll() {
		t.Error("it leads without the whole ledger")
	}
}

func TestAHubWithoutTheQuestionsGivesTheWholeLedger(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, b := s.carders(1)
	a := fl.hosts[0]
	b.changes.Store(&changing{old: true})
	j, err := b.Join(t.Context(), b.server, staff.Work)
	must(t, err)
	if !j.Whole || !b.holdsAll() {
		t.Errorf("it joined with %+v", j)
	}
	b.serve()
	fl.doesIts(b, "sto_1")
	b.until("it follows the ledger", func() bool { return b.ended("sto_1") })
	b.stop()

	w := a.clone()
	git(t, w.child, "remote", "set-url", "origin", fl.bare)
	later := s.member(w, false)
	_, err = later.Join(t.Context(), later.server, staff.Work)
	must(t, err)
	if later.holdsAll() {
		t.Fatal("it holds all before the hub is an earlier one")
	}
	later.changes.Store(&changing{old: true})
	later.serve()
	fl.doesIts(later, "sto_2")
	if !later.holdsAll() {
		t.Error("it works for an earlier hub without the whole ledger")
	}
}

func TestAServeGoesOnWithTheLedgerThatAJoinFetchedBesideIt(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl, b := s.carders(1)
	a := fl.hosts[0]
	_, err := b.Join(t.Context(), b.server, staff.Work)
	must(t, err)
	b.serve()
	b.says("this machine stands by for work")
	beside, err := OpenToJoin(b.Root)
	must(t, err)
	j, err := beside.Join(t.Context(), b.server, staff.Lead)
	must(t, err)
	must(t, beside.Close())
	if !j.Whole {
		t.Errorf("it joined with %+v", j)
	}
	fl.doesIts(b, "sto_1")
	b.until("its serve follows the whole ledger", func() bool { return b.ended("sto_1") && b.ended("sto_gone0") })
	if a.asideCount()+b.asideCount() != 0 {
		t.Error("events were set aside")
	}
}
