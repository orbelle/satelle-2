package hosttest

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/cloudtest"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/orbelle/satelle/v2/staff"
)

type Fleet struct {
	*Site
	Bare   string
	Folder string
	Hosts  []*Member
}

func (s *Site) Fleet(n int, config string, flows map[string]string, scripts map[string]string) *Fleet {
	s.T.Helper()
	fl := &Fleet{Site: s, Folder: s.T.TempDir()}
	w := NewSmall(s.T)
	fl.Bare = filepath.Join(s.T.TempDir(), "child.git")
	Git(s.T, w.Child, "clone", "--quiet", "--bare", w.Child, fl.Bare)
	Git(s.T, w.Child, "remote", "add", "origin", fl.Bare)
	at := filepath.Join(w.Root, factory.Folder)
	Write(s.T, filepath.Join(at, factory.ConfigFile), fmt.Sprintf("name = \"trial\"\n[machine]\n%s[repositories.child]\npath = \"../child\"\nbranch = \"main\"\n", s.Grace)+config)
	Write(s.T, filepath.Join(at, factory.MachinesFile), fmt.Sprintf("max_stories = %d\n", cmp.Or(s.Items, 1)))
	for name, text := range flows {
		Write(s.T, filepath.Join(at, "workflows", name), text)
	}
	for name, text := range scripts {
		Write(s.T, filepath.Join(at, "scripts", name), "#!/bin/sh\nset -eu\nstage="+fl.Folder+"\n"+text)
		Must(s.T, os.Chmod(filepath.Join(at, "scripts", name), 0o755))
	}
	Git(s.T, w.Root, "add", "--all")
	Git(s.T, w.Root, "commit", "--quiet", "-m", "Shared")
	w.ApplyNow()
	for i := range n {
		of := w
		if i != 0 {
			of = w.Clone()
			Git(s.T, of.Child, "remote", "set-url", "origin", fl.Bare)
		}
		var m *Member
		if s.Moves {
			var deploy func(string) string
			m, deploy = s.Movable(of, "")
			s.Deploys = append(s.Deploys, deploy)
		} else {
			m = s.Member(of, false)
			_, err := m.Join(s.T.Context(), m.Server, "")
			Must(s.T, err)
		}
		fl.Hosts = append(fl.Hosts, m)
	}
	for i, m := range fl.Hosts {
		if s.Unswept {
			m.Swept = time.Now().Add(24 * time.Hour)
		}
		m.AroundWork = s.Around
		if s.Hands {
			m.ServeNext(Takes)
		} else {
			m.ServeNow()
		}
		if i == 0 {
			m.Says("this machine is prime under number")
		} else {
			m.Says("this machine stands by for work")
		}
	}
	return fl
}

func (fl *Fleet) Joins() *Member {
	fl.T.Helper()
	w := fl.Hosts[0].Clone()
	Git(fl.T, w.Child, "remote", "set-url", "origin", fl.Bare)
	m := fl.Member(w, true)
	_, err := m.Join(fl.T.Context(), m.Server, "")
	Must(fl.T, err)
	m.ServeNow()
	return m
}

func (fl *Fleet) Ready() {
	fl.T.Helper()
	fl.Hosts[0].Until("every host says what it can do", func() bool {
		known := fl.Hosts[0].Role.Known()
		return len(known) == len(fl.Hosts) && !slices.ContainsFunc(known, func(h cloud.Host) bool {
			o, _ := factory.Offered(h)
			remote, lacks := factory.HasNot(o, []string{factory.RemoteOf("child")})
			return o.Check == nil || o.Check.State == cloud.CheckRuns || !h.Serves || o.Lacks[factory.RepositoryOf("child")] != "" || !slices.Contains(o.Has, factory.RepositoryOf("child")) || remote != "" && !lacks
		})
	})
}

func (m *Member) Did(id, operation string) (found []engine.Action) {
	m.T.Helper()
	for _, e := range m.Events0() {
		if e.Subject == id && e.Operation == operation {
			var a engine.Action
			Must(m.T, json.Unmarshal([]byte(e.Evidence), &a))
			a.Step = e.Station
			found = append(found, a)
		}
	}
	return found
}

func Column(t *testing.T, address, query string) []string {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), address)
	Must(t, err)
	defer conn.Close(t.Context())
	rows, err := conn.Query(t.Context(), query)
	Must(t, err)
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	Must(t, err)
	return found
}

