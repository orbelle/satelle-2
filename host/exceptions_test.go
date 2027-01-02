package host

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	inkOwns     = "[[owns]]\nrepositories = [\"factory\"]\ncommands = [\"ink\"]\n"
	mayBeExempt = "longest_exception = \"4h\"\n" + pressOwns + inkOwns
	madeUpToken = "tok-made-up-4711"
)

func (w *trial) refusedToRun(command string, item ...string) string {
	w.t.Helper()
	w.t.Setenv("CLAUDE_PROJECT_DIR", w.Root)
	call, err := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": command}})
	must(w.t, err)
	var out bytes.Buffer
	must(w.t, MayChange(w.t.Context(), bytes.NewReader(call), &out, item))
	return refusalIn(w.t, out.String())
}

func (w *trial) exceptionNow(id string) engine.Exception {
	w.t.Helper()
	all, err := w.exceptions()
	must(w.t, err)
	if x := engine.ExceptionIn(all, id); x != nil {
		return *x
	}
	return engine.Exception{}
}

func (w *trial) recordedNow(id string) (x engine.Exception, request engine.Item) {
	w.Book.View(func(_ engine.Applied, state engine.State) {
		if found := engine.ExceptionIn(state.Exceptions, id); found != nil {
			x = *found
			request = *state.Items[x.Request]
		}
	})
	return x, request
}

func (w *trial) cannotKeep() (mend func()) {
	w.t.Helper()
	at := w.runtime(exceptionsFolder)
	must(w.t, os.RemoveAll(at))
	write(w.t, at, "in the way")
	return func() { must(w.t, os.Remove(at)) }
}

func TestAnExceptionNeedsAReasonAndATimeThatTheFactoryAllows(t *testing.T) {
	t.Parallel()
	w := newNotes(t)
	for _, c := range []struct {
		name, owns, repository, reason string
		lasts                          time.Duration
		want                           string
	}{
		{"no longest time", pressOwns, "child", "the press is down", time.Hour, "sets no longest time"},
		{"no reason", mayBeExempt, "child", " ", time.Hour, "needs a reason"},
		{"no time", mayBeExempt, "child", "the press is down", 0, "needs a time"},
		{"too long", mayBeExempt, "child", "the press is down", 4*time.Hour + time.Second, "longer than the 4h"},
		{"a repository that owns nothing", mayBeExempt, "moon", "the press is down", time.Hour, `repository "moon" owns`},
	} {
		w.put(map[string]string{ownsFile: c.owns})
		_, err := w.BeginException(t.Context(), c.repository, c.reason, c.lasts, "", ann)
		holds(t, err, c.want)
		_, err = w.KeepException(t.Context(), c.repository, c.reason, c.lasts, "", ann)
		holds(t, err, c.want)
		if all, err := w.exceptions(); err != nil || len(all) != 0 {
			t.Errorf("%s: there is %+v %v", c.name, all, err)
		}
	}
	if _, err := w.BeginException(t.Context(), "child", "the press is down", 4*time.Hour, "", ann); err != nil {
		t.Errorf("the longest time itself is refused: %v", err)
	}
}

func TestAnExceptionLetsOnlyAnOpenedSessionRunWhatThatRepositoryOwns(t *testing.T) {
	w := newNotes(t)
	w.put(map[string]string{ownsFile: mayBeExempt})
	past := engine.NewException{ID: "exc_past", Request: "sto_past", Repository: "child", Reason: "it was down", At: time.Now().Add(-2 * time.Hour), Until: time.Now().Add(-time.Hour)}
	must(t, w.Book.CarryException(past, ann))
	if w.refusedToRun("press print") == "" {
		t.Error("a command runs under an exception whose time is over")
	}
	_, err := w.BeginException(t.Context(), "child", "the press is down", time.Hour, "", ann)
	holds(t, err, "nobody has said what was changed")
	_, err = w.EndException("nothing", ann)
	must(t, err)
	o, err := w.BeginException(t.Context(), "child", "the press is down", time.Hour, "", ann)
	must(t, err)

	for name, refusal := range map[string]string{
		"a command of another repository": w.refusedToRun("ink fill"),
		"a line with both":                w.refusedToRun("press print && ink fill"),
		"an agent of a step":              w.refusedToRun("press print", "factory", "small", "first"),
	} {
		if refusal == "" {
			t.Errorf("%s runs", name)
		}
	}
	t.Run("inside a step", func(t *testing.T) {
		t.Setenv("SATELLE_SESSION", "one")
		if w.refusedToRun("press print") == "" {
			t.Error("the agent of a step runs it when its hook is not told of the step")
		}
	})
	mend := w.cannotKeep()
	if refusal := w.refusedToRun("press print"); !strings.Contains(refusal, "cannot be written") {
		t.Errorf("a use that cannot be written is answered with %q", refusal)
	}
	mend()
	if x := w.exceptionNow(o.ID); len(x.Ran) != 0 {
		t.Fatalf("what was refused stands as run: %+v", x.Ran)
	}

	if refusal := w.refusedToRun("cd x && press print --token " + madeUpToken + "; sh tools/plates.sh go " + madeUpToken); refusal != "" {
		t.Fatalf("under the exception it is refused: %s", refusal)
	}
	kept := read(t, w.runtime(exceptionsFolder), o.ID+".json")
	must(t, w.carryExceptions())
	x, _ := w.recordedNow(o.ID)
	if len(x.Ran) != 2 || x.Ran[0].Command != "press" || x.Ran[1].Command != "tools/plates.sh go" || exists(w.exceptionFile(o.ID)) {
		t.Errorf("the ledger holds %+v", x.Ran)
	}
	events, err := w.store.Read(0)
	must(t, err)
	for _, e := range events {
		kept += e.Evidence
	}
	if strings.Contains(kept, madeUpToken) {
		t.Error("an argument of a command is written down")
	}
	_, err = w.EndException("the plates", ann)
	must(t, err)
	if w.refusedToRun("press print") == "" {
		t.Error("a command runs after the end")
	}
}

