package lead_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestAMissingToolIsOneActionThatNamesTheStoriesItStopsUntilItIsThere(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, map[string]string{factory.ToolsFile: hosttest.ListOf("quill", "1.2")})
	m.RaiseAt("sto_1")
	m.RaiseAt("sto_2")
	m.ServeNow()
	both := []string{"sto_1", "sto_2"}
	m.Until("one blocker names both stories", func() bool {
		found := m.Quill()
		return found.Kind == engine.KindBlocker && slices.Equal(found.Items, both)
	})
	found := m.Quill()
	if len(m.OpenTroubles()) != 1 || found.For != engine.ForOrchestrator || found.By != factory.Satelle.Name || len(found.Machines) != 1 || !strings.Contains(found.Reason, "quill is not on the PATH") || found.Since.IsZero() {
		t.Errorf("the open ones are %+v", m.OpenTroubles())
	}
	m.Gets("quill", "1.2")
	m.Until("the action is over and both stories end", func() bool { return len(m.OpenTroubles()) == 0 && m.Ended("sto_1") && m.Ended("sto_2") })
	raised, ended := m.OfTrouble(engine.OpTroubleRaised), m.OfTrouble(engine.OpTroubleEnded)
	if len(raised) != 1 || len(ended) != 1 || raised[0].Sequence != found.ID || ended[0].Subject != raised[0].Subject {
		t.Errorf("the ledger begins it with %+v and ends it with %+v", raised, ended)
	}
	for _, e := range slices.Concat(raised, m.OfTrouble(engine.OpTroubleChanged), ended) {
		var said engine.Trouble
		if err := json.Unmarshal([]byte(e.Evidence), &said); err != nil || said.ID != found.ID {
			t.Errorf("%s is about %d, and not %d: %v", e.Operation, said.ID, found.ID, err)
		}
	}
}

func TestAMachineShortOfMemoryIsOneLimitForTheOrchestratorUntilItTakesWorkAgain(t *testing.T) {
	hosttest.Proc(t)
	stage := t.TempDir()
	m := hosttest.Alone(t, map[string]string{"workflows/small.toml": hosttest.TwoSteps, "workflows/rules.toml": hosttest.Seen, "scripts/look": "#!/bin/sh\ntrue\n", "scripts/hold": "#!/bin/sh\nset -eu\nstage=" + stage + "\n" + hosttest.Hold})
	now := time.Now()
	reads := func(free, pressure float64) {
		t.Helper()
		now = now.Add(time.Hour)
		m.Memory(now, free, pressure)
	}
	hosttest.Write(t, filepath.Join(factory.ProcDir, "meminfo"), "MemTotal: 100 kB\nMemAvailable: 50 kB\n")
	m.ServeNow()
	m.RaiseAt("sto_1")
	m.Until("the first story runs", func() bool { return factory.Exists(filepath.Join(stage, "sto_1")) })
	reads(7, 0)
	of := func(operation string) (n int) {
		for _, e := range m.Events0() {
			if e.Operation == operation {
				n++
			}
		}
		return n
	}
	m.Until("the limit is there", func() bool { return len(m.OpenTroubles()) == 1 })
	found := m.OpenTroubles()[0]
	if found.Kind != engine.KindLimit || found.For != engine.ForOrchestrator || !strings.HasSuffix(found.Title, ": short of memory") || found.Reason != "free memory is 7% and the least is 30%" || len(found.Machines) != 1 {
		t.Errorf("the limit is %+v", found)
	}
	m.RaiseAt("sto_2")
	m.Lists("sto_2", func(s work.Status) []factory.Line { return s.Places }, "it is short of memory: "+found.Reason)
	hosttest.Write(t, filepath.Join(stage, "open-sto_1"), "")
	m.Until("what ran has come to its end", func() bool { return m.ItemNow("sto_1").Step == "second" })
	m.Lists("sto_1", func(s work.Status) []factory.Line { return s.Places }, "it is short of memory: "+found.Reason)
	reads(6, 40)
	if ended, lapsed := of(engine.OpTroubleEnded), of(engine.OpLapsed); ended != 0 || lapsed != 0 || factory.Exists(filepath.Join(stage, "sto_2")) {
		t.Errorf("while it is short the ledger has %d limits ended and %d steps lapsed, or the second story began", ended, lapsed)
	}
	hosttest.Write(t, filepath.Join(stage, "open-sto_2"), "")
	reads(50, 0)
	reads(50, 0)
	m.Until("the limit is over and the work goes on", func() bool {
		return len(m.OpenTroubles()) == 0 && m.Ended("sto_1") && m.Ended("sto_2")
	})
	if raised, changed, ended := of(engine.OpTroubleRaised), of(engine.OpTroubleChanged), of(engine.OpTroubleEnded); raised != 1 || changed != 0 || ended != 1 {
		t.Errorf("the ledger has %d raised, %d changed and %d ended", raised, changed, ended)
	}
}