func (m *Member) Runs(id string) (who string) {
	for _, a := range m.Book.Begun(func(a engine.Action) bool { return a.Item == id }) {
		who = a.Worker
	}
	return who
}

func (m *Member) Started(id string) func() bool {
	return func() bool { return m.Runs(id) != "" }
}

const TwoSteps = "name = \"small\"\nstart = \"first\"\n[steps.first]\ncommand = \"hold\"\npass = \"second\"\n[steps.second]\ncommand = \"small\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n"

const Seen = "[gates.seen]\ncommand = \"look\"\n[[workflows.rule]]\nworkflow = \"small\"\n"

var Hold = "echo start >> $stage/$SATELLE_ITEM\n" + Awaits("$stage/open-$SATELLE_ITEM") + "echo $SATELLE_ITEM > made-$SATELLE_ITEM\ngit add --all\ngit commit --quiet -m made\n"

func (m *Member) Waits(id string, want ...string) {
	m.T.Helper()
	m.Lists(id, func(s work.Status) []factory.Line { return s.Waits }, want...)
}

func (m *Member) Lists(id string, of func(work.Status) []factory.Line, want ...string) {
	m.T.Helper()
	m.Until(fmt.Sprintf("status says of %s %q", id, want), func() bool {
		f, err := host.Open(m.Root)
		Must(m.T, err)
		defer f.Close()
		now, err := f.Status(m.T.Context())
		Must(m.T, err)
		return slices.ContainsFunc(of(now), func(l factory.Line) bool {
			return l.Item == id && !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(l.What, w) })
		})
	})
}

func (m *Member) ObstacleOf(id string) (factory.Obstacle, bool) {
	found, ok := m.Factory.Waits.Load(id)
	if !ok {
		return factory.Obstacle{}, false
	}
	return found.(factory.Obstacle), true
}

func (fl *Fleet) AllKeepOne(value string) {
	fl.T.Helper()
	for _, m := range fl.Hosts {
		m.Keeps(value)
	}
	fl.Hosts[0].Until("the prime knows that every host has the secret", func() bool {
		return !slices.ContainsFunc(fl.Hosts[0].Role.Known(), func(h cloud.Host) bool {
			o, _ := fl.Hosts[0].OfferOf(h)
			return !slices.Contains(o.Has, factory.SecretOf("ONE"))
		})
	})
}

var leaves = "leave $stage/left-$SATELLE_ITEM-$SATELLE_ATTEMPT\n" + Hold

const Parks = "[steps.parked]\npark = true\n[[route]]\nfrom = [\"*\"]\nto = \"parked\"\n"

func (s *Site) Leaving() (fl *Fleet, left map[string][]int) {
	s.T.Helper()
	s.Grace = NoGrace
	fl = s.Fleet(2, "", map[string]string{"small.toml": TwoSteps + Parks, "rules.toml": Seen}, map[string]string{"hold": leaves, "look": "test -e made-$SATELLE_ITEM\n"})
	a := fl.Hosts[0]
	fl.Ready()
	left = map[string][]int{}
	for i, id := range []string{"sto_1", "sto_2"} {
		a.RaiseAt(id)
		a.Until(id+" is begun", func() bool { return factory.Exists(filepath.Join(fl.Folder, id)) })
		if who := a.Runs(id); who != fmt.Sprintf("host %d", i+1) {
			s.T.Fatalf("%s is with %s", id, who)
		}
		left[id] = PidsIn(s.T, filepath.Join(fl.Folder, "left-"+id+"-1"))
	}
	return fl, left
}

func RunsAs(t *testing.T, model, script string) {
	t.Helper()
	path := filepath.Join(os.Getenv("STAGE"), "as", model)
	Write(t, path, "#!/bin/sh\n"+script)
	Must(t, os.Chmod(path, 0o755))
	t.Cleanup(func() { os.Remove(path) })
}

func (m *Member) LentBy(p *factory.Places) {
	m.T.Helper()
	program, err := os.Executable()
	Must(m.T, err)
	watch, err := host.Watching(program)
	Must(m.T, err)
	m.Lent = &factory.Lent{Watch: watch, Places: p, Ready: func(ready bool) bool { return ready }}
}

const guest = "name = \"small\"\nstart = \"first\"\n[steps.first]\nagent = \"guest\"\nskill = \"do\"\nwrites = [\"**\"]\npass = \"second\"\n[steps.second]\ncommand = \"small\"\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n"

func (s *Site) Trials(n int) *Fleet {
	s.T.Helper()
	return s.Fleet(n, "[trial]\nends = [\"second\"]\n", map[string]string{"small.toml": TwoSteps, "rules.toml": Seen}, map[string]string{"hold": Hold, "look": "true\n"})
}

