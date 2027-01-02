package hosttest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/lead"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/internal/browsertest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

type Member struct {
	*Trial
	Server string
	Line   string
	Cut    cutting
	Wire   wire
	Under  atomic.Int64
	Asked  atomic.Pointer[func(*http.Request)]
	Said   cloudtest.Log
	Stop   func()
	Hears  func(string)
	Cancel context.CancelFunc
	over   chan error
	Next   string
	form   string

	Contents sync.Map
}

type Site struct {
	*cloudtest.Stage
	Memory *cloudtest.Memory
	hubs   http.Handler

	T       *testing.T
	Address string
	Line    string
	Hands   bool
	Items   int
	Grace   string

	Moves   bool
	Parted  bool
	Unswept bool
	Around  time.Duration
	Deploys []func(hub string) (pages string)
}

func NewSite(t *testing.T, d cloudtest.Database) *Site {
	t.Helper()
	s := cloudtest.On(t, d)
	return &Site{Stage: s, T: t, Address: s.StartHub().URL, Line: "satelle test"}
}

func (s *Site) Member(w *Trial, asDevice bool) *Member {
	s.T.Helper()
	m := &Member{Trial: w, Line: s.Line, Stop: func() {}}
	m.Cut.wire = &m.Wire
	w.Left(9, time.Now())
	if s.Memory != nil {
		s.remembers(m, m.front(s.hubs), asDevice)
		return m
	}
	to, err := url.Parse(s.Address)
	Must(s.T, err)
	hub := httptest.NewServer(m.front(httputil.NewSingleHostReverseProxy(to)))
	s.T.Cleanup(hub.Close)
	m.Server = s.StartServer(cloudtest.Ann, hub.URL).URL
	s.SignsIn(m, m.Server, asDevice)
	return m
}

func (m *Member) front(forward http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.NoticesPath {
			m.Wire.carry(w, r, &m.Cut, forward)
			return
		}
		m.Under.Add(1)
		defer m.Under.Add(-1)
		if m.Cut.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if asked := m.Asked.Load(); asked != nil {
			(*asked)(r)
		}
		if sum, content := strings.CutPrefix(r.URL.Path, cloud.AttachmentsPath); content {
			m.answersContent(w, r, sum)
			return
		}
		forward.ServeHTTP(w, r)
	})
}

