package factory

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

type Examination struct {
	F        *Factory
	Findings []Finding
	limits   map[engine.Account]engine.Limit
	probes   map[engine.Account]engine.Probe
	events   []ledger.Event
	kept     map[string]cloud.Agent
	rule     *engine.Applies
	brought  engine.Brought
	running  engine.Running
	inForce  bool
}

func (d *Examination) Found(what string, err error, fix string) bool {
	n := Finding{What: what, Works: err == nil}
	if err != nil {
		n.Fault = Veil(err.Error())
		n.Fix = fix
	}
	d.Findings = append(d.Findings, n)
	return err == nil
}

func Doctor(ctx context.Context, root, version string, released bool) []Finding {
	d := &Examination{F: &Factory{Root: root, Live: map[string]int{}}}
	d.F.Begun, d.F.Role.Started, _ = d.F.started()
	d.Findings = LookAtService(ctx, root, true).Parts
	if runtime.GOOS == "linux" {
		d.weight(ctx)
	}
	if released {
		d.release(ctx, version)
	}
	d.serve(ctx)
	d.temporary()
	if !d.git(ctx) {
		return d.Findings
	}
	source := d.ledger(ctx)
	if ctx.Err() != nil {
		return d.Findings
	}
	d.Joined(ctx)
	head := d.F.Tree().Commit(ctx, "HEAD")
	if head == "" {
		d.Found("factory", errors.New("the factory repository has no commit"), "git add "+Folder+" && git commit")
		return d.Findings
	}
	if source == "" {
		d.Found("applied", errors.New("nothing is applied"), "satelle apply")
		source = head
	} else {
		d.inForce = true
		d.applied(ctx, source, head)
		d.brings()
	}
	d.Substrate(ctx, source)
	return d.Findings
}

func (d *Examination) release(ctx context.Context, version string) {
	newest, err := Newest(ctx)
	if err != nil {
		d.Findings = append(d.Findings, Finding{What: "release", Works: true, Note: Veil("whether a newer one is there is not known: " + err.Error())})
		return
	}
	if NewerThan(newest, version) {
		err = fmt.Errorf("release %s is there, and this is %s", newest, version)
	}
	d.Found("release", err, "satelle update")
}

func (d *Examination) serve(ctx context.Context) {
	if !d.F.Serving() {
		return
	}
	again := "stop serve, and run satelle serve"
	now, err := d.F.Served()
	if now.Service {
		satelle := "satelle"
		if own, err := os.Executable(); err == nil && now.Program != "" && now.Program != own {
			satelle = Word(now.Program)
		}
		again = satelle + " service remove && " + satelle + " service install"
		if off, _ := givesNoWay(ctx); off {
			again += " --give-way " + GiveWayOff
		}
	}
	if err != nil {
		d.Found("serve", fmt.Errorf("which program it runs is not known: %w", err), again)
		return
	}
	said, err := VersionOf(ctx, now.Program)
	if err != nil {
		d.Found("serve", fmt.Errorf("it runs %s, and the program on the disk cannot take its place: %w", now.Version, err),
			fmt.Sprintf("mv %s.prev %s", now.Program, now.Program))
		return
	}
	if said != now.Version {
		err = fmt.Errorf("it runs %s, and %s is %s", now.Version, now.Program, said)
	}
	if now.Change != nil {
		again = "satelle status"
	}
	d.Found("serve", err, again)
}

func (d *Examination) temporary() {
	places := TemporaryIn()
	if now, err := d.F.Served(); d.F.Serving() && err == nil && len(now.Temporary) != 0 {
		places = now.Temporary
	}
	dir, err := madeIn(places, func(string) error { return nil })
	if !d.Found("temporary folder", err, "make room in /var/tmp, or give satelle serve a folder on a disk with TMPDIR") {
		return
	}
	os.Remove(dir)
	if LiesInMemory(filepath.Dir(dir)) {
		d.Findings[len(d.Findings)-1].Note = fmt.Sprintf("the temporary folders of runs are in memory, in %s: make /var/tmp a folder on a disk, or give satelle serve one with TMPDIR", filepath.Dir(dir))
	}
}

func (d *Examination) git(ctx context.Context) bool {
	_, err := exec.LookPath("git")
	if !d.Found("git", err, "install git and put it on PATH") {
		return false
	}
	for _, key := range []string{"user.name", "user.email"} {
		value, _ := d.F.Tree().Line(ctx, "config", key)
		if value == "" {
			d.Found("git "+key, errors.New("it is not set, and a script that commits or merges needs it"), "git config --global "+key+" VALUE")
		}
	}
	return true
}

func (d *Examination) ledger(ctx context.Context) string {
	path := d.F.Runtime("ledger.db")
	if !Exists(path) {
		return ""
	}
	done, err := d.F.TakesTurn(ctx)
	if err != nil {
		return ""
	}
	fix := "cp BACKUP " + path
	events, applied, state, err := recorded(path)
	done()
	if !d.Found("ledger", err, fix) || applied.Current == "" {
		return ""
	}
	d.limits, d.probes, d.events, d.running = state.Limits, state.Probes, events, applied.Running
	set := applied.Sets[applied.Current]
	d.rule, d.brought = set.Applies, applied.Brought[applied.Current]
	return set.Source
}

