package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	PartMachine = "machine"
	PartFiles   = "files"
	PartWork    = "work"

	WaitsForTime   = "for a time"
	WaitsForPerson = "for somebody outside"
)

const (
	looksFor  = 8 * time.Second
	agentsFor = 17 * time.Second
	endsIn    = 3 * time.Second
)

type Finding struct {
	What   string
	Part   string `json:",omitempty"`
	Works  bool
	State  string    `json:",omitempty"`
	Until  time.Time `json:",omitzero"`
	Fault  string    `json:",omitempty"`
	Note   string    `json:",omitempty"`
	Fix    string    `json:",omitempty"`
	Items  []string  `json:",omitempty"`
	Waits  string    `json:",omitempty"`
	Missed bool      `json:",omitempty"`
}

func (n Finding) Wrong() bool { return !n.Works && n.State != cloud.AtLimit }

type doctor struct {
	f        *Factory
	form     string
	part     string
	mu       sync.Mutex
	over     bool
	left     []string
	findings []Finding
	asks     []askedAgent
	config   Config
	limits   map[engine.Account]engine.Limit
	holds    func(cloud.Head) bool
	probes   map[engine.Account]engine.Probe
	kept     map[string]cloud.Agent
	rule     *engine.Applies
	brought  engine.Brought
	running  engine.Running
	inForce  bool
}

type askedAgent struct {
	what  string
	name  string
	agent Agent
	path  string
}

type lookOf struct {
	part  string
	names []string
	does  func(*doctor, context.Context)
}

func (d *doctor) add(n Finding) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.over {
		n.Part = d.part
		d.findings = append(d.findings, n)
	}
}

func (d *doctor) looked(name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.over {
		d.left = slices.DeleteFunc(d.left, func(other string) bool { return other == name })
	}
}

func (d *doctor) ends() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.over = true
}

func (d *doctor) missed(what, why string) {
	d.add(Finding{What: what, Works: true, Missed: true, Note: veil(why)})
}

func (d *doctor) found(what string, err error, fix string) bool {
	n := Finding{What: what, Works: err == nil}
	if err != nil {
		n.Fault = veil(err.Error())
		n.Fix = fix
	}
	d.add(n)
	return err == nil
}

func Doctor(ctx context.Context, root, version, form string, released bool) (findings []Finding) {
	looks := []lookOf{
		{PartMachine, []string{"service"}, func(d *doctor, ctx context.Context) {
			for _, n := range LookAtService(ctx, root, true).Parts {
				d.add(n)
			}
			if runtime.GOOS == "linux" {
				d.weight(ctx)
			}
		}},
		{PartMachine, []string{"serve"}, (*doctor).serve},
		{PartMachine, []string{"temporary folder"}, (*doctor).temporary},
		{PartMachine, []string{"git"}, (*doctor).git},
		{PartMachine, []string{"sign-in"}, (*doctor).joined},
		{PartFiles, []string{"ledger", lookedWork, lookedFiles}, (*doctor).factory},
	}
	if released {
		looks = slices.Insert(looks, 1, lookOf{PartMachine, []string{"release"}, func(d *doctor, ctx context.Context) { d.release(ctx, version) }})
	}
	within, cancel := context.WithTimeout(ctx, looksFor)
	defer cancel()
	all := make([]*doctor, len(looks))
	done := make([]chan struct{}, len(looks))
	for i, l := range looks {
		d := &doctor{f: &Factory{Root: root, live: map[string]int{}}, form: form, part: l.part, left: slices.Clone(l.names)}
		d.f.begun, d.f.role.started, _ = d.f.started()
		context.AfterFunc(within, d.ends)
		all[i], done[i] = d, make(chan struct{})
		go func() {
			defer close(done[i])
			if l.does(d, within); len(l.names) == 1 {
				d.looked(l.names[0])
			}
		}()
	}
	for i, d := range all {
		select {
		case <-done[i]:
		case <-within.Done():
		}
		d.ends()
		findings = append(findings, d.findings...)
		for _, name := range d.left {
			part := looks[i].part
			if name == lookedWork {
				part = PartWork
			}
			findings = append(findings, Finding{What: name, Part: part, Works: true, Missed: true})
		}
	}
	last := all[len(all)-1]
	findings = append(findings, last.ask(ctx)...)
	slices.SortStableFunc(findings, func(a, b Finding) int {
		of := []string{PartMachine, PartFiles, PartWork}
		return cmp.Compare(slices.Index(of, a.Part), slices.Index(of, b.Part))
	})
	return findings
}