const sealed = "name = \"sealed\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\nsecrets = [\"ONE\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func TestAStoryThatJoinsWhatIsMissingIsNamedAndStillGetsItsWork(t *testing.T) {
	testutil.Beside(t)
	fl := hosttest.NewSite(t, cloudtest.Migrated(t)).Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n",
		map[string]string{"small.toml": hosttest.TwoSteps, "sealed.toml": sealed, "rules.toml": hosttest.Seen},
		map[string]string{"one": "echo the store is shut >&2\nexit 1\n", "hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	m := fl.Hosts[0]
	missing := m.WithoutONE
	m.Until("the secret is missing", func() bool { return missing().ID != 0 })
	id := missing().ID
	m.RaiseAt("sto_1")
	_, err := m.Raise(engine.Raising{Kind: engine.KindLimit, Item: "sto_1", Wrong: "It cannot be tried with the secret"}, id, engine.Actor{Name: "claude", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}})
	hosttest.Must(t, err)
	if now := missing(); now.ID != id || now.Kind != engine.KindLimit || !slices.Equal(now.Stories(), []string{"sto_1"}) || len(now.Items) != 0 {
		t.Errorf("with the story it is %+v", now)
	}
	fl.OpenItem("sto_1")
	m.Until("the story ends and is no longer named", func() bool { return m.Ended("sto_1") && len(missing().Stories()) == 0 })
	if now := missing(); now.ID != id || now.Kind != engine.KindLimit {
		t.Errorf("after the story it is %+v", now)
	}
}

func TestAnActionAboutASecretFollowsTheRolesAndTheWorkflowsWhileServeRuns(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "secrets = [\"ONE\"]\n[secrets.ONE]\ncommand = \"one\"\n",
		map[string]string{"small.toml": hosttest.TwoSteps, "rules.toml": hosttest.Seen},
		map[string]string{"one": "echo the store is shut >&2\nexit 1\n", "hold": hosttest.Hold, "look": "test -e made-$SATELLE_ITEM\n"})
	m := fl.Hosts[0]
	s.OnlyWorks(m, 2, "nut")
	lackIt := func() bool {
		now, err := m.Status(t.Context())
		hosttest.Must(t, err)
		return len(now.Joined.Hosts) == 2 && !slices.ContainsFunc(now.Joined.Hosts, func(h cloud.Host) bool {
			return !slices.ContainsFunc(h.Lacks(), func(l cloud.Lack) bool { return l.What == factory.SecretOf("ONE") })
		})
	}
	names := func(what string, machines ...string) {
		t.Helper()
		m.Until(what, func() bool { return slices.Equal(m.WithoutONE().Machines, machines) })
		m.Until("status still lists the secret as what both machines lack", lackIt)
	}
	m.Until("both machines lack the secret", lackIt)
	both := slices.Sorted(slices.Values([]string{m.Name(), "nut (host 2)"}))
	hosttest.Must(t, m.Book.Troubled([]engine.Trouble{{Key: query.LackKey(factory.SecretOf("ONE")), Kind: engine.KindLimit, For: engine.ForOrchestrator, Title: "secret ONE: missing",
		Follows: "No machine has it, and no work waits for it now", Reason: "m1: the store is shut", Machines: both}}, func(engine.Trouble) bool { return true }, factory.Satelle))
	m.Until("the action from before ends", func() bool {
		return slices.ContainsFunc(m.Events0(), func(e ledger.Event) bool {
			return e.Operation == engine.OpTroubleEnded && strings.Contains(e.Evidence, "secret ONE")
		})
	})
	names("without a step that names the secret there is no action")

	m.Put(map[string]string{"workflows/sealed.toml": sealed})
	names("a step names the secret, and the action both machines", both...)
	runs := func(machine, roles string) string {
		return fmt.Sprintf("[machines.%q]\ncan_run = [%s]\n", machine, roles)
	}
	machines := hosttest.Read(t, m.Root, filepath.Join(factory.Folder, factory.MachinesFile)) + runs(m.FullName(), `"orchestrator", "builder"`)
	m.Put(map[string]string{factory.MachinesFile: machines, "workflows/roles.toml": "[can_run.roles]\norchestrator = []\nbuilder = [\"small\"]\nsealer = [\"sealed\"]\n"})
	names("the role of the prime has no such step", "nut (host 2)")
	m.Put(map[string]string{factory.MachinesFile: machines + runs("nut", `"builder"`)})
	names("the role of neither has such a step")
}

