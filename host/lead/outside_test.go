package lead_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheNextPrimeGivesOutNoMessageThatTheLastOneGaveOut(t *testing.T) {
	testutil.Beside(t)
	s := hosttest.NewSite(t, cloudtest.Migrated(t))
	a, b := s.Pair()
	a.ServeNow()
	a.Says("this machine is prime under number")
	b.ServeNow()
	b.Says("and this machine stands by")
	hosttest.Must(t, a.Book.Create("sto_1", engine.Created{Title: "a wish", Repository: "child", Origin: hosttest.Eve}, hosttest.Ann))
	writes := func(m *hosttest.Member, text string) uint64 {
		t.Helper()
		n, err := m.WriteMessage("sto_1", text, hosttest.Writer)
		hosttest.Must(t, err)
		return n
	}
	first, second := writes(a, "one"), writes(a, "two")
	if taken, err := a.TakeMessage(t.Context(), "mail", factory.Satelle); err != nil || taken.ID != first || taken.Item != "sto_1" || taken.Text != "one" {
		t.Fatalf("the prime gives out %+v %v", taken, err)
	}
	a.Stop()
	b.Says("this machine is prime under number")
	if taken, err := b.TakeMessage(t.Context(), "mail", factory.Satelle); err != nil || taken.ID != second {
		t.Errorf("the next prime gives out %+v %v", taken, err)
	}
	if taken, err := b.TakeMessage(t.Context(), "mail", factory.Satelle); err != nil || taken.Item != "" {
		t.Errorf("the next prime gives one out again: %+v %v", taken, err)
	}

	later := func(what string, taken engine.Taken, err error) {
		t.Helper()
		if !errors.As(err, new(factory.NotNow)) || taken.Item != "" {
			t.Errorf("%s: %+v is given out with %v", what, taken, err)
		}
	}
	taken, err := a.TakeMessage(t.Context(), "mail", factory.Satelle)
	later("serve does not run", taken, err)
	unsent := writes(b, "three")
	b.Syncing.Lock()
	taken, err = b.TakeMessageWithin(t.Context(), "mail", factory.Satelle, time.Second)
	b.Syncing.Unlock()
	later("the server did not take the record", taken, err)
	if m := b.Message("sto_1", unsent); m.State != engine.MessageFailed || !strings.Contains(m.Reason, "was given to nobody") {
		t.Errorf("a message that nobody was given is %+v", m)
	}
	kept := writes(b, "four")
	b.Cut.Store(true)
	b.Until("the server is away", func() bool { return !b.At().Away.IsZero() })
	taken, err = b.TakeMessage(t.Context(), "mail", factory.Satelle)
	later("the server is away", taken, err)
	if m := b.Message("sto_1", kept); m.State != engine.MessageWaits || !m.Given.IsZero() {
		t.Errorf("a message that was not given out is %+v", m)
	}
}