const (
	lookedWork  = "the work"
	lookedFiles = "the files of the factory"
)

func (d *doctor) factory(ctx context.Context) {
	source, whole := d.ledger(ctx)
	if !whole && ctx.Err() != nil {
		return
	}
	d.looked("ledger")
	if !whole {
		d.part = PartWork
		d.missed(lookedWork, "the ledger cannot be read")
		d.part = PartFiles
	}
	d.looked(lookedWork)
	if _, err := exec.LookPath("git"); err != nil {
		d.missed(lookedFiles, "that needs git")
		d.looked(lookedFiles)
		return
	}
	head := d.f.tree().commit(ctx, "HEAD")
	if head == "" {
		d.found("factory", errors.New("the factory repository has no commit"), "git add "+folder+" && git commit -m 'The factory'")
		d.looked(lookedFiles)
		return
	}
	switch {
	case !whole:
		source = head
	case source == "":
		d.found("applied", errors.New("nothing is applied"), "satelle apply")
		source = head
	default:
		d.inForce = true
		d.applied(ctx, source, head)
		d.brings()
	}
	d.substrate(ctx, source)
	d.looked(lookedFiles)
}

func (d *doctor) release(ctx context.Context, version string) {
	newest, err := Newest(ctx)
	if err != nil {
		d.add(Finding{What: "release", Works: true, Missed: true, Note: veil("whether a newer one is there is not known: " + err.Error())})
		return
	}
	if newerThan(newest, version) {
		err = fmt.Errorf("release %s is there, and this is %s", newest, version)
	}
	d.found("release", err, "satelle update")
}

func (d *doctor) serve(ctx context.Context) {
	if !d.f.Serving() {
		return
	}
	again := `pgrep -fl "satelle.* (serve|service run)"`
	now, err := d.f.served()
	if now.Process != 0 {
		again = fmt.Sprintf("kill %d", now.Process)
	}
	if now.Service {
		satelle := "satelle"
		if own, err := os.Executable(); err == nil && now.Program != "" && now.Program != own {
			satelle = word(now.Program)
		}
		again = satelle + " service remove && " + satelle + " service install"
		if off, _ := givesNoWay(ctx); off {
			again += " --give-way " + GiveWayOff
		}
	}
	if err != nil {
		d.found("serve", fmt.Errorf("which program it runs is not known: %w", err), again)
		return
	}
	said, err := versionOf(ctx, now.Program)
	if err != nil {
		again = "mv " + word(now.Program+kept) + " " + word(now.Program)
		if own, err := os.Executable(); err == nil && !exists(now.Program+kept) {
			again = "install -m 755 " + word(own) + " " + word(now.Program)
		}
		d.found("serve", fmt.Errorf("it runs %s, and the program on the disk cannot take its place: %w", now.Version, err), again)
		return
	}
	if said != now.Version {
		err = fmt.Errorf("it runs %s, and %s is %s", now.Version, now.Program, said)
	}
	if now.Change != nil {
		again = "satelle status"
	}
	d.found("serve", err, again)
}

func (d *doctor) temporary(context.Context) {
	places := temporaryIn()
	if now, err := d.f.served(); d.f.Serving() && err == nil && len(now.Temporary) != 0 {
		places = now.Temporary
	}
	dir, err := madeIn(places, func(string) error { return nil })
	if err != nil {
		d.found("temporary folder", fmt.Errorf("%w; make room there, or give satelle serve a folder on a disk with TMPDIR", err), "df -h "+word(cmp.Or(slices.Concat(places, []string{"/var/tmp"})...)))
		return
	}
	os.Remove(dir)
	n := Finding{What: "temporary folder", Works: true}
	if liesInMemory(filepath.Dir(dir)) {
		n.Note = fmt.Sprintf("the temporary folders of runs are in memory, in %s: make /var/tmp a folder on a disk, or give satelle serve one with TMPDIR", filepath.Dir(dir))
	}
	d.add(n)
}

