package work_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/host/share"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const (
	inkOwns     = "[[owns]]\nrepositories = [\"factory\"]\ncommands = [\"ink\"]\n"
	mayBeExempt = "longest_exception = \"4h\"\n" + hosttest.PressOwns + inkOwns
	madeUpToken = "tok-made-up-4711"
)

func TestAnExceptionNeedsAReasonAndATimeThatTheFactoryAllows(t *testing.T) {
	testutil.Beside(t)
	w := hosttest.NewNotes(t)
	for _, c := range []struct {
		name, owns, repository, reason string
		lasts                          time.Duration
		want                           string
	}{
		{"no longest time", hosttest.PressOwns, "child", "the press is down", time.Hour, "sets no longest time"},
		{"no reason", mayBeExempt, "child", " ", time.Hour, "needs a reason"},
		{"no time", mayBeExempt, "child", "the press is down", 0, "needs a time"},
		{"too long", mayBeExempt, "child", "the press is down", 4*time.Hour + time.Second, "longer than the 4h"},
		{"a repository that owns nothing", mayBeExempt, "moon", "the press is down", time.Hour, `repository "moon" owns`},
	} {
		w.Put(map[string]string{factory.OwnsFile: c.owns})
		_, err := w.BeginException(t.Context(), c.repository, c.reason, c.lasts, "", hosttest.Ann)
		hosttest.Holds(t, err, c.want)
		_, err = w.KeepException(t.Context(), c.repository, c.reason, c.lasts, "", hosttest.Ann)
		hosttest.Holds(t, err, c.want)
		if all, err := w.Exceptions(); err != nil || len(all) != 0 {
			t.Errorf("%s: there is %+v %v", c.name, all, err)
		}
	}
	if _, err := w.BeginException(t.Context(), "child", "the press is down", 4*time.Hour, "", hosttest.Ann); err != nil {
		t.Errorf("the longest time itself is refused: %v", err)
	}
}

func TestAnExceptionLetsOnlyAnOpenedSessionRunWhatThatRepositoryOwns(t *testing.T) {
	w := hosttest.NewNotes(t)
	w.Put(map[string]string{factory.OwnsFile: mayBeExempt})
	past := engine.NewException{ID: "exc_past", Request: "sto_past", Repository: "child", Reason: "it was down", At: time.Now().Add(-2 * time.Hour), Until: time.Now().Add(-time.Hour)}
	hosttest.Must(t, w.Book.CarryException(past, hosttest.Ann))
	if w.RefusedToRun("press print") == "" {
		t.Error("a command runs under an exception whose time is over")
	}
	_, err := w.BeginException(t.Context(), "child", "the press is down", time.Hour, "", hosttest.Ann)
	hosttest.Holds(t, err, "nobody has said what was changed")
	_, err = w.EndException("nothing", hosttest.Ann)
	hosttest.Must(t, err)
	o, err := w.BeginException(t.Context(), "child", "the press is down", time.Hour, "", hosttest.Ann)
	hosttest.Must(t, err)

	for name, refusal := range map[string]string{
		"a command of another repository": w.RefusedToRun("ink fill"),
		"a line with both":                w.RefusedToRun("press print && ink fill"),
		"an agent of a step":              w.RefusedToRun("press print", "factory", "small", "first"),
	} {
		if refusal == "" {
			t.Errorf("%s runs", name)
		}
	}
	t.Run("inside a step", func(t *testing.T) {
		t.Setenv("SATELLE_SESSION", "one")
		if w.RefusedToRun("press print") == "" {
			t.Error("the agent of a step runs it when its hook is not told of the step")
		}
	})
	mend := w.CannotKeep()
	if refusal := w.RefusedToRun("press print"); !strings.Contains(refusal, "cannot be written") {
		t.Errorf("a use that cannot be written is answered with %q", refusal)
	}
	mend()
	if x := w.ExceptionNow(o.ID); len(x.Ran) != 0 {
		t.Fatalf("what was refused stands as run: %+v", x.Ran)
	}

	if refusal := w.RefusedToRun("cd x && press print --token " + madeUpToken + "; sh tools/plates.sh go " + madeUpToken); refusal != "" {
		t.Fatalf("under the exception it is refused: %s", refusal)
	}
	kept := hosttest.Read(t, w.Runtime(factory.ExceptionsFolder), o.ID+".json")
	hosttest.Must(t, w.CarryExceptions())
	x, _ := w.RecordedNow(o.ID)
	if len(x.Ran) != 2 || x.Ran[0].Command != "press" || x.Ran[1].Command != "tools/plates.sh go" || factory.Exists(w.ExceptionFile(o.ID)) {
		t.Errorf("the ledger holds %+v", x.Ran)
	}
	events, err := w.Store.Read(0)
	hosttest.Must(t, err)
	for _, e := range events {
		kept += e.Evidence
	}
	if strings.Contains(kept, madeUpToken) {
		t.Error("an argument of a command is written down")
	}
	_, err = w.EndException("the plates", hosttest.Ann)
	hosttest.Must(t, err)
	if w.RefusedToRun("press print") == "" {
		t.Error("a command runs after the end")
	}
}

func TestAnExceptionThatCannotBeKeptIsNotOpened(t *testing.T) {
	w := hosttest.NewNotes(t)
	w.Put(map[string]string{factory.OwnsFile: mayBeExempt})
	mend := w.CannotKeep()
	if _, err := w.KeepException(t.Context(), "child", "the press is down", time.Hour, "", hosttest.Ann); err == nil {
		t.Error("it is not said that the exception is not kept")
	}
	mend()
	if all, err := w.Exceptions(); err != nil || len(all) != 0 || w.RefusedToRun("press print") == "" {
		t.Errorf("an exception is open: %+v %v", all, err)
	}
	w.Put(map[string]string{"workflows/rules.toml": "[workflows]\ndefault = \"letters\"\n"})
	_, err := w.KeepException(t.Context(), "child", "the press is down", time.Hour, "", hosttest.Ann)
	hosttest.Holds(t, err, engine.NoRequests.Error())
}

