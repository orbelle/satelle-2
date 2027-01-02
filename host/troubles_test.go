package host

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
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

func (w *trial) withoutONE() (found engine.Trouble) {
	for _, t := range w.openTroubles() {
		if strings.HasPrefix(t.Title, "secret ONE") {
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
	virtually(t, func(t *testing.T) {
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
	})
}

func TestAMachineShortOfMemoryIsOneLimitForTheOrchestratorUntilItTakesWorkAgain(t *testing.T) {
	virtually(t, func(t *testing.T) {
		proc(t)
		stage := t.TempDir()
		m := alone(t, map[string]string{"workflows/small.toml": twoSteps, "workflows/rules.toml": seen, "scripts/look": "#!/bin/sh\ntrue\n", "scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hold})
		now := time.Now()
		reads := func(free, pressure float64) {
			t.Helper()
			now = now.Add(time.Hour)
			m.memory(now, free, pressure)
		}
		write(t, filepath.Join(procDir, "meminfo"), "MemTotal: 100 kB\nMemAvailable: 50 kB\n")
		m.serve()
		m.raise("sto_1")
		m.until("the first story runs", func() bool { return exists(filepath.Join(stage, "sto_1")) })
		reads(7, 0)
		of := func(operation string) (n int) {
			for _, e := range m.events0() {
				if e.Operation == operation {
					n++
				}
			}
			return n
		}
		m.until("the limit is there", func() bool { return len(m.openTroubles()) == 1 })
		found := m.openTroubles()[0]
		if found.Kind != engine.KindLimit || found.For != engine.ForOrchestrator || !strings.HasSuffix(found.Title, ": short of memory") || found.Reason != "free memory is 7% and the least is 30%" || len(found.Machines) != 1 {
			t.Errorf("the limit is %+v", found)
		}
		m.raise("sto_2")
		m.lists("sto_2", func(s Status) []Line { return s.Places }, "it is short of memory: "+found.Reason)
		write(t, filepath.Join(stage, "open-sto_1"), "")
		m.until("what ran has come to its end", func() bool { return m.itemNow("sto_1").Step == "second" })
		m.lists("sto_1", func(s Status) []Line { return s.Places }, "it is short of memory: "+found.Reason)
		reads(6, 40)
		if ended, lapsed := of(engine.OpTroubleEnded), of(engine.OpLapsed); ended != 0 || lapsed != 0 || exists(filepath.Join(stage, "sto_2")) {
			t.Errorf("while it is short the ledger has %d limits ended and %d steps lapsed, or the second story began", ended, lapsed)
		}
		write(t, filepath.Join(stage, "open-sto_2"), "")
		reads(50, 0)
		reads(50, 0)
		m.until("the limit is over and the work goes on", func() bool {
			return len(m.openTroubles()) == 0 && m.ended("sto_1") && m.ended("sto_2")
		})
		if raised, changed, ended := of(engine.OpTroubleRaised), of(engine.OpTroubleChanged), of(engine.OpTroubleEnded); raised != 1 || changed != 0 || ended != 1 {
			t.Errorf("the ledger has %d raised, %d changed and %d ended", raised, changed, ended)
		}
	})
}

const sealed = "name = \"sealed\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAStoryThatJoinsWhatIsMissingIsNamedAndStillGetsItsWork(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		fl := memorySite(t).fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n",
			map[string]string{"small.toml": twoSteps, "sealed.toml": sealed, "rules.toml": seen},
			map[string]string{"one": "echo the store is shut >&2\nexit 1\n", "hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
		m := fl.hosts[0]
		missing := m.withoutONE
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
	})
}

func TestAnActionAboutASecretFollowsTheRolesAndTheWorkflowsWhileServeRuns(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		fl := s.fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n",
			map[string]string{"small.toml": twoSteps, "rules.toml": seen},
			map[string]string{"one": "echo the store is shut >&2\nexit 1\n", "hold": hold, "look": "test -e made-$SATELLE_ITEM\n"})
		m := fl.hosts[0]
		s.onlyWorks(m, 2, "nut")
		lackIt := func() bool {
			now, err := m.Status(t.Context())
			must(t, err)
			return len(now.Joined.Hosts) == 2 && !slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool {
				return !slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool { return l.What == secretOf("ONE") })
			})
		}
		names := func(what string, machines ...string) {
			t.Helper()
			m.until(what, func() bool { return slices.Equal(m.withoutONE().Machines, machines) })
			m.until("status still lists the secret as what both machines lack", lackIt)
		}
		m.until("both machines lack the secret", lackIt)
		both := slices.Sorted(slices.Values([]string{m.name(), "nut (host 2)"}))
		must(t, m.Book.Troubled([]engine.Trouble{{Key: query.LackKey(secretOf("ONE")), Kind: engine.KindLimit, For: engine.ForOrchestrator, Title: "secret ONE: missing",
			Follows: "No machine has it, and no work waits for it now", Reason: "m1: the store is shut", Machines: both}}, func(engine.Trouble) bool { return true }, satelle))
		m.until("the action from before ends", func() bool {
			return slices.ContainsFunc(m.events0(), func(e ledger.Event) bool {
				return e.Operation == engine.OpTroubleEnded && strings.Contains(e.Evidence, "secret ONE")
			})
		})
		names("without a step that names the secret there is no action")

		m.put(map[string]string{"workflows/sealed.toml": sealed})
		names("a step names the secret, and the action both machines", both...)
		runs := func(machine, roles string) string {
			return fmt.Sprintf("[machines.%q]\ncan_run = [%s]\n", machine, roles)
		}
		machines := read(t, m.Root, filepath.Join(folder, machinesFile)) + runs(m.fullName(), `"orchestrator", "builder"`)
		m.put(map[string]string{machinesFile: machines, "workflows/roles.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\nsealer = [\"sealed\"]\n"})
		names("the role of the prime has no such step", "nut (host 2)")
		m.put(map[string]string{machinesFile: machines + runs("nut", `"builder"`)})
		names("the role of neither has such a step")
	})
}