func (d *doctor) git(ctx context.Context) {
	_, err := exec.LookPath("git")
	if !d.found("git", err, installsGit()) {
		return
	}
	for _, key := range []string{"user.name", "user.email"} {
		value, _ := d.f.tree().line(ctx, "config", key)
		if value == "" {
			d.found("git "+key, errors.New("it is not set, and a script that commits or merges needs it"), "git config --global "+key+" VALUE")
		}
	}
}

func installsGit() string {
	for _, by := range [][2]string{{"apt-get", "sudo apt-get install -y git"}, {"dnf", "sudo dnf install -y git"}, {"apk", "sudo apk add git"}, {"pacman", "sudo pacman -S --noconfirm git"}, {"zypper", "sudo zypper install -y git"}, {"brew", "brew install git"}} {
		if _, err := exec.LookPath(by[0]); err == nil {
			return by[1]
		}
	}
	if runtime.GOOS == "darwin" {
		return "xcode-select --install"
	}
	return "curl -sSL https://git-scm.com/install/linux"
}

func (d *doctor) ledger(ctx context.Context) (source string, whole bool) {
	path := d.f.runtime("ledger.db")
	if !exists(path) {
		return "", true
	}
	store, err := openStore(path, "ro")
	if err != nil {
		d.found("ledger", err, "cp BACKUP "+word(path))
		return "", false
	}
	defer store.Close()
	applied, state, err := d.folded(ctx, store, path)
	if err != nil && ctx.Err() != nil {
		return "", false
	}
	if !d.found("ledger", err, "cp BACKUP "+word(path)) {
		return "", false
	}
	d.work(applied, state)
	if applied.Current == "" {
		return "", true
	}
	d.limits, d.probes, d.running = state.Limits, state.Probes, applied.Running
	kept, err := d.f.results()
	if err != nil {
		path := d.f.runtime(checksFile)
		d.found("results of the agents", err, "mv "+word(path)+" "+word(path+".old"))
	}
	d.kept = stand(kept, d.probes, func(h cloud.Head) bool { return store.holds(h.Sequence, h.Hash) })
	set := applied.Sets[applied.Current]
	d.rule, d.brought = set.Applies, applied.Brought[applied.Current]
	return set.Source, true
}

func (d *doctor) folded(ctx context.Context, store *Store, path string) (applied engine.Applied, state engine.State, err error) {
	last, err := store.last()
	if err != nil {
		return applied, state, err
	}
	if s, err := openShelfAs(d.f.runtime(stateFile), "ro"); err == nil {
		defer s.close()
		if store.fits(s.stateHead, d.form, last) == nil {
			if book, err := engine.Reopen(noWrites{store}, wholeShelf{s}, "", time.Now); err == nil {
				book.View(func(a engine.Applied, s engine.State) { applied, state = a, s })
				return applied, state, nil
			}
		}
	}
	done, err := d.f.takesTurn(ctx)
	if err != nil {
		return applied, state, err
	}
	defer done()
	_, applied, state, err = recorded(path)
	return applied, state, err
}

func (d *doctor) work(applied engine.Applied, state engine.State) {
	was := d.part
	d.part = PartWork
	defer func() { d.part = was }()
	p := engine.ProgressOf(applied, state, time.Now())
	for _, c := range p.Causes() {
		n := Finding{What: strings.Join(c.Items, ", "), Fault: veil(c.Says), Items: c.Items}
		n.Fix = "satelle story show " + c.Items[0]
		if it := state.Items[c.On]; it != nil && !it.Ended {
			n.Fix = "satelle story show " + c.On
		}
		d.add(n)
	}
	for _, waits := range [][2]string{{engine.ByTime, WaitsForTime}, {engine.ByPerson, WaitsForPerson}} {
		n := Finding{What: "waits " + waits[1], Works: true, Waits: waits[1]}
		for _, s := range p.Items {
			if s.By == waits[0] && !s.Nothing {
				n.Items = append(n.Items, s.ID)
			}
		}
		if len(n.Items) != 0 {
			d.add(n)
		}
	}
}