func TestNoTroubleEndsWhileNoMachineIsPrimeOrBeforeANewPrimeHasLooked(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	fl := s.Fleet(2, "", map[string]string{"../tools.toml": hosttest.ListOf("quill", "1.2")}, nil)
	a, b := fl.Hosts[0], fl.Hosts[1]
	fl.Ready()
	a.RaiseAt("sto_1")
	a.Until("the blocker names both machines and the story", func() bool {
		found := a.Quill()
		return found.Kind == engine.KindBlocker && len(found.Machines) == 2 && slices.Equal(found.Items, []string{"sto_1"})
	})
	id := a.Quill().ID
	stays := func(when string, m *hosttest.Member) {
		t.Helper()
		if now := m.Quill(); now.ID != id || now.Kind != engine.KindBlocker || len(m.OfTrouble(engine.OpTroubleRaised)) != 1 || len(m.OfTrouble(engine.OpTroubleEnded)) != 0 {
			t.Errorf("%s the action %d is %+v", when, id, now)
		}
	}
	a.Stop()
	b.Says("this machine is prime under number")
	b.Until("the next prime has tried to place the story", func() bool { return slices.Equal(b.Quill().Machines, []string{b.Name()}) })
	stays("under the next prime", b)
	b.Stop()
	before := len(b.Events0())
	again, err := host.Open(b.Root)
	hosttest.Must(t, err)
	defer again.Close()
	hosttest.Must(t, again.NoteTroubles(t.Context(), b.Role.Known()))
	if after := len(b.Events0()); after != before {
		t.Errorf("a serve that has not looked yet wrote %d events", after-before)
	}
	stays("while no machine is prime", b)
	b.ServeNow()
	b.Until("the only machine leads again", func() bool { return b.Quill().ID == id && b.Role.Loops.Load() })
	b.Gets("quill", "1.2")
	b.Until("the tool is there and the action is over", func() bool { return b.Quill().ID == 0 && len(b.OfTrouble(engine.OpTroubleEnded)) == 1 })
	if raised := b.OfTrouble(engine.OpTroubleRaised); len(raised) != 1 || raised[0].Sequence != id {
		t.Errorf("it was raised by %+v", raised)
	}
}

func TestAHoldWithoutAnEndIsAnActionWithinAMinuteAndGoesWithTheHold(t *testing.T) {
	testutil.Beside(t)
	m := hosttest.Alone(t, nil)
	lead := engine.Actor{Name: "conductor", Kind: ledger.KindAgent, Roles: []string{engine.Orchestrator}}
	m.RaiseAt("sto_1")
	hosttest.Must(t, m.Book.Pause("sto_1", "", time.Time{}, "no paper", lead))
	m.ServeNow()
	still := func() (found engine.Trouble) {
		for _, t := range m.OpenTroubles() {
			if slices.Equal(t.Items, []string{"sto_1"}) {
				found = t
			}
		}
		return found
	}
	m.Until("the hold is an action", func() bool { return still().ID != 0 })
	found := still()
	if found.For != engine.ForOrchestrator || found.Kind != engine.KindLimit || found.Title != "sto_1: nothing moves it" || !strings.Contains(found.Follows, "its hold has neither a time nor an item") {
		t.Errorf("it is %+v", found)
	}
	if after := found.Since.Sub(m.ItemNow("sto_1").Paused.At); after > time.Minute {
		t.Errorf("it came %s after the hold", after)
	}
	hosttest.Must(t, m.ResolveAction(found.ID, "the shop is closed", time.Now().Add(2*time.Second), lead))
	if answered := still(); answered.Whose() != engine.ForNobody {
		t.Errorf("once it is answered it is %+v", answered)
	}
	m.Until("the action is open again", func() bool { return still().Whose() == engine.ForOrchestrator })
	if back := still(); back.ID != found.ID || len(back.PutOff) != 1 || back.PutOff[0].Reason != "the shop is closed" || back.PutOff[0].By != lead.Name {
		t.Errorf("it is back as %+v", back)
	}
	hosttest.Must(t, m.Book.Unpause("sto_1", "there is paper", lead))
	m.Until("the action goes with the hold", func() bool { return still().ID == 0 })
}