func TestNoTroubleEndsWhileNoMachineIsPrimeOrBeforeANewPrimeHasLooked(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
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
	})
}

func (m *member) name() string {
	for _, h := range m.role.known() {
		if h.This {
			return h.Name()
		}
	}
	return ""
}

func TestAHoldWithoutAnEndIsAnActionWithinAMinuteAndGoesWithTheHold(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		m := alone(t, nil)
		lead := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
		m.raise("sto_1")
		must(t, m.Book.Pause("sto_1", "", time.Time{}, "no paper", lead))
		m.serve()
		still := func() (found engine.Trouble) {
			for _, t := range m.openTroubles() {
				if slices.Equal(t.Items, []string{"sto_1"}) {
					found = t
				}
			}
			return found
		}
		m.until("the hold is an action", func() bool { return still().ID != 0 })
		found := still()
		if found.For != engine.ForOrchestrator || found.Kind != engine.KindLimit || found.Title != "sto_1: nothing moves it" || !strings.Contains(found.Follows, "its hold has neither a time nor an item") {
			t.Errorf("it is %+v", found)
		}
		if after := found.Since.Sub(m.itemNow("sto_1").Paused.At); after > time.Minute {
			t.Errorf("it came %s after the hold", after)
		}
		must(t, m.ResolveAction(found.ID, "the shop is closed", time.Now().Add(2*time.Second), lead))
		if answered := still(); answered.Whose() != engine.ForNobody {
			t.Errorf("once it is answered it is %+v", answered)
		}
		m.until("the action is open again", func() bool { return still().Whose() == engine.ForOrchestrator })
		if back := still(); back.ID != found.ID || len(back.PutOff) != 1 || back.PutOff[0].Reason != "the shop is closed" || back.PutOff[0].By != lead.Name {
			t.Errorf("it is back as %+v", back)
		}
		must(t, m.Book.Unpause("sto_1", "there is paper", lead))
		m.until("the action goes with the hold", func() bool { return still().ID == 0 })
	})
}
