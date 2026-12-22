package host

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

type Finding struct {
	What  string
	Works bool
	Fault string `json:",omitempty"`
	Note  string `json:",omitempty"`
	Fix   string `json:",omitempty"`
}

type doctor struct {
	f        *Factory
	findings []Finding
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
	if released {
		d.release(ctx, version)
	}
	d.serve(ctx)
	if !d.git(ctx) {
		return d.findings
	}
	source := d.ledger()
	d.joined(ctx)
	head := d.f.tree().commit(ctx, "HEAD")
	if head == "" {
		d.found("factory", errors.New("the factory repository has no commit"), "git add "+folder+" && git commit")
		return d.findings
	}
	if source == "" {
		d.found("applied", errors.New("nothing is applied"), "satelle apply")
		source = head
	} else {
		d.applied(ctx, source, head)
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

func (d *doctor) ledger() string {
	path := d.f.runtime("ledger.db")
	if !exists(path) {
		return ""
	}
	fix := "cp BACKUP " + path
	store, err := openStore(path, "ro")
	if err != nil {
		d.found("ledger", err, fix)
		return ""
	}
	defer store.Close()
	events, err := store.Read(0)
	if err == nil {
		err = ledger.Verify(events)
	}
	var applied engine.Applied
	if err == nil {
		applied, _, err = engine.Fold(events)
	}
	if !d.found("ledger", err, fix) || applied.Current == "" {
		return ""
	}
	return applied.Sets[applied.Current].Source
}

func (d *doctor) applied(ctx context.Context, source, head string) {
	if d.f.tree().commit(ctx, source) == "" {
		d.found("applied", fmt.Errorf("commit %s is no longer in the factory repository", source), "git fetch REMOTE "+source)
		return
	}
	changed, err := d.f.tree().differs(ctx, source, head)
	if err == nil && changed {
		err = errors.New("the committed " + folder + " differs from what is applied")
	}
	d.found("applied", err, "satelle apply")
}

func (d *doctor) substrate(ctx context.Context, commit string) {
	scratch, err := os.MkdirTemp("", "satelle-")
	if err != nil {
		d.found(folder, err, "make room in "+os.TempDir())
		return
	}
	defer os.RemoveAll(scratch)
	f := &Factory{Root: d.f.Root, live: map[string]int{}, scratch: scratch}
	edit := "$EDITOR " + folder + " && git commit -a && satelle apply"
	c, err := f.configAt(ctx, commit)
	if !d.found(configFile, err, edit) {
		return
	}
	agents, err := f.agentsAt(ctx, commit)
	d.found(agentsFile, err, edit)
	_, _, err = f.load(ctx, commit)
	d.found("workflows", err, edit)
	for _, r := range c.Machine.Pressure.limits() {
		if r.limit != 0 {
			_, err := pressed(r.name)
			d.found("pressure of "+r.name, err, edit)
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

func (d *doctor) repository(ctx context.Context, name string, r Repository) bool {
	what := "repository " + name
	t := r.tree()
	if _, err := t.line(ctx, "rev-parse", "--git-dir"); err != nil {
		return d.found(what, err, "git clone URL "+r.Path)
	}
	if t.commit(ctx, "refs/heads/"+r.Branch) == "" {
		return d.found(what, fmt.Errorf("it has no branch %s", r.Branch), "git -C "+r.Path+" branch "+r.Branch)
	}
	return d.found(what, nil, "")
}

func (d *doctor) agent(ctx context.Context, f *Factory, name string, a Agent, where string, c Config) {
	use := adapters[a.Program]
	what := fmt.Sprintf("agent %s in %s", name, where)
	if _, err := exec.LookPath(a.Program); err != nil {
		d.found(what, fmt.Errorf("%s is not on PATH", a.Program), use.install)
		return
	}
	s := session{id: newUUID(), dir: c.Repositories[where].Path, config: c, prompt: "The verdict is passed. The reason is ok."}
	report := f.ask(ctx, a, s, nil)
	var err error
	if report.Verdict != engine.Passed {
		err = errors.New(strings.TrimSpace(string(report.Verdict) + ": " + report.Reason))
	}
	d.found(what, err, use.signIn)
}