func excepting(t *testing.T) (s *hosttest.Site, a, b *hosttest.Member) {
	t.Helper()
	s = hosttest.NewSite(t, cloudtest.Migrated(t))
	w := hosttest.NewNotes(t)
	w.Put(map[string]string{factory.OwnsFile: mayBeExempt})
	a, b = s.PairOf(w)
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	a.Soon(b, "both hold one ledger, and the server has it", func() bool { return a.At().Sent == uint64(len(a.Events0())) && slices.Equal(a.Events0(), b.Events0()) })
	return s, a, b
}

func TestAnExceptionOfAnOutageHoldsThereAndReachesTheLedgerOnce(t *testing.T) {
	testutil.Beside(t)
	_, a, b := excepting(t)
	a.CutOff()
	b.CutOff()
	for _, act := range []string{factory.ExceptionBegin, factory.ExceptionEnd} {
		if err := b.MayChange(t.Context(), act); !errors.As(err, new(factory.Away)) {
			t.Fatalf("%s cannot be kept: %v", act, err)
		}
	}
	o, err := b.KeepException(t.Context(), "child", "the press is down", time.Hour, "machine two", hosttest.Ann)
	hosttest.Must(t, err)
	_, err = b.KeepException(t.Context(), "child", "again", time.Hour, "", hosttest.Ann)
	hosttest.Holds(t, err, "exception "+o.ID)
	if !b.RunsExcepted("press") || a.RunsExcepted("press") {
		t.Error("it does not hold on its machine, or holds on one that has not heard of it")
	}
	now, err := b.Status(t.Context())
	hosttest.Must(t, err)
	if len(now.Exceptions) != 1 || now.Exceptions[0].Reason != "the press is down" || !now.Exceptions[0].Until.Equal(o.Until) {
		t.Errorf("status shows %+v", now.Exceptions)
	}
	if x, _ := b.RecordedNow(o.ID); x.ID != "" {
		t.Error("the ledger has it before the server answers")
	}
	a.Cut.Store(false)
	b.Cut.Store(false)
	b.Soon(a, "the ledger has what ran, and the request waits", func() bool {
		x, request := b.RecordedNow(o.ID)
		return len(x.Ran) == 1 && request.Paused != nil
	})
	b.CutOff()
	if !b.RunsExcepted("tools/plates.sh go") {
		t.Error("it does not hold in the next outage")
	}
	ended, err := b.KeepExceptionEnd("new plates", hosttest.Ann)
	if err != nil || !slices.Equal(ended, []string{o.ID}) || b.RunsExcepted("press") {
		t.Errorf("it is ended as %v %v, and goes on", ended, err)
	}
	b.Cut.Store(false)
	b.Soon(a, "the ledger has the end, and nothing is kept", func() bool {
		x, _ := b.RecordedNow(o.ID)
		return x.Ended != nil && !factory.Exists(b.ExceptionFile(o.ID))
	})
	x, request := b.RecordedNow(o.ID)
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
	b.RecordedOnce(x)
}

func TestTheEndOfAnExceptionThatThePrimeRefusesIsShownWithItsWords(t *testing.T) {
	testutil.Beside(t)
	_, a, b := excepting(t)
	o, err := a.BeginException(t.Context(), "child", "the ink is dry", time.Hour, "", hosttest.Ann)
	hosttest.Must(t, err)
	b.Soon(a, "the other machine hears of it", func() bool { return b.ExceptionNow(o.ID).ID != "" })
	b.CutOff()
	_, err = b.KeepExceptionEnd("said too late", hosttest.Ann)
	hosttest.Must(t, err)
	_, err = a.EndException("new ink", hosttest.Ann)
	hosttest.Must(t, err)
	b.Cut.Store(false)
	a.Soon(b, "status shows what was not taken", func() bool {
		list, err := a.Missed()
		return err == nil && slices.ContainsFunc(list, func(m share.Missed) bool { return m.Item == o.Request && strings.Contains(m.Reason, "said too late") })
	})
	b.Soon(a, "it is kept no longer", func() bool { return !factory.Exists(b.ExceptionFile(o.ID)) })
	if x, _ := a.RecordedNow(o.ID); x.Ended.What != "new ink" {
		t.Errorf("it was ended with %+v", x.Ended)
	}
}

func TestAnExceptionOfAPrimeThatWasReplacedReachesTheNextPrime(t *testing.T) {
	testutil.Beside(t)
	s, a, b := excepting(t)
	a.CutOff()
	o, err := a.BeginException(t.Context(), "child", "nobody heard of it", 3*time.Hour, "", hosttest.Ann)
	hosttest.Must(t, err)
	if !a.RunsExcepted("press") {
		t.Error("it does not hold")
	}
	s.Passes(time.Hour, a, b)
	b.Soon(a, "the other machine is prime", func() bool { return strings.Contains(b.Said.String(), "this machine is prime under number") })
	a.Cut.Store(false)
	b.Soon(a, "the next prime has what was set aside", func() bool { x, _ := b.RecordedNow(o.ID); return len(x.Ran) == 1 })
	x, _ := b.RecordedNow(o.ID)
	b.RecordedOnce(x)
	a.Soon(b, "nothing is kept", func() bool { return !factory.Exists(a.ExceptionFile(o.ID)) && a.AsideCount() == 1 })
}