func recorded(path string) (events []ledger.Event, applied engine.Applied, state engine.State, err error) {
	store, err := openStore(path, "ro")
	if err != nil {
		return nil, applied, state, err
	}
	defer store.Close()
	events, err = store.Read(0)
	if err == nil {
		err = ledger.Verify(events)
	}
	if err == nil {
		applied, state, err = engine.Fold(events)
	}
	return events, applied, state, err
}

func (d *doctor) applied(ctx context.Context, source, head string) {
	if d.f.tree().commit(ctx, source) == "" {
		d.found("applied", fmt.Errorf("commit %s is no longer in the factory repository", source), d.f.mends(ctx))
		return
	}
	changed, err := d.f.tree().differs(ctx, source, head)
	fix := "satelle apply"
	if d.rule != nil {
		changed = changed && d.f.newer(ctx, source) != ""
		fix = "satelle story new FILE"
	}
	if err == nil && changed {
		err = errors.New("the committed " + folder + " differs from what is applied")
		if d.rule != nil {
			err = fmt.Errorf("%w; a story that workflow %s takes and that changes %s applies it", err, d.rule.Workflow, folder)
		}
	}
	d.found("applied", err, fix)
}

func (d *doctor) brings() {
	if d.brought.As != "" || d.brought.Item == "" {
		d.add(Finding{What: "applied commit", Works: true, Note: veil(d.brought.String())})
	}
	if d.rule == nil {
		d.add(Finding{What: "apply", Works: true, Note: engine.NoneApplies})
	}
}

func (d *doctor) substrate(ctx context.Context, commit string) {
	f, done, err := d.apart()
	if err != nil {
		d.found(folder, err, "df -h "+word(os.TempDir()))
		return
	}
	defer done()
	const edit = "satelle check"
	c, err := f.configAt(ctx, commit)
	if !d.found(configFile, err, edit) {
		return
	}
	d.config = c
	set, _, unloaded := f.load(ctx, commit)
	agents, err := f.agentsAt(ctx, commit)
	d.found(agentsFile, err, edit)
	tools, unread := f.toolsAt(ctx, commit)
	if unread != nil {
		d.found(toolsFile, unread, edit)
	}
	d.found("workflows", unloaded, edit)
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if change := agents[name].instead(); change != "" {
			d.add(Finding{What: "level of agent " + name, Works: true, Note: "in " + agentsFile + " write " + change})
		}
	}
	d.part = PartMachine
	d.memory(ctx, f, c, set)
	if d.inForce {
		d.automodes(c.Permits)
	}
	d.tools(ctx, f, c, tools)
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		r := c.Repositories[name]
		if d.repository(ctx, name, r) {
			for _, agent := range slices.Sorted(maps.Keys(agents)) {
				d.agent(f, agent, agents[agent], name, r.Path)
			}
		}
	}
}

func (d *doctor) memory(ctx context.Context, f *Factory, c Config, set *engine.Set) {
	limit := f.memoryToHold(c, set)
	if limit == 0 {
		return
	}
	n := Finding{What: "memory of a run", Works: true}
	if d.f.Serving() {
		for _, l := range d.f.lacking() {
			if l.What == holdsRun {
				n.Note = l.Why
			}
		}
	} else if err := f.holdsMemory(ctx, c, limit); err != nil {
		n.Note = veil(err.Error())
	}
	d.add(n)
}

func (d *doctor) apart() (f *Factory, done func(), err error) {
	scratch, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		return nil, nil, err
	}
	f = &Factory{Root: d.f.Root, live: map[string]int{}, scratch: scratch, begun: d.f.begun, folded: d.running, tell: func(string) {}}
	f.role.started = d.f.role.started
	return f, func() { os.RemoveAll(scratch) }, nil
}

