package host

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

var (
	withoutTheServer = []string{"givens", "exceptions", "agents", "limits", "troubles", "settings", "pace"}
	asPrime          = []string{"acts", "refusals", "givens", "exceptions of others", "exceptions", "agents", "limits", "troubles", "settings", "pace"}
)

type beating struct {
	*shift
	m     *member
	did   []string
	given []machines
	fails string
}

func (m *member) beating() *beating {
	m.t.Helper()
	ctx, cancel := context.WithCancel(m.t.Context())
	turn, err := m.shift(ctx, os.Args[0], "satelle test", func(s string) { m.said.Write([]byte(s + "\n")) })
	must(m.t, err)
	b := &beating{shift: turn, m: m}
	m.t.Cleanup(func() {
		cancel()
		turn.halt()
		m.share.stop()
	})
	if j, err := m.joined(); err == nil && j != nil {
		m.role.set(true, j.others(), 0, time.Time{})
		m.role.know(j.Hosts)
		m.role.expects(j.Others)
	}
	turn.duties = slices.Clone(duties)
	for i, d := range turn.duties {
		ends := func(err error) error {
			b.did = append(b.did, d.name)
			if d.name == b.fails {
				return errors.Join(err, errors.New("the duty fails"))
			}
			return err
		}
		w := &turn.duties[i]
		if d.always != nil {
			w.always = func(f *Factory, ctx context.Context) error { return ends(d.always(f, ctx)) }
		}
		if d.machines != nil {
			w.machines = func(f *Factory, ctx context.Context, all machines) error {
				b.given = append(b.given, all)
				return ends(d.machines(f, ctx, all))
			}
		}
		if d.answer != nil {
			w.answer = func(f *Factory, ctx context.Context, n cloud.Naming) error { return ends(d.answer(f, ctx, n)) }
		}
	}
	return b
}

func (b *beating) beat() error {
	b.did, b.given = nil, nil
	return b.take(b.m.t.Context())
}

func (b *beating) didAll(want []string, whole bool, hosts ...int64) {
	b.m.t.Helper()
	if !slices.Equal(b.did, want) {
		b.m.t.Errorf("these duties ran: %q, and not %q\n%s", b.did, want, b.m.said.String())
	}
	if len(b.given) != 4 {
		b.m.t.Errorf("%d duties were given machines", len(b.given))
	}
	for _, all := range b.given {
		var ids []int64
		for _, h := range all.hosts {
			ids = append(ids, h.ID)
		}
		if slices.Sort(ids); all.whole != whole || !slices.Equal(ids, hosts) || !thisOf(all.hosts).This {
			b.m.t.Errorf("a duty was given %+v, and not the machines %v, whole %v", all, hosts, whole)
		}
	}
}

func TestAMachineThatLeadsDoesItsDutiesWithAndWithoutTheServer(t *testing.T) {
	t.Parallel()
	t.Run("not joined", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			a := alone(t, nil).beating()
			must(t, a.beat())
			a.didAll(withoutTheServer, false, 0)
		})
	})
	t.Run("the server does not answer", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			w := newSmall(t)
			w.apply()
			m := memorySite(t).member(w, false)
			_, err := m.Join(t.Context(), m.server, "")
			must(t, err)
			a := m.beating()
			must(t, a.beat())
			m.cut.Store(true)
			holds(t, a.beat(), "the hub does not say which machine is prime")
			a.didAll(withoutTheServer, false, 1)
		})
	})
	t.Run("named prime", func(t *testing.T) {
		t.Parallel()
		virtually(t, func(t *testing.T) {
			one, two := memorySite(t).pair()
			a, b := one.beating(), two.beating()
			must(t, a.beat())
			must(t, b.beat())
			must(t, a.beat())
			a.didAll(asPrime, true, 1, 2)
		})
	})
}

func (m *member) refusesEvents(operation, why string) {
	m.t.Helper()
	_, err := m.store.db.Exec("CREATE TRIGGER " + strings.ReplaceAll(why, " ", "_") + " BEFORE INSERT ON events WHEN json_extract(new.event, '$.Operation') = '" + operation + "' BEGIN SELECT RAISE(ABORT, '" + why + "'); END")
	must(m.t, err)
}

func (s *site) afterAsking(path string) (asked chan struct{}) {
	asked = make(chan struct{}, 100)
	hubs := s.hubs
	s.hubs = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hubs.ServeHTTP(w, r)
		if r.URL.Path == path {
			asked <- struct{}{}
		}
	})
	return asked
}