func TestAnExceptionThatCannotBeKeptIsNotOpened(t *testing.T) {
	w := newNotes(t)
	w.put(map[string]string{ownsFile: mayBeExempt})
	mend := w.cannotKeep()
	if _, err := w.KeepException(t.Context(), "child", "the press is down", time.Hour, "", ann); err == nil {
		t.Error("it is not said that the exception is not kept")
	}
	mend()
	if all, err := w.exceptions(); err != nil || len(all) != 0 || w.refusedToRun("press print") == "" {
		t.Errorf("an exception is open: %+v %v", all, err)
	}
	w.put(map[string]string{"workflows/rules.toml": "[workflows]\ndefault = \"letters\"\n"})
	_, err := w.KeepException(t.Context(), "child", "the press is down", time.Hour, "", ann)
	holds(t, err, engine.NoRequests.Error())
}

func excepting(t *testing.T) (s *site, a, b *member) {
	t.Helper()
	s = newSite(t, cloudtest.Migrated(t))
	w := newNotes(t)
	w.put(map[string]string{ownsFile: mayBeExempt})
	a, b = s.pairOf(w)
	a.serve()
	a.says("this machine is prime under number")
	b.serve()
	b.says("and this machine stands by")
	a.soon(b, "both hold one ledger, and the server has it", func() bool { return a.at().Sent == uint64(len(a.events0())) && slices.Equal(a.events0(), b.events0()) })
	return s, a, b
}

func (m *member) soon(other *member, what string, done func() bool) {
	m.t.Helper()
	m.until(what, func() bool { hurry(m, other); return done() })
}

func (m *member) runsExcepted(command string) bool {
	m.t.Helper()
	open, err := m.exceptedHere()
	must(m.t, err)
	if len(open) == 0 {
		return false
	}
	must(m.t, m.ranUnder(open[0].ID, command))
	return true
}

func (m *member) recordedOnce(x engine.Exception) {
	m.t.Helper()
	did := operations(m.events0(), x.Request)
	for op, n := range map[string]int{engine.OpCreated: 1, engine.OpExceptionBegun: 1, engine.OpExceptionRan: len(x.Ran)} {
		if got := len(did) - len(slices.DeleteFunc(slices.Clone(did), func(o string) bool { return o == op })); got != n {
			m.t.Errorf("%s stands %d times, and not %d", op, got, n)
		}
	}
}

func TestAnExceptionOfAnOutageHoldsThereAndReachesTheLedgerOnce(t *testing.T) {
	t.Parallel()
	_, a, b := excepting(t)
	a.cutOff()
	b.cutOff()
	for _, act := range []string{ExceptionBegin, ExceptionEnd} {
		if err := b.MayChange(t.Context(), act); !errors.As(err, new(Away)) {
			t.Fatalf("%s cannot be kept: %v", act, err)
		}
	}
	o, err := b.KeepException(t.Context(), "child", "the press is down", time.Hour, "machine two", ann)
	must(t, err)
	_, err = b.KeepException(t.Context(), "child", "again", time.Hour, "", ann)
	holds(t, err, "exception "+o.ID)
	if !b.runsExcepted("press") || a.runsExcepted("press") {
		t.Error("it does not hold on its machine, or holds on one that has not heard of it")
	}
	now, err := b.Status(t.Context())
	must(t, err)
	if len(now.Exceptions) != 1 || now.Exceptions[0].Reason != "the press is down" || !now.Exceptions[0].Until.Equal(o.Until) {
		t.Errorf("status shows %+v", now.Exceptions)
	}
	if x, _ := b.recordedNow(o.ID); x.ID != "" {
		t.Error("the ledger has it before the server answers")
	}
	a.cut.Store(false)
	b.cut.Store(false)
	b.soon(a, "the ledger has what ran, and the request waits", func() bool {
		x, request := b.recordedNow(o.ID)
		return len(x.Ran) == 1 && request.Paused != nil
	})
	b.cutOff()
	if !b.runsExcepted("tools/plates.sh go") {
		t.Error("it does not hold in the next outage")
	}
	ended, err := b.KeepExceptionEnd("new plates", ann)
	if err != nil || !slices.Equal(ended, []string{o.ID}) || b.runsExcepted("press") {
		t.Errorf("it is ended as %v %v, and goes on", ended, err)
	}
	b.cut.Store(false)
	b.soon(a, "the ledger has the end, and nothing is kept", func() bool {
		x, _ := b.recordedNow(o.ID)
		return x.Ended != nil && !exists(b.exceptionFile(o.ID))
	})
	x, request := b.recordedNow(o.ID)
	if x.Reason != o.Reason || !x.At.Equal(o.At) || !x.Until.Equal(o.Until) || x.Machine != "machine two" || x.By == "" || len(x.Ran) != 2 || x.Ended.By == "" || x.Ended.What != "new plates" {
		t.Errorf("the ledger says %+v %+v", x, x.Ended)
	}
	if request.Paused != nil {
		t.Error("the request still waits")
	}
	for _, want := range []string{o.ID, "child", "the press is down", "Ran under it: press", "Ran under it: tools/plates.sh go", "new plates"} {
		if !strings.Contains(request.Text, want) {
			t.Errorf("the request lacks %q:\n%s", want, request.Text)
		}
	}
	b.recordedOnce(x)
}