func recorded(path string) (events []ledger.Event, applied engine.Applied, state engine.State, err error) {
	store, err := OpenStoreAs(path, "ro")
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

func (d *Examination) applied(ctx context.Context, source, head string) {
	if d.F.Tree().Commit(ctx, source) == "" {
		d.Found("applied", fmt.Errorf("commit %s is no longer in the factory repository", source), d.F.mends(ctx))
		return
	}
	changed, err := d.F.Tree().differs(ctx, source, head)
	fix := "satelle apply"
	if d.rule != nil {
		changed = changed && d.F.Newer(ctx, source) != ""
		fix = d.story()
	}
	if err == nil && changed {
		err = errors.New("the committed " + Folder + " differs from what is applied")
	}
	d.Found("applied", err, fix)
}

func (d *Examination) story() string {
	return "satelle story new FILE, with a story that workflow " + d.rule.Workflow + " takes and that changes " + Folder
}

func (d *Examination) brings() {
	if d.brought.As != "" || d.brought.Item == "" {
		d.Findings = append(d.Findings, Finding{What: "applied commit", Works: true, Note: Veil(d.brought.String())})
	}
	if d.rule == nil {
		d.Findings = append(d.Findings, Finding{What: "apply", Works: true, Note: engine.NoneApplies})
	}
}

func (d *Examination) Substrate(ctx context.Context, commit string) {
	scratch, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		d.Found(Folder, err, "make room in "+os.TempDir())
		return
	}
	defer os.RemoveAll(scratch)
	f := &Factory{Root: d.F.Root, Live: map[string]int{}, scratch: scratch, Begun: d.F.Begun, folded: d.running, Say: func(string) {}}
	f.Role.Started = d.F.Role.Started
	edit := "$EDITOR " + Folder + " && git commit -a && satelle apply"
	if d.rule != nil {
		edit = d.story() + "; or, when that workflow cannot run, " + edit + " --repair REASON"
	}
	c, err := f.ConfigAt(ctx, commit)
	if !d.Found(ConfigFile, err, edit) {
		return
	}
	set, _, unloaded := f.Load(ctx, commit)
	d.memory(ctx, f, c, set)
	if d.inForce {
		d.automodes(c.Permits)
	}
	agents, err := f.AgentsAt(ctx, commit)
	d.Found(AgentsFile, err, edit)
	d.tools(ctx, f, c, commit, edit)
	d.Found("workflows", unloaded, edit)
	kept, err := d.F.Results()
	d.kept = Stand(kept, d.probes, func(h cloud.Head) bool {
		return h.Sequence != 0 && h.Sequence <= uint64(len(d.events)) && d.events[h.Sequence-1].Hash == h.Hash
	})
	if err != nil {
		path := d.F.Runtime(ChecksFile)
		d.Found("results of the agents", err, "mv "+path+" "+path+".old")
	}
	for _, name := range slices.Sorted(maps.Keys(agents)) {
		if change := agents[name].instead(); change != "" {
			d.Findings = append(d.Findings, Finding{What: "level of agent " + name, Works: true, Note: "in " + AgentsFile + " write " + change})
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

func (d *Examination) memory(ctx context.Context, f *Factory, c Config, set *engine.Set) {
	limit := f.MemoryToHold(c, set)
	if limit == 0 {
		return
	}
	n := Finding{What: "memory of a run", Works: true}
	if d.F.Serving() {
		for _, l := range d.F.Lacking() {
			if l.What == HoldsRun {
				n.Note = l.Why
			}
		}
	} else if err := f.HoldsMemory(ctx, c, limit); err != nil {
		n.Note = Veil(err.Error())
	}
	d.Findings = append(d.Findings, n)
}

func (d *Examination) tools(ctx context.Context, f *Factory, c Config, commit, edit string) {
	tools, err := f.ToolsAt(ctx, commit)
	if err != nil {
		d.Found(ToolsFile, err, edit)
	}
	for _, name := range slices.Sorted(maps.Keys(tools)) {
		t := tools[name]
		if len(t.Secrets) != 0 && !f.ReadsAny(ctx, c, t.Secrets) {
			continue
		}
		_, err := f.ToolFault(ctx, name, t)
		d.Found(ToolOf(name, t.Version), err, f.mendsTool(name, t))
	}
}

func (d *Examination) repository(ctx context.Context, name string, r Repository) bool {
	what := "repository " + name
	fix := "git clone URL " + r.Path
	if _, err := r.Tree().Line(ctx, "rev-parse", "--git-dir"); err == nil {
		fix = "git -C " + r.Path + " branch " + r.Branch
	}
	return d.Found(what, r.There(ctx), fix)
}

func (d *Examination) agent(ctx context.Context, f *Factory, name string, a Agent, where string, c Config) {
	use := Adapters[a.Program]
	what := fmt.Sprintf("agent %s in %s", name, where)
	if _, err := f.Finds(a.Program); err != nil {
		d.state(what, cloud.Agent{State: cloud.Failing}, fmt.Errorf("%s is not on PATH", a.Program), use.Install)
		return
	}
	n := StateOf(name, a, d.kept[name], d.limits[engine.Account{Agent: name, Program: a.Program, Model: a.Model}], time.Now())
	if n.State != cloud.AtLimit {
		r := f.Tries(ctx, a, c.Repositories[where].Path, c)
		if n = ResultOf(name, a, r, time.Now()); n.State != cloud.AtLimit {
			d.state(what, n, Fault(r), use.SignIn)
			return
		}
		d.kept[name] = n
	}
	d.state(what, n, errors.New(n.Reason), "satelle doctor, once that time has passed")
}

func (d *Examination) state(what string, n cloud.Agent, err error, fix string) {
	d.Found(what, err, fix)
	last := &d.Findings[len(d.Findings)-1]
	last.State, last.Until = n.State, n.Until
}
