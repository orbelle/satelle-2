package host

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

func (w *trial) openTroubles() (open []engine.Trouble) {
	w.Book.View(func(_ engine.Applied, state engine.State) { open = state.Troubles })
	return open
}

func (w *trial) quill() (found engine.Trouble) {
	for _, t := range w.openTroubles() {
		if strings.HasPrefix(t.Title, "tool quill") {
			return t
		}
	}
	return found
}

func (m *member) ofTrouble(operation string) (found []ledger.Event) {
	m.t.Helper()
	for _, e := range m.events0() {
		if e.Operation == operation && strings.Contains(e.Evidence, "tool quill") {
			found = append(found, e)
		}
	}
	return found
}

func TestAMissingToolIsOneActionThatNamesTheStoriesItStopsUntilItIsThere(t *testing.T) {
	t.Parallel()
	m := alone(t, map[string]string{toolsFile: listOf("quill", "1.2")})
	m.raise("sto_1")
	m.raise("sto_2")
	m.serve()
	both := []string{"sto_1", "sto_2"}
	m.until("one blocker names both stories", func() bool {
		found := m.quill()
		return found.Kind == engine.KindBlocker && slices.Equal(found.Items, both)
	})
	found := m.quill()
	if len(m.openTroubles()) != 1 || found.For != engine.ForOrchestrator || found.By != satelle.Name || len(found.Machines) != 1 || !strings.Contains(found.Reason, "quill is not on the PATH") || found.Since.IsZero() {
		t.Errorf("the open ones are %+v", m.openTroubles())
	}
	m.gets("quill", "1.2")
	m.until("the action is over and both stories end", func() bool { return len(m.openTroubles()) == 0 && m.ended("sto_1") && m.ended("sto_2") })
	raised, ended := m.ofTrouble(engine.OpTroubleRaised), m.ofTrouble(engine.OpTroubleEnded)
	if len(raised) != 1 || len(ended) != 1 || raised[0].Sequence != found.ID || ended[0].Subject != raised[0].Subject {
		t.Errorf("the ledger begins it with %+v and ends it with %+v", raised, ended)
	}
	for _, e := range slices.Concat(raised, m.ofTrouble(engine.OpTroubleChanged), ended) {
		var said engine.Trouble
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil || said.ID != found.ID {
			t.Errorf("%s is about %d, and not %d: %v", e.Operation, said.ID, found.ID, err)
		}
	}
}

func TestAStoryThatJoinsWhatIsMissingIsNamedAndStillGetsItsWork(t *testing.T) {
	t.Parallel()
	fl := newSite(t, cloudtest.Migrated(t)).fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n",
		map[string]string{"small.toml": twoSteps, "rules.toml": seen},
		map[string]string{"one": "echo the store is shut >&2\nexit 1\n", "hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
	m := fl.hosts[0]
	missing := func() (found engine.Trouble) {
		for _, t := range m.openTroubles() {
			if strings.HasPrefix(t.Title, "secret ONE") {
				found = t
			}
		}
		return found
	}
	m.until("the secret is missing", func() bool { return missing().ID != 0 })
	id := missing().ID
	m.raise("sto_1")
	_, err := m.Raise(engine.Raising{Kind: engine.KindLimit, Item: "sto_1", Wrong: "It cannot be tried with the secret"}, id, engine.Actor{Name: "claude", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	must(t, err)
	if now := missing(); now.ID != id || now.Kind != engine.KindLimit || !slices.Equal(now.Stories(), []string{"sto_1"}) || len(now.Items) != 0 {
		t.Errorf("with the story it is %+v", now)
	}
	fl.open("sto_1")
	m.until("the story ends and is no longer named", func() bool { return m.ended("sto_1") && len(missing().Stories()) == 0 })
	if now := missing(); now.ID != id || now.Kind != engine.KindLimit {
		t.Errorf("after the story it is %+v", now)
	}
}

func TestNoTroubleEndsWhileNoMachineIsPrimeOrBeforeANewPrimeHasLooked(t *testing.T) {
	t.Parallel()
	s := newSite(t, cloudtest.Migrated(t))
	fl := s.fleet(2, "", map[string]string{"../tools.toml": listOf("quill", "1.2")}, nil)
	a, b := fl.hosts[0], fl.hosts[1]
	fl.ready()
	a.raise("sto_1")
	a.until("the blocker names both machines and the story", func() bool {
		found := a.quill()
		return found.Kind == engine.KindBlocker && len(found.Machines) == 2 && slices.Equal(found.Items, []string{"sto_1"})
	})
	id := a.quill().ID
	stays := func(when string, m *member) {
		t.Helper()
		if now := m.quill(); now.ID != id || now.Kind != engine.KindBlocker || len(m.ofTrouble(engine.OpTroubleRaised)) != 1 || len(m.ofTrouble(engine.OpTroubleEnded)) != 0 {
			t.Errorf("%s the action %d is %+v", when, id, now)
		}
	}
	a.stop()
	b.says("this machine is prime under number")
	b.until("the next prime has tried to place the story", func() bool { return slices.Equal(b.quill().Machines, []string{b.name()}) })
	stays("under the next prime", b)
	b.stop()
	before := len(b.events0())
	again, err := Open(b.Root)
	must(t, err)
	defer again.Close()
	must(t, again.noteTroubles(t.Context(), b.role.known()))
	if after := len(b.events0()); after != before {
		t.Errorf("a serve that has not looked yet wrote %d events", after-before)
	}
	stays("while no machine is prime", b)
	b.serve()
	b.until("the only machine leads again", func() bool { return b.quill().ID == id && b.role.loops.Load() })
	b.gets("quill", "1.2")
	b.until("the tool is there and the action is over", func() bool { return b.quill().ID == 0 && len(b.ofTrouble(engine.OpTroubleEnded)) == 1 })
	if raised := b.ofTrouble(engine.OpTroubleRaised); len(raised) != 1 || raised[0].Sequence != id {
		t.Errorf("it was raised by %+v", raised)
	}
}

func (m *member) name() string {
	for _, h := range m.role.known() {
		if h.This {
			return h.Name()
		}
	}
	return ""
}