func (d *doctor) tools(ctx context.Context, f *Factory, c Config, tools map[string]Tool) {
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		if len(t.Secrets) != 0 && !f.readsAny(ctx, c, t.Secrets) {
			continue
		}
		_, err := f.toolFault(ctx, name, t)
		d.found(toolOf(name, t.Version), err, "satelle machine tools")
	}
}

func (d *doctor) repository(ctx context.Context, name string, r Repository) bool {
	path := word(r.Path)
	fix := "git -C " + path + " worktree repair"
	if _, err := r.tree().line(ctx, "rev-parse", "--git-dir"); err != nil {
		fix = "git -C " + path + " status"
		if !exists(r.Path) {
			fix = "git clone " + word(cmp.Or(r.URL, "URL")) + " " + path
		}
	} else if r.tree().commit(ctx, "refs/heads/"+r.preferred()) == "" {
		fix = "git -C " + path + " branch " + word(r.preferred())
	}
	return d.found("repository "+name, r.there(ctx), fix)
}

func (d *doctor) agent(f *Factory, name string, a Agent, where, path string) {
	use := adapters[a.Program]
	what := fmt.Sprintf("agent %s in %s", name, where)
	if _, err := f.finds(a.Program); err != nil {
		d.state(what, cloud.Agent{State: cloud.Failing}, fmt.Errorf("%s is not on PATH", a.Program), use.install)
		return
	}
	kept := d.kept[name]
	n := stateOf(name, a, kept, d.limits[engine.Account{Agent: name, Program: a.Program, Model: a.Model}], time.Now())
	switch {
	case n.State == cloud.AtLimit:
		d.state(what, n, errors.New(n.Reason), "")
	case a.counts(kept) && kept.State == cloud.Working:
		n.State = cloud.Working
		d.state(what, n, nil, "")
	default:
		d.mu.Lock()
		defer d.mu.Unlock()
		if !d.over {
			d.asks = append(d.asks, askedAgent{what, name, a, path})
		}
	}
}

func (d *doctor) ask(ctx context.Context) []Finding {
	if len(d.asks) == 0 {
		return nil
	}
	by := &doctor{f: d.f, part: PartMachine}
	f, done, err := d.apart()
	if err != nil {
		by.found(folder, err, "df -h "+word(os.TempDir()))
		return by.findings
	}
	defer done()
	defer f.dropsAllLeft()
	within, cancel := context.WithTimeout(ctx, agentsFor)
	defer cancel()
	said := make([]chan engine.Report, len(d.asks))
	for i, a := range d.asks {
		said[i] = make(chan engine.Report, 1)
		go func() {
			r := f.tries(within, a.agent, a.path, d.config)
			if within.Err() == nil || r.Verdict == engine.Passed {
				said[i] <- r
			}
			close(said[i])
		}()
	}
	late := make(chan struct{})
	defer context.AfterFunc(within, func() { time.AfterFunc(endsIn, func() { close(late) }) })()
	for i, a := range d.asks {
		var r engine.Report
		answered := false
		select {
		case r, answered = <-said[i]:
		case <-late:
		}
		if !answered {
			by.missed(a.what, "")
			continue
		}
		n := resultOf(a.name, a.agent, r, time.Now())
		fix := ""
		if n.State == cloud.Failing {
			fix = adapters[a.agent.Program].signIn
			if !cloud.SignedOut(r.Reason) {
				fix = "cd " + word(a.path) + " && " + adapters[a.agent.Program].hello(a.agent.Model)
			}
		}
		by.state(a.what, n, fault(r), fix)
	}
	return by.findings
}

func (d *doctor) state(what string, n cloud.Agent, err error, fix string) {
	said := Finding{What: what, Works: err == nil, State: n.State, Until: n.Until}
	if err != nil {
		said.Fault, said.Fix = veil(err.Error()), fix
	}
	d.add(said)
}
