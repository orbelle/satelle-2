package host

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestWorkOnAnotherMachineHasItsWholeLimitOnceItBegins(t *testing.T) {
	testutil.OnTheRealClock(t, "it needs a real process: the script of a secret is held for longer than the limit")
	const limit = 20 * time.Second
	s := newSite(t, cloudtest.Migrated(t))
	flow := func(name, first string) string {
		return "name = \"" + name + "\"\nstart = \"first\"\n[steps.first]\n" + first + "pass = \"last\"\nstuck = \"held\"\n[steps.held]\npark = true\n[steps.last]\nend = true\n"
	}
	const own = "secrets = [\"ONE\"]\nlimit = \"20s\"\n"
	fl := s.fleet(2, theSecret, map[string]string{
		"small.toml":  flow("small", "command = \"small\"\n"),
		"asking.toml": flow("asking", "needs = [\"asked\"]\ncommand = \"small\"\n"),
		"judged.toml": flow("judged", "command = \"small\"\ngates = [\"slow\"]\n"),
		"rules.toml":  "[gates.slow]\ncommand = \"slow\"\n" + own + "[gates.asked]\nask = \"slow\"\nanswer = \"reply\"\n" + own + onlyRule,
	}, map[string]string{
		"one":   "while [ -e $stage/shut ]; do sleep 0.1; done\n" + readsOne,
		"slow":  "echo $$ >> $stage/ran-$SATELLE_ITEM\n[ ! -e $stage/hangs ] || sleep 300\n",
		"reply": "true\n",
	})
	a := fl.hosts[0]
	fl.ready()
	fl.allKeepOne("a-value-of-one-4731")
	letsGo := func(ids []string) (opened time.Time) {
		t.Helper()
		time.Sleep(limit + time.Second)
		for _, id := range ids {
			if exists(fl.file("ran-" + id)) {
				t.Fatalf("the script of %s ran before it was let go", id)
			}
		}
		opened = time.Now()
		must(t, os.Remove(fl.file("shut")))
		return opened
	}

	write(t, fl.file("shut"), "")
	ids := append(fl.onBoth("asking", "asked"), fl.onBoth("judged", "slow")...)
	letsGo(ids)
	fl.pass(ids...)
	for _, id := range ids {
		for _, begun := range a.did(id, engine.OpStarted) {
			if begun.Works() && !begun.Tells {
				t.Errorf("the start of %s on %s does not say that its machine tells when it begins: %+v", id, begun.Worker, begun)
			}
		}
	}

	write(t, fl.file("hangs"), "")
	write(t, fl.file("shut"), "")
	a.raiseAs("sto_hangs1", "child", "judged")
	a.raiseAs("sto_hangs2", "child", "judged")
	ids = []string{"sto_hangs1", "sto_hangs2"}
	for _, id := range ids {
		a.until(id+" is at its gate", func() bool {
			return len(a.Book.Begun(func(o engine.Action) bool { return o.Item == id && o.Gate == "slow" })) != 0
		})
	}
	opened := letsGo(ids)
	on := map[string]bool{}
	for _, id := range ids {
		a.until(id+" leaves its step", func() bool { return a.itemNow(id).Step != "first" })
		if it := a.itemNow(id); it.Step != "held" || it.Last.Reason != "slow cannot: the limit of 20s ran out" {
			t.Errorf("%s is at %s: %s", id, it.Step, it.Last.Reason)
		}
		for _, e := range a.events0() {
			if e.Subject != id || e.Operation != engine.OpFinished || !strings.Contains(e.Evidence, "ran out") {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, e.At)
			must(t, err)
			if at.Before(opened.Add(limit)) {
				t.Errorf("the script of %s could start at %s and was ended at %s", id, opened, at)
			}
		}
		for _, begun := range a.did(id, engine.OpStarted) {
			on[begun.Worker] = on[begun.Worker] || begun.Gate == "slow"
		}
		pid, err := strconv.Atoi(strings.TrimSpace(read(t, fl.stage, "ran-"+id)))
		must(t, err)
		a.until("the script of "+id+" is gone", func() bool { return dead(pid) })
	}
	if !on["host 1"] || !on["host 2"] {
		t.Errorf("the gates that hang ran on %v", on)
	}
}

func TestOnlyAMachineThatSaysWhenWorkBeganIsHeldToTell(t *testing.T) {
	ownFolder(t)
	w := newSmall(t)
	for says, o := range map[bool]offer{false: {Items: 1}, true: {Items: 1, Begins: true}} {
		w.two(o)
		if got := w.tells("host 2"); got != says || !w.tells("host 1") {
			t.Errorf("with the offer %+v the other machine tells: %v, and this one: %v", o, got, w.tells("host 1"))
		}
	}
}
