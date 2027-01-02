package host

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Finding struct {
	What  string
	Works bool
	State string    `json:",omitempty"`
	Until time.Time `json:",omitzero"`
	Fault string    `json:",omitempty"`
	Note  string    `json:",omitempty"`
	Fix   string    `json:",omitempty"`
}

type doctor struct {
	f        *Factory
	findings []Finding
	limits   map[engine.Account]engine.Limit
	probes   map[engine.Account]engine.Probe
	holds    func(cloud.Head) bool
	kept     map[string]cloud.Agent
	rule     *engine.Applies
	brought  engine.Brought
	running  engine.Running
	inForce  bool
	untold   bool
}

func (d *doctor) found(what string, err error, fix string) bool {
	n := Finding{What: what, Works: err == nil}
	if err != nil {
		n.Fault = veil(err.Error())
		n.Fix = fix
	}
	d.findings = append(d.findings, n)
	return err == nil
}

func Doctor(ctx context.Context, root, version string, released bool) []Finding {
	d := &doctor{f: &Factory{Root: root, live: map[string]int{}}}
	d.f.begun, d.f.role.started, _ = d.f.started()
	d.findings = LookAtService(ctx, root, true).Parts
	if runtime.GOOS == "linux" {
		d.weight(ctx)
	}
	if released {
		d.release(ctx, version)
	}
	d.serve(ctx)
	d.temporary()
	if !d.git(ctx) {
		return d.findings
	}
	source := d.ledger(ctx)
	if ctx.Err() != nil {
		return d.findings
	}
	d.joined(ctx)
	head := d.f.tree().commit(ctx, "HEAD")
	if head == "" {
		d.found("factory", errors.New("the factory repository has no commit"), "git add "+folder+" && git commit")
		return d.findings
	}
	if d.untold {
		return d.findings
	}
	if source == "" {
		d.found("applied", errors.New("nothing is applied"), "satelle apply")
		source = head
	} else {
		d.inForce = true
		d.applied(ctx, source, head)
		d.brings()
	}
	d.substrate(ctx, source)
	return d.findings
}