func (fl *Fleet) Remote() string {
	fl.T.Helper()
	bare := filepath.Join(fl.T.TempDir(), "factory.git")
	Git(fl.T, fl.Hosts[0].Root, "clone", "--quiet", "--bare", "--single-branch", "--branch", "main", fl.Hosts[0].Root, bare)
	for i, m := range fl.Hosts {
		Git(fl.T, m.Root, "remote", []string{"add", "set-url"}[min(i, 1)], "origin", bare)
	}
	return bare
}

func (m *Member) Guest() (id, commit string) {
	m.T.Helper()
	at := filepath.Join(m.Root, factory.Folder)
	commit = m.Beside(func() {
		Write(m.T, filepath.Join(at, "workflows", "small.toml"), guest)
		Write(m.T, filepath.Join(at, "skills", "do.md"), "Do it.\n")
		Write(m.T, filepath.Join(at, factory.AgentsFile), "[agents.guest]\nprogram = \"claude\"\nmodel = \"guest\"\nfamily = \"one\"\nlimit = \"1m\"\n")
	})
	return m.Tried(commit), commit
}

func (m *Member) Passed(id string) {
	m.T.Helper()
	defer func() {
		if m.T.Failed() {
			now, err := m.Status(context.Background())
			m.T.Logf("%s waits for %+v, and has no place for %+v, %v", id, now.Waits, now.Places, err)
		}
	}()
	m.Until("the trial ends", func() bool { return m.Ended(id) })
	it, err := m.Item(id)
	Must(m.T, err)
	if it.Step != "second" || it.Trial.Result != engine.Passed {
		m.T.Errorf("the trial ended at %s: %+v", it.Step, it.Trial)
	}
}

func (w *Trial) Two(other factory.Offer) {
	w.T.Helper()
	other.Has = append([]string{factory.RepositoryOf("child"), factory.RemoteOf("child")}, other.Has...)
	for _, need := range other.Has {
		w.HoldsAll(need)
	}
	text, err := OfferText(other)
	Must(w.T, err)
	w.Role.Know([]cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}, {ID: 2, Serves: true, Offer: text}})
}

func (w *Trial) BesideMachines(names ...string) (all []cloud.Host) {
	w.T.Helper()
	Must(w.T, w.Book.Create("sto_1", engine.Created{Title: "one", Repository: "child"}, Ann))
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	for _, need := range has {
		w.HoldsAll(need)
	}
	text, err := OfferText(factory.Offer{Items: 9, Has: has})
	Must(w.T, err)
	all = []cloud.Host{{ID: 1, This: true, Prime: true, Serves: true}}
	for i, name := range names {
		all = append(all, cloud.Host{ID: int64(i + 2), Machine: name, Serves: true, Offer: text})
	}
	w.Role.Know(all)
	return all
}

const OnlyRule = "[[workflows.rule]]\nworkflow = \"small\"\n"

func (m *Member) DidOnce(stage, id, who string) {
	m.T.Helper()
	var second []string
	for _, a := range m.Did(id, engine.OpStarted) {
		if a.Step == "second" {
			second = append(second, a.Worker)
		}
	}
	if !slices.Equal(second, []string{who}) {
		m.T.Errorf("the step of %s was started on %v and not once on %s", id, second, who)
	}
	if lapsed := m.Did(id, engine.OpLapsed); len(lapsed) != 0 {
		m.T.Errorf("work of %s lapsed: %+v", id, lapsed)
	}
	if n := strings.Count(Read(m.T, stage, "ran"), id+"\n"); n != 1 {
		m.T.Errorf("the script ran %d times for %s", n, id)
	}
}

func (w *Trial) Among(others ...cloud.Host) {
	w.T.Helper()
	w.Two(factory.Offer{Items: 9})
	known := w.Role.Known()
	hosts := []cloud.Host{known[0]}
	hosts[0].Principal, hosts[0].Does, hosts[0].Manages = "ann", staff.Lead, true
	for i, h := range others {
		h.ID, h.Serves, h.Offer = int64(i+2), true, known[1].Offer
		hosts = append(hosts, h)
	}
	w.Role.Know(hosts)
}

func (w *Trial) Of(id, name string) {
	w.T.Helper()
	Must(w.T, w.Book.Create(id, engine.Created{Title: id, Repository: "child"}, engine.Actor{Name: name, Kind: ledger.KindPerson}))
}