func TestAMachineWithoutTheLedgerRefusesWhatAnotherRepositoryOwnsButUnderAnException(t *testing.T) {
	s := newSite(t, cloudtest.Migrated(t))
	w := newNotes(t)
	w.put(map[string]string{ownsFile: mayBeExempt})
	w.apply()
	a, b := s.member(w, false), s.member(w.clone(), false)
	_, err := a.Join(t.Context(), a.server, staff.Lead)
	must(t, err)
	must(t, a.send(t.Context()))
	_, err = b.Join(t.Context(), b.server, staff.Work)
	must(t, err)
	a.serve()
	a.says("this machine is prime under number")
	for what, refusal := range map[string]string{"an agent of a step": b.refusedToRun("press print", "factory", "small", "first"), "a session of a person": b.refusedToRun("press print")} {
		if !strings.Contains(refusal, "child") {
			t.Errorf("%s is told %q", what, refusal)
		}
	}
	o, err := a.BeginException(t.Context(), "child", "the press is down", time.Hour, "", ann)
	must(t, err)
	a.sentAll()
	if refusal := b.refusedToRun("press print"); refusal != "" {
		t.Errorf("under the exception it is refused: %s", refusal)
	}
	if b.refusedToRun("press print", "factory", "small", "first") == "" {
		t.Error("the exception lets an agent of a step run it")
	}
	b.stale = 0
	b.serve()
	b.soon(a, "the ledger has what ran, and nothing is kept", func() bool {
		x, _ := a.recordedNow(o.ID)
		return len(x.Ran) == 1 && !exists(b.exceptionFile(o.ID))
	})
	x, _ := a.recordedNow(o.ID)
	a.recordedOnce(x)
	if whole, err := b.store.whole(); whole || err != nil {
		t.Errorf("the machine has read the whole ledger: %v, %v", whole, err)
	}
}

func TestTheEndOfAnExceptionThatThePrimeRefusesIsShownWithItsWords(t *testing.T) {
	t.Parallel()
	_, a, b := excepting(t)
	o, err := a.BeginException(t.Context(), "child", "the ink is dry", time.Hour, "", ann)
	must(t, err)
	b.soon(a, "the other machine hears of it", func() bool { return b.exceptionNow(o.ID).ID != "" })
	b.cutOff()
	_, err = b.KeepExceptionEnd("said too late", ann)
	must(t, err)
	_, err = a.EndException("new ink", ann)
	must(t, err)
	b.cut.Store(false)
	a.soon(b, "status shows what was not taken", func() bool {
		list, err := a.missed()
		return err == nil && slices.ContainsFunc(list, func(m missed) bool { return m.Item == o.Request && strings.Contains(m.Reason, "said too late") })
	})
	b.soon(a, "it is kept no longer", func() bool { return !exists(b.exceptionFile(o.ID)) })
	if x, _ := a.recordedNow(o.ID); x.Ended.What != "new ink" {
		t.Errorf("it was ended with %+v", x.Ended)
	}
}

func TestAnExceptionOfAPrimeThatWasReplacedReachesTheNextPrime(t *testing.T) {
	t.Parallel()
	s, a, b := excepting(t)
	a.cutOff()
	o, err := a.BeginException(t.Context(), "child", "nobody heard of it", 3*time.Hour, "", ann)
	must(t, err)
	if !a.runsExcepted("press") {
		t.Error("it does not hold")
	}
	s.passes(time.Hour, a, b)
	b.soon(a, "the other machine is prime", func() bool { return strings.Contains(b.said.String(), "this machine is prime under number") })
	a.cut.Store(false)
	b.soon(a, "the next prime has what was set aside", func() bool { x, _ := b.recordedNow(o.ID); return len(x.Ran) == 1 })
	x, _ := b.recordedNow(o.ID)
	b.recordedOnce(x)
	a.soon(b, "nothing is kept", func() bool { return !exists(a.exceptionFile(o.ID)) && a.asideCount() == 1 })
}