func (d *doctor) release(ctx context.Context, version string) {
	newest, err := Newest(ctx)
	if err != nil {
		d.findings = append(d.findings, Finding{What: "release", Works: true, Note: veil("whether a newer one is there is not known: " + err.Error())})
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
	again := "stop serve, and run satelle serve"
	now, err := d.f.served()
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
		d.found("serve", fmt.Errorf("it runs %s, and the program on the disk cannot take its place: %w", now.Version, err),
			fmt.Sprintf("mv %s.prev %s", now.Program, now.Program))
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

func (d *doctor) temporary() {
	places := temporaryIn()
	if now, err := d.f.served(); d.f.Serving() && err == nil && len(now.Temporary) != 0 {
		places = now.Temporary
	}
	dir, err := madeIn(places, func(string) error { return nil })
	if !d.found("temporary folder", err, "make room in /var/tmp, or give satelle serve a folder on a disk with TMPDIR") {
		return
	}
	os.Remove(dir)
	if liesInMemory(filepath.Dir(dir)) {
		d.findings[len(d.findings)-1].Note = fmt.Sprintf("the temporary folders of runs are in memory, in %s: make /var/tmp a folder on a disk, or give satelle serve one with TMPDIR", filepath.Dir(dir))
	}
}

func (d *doctor) git(ctx context.Context) bool {
	_, err := exec.LookPath("git")
	if !d.found("git", err, "install git and put it on PATH") {
		return false
	}
	for _, key := range []string{"user.name", "user.email"} {
		value, _ := d.f.tree().line(ctx, "config", key)
		if value == "" {
			d.found("git "+key, errors.New("it is not set, and a script that commits or merges needs it"), "git config --global "+key+" VALUE")
		}
	}
	return true
}

func (d *doctor) ledger(ctx context.Context) string {
	path := d.f.runtime("ledger.db")
	if !exists(path) {
		return d.inPart(ctx)
	}
	done, err := d.f.takesTurn(ctx)
	if err != nil {
		return ""
	}
	fix := "cp BACKUP " + path
	events, whole, applied, state, err := recorded(path)
	done()
	if err == nil && !whole && d.f.lacksLedger() != nil {
		return d.inPart(ctx)
	}
	if !d.found("ledger", err, fix) || applied.Current == "" {
		return ""
	}
	return d.knows(applied, state.Limits, state.Probes, func(h cloud.Head) bool {
		return h.Sequence != 0 && h.Sequence <= uint64(len(events)) && events[h.Sequence-1].Hash == h.Hash
	})
}

func (d *doctor) inPart(ctx context.Context) string {
	j, err := d.f.joined()
	if j == nil || err != nil {
		return ""
	}
	n := Finding{What: "ledger", Works: true, Note: "this machine does not hold the whole ledger and asks the hub for what its work needs; satelle join --as lead fetches the whole ledger"}
	defer func() { d.findings = append(d.findings, n) }()
	p, err := d.f.ruledNow(ctx, j)
	if errors.Is(err, errNothingApplied) {
		return ""
	}
	if err != nil {
		d.untold = true
		n.Note = veil(n.Note + "; what is applied is not known here, and what rests on it is not looked at: " + err.Error())
		return ""
	}
	limits, probes := map[engine.Account]engine.Limit{}, map[engine.Account]engine.Probe{}
	for _, l := range p.Limits {
		limits[l.Account] = l
	}
	for _, o := range p.Probes {
		probes[o.Account] = o.Probe
	}
	return d.knows(p.Applied, limits, probes, func(h cloud.Head) bool { return h.Sequence != 0 && h.Sequence <= p.Head.Sequence })
}

func (f *Factory) ruledNow(ctx context.Context, j *joined) (engine.Pulled, error) {
	st, err := f.stockOf(j)
	if err != nil {
		return engine.Pulled{}, err
	}
	defer st.log.Close()
	s, err := client.SignedIn(j.Server)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, answering)
		defer cancel()
		p := st.pull(ctx, s)
		if err = p.applied(); err == nil {
			p.book.Head.Sequence = p.head
			return p.book, nil
		}
	}
	if st.book.Applied.Current != "" && !errors.Is(err, errNothingApplied) {
		return st.pulled(), nil
	}
	return engine.Pulled{}, err
}

func (d *doctor) knows(applied engine.Applied, limits map[engine.Account]engine.Limit, probes map[engine.Account]engine.Probe, holds func(cloud.Head) bool) string {
	d.limits, d.probes, d.holds, d.running = limits, probes, holds, applied.Running
	set := applied.Sets[applied.Current]
	d.rule, d.brought = set.Applies, applied.Brought[applied.Current]
	return set.Source
}

func recorded(path string) (events []ledger.Event, whole bool, applied engine.Applied, state engine.State, err error) {
	store, err := openStore(path, "ro")
	if err != nil {
		return nil, false, applied, state, err
	}
	defer store.Close()
	if whole, err = store.whole(); err == nil {
		events, err = store.Read(0)
	}
	if err == nil {
		err = ledger.Verify(events)
	}
	if err == nil {
		applied, state, err = engine.Fold(events)
	}
	return events, whole, applied, state, err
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
		fix = d.story()
	}
	if err == nil && changed {
		err = errors.New("the committed " + folder + " differs from what is applied")
	}
	d.found("applied", err, fix)
}

func (d *doctor) story() string {
	return "satelle story new FILE, with a story that workflow " + d.rule.Workflow + " takes and that changes " + folder
}

func (d *doctor) brings() {
	if d.brought.As != "" || d.brought.Item == "" {
		d.findings = append(d.findings, Finding{What: "applied commit", Works: true, Note: veil(d.brought.String())})
	}
	if d.rule == nil {
		d.findings = append(d.findings, Finding{What: "apply", Works: true, Note: engine.NoneApplies})
	}
}