func TestADutyThatFailsKeepsNoOtherFromRunning(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		ordered := s.afterAsking(cloud.OrdersPath)
		one, two := s.pairOf(newNotes(t))
		a, b := one.beating(), two.beating()
		must(t, a.beat())
		must(t, b.beat())
		two.raise("sto_aside")
		must(t, b.beat())
		must(t, two.prepareAsides(t.Context()))
		must(t, b.beat())
		one.refusesEvents(OpAside, "nothing set aside is written")
		one.refusesEvents(engine.OpCreated, "no story is written")
		broken := asideFile + "1-1-x.jsonl"
		write(t, one.runtime(broken), "no event")
		file, over := noted(t, "asked"), make(chan error, 1)
		ctx, ends := context.WithCancel(t.Context())
		go func() {
			_, err := two.fromScript(ctx, "sto_caller", "story new", "", file, enough)
			over <- err
		}()
		<-ordered
		a.fails = "acts"
		err := a.beat()
		ends()
		<-over
		for _, want := range []string{"nothing set aside is written", "no story is written", broken, "the duty fails"} {
			holds(t, err, want)
		}
		a.didAll(asPrime, true, 1, 2)
	})
}

func TestAnAnswerGoesOutWithTheNextBeatWhichComesAtOnce(t *testing.T) {
	t.Parallel()
	for name, ask := range map[string]struct {
		path string
		asks func(ctx context.Context, m *member, file string) error
	}{
		"to an order": {cloud.OrdersPath, func(ctx context.Context, m *member, file string) error {
			_, err := m.fromScript(ctx, "sto_caller", "story new", "", file, enough)
			return err
		}},
		"to a command": {cloud.CommandsPath, func(ctx context.Context, m *member, _ string) error {
			_, err := m.commandWithin(ctx, newNote("asked"), enough)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			virtually(t, func(t *testing.T) {
				s := memorySite(t)
				asked := s.afterAsking(ask.path)
				one, two := s.pairOf(newNotes(t))
				one.carries(func() {})
				a, b := one.beating(), two.beating()
				must(t, a.beat())
				must(t, b.beat())
				must(t, a.beat())
				file, over := noted(t, "asked"), make(chan error, 1)
				ctx, ends := context.WithCancel(t.Context())
				defer ends()
				go func() { over <- ask.asks(ctx, two, file) }()
				<-asked
				one.share.hurry.Store(false)
				a.fails = "acts"
				holds(t, a.beat(), "the duty fails")
				if !one.share.hurry.Load() {
					t.Error("the next beat does not come at once")
				}
				if made := one.titled("asked"); len(made) != 1 {
					t.Errorf("what was asked was done as %q", made)
				}
				select {
				case err := <-over:
					t.Fatalf("it was answered before the next beat: %v", err)
				case <-time.After(3 * time.Second):
				}
				a.fails = ""
				must(t, a.beat())
				select {
				case err := <-over:
					must(t, err)
				case <-time.After(3 * time.Second):
					t.Error("the next beat did not bring the answer")
				}
			})
		})
	}
}

func TestAMachineThatDoesNotLeadDoesNoDutyOfTheLead(t *testing.T) {
	t.Parallel()
	virtually(t, func(t *testing.T) {
		s := memorySite(t)
		var hides atomic.Bool
		hubs := s.hubs
		s.hubs = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hides.Load() && r.Method == http.MethodGet && r.URL.Path == cloud.EventsPath {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			hubs.ServeHTTP(w, r)
		})
		one, two := s.pair()
		a, b := one.beating(), two.beating()
		none := func(when string, b *beating) {
			t.Helper()
			if len(b.did) != 0 {
				t.Errorf("%s these duties ran: %q", when, b.did)
			}
		}
		must(t, a.beat())
		must(t, b.beat())
		two.says("and this machine stands by")
		none("while another leads", b)
		must(t, a.beat())
		must(t, one.HandBack(t.Context()))
		one.raise("sto_1")
		must(t, a.beat())
		one.says("it hands over to a machine that comes first")
		none("as the lead is handed over", a)
		hides.Store(true)
		holds(t, b.beat(), "502")
		if j := two.at(); !j.led() {
			t.Errorf("the other machine was not named prime:\n%s", two.said.String())
		}
		none("before the ledger was followed to its end", b)
		hides.Store(false)
		must(t, b.beat())
		b.didAll(asPrime, true, 1, 2)
	})
}