func (fl *Fleet) Gives(host int, name, role string) {
	fl.T.Helper()
	if fl.Memory != nil {
		fl.Memory.Gives(int64(host), name, role)
		return
	}
	cloudtest.Exec(fl.T, fl.Owner,
		"INSERT INTO cloud.members (factory, account, name, role) SELECT id, account, 'ann', 'admin' FROM cloud.factories",
		"INSERT INTO cloud.accounts (namespace, subject, email, principal) SELECT namespace, 'sub-"+name+"', '"+name+"@example.com', '"+name+"' FROM cloud.accounts LIMIT 1",
		"INSERT INTO cloud.members (factory, account, name, role) SELECT f.id, a.id, '"+name+"', '"+role+"' FROM cloud.factories f, cloud.accounts a WHERE a.principal = '"+name+"'",
		fmt.Sprintf("UPDATE cloud.credentials SET account = (SELECT id FROM cloud.accounts WHERE principal = '%s') WHERE id = %d", name, host))
}

func (w *Trial) JoinedBy(names map[string]factory.Offer) {
	w.T.Helper()
	has := []string{factory.RepositoryOf("child"), factory.RemoteOf("child")}
	w.HoldsAll(has...)
	all := []cloud.Host{{ID: 1, Machine: "nut", This: true, Prime: true, Serves: true}}
	for i, name := range slices.Sorted(maps.Keys(names)) {
		o := names[name]
		o.Has = append(slices.Clone(has), o.Has...)
		text, err := OfferText(o)
		Must(w.T, err)
		all = append(all, cloud.Host{ID: int64(i + 2), Machine: name, Serves: true, Offer: text})
	}
	w.Role.Know(all)
}

func (w *Trial) GoesAs(what string, a engine.Action, want, because string) {
	w.T.Helper()
	if who, why, _ := w.Assign(w.T.Context(), a); who != want || !strings.Contains(why, because) {
		w.T.Errorf("%s goes to %q, and not to %q because %q: %s", what, who, want, because, why)
	}
}

type Ahead struct {
	*Trial
	factory.Place
	Old, Now engine.Revision
}

func NewAhead(t *testing.T) *Ahead {
	t.Helper()
	w := NewSmall(t)
	Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "small.toml"), strings.NewReplacer("\"hold\"\n", "\"small\"\ngates = [\"seen\"]\n").Replace(TwoSteps))
	Write(t, filepath.Join(w.Root, factory.Folder, "workflows", "rules.toml"), strings.Replace(Seen, "\"look\"", "\"small\"", 1))
	Git(t, w.Root, "commit", "--quiet", "-am", "A gate")
	w.ApplyNow()
	w.Role.Know([]cloud.Host{{ID: 1, This: true}, {ID: 2}})
	h := &Ahead{Trial: w, Place: w.Story("sto_1", "child")}
	h.Old = w.RevisionOf("sto_1")
	Must(t, w.Book.Revise("sto_1", h.Old, Ann))
	w.RevisionOf("sto_1")
	w.Commit(h.Place, "recorded")
	h.Now = w.RevisionOf("sto_1")
	Must(t, w.Book.Revise("sto_1", h.Now, Ann))
	return h
}

func (h *Ahead) BeginsAs(who string) engine.Action {
	h.T.Helper()
	due, err := h.Book.Due()
	Must(h.T, err)
	i := slices.IndexFunc(due, func(a engine.Action) bool { return a.Item == "sto_1" })
	if i < 0 {
		h.T.Fatal("nothing is due")
	}
	Must(h.T, h.Book.Do(due[i], factory.Satelle, who))
	return due[i]
}

func (h *Ahead) StoppedAs(who string) {
	h.T.Helper()
	h.BeginsAs(who)
	Must(h.T, h.Book.Lapse("sto_1", who, "stopped", factory.Satelle))
}

func (h *Ahead) FinishedAs(who string) {
	h.T.Helper()
	r := h.BeginsAs(who).Answer(engine.Passed, "")
	r.After = &h.Now
	Must(h.T, h.Book.Finish(r, factory.Satelle))
}

func (h *Ahead) OpensAgain() {
	h.T.Helper()
	Must(h.T, h.Close())
	hosts := h.Role.Known()
	f, err := host.Open(h.Root)
	Must(h.T, err)
	f.Role.Know(hosts)
	h.Factory = f
}

func (h *Ahead) Tip() string { return Git(h.T, h.Dir, "rev-parse", "HEAD") }