func (d *doctor) substrate(ctx context.Context, commit string) {
	scratch, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		d.found(folder, err, "make room in "+os.TempDir())
		return
	}
	defer os.RemoveAll(scratch)
	f := &Factory{Root: d.f.Root, live: map[string]int{}, scratch: scratch, begun: d.f.begun, folded: d.running, tell: func(string) {}}
	f.role.started = d.f.role.started
	edit := "$EDITOR " + folder + " && git commit -a && satelle apply"
	if d.rule != nil {
		edit = d.story() + "; or, when that workflow cannot run, " + edit + " --repair REASON"
	}
	c, err := f.configAt(ctx, commit)
	if !d.found(configFile, err, edit) {
		return
	}
	set, _, unloaded := f.load(ctx, commit)
	d.memory(ctx, f, c, set)
	if d.inForce {
		d.automodes(c.Permits)
	}
	agents, err := f.agentsAt(ctx, commit)
	d.found(agentsFile, err, edit)
	d.tools(ctx, f, c, commit, edit)
	d.found("workflows", unloaded, edit)
	kept, err := d.f.results()
	d.kept = stand(kept, d.probes, d.holds)
	if err != nil {
		path := d.f.runtime(checksFile)
		d.found("results of the agents", err, "mv "+path+" "+path+".old")
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if change := agents[name].instead(); change != "" {
			d.findings = append(d.findings, Finding{What: "level of agent " + name, Works: true, Note: "in " + agentsFile + " write " + change})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Repositories)) {
		r := c.Repositories[name]
		if d.repository(ctx, name, r) {
			for _, agent := range slices.Sorted(maps.Keys(agents)) {
				d.agent(ctx, f, agent, agents[agent], name, c)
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
	d.findings = append(d.findings, n)
}

func (d *doctor) tools(ctx context.Context, f *Factory, c Config, commit, edit string) {
	tools, err := f.toolsAt(ctx, commit)
	if err != nil {
		d.found(toolsFile, err, edit)
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		if len(t.Secrets) != 0 && !f.readsAny(ctx, c, t.Secrets) {
			continue
		}
		_, err := f.toolFault(ctx, name, t)
		d.found(toolOf(name, t.Version), err, f.mendsTool(name, t))
	}
}

func (d *doctor) repository(ctx context.Context, name string, r Repository) bool {
	what := "repository " + name
	fix := "git clone URL " + r.Path
	if _, err := r.tree().line(ctx, "rev-parse", "--git-dir"); err == nil {
		fix = "git -C " + r.Path + " branch " + r.Branch
	}
	return d.found(what, r.there(ctx), fix)
}

func (d *doctor) agent(ctx context.Context, f *Factory, name string, a Agent, where string, c Config) {
	use := adapters[a.Program]
	what := fmt.Sprintf("agent %s in %s", name, where)
	if _, err := f.finds(a.Program); err != nil {
		d.state(what, cloud.Agent{State: cloud.Failing}, fmt.Errorf("%s is not on PATH", a.Program), use.install)
		return
	}
	n := stateOf(name, a, d.kept[name], d.limits[engine.Account{Agent: name, Program: a.Program, Model: a.Model}], time.Now())
	if n.State != cloud.AtLimit {
		r := f.tries(ctx, a, c.Repositories[where].Path, c)
		if n = resultOf(name, a, r, time.Now()); n.State != cloud.AtLimit {
			d.state(what, n, fault(r), use.signIn)
			return
		}
		d.kept[name] = n
	}
	d.state(what, n, errors.New(n.Reason), "satelle doctor, once that time has passed")
}

func (d *doctor) state(what string, n cloud.Agent, err error, fix string) {
	d.found(what, err, fix)
	last := &d.findings[len(d.findings)-1]
	last.State, last.Until = n.State, n.Until
}