func (s *Site) SignsIn(m *Member, pages string, asDevice bool) {
	s.T.Helper()
	b := s.SignIn(pages, cloudtest.Ann)
	_, err := client.Login(s.T.Context(), m.Server, asDevice, func(_ string, args ...any) {
		for _, a := range args {
			if word, ok := a.(string); ok && regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`).MatchString(word) {
				if asked, _ := cloudtest.Confirm(b, pages, word, "approve"); strings.Contains(asked.Body, "as a device") != asDevice {
					s.T.Errorf("the page does not say how the machine signs in:\n%s", asked.Body)
				}
			}
		}
	})
	Must(s.T, err)
}

func whenFree(serve func() error) error {
	for end := time.Now().Add(testutil.Patience); ; time.Sleep(20 * time.Millisecond) {
		if err := serve(); !errors.Is(err, lead.ErrServing) || time.Now().After(end) {
			return err
		}
	}
}

func (m *Member) Reopens() {
	m.T.Helper()
	m.Stop()
	Must(m.T, m.Close())
	var err error
	if m.form == "" {
		m.Factory, err = host.Open(m.Root)
	} else if m.Factory, err = host.ToServe(m.Root, &factory.Opener{Form: m.form, Runs: m.form}); err == nil {
		m.StartState.LetGo(false)
	}
	Must(m.T, err)
}

func (m *Member) HoldsState(form string) (letGo func()) {
	m.T.Helper()
	for _, end := range []string{"", "-wal", "-shm"} {
		Must(m.T, os.RemoveAll(m.Runtime(factory.StateFile+end)))
	}
	lock, err := m.Locks(factory.StateLock, factory.Answering)
	Must(m.T, err)
	m.form = form
	letGo = sync.OnceFunc(func() { lock.Close() })
	m.T.Cleanup(letGo)
	return letGo
}

func (m *Member) ComesBack(line string) (letGo func()) {
	m.T.Helper()
	m.HandsOver()
	letGo = m.HoldsState(line)
	m.ServeNext(Takes)
	return letGo
}

func (m *Member) KeepsItsState() {
	m.T.Helper()
	m.Until("its state is in place", func() bool { return !m.MakesState() })
	if head, err := m.KeptAt(); err != nil || head.Form != m.form {
		m.T.Errorf("what is kept is %+v, %v", head, err)
	}
}

func (m *Member) ServeNow() {
	m.T.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var all sync.WaitGroup
	all.Go(func() {
		if err := whenFree(func() error {
			return m.Serve(ctx, m.Line, func(s string) {
				m.Said.Write([]byte(s + "\n"))
				if m.Hears != nil {
					m.Hears(s)
				}
			})
		}); err != nil {
			m.T.Errorf("serve: %v", err)
		}
	})
	m.Stop = sync.OnceFunc(func() { cancel(); all.Wait() })
	m.T.Cleanup(m.Stop)
}

func (m *Member) Until(what string, done func() bool) {
	m.T.Helper()
	testutil.Until(m.T, 20*time.Millisecond, what, done, m.Said.String)
}

func (m *Member) Says(what string) {
	m.T.Helper()
	m.Until("serve says "+what, func() bool { return strings.Contains(m.Said.String(), what) })
}

func (m *Member) Events0() []ledger.Event {
	m.T.Helper()
	events, err := m.Store.Read(0)
	Must(m.T, err)
	return events
}

func (m *Member) Ended(id string) bool {
	it, err := m.Item(id)
	return err == nil && it.Ended
}

func NewSmall(t *testing.T) *Trial {
	t.Helper()
	w := NewTrial(t)
	Must(t, os.RemoveAll(filepath.Join(w.Root, factory.Folder, "workflows")))
	Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "small.toml"), "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"small\"\npass = \"last\"\n[steps.last]\nend = true\n")
	Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), "[[workflows.rule]]\nworkflow = \"small\"\n")
	Must(t, os.Remove(filepath.Join(w.Root, factory.Folder, factory.AgentsFile)))
	Write(t, filepath.Join(w.Root, factory.Folder, "scripts", "small"), "#!/bin/sh\necho it is so\n")
	Must(t, os.Chmod(filepath.Join(w.Root, factory.Folder, "scripts", "small"), 0o755))
	Git(t, w.Root, "add", "--all")
	Git(t, w.Root, "commit", "--quiet", "-m", "Small")
	return w
}

func (w *Trial) Clone() *Trial {
	w.T.Helper()
	dir, err := filepath.EvalSymlinks(w.T.TempDir())
	Must(w.T, err)
	testutil.DropLeftFolders(w.T, dir)
	c := &Trial{T: w.T, Child: filepath.Join(dir, "child")}
	Git(w.T, dir, "clone", "--quiet", w.Child, c.Child)
	Git(w.T, dir, "clone", "--quiet", w.Root, filepath.Join(dir, "factory"))
	c.Factory, err = host.Open(filepath.Join(dir, "factory"))
	Must(w.T, err)
	w.T.Cleanup(func() { c.Close() })
	return c
}

func (m *Member) RaiseAt(id string) {
	m.T.Helper()
	Must(m.T, m.Book.Create(id, engine.Created{Title: id, Repository: "child"}, Ann))
}

func (s *Site) Pair() (a, b *Member) {
	s.T.Helper()
	return s.PairOf(NewSmall(s.T))
}

func (s *Site) PairOf(w *Trial) (a, b *Member) {
	s.T.Helper()
	w.ApplyNow()
	a, b = s.Member(w, false), s.Member(w.Clone(), false)
	for _, m := range []*Member{a, b} {
		_, err := m.Join(s.T.Context(), m.Server, "")
		Must(s.T, err)
	}
	return a, b
}

func (s *Site) Lacking() (a, b *Member) {
	s.T.Helper()
	w := NewSmall(s.T)
	w.ApplyNow()
	past, err := engine.Open(w.Store, "nut", func() time.Time { return time.Now().Add(-11 * time.Minute) })
	Must(s.T, err)
	Must(s.T, past.Create("sto_1", engine.Created{Title: "a story"}, Ann))
	Must(s.T, past.Revise("sto_1", engine.Revision{ID: strings.Repeat("a", 40)}, factory.Satelle))
	Must(s.T, w.Book.Follow())
	a = s.Member(w, false)
	_, err = a.Join(s.T.Context(), a.Server, "")
	Must(s.T, err)
	Must(s.T, a.Send(s.T.Context()))
	b = s.Member(w.Clone(), false)
	_, err = b.Join(s.T.Context(), b.Server, "")
	Must(s.T, err)
	return a, b
}

func (s *Site) Movable(w *Trial, named string) (m *Member, deploy func(hub string) (pages string)) {
	s.T.Helper()
	m = &Member{Trial: w, Line: s.Line, Stop: func() {}}
	m.Cut.wire = &m.Wire
	w.Left(9, time.Now())
	before := s.StartHub().URL
	var next atomic.Pointer[http.Handler]
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cloud.NoticesPath {
			m.Wire.carry(w, r, &m.Cut, *next.Load())
			return
		}
		if m.Cut.Load() && strings.HasPrefix(r.URL.Path, "/v1/") && r.URL.Path != cloud.AddressPath {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		(*next.Load()).ServeHTTP(w, r)
	}))
	s.T.Cleanup(front.Close)
	deploy = func(hub string) string {
		s.T.Helper()
		pages := s.StartServer(cloudtest.Ann, hub).URL
		to, err := url.Parse(pages)
		Must(s.T, err)
		at := cloudtest.Both(pages, before)
		if s.Parted {
			at = httputil.NewSingleHostReverseProxy(to)
		}
		next.Store(&at)
		return pages
	}
	m.Server = front.URL
	s.SignsIn(m, deploy(cmp.Or(named, m.Server)), false)
	_, err := m.Join(s.T.Context(), m.Server, "")
	Must(s.T, err)
	return m, deploy
}

func NeverBothLead(t *testing.T, a, b *Member) {
	t.Helper()
	over, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			_, first := a.Role.May()
			_, other := b.Role.May()
			_, still := a.Role.May()
			if first && other && still {
				t.Error("two machines lead at once")
				return
			}
			select {
			case <-over:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { close(over); <-ended })
}

func Operations(events []ledger.Event, id string) (found []string) {
	for _, e := range events {
		if e.Subject == id {
			found = append(found, e.Operation)
		}
	}
	return found
}

func WithAgents(t *testing.T) *Trial {
	t.Helper()
	w := NewSmall(t)
	data, err := os.ReadFile(filepath.Join(Stage, "factory", factory.AgentsFile))
	Must(t, err)
	Write(t, filepath.Join(w.Root, factory.Folder, factory.AgentsFile), string(data))
	Git(t, w.Root, "add", "--all")
	Git(t, w.Root, "commit", "--quiet", "-m", "Agents")
	return w
}

func (w *Trial) told(id int64) (states map[string][]string, all int) {
	w.T.Helper()
	events, err := w.Store.Read(0)
	Must(w.T, err)
	states = map[string][]string{}
	for _, e := range events {
		var said factory.Health
		if e.Operation != factory.OpChecked {
			continue
		}
		Must(w.T, json.Unmarshal([]byte(e.Evidence), &said))
		if said.ID == id {
			states[said.Agent] = append(states[said.Agent], said.State)
			all++
		}
	}
	return states, all
}

func (m *Member) TellsStates(id int64, want ...string) {
	m.T.Helper()
	states, _ := m.told(id)
	if len(states) != 4 {
		m.T.Errorf("host %d has records of %d agents and not of 4", id, len(states))
	}
	for name, got := range states {
		if !slices.Equal(got, want) {
			m.T.Errorf("the records of %s on host %d are %q and not %q", name, id, got, want)
		}
	}
}

func (m *Member) Counts(id int64, n int) {
	m.T.Helper()
	m.Until("the agents of the host are recorded", func() bool { _, all := m.told(id); return all >= n })
}

func (s *Site) AttendedPair() (a, b *Member) {
	s.T.Helper()
	w := NewSmall(s.T)
	w.Edit(factory.ConfigFile, "[machine]\n", "[session]\ngone_after = \"1h\"\n[machine]\n")
	Git(s.T, w.Root, "commit", "--quiet", "--all", "-m", "Say how long a session counts")
	return s.PairOf(w)
}

func (m *Member) Attended() work.Orchestrates {
	m.T.Helper()
	now, err := m.Status(m.T.Context())
	Must(m.T, err)
	if now.Session == nil {
		m.T.Fatal("the status does not say whether a session is there")
	}
	return *now.Session
}

func (s *Site) ForWork(w *Trial) (m *Member, b *browsertest.Browser) {
	s.T.Helper()
	return s.WithKey(w, true)
}

func (s *Site) WithKey(w *Trial, work bool) (m *Member, b *browsertest.Browser) {
	s.T.Helper()
	m = s.Member(w, false)
	return m, s.WithOneKey(work, m)
}

func (s *Site) WithOneKey(work bool, all ...*Member) *browsertest.Browser {
	s.T.Helper()
	name := "remotes"
	if !work {
		name = "person"
	}
	b := s.SignIn(all[0].Server, cloudtest.Ann)
	private := all[0].NewKey(b, name, "trial", work)
	for _, m := range all {
		_, err := client.LoginWithKey(s.T.Context(), m.Server, private)
		Must(s.T, err)
	}
	return b
}

func (m *Member) Commanded(act string) (factory.Caller, error) {
	m.T.Helper()
	by, err := m.Caller(m.T.Context(), act)
	Must(m.T, err)
	return by, m.ActsHere(m.T.Context(), by, act)
}

func (m *Member) Orchestrates() bool {
	m.T.Helper()
	by, err := m.Commanded("story new")
	if by.Name != engine.Orchestrator || by.Kind != ledger.KindAgent || !slices.Equal(by.Roles, []string{engine.Orchestrator}) {
		m.T.Errorf("a command on a machine for work is of %+v", by)
	}
	return err == nil
}

func (m *Member) RaisesByCommand(id string) {
	m.T.Helper()
	by, err := m.Commanded("story new")
	Must(m.T, err)
	Must(m.T, m.Book.Create(id, engine.Created{Title: id, Repository: "child"}, by.Actor))
}

func (m *Member) IsRefusedForThePrime() {
	m.T.Helper()
	hosts, err := m.AskHosts(m.T.Context(), m.Server, "trial")
	Must(m.T, err)
	i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return h.Prime })
	if i < 0 || hosts[i].This {
		m.T.Fatalf("no other machine is prime: %+v", hosts)
	}
	_, err = m.Commanded("story new")
	Holds(m.T, err, "story new is refused here: "+cloud.NameOf(hosts, hosts[i].ID)+" is prime for this factory, so run it there")
}

func (m *Member) NewKey(b *browsertest.Browser, name, factory string, work bool) (private string) {
	m.T.Helper()
	at, err := client.SignedIn(m.Server)
	Must(m.T, err)
	_, err = at.NewKey(m.T.Context(), name, factory, work, func(_ string, args ...any) {
		cloudtest.Confirm(b, m.Server, args[2].(string), "approve")
	}, func(text string) error { private = text; return nil })
	Must(m.T, err)
	return private
}

func (m *Member) LeadsNotFor(d time.Duration) {
	m.T.Helper()
	for over := time.Now().Add(d); time.Now().Before(over); time.Sleep(20 * time.Millisecond) {
		if at := m.At(); m.MayAct() || at.Led() {
			m.T.Fatalf("it leads while its state is not in place\n%s", m.Said.String())
		}
	}
}

func (s *Site) TermNow() string {
	s.T.Helper()
	return strings.Join(Column(s.T, s.Owner, "SELECT term::text FROM cloud.primes"), " ")
}
