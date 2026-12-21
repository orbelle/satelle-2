package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/orbelle/satelle/v2/worktree"
	"github.com/pelletier/go-toml/v2"
)

// Stage 4: story worktrees and the agent commands that act on them. satelle
// open (an operator's act) claims an interactive lease, prepares the item's
// worktree under the member's declared root and starts a harness there;
// satelle commit, push and done act on the lease found from the working
// directory (SPEC 8.2, 8.3).

// controlRepo resolves the ledger and the control repository for commands
// run from the control checkout.
func controlRepo(g globals, what string) (dir, project, control string, err error) {
	dir, project, err = ledgerPaths(g.dir)
	if err != nil {
		return "", "", "", err
	}
	if project == "" {
		return "", "", "", fmt.Errorf("%s needs the control repository: run it inside the repository whose .satelle/ holds satelle.toml", what)
	}
	return dir, project, filepath.Dir(project), nil
}

// memberAdd is satelle member add NAME --checkout P --worktrees W: where the
// member's checkout and story worktrees are on this host, in the
// machine-local members.local.toml (appendix A.1).
func memberCommand(args []string, g globals) error {
	const use = "usage: satelle member add NAME --checkout PATH --worktrees PATH"
	if len(args) < 2 || args[0] != "add" || strings.HasPrefix(args[1], "-") {
		return errors.New(use)
	}
	name := args[1]
	fs := flag.NewFlagSet("member add", flag.ContinueOnError)
	checkout := fs.String("checkout", "", "the member's checkout on this host")
	worktrees := fs.String("worktrees", "", "the directory story worktrees are created under")
	if err := fs.Parse(args[2:]); err != nil || fs.NArg() != 0 || *checkout == "" || *worktrees == "" {
		return errors.New(use)
	}
	dir, project, _, err := controlRepo(g, "member add")
	if err != nil {
		return err
	}
	declared, err := declaredMembers(dir, project)
	if err != nil {
		return err
	}
	if !slices.Contains(declared, name) {
		return refused(fmt.Errorf("member %q is not declared (members: %s)", name, strings.Join(declared, ", ")))
	}
	top, wt, err := placeMember(*checkout, *worktrees)
	if err != nil {
		return err
	}
	path, err := writeMemberEntry(project, name, top, wt)
	if err != nil {
		return err
	}
	fmt.Printf("member %s: checkout %s, worktrees under %s (%s)\n", name, top, wt, path)
	return nil
}

// placeMember checks a member's place on this host as member add does: the
// checkout is a Git top level and the worktree root is outside it. It returns
// the checkout's physical top level and the absolute worktree root.
func placeMember(checkout, worktrees string) (top, wt string, err error) {
	co, err := filepath.Abs(checkout)
	if err != nil {
		return "", "", err
	}
	if top, err = gitx.TopLevel(co); err != nil {
		return "", "", refused(fmt.Errorf("%s is not a git checkout: %w", co, err))
	}
	if wt, err = filepath.Abs(worktrees); err != nil {
		return "", "", err
	}
	if rel, err := filepath.Rel(top, wt); err == nil && filepath.IsLocal(rel) {
		return "", "", refused(fmt.Errorf("the worktree root %s is inside the checkout %s; put it beside it (for example %s-wt)", wt, top, top))
	}
	return top, wt, nil
}

// writeMemberEntry records member name's checkout and worktree root in the
// project's machine-local members.local.toml, keeping every other entry, and
// returns the file's path (satelle member add and satelle factory setup).
func writeMemberEntry(project, name, top, wt string) (string, error) {
	path := filepath.Join(project, "members.local.toml")
	file := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := toml.Unmarshal(data, &file); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	members, _ := file["members"].(map[string]any)
	if members == nil {
		members = map[string]any{}
	}
	members[name] = map[string]any{"checkout": top, "worktrees": wt}
	file["members"] = members
	data, err := toml.Marshal(file)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, append([]byte("# Machine-local: where members live on this host (satelle member add). Not tracked.\n"), data...), 0o644); err != nil {
		return "", err
	}
	_ = worktree.WriteFactoryPointer(top, project)
	return path, nil
}

// declaredMembers are the members of the applied policy, or before the first
// apply those of the working tree's satelle.toml.
func declaredMembers(dir, project string) ([]string, error) {
	s, err := replica.Snapshot(dir)
	if err != nil {
		return nil, err
	}
	if s.Policy != nil {
		return slices.Sorted(maps.Keys(s.Policy.Members)), nil
	}
	cfg, err := readSettings(project)
	if err != nil || cfg == nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(cfg.Members)), nil
}

// memberPlace returns where member's checkout and worktree root are on this
// host. The control repository is member self's checkout by default; the
// worktree root is always declared (satelle member add).
func memberPlace(control, member string) (string, string, error) {
	local, err := policy.LoadLocal(control)
	if err != nil {
		return "", "", err
	}
	m := local.Members[member]
	if m.Checkout == "" && member == "self" {
		m.Checkout = control
	}
	if m.Checkout == "" || m.Worktrees == "" {
		return "", "", refused(fmt.Errorf("member %s has no %s on this host; run satelle member add %s --checkout PATH --worktrees PATH",
			member, map[bool]string{true: "worktree root", false: "checkout"}[m.Checkout != ""], member))
	}
	return m.Checkout, m.Worktrees, nil
}

func openCommand(args []string, g globals) error {
	const use = "usage: satelle open ITEM [--no-launch] [-- COMMAND ARGS...] (default command: claude)"
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		return errors.New(use)
	}
	id := args[0]
	noLaunch := false
	var command []string
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--no-launch" || a == "-no-launch":
			noLaunch = true
		case a == "--":
			command = args[i+1:]
			i = len(args)
		default:
			return errors.New(use)
		}
	}
	if noLaunch && len(command) != 0 {
		return errors.New(use)
	}
	if isClaude(command) {
		for _, a := range command[1:] {
			if a == "--settings" || strings.HasPrefix(a, "--settings=") {
				return refused(errors.New("open supplies claude's --settings (the applied hooks and autoMode); pass other arguments only"))
			}
		}
	}
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		return refused(fmt.Errorf("open is an operator's act; SATELLE_ITEM=%s says this runs under an item's lease", item))
	}
	dir, project, control, err := controlRepo(g, "open")
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	it := s.Items[id]
	switch {
	case it == nil:
		return refused(fmt.Errorf("no item %s", id))
	case s.Policy == nil:
		return refused(errors.New("no policy is applied, so no item is placed on a station; satelle policy apply first"))
	}
	pol, err := policy.Load(control, s.Policy.Revision)
	if err != nil {
		return fmt.Errorf("applied policy %s: %w", s.Policy.Revision, err)
	}
	if st, ok := pol.Workflows[it.Workflow].Stations[it.Station]; ok && !st.Worktree {
		return refused(fmt.Errorf("station %s declares no worktree: its work does not write the tree, so open prepares no story branch for it", it.Station))
	}
	main := cmp.Or(pol.Members[it.Member].Main, "main")
	checkout, root, err := memberPlace(control, it.Member)
	if err != nil {
		return err
	}
	claimed, err := f.Claim(actor, factory.Claim{Item: id, Interactive: true})
	if err != nil {
		return refused(err)
	}
	epoch := claimed.Lease.Epoch
	prepared := false
	defer func() {
		if !prepared {
			_ = f.Release(actor, id, epoch) // the session never started
		}
	}()
	w, err := gitx.EnsureWorktree(checkout, root, id, main, claimed.Git.Pushed)
	if err != nil {
		return refused(err)
	}
	if w.Preserved != "" {
		fmt.Printf("local work on %s did not contain the recorded tip %s: it is kept on %s and the branch resumes from the recorded tip\n",
			w.Branch, shortRev(claimed.Git.Pushed), w.Preserved)
	}
	if err := f.RecordWorktree(actor, id, epoch, w.Branch, w.Base); err != nil {
		return err
	}
	runtime := filepath.Join(project, "runtime")
	base := cmp.Or(claimed.Git.Base, w.Base)
	lf := worktree.Lease{Item: id, Epoch: epoch, Until: claimed.Lease.Until, Holder: actor, Member: it.Member, Station: it.Station,
		Base: base, Policy: s.Policy.Revision, Branch: w.Branch, Worktree: w.Path, Checkout: checkout, Project: project}
	if err := worktree.Write(runtime, lf); err != nil {
		return err
	}
	if err := worktree.WritePointer(w.Path, worktree.Pointer{Project: project, Item: id}); err != nil {
		return err
	}
	prepared = true
	fmt.Printf("opened %s (epoch %d, %s/%s) in %s on %s, base %s; lease until %s\n", id, epoch, it.Workflow, it.Station, w.Path, w.Branch,
		shortRev(base), time.UnixMilli(claimed.Lease.Until).UTC().Format(time.RFC3339))
	if noLaunch {
		fmt.Println("No session launched: work there with satelle commit, push and done; the first hook event from the worktree binds its session, whose hooks renew the lease.")
		return nil
	}
	if len(command) == 0 {
		command = []string{"claude"}
	}
	settingsEnv, err := driver.Withhold(pol.Withheld(cmp.Or(it.Member, "self")), filepath.Join(runtime, "open", fmt.Sprintf("%s-%d", id, epoch)))
	if err != nil {
		finishLaunch(f, actor, lf)
		return fmt.Errorf("the session's withheld credential directories cannot be prepared: %w", err)
	}
	if isClaude(command) {
		// The applied revision's hooks and autoMode go in the launch settings,
		// whatever the story branch tracks in .claude/settings.json (SPEC 9.2),
		// for the default launch and an explicit claude command alike; the
		// command's own arguments follow them unchanged.
		settings, err := hook.LaunchSettings(control, pol, gitOrigin(control))
		if err != nil {
			finishLaunch(f, actor, lf)
			return err
		}
		command = append([]string{command[0], "--settings", settings}, command[1:]...)
		settingsEnv = append(settingsEnv, hook.SettingsEnv+"="+settings)
	}
	return launch(f, actor, lf, command, settingsEnv...)
}

// isClaude reports whether command runs Claude Code (by its program name).
func isClaude(command []string) bool {
	return len(command) > 0 && strings.TrimSuffix(filepath.Base(command[0]), ".exe") == "claude"
}

func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return cmp.Or(rev, "none")
}

// launch runs the interactive harness in the worktree, renews the lease at a
// third of its length while it lives, and releases the lease when it ends
// without presenting (SPEC 8.2: whatever supervises the session renews).
func launch(f *replica.Store, actor string, lf worktree.Lease, command []string, env ...string) error {
	if _, err := exec.LookPath(command[0]); err != nil {
		finishLaunch(f, actor, lf)
		return fmt.Errorf("launch %s: %w", command[0], err)
	}
	// The harness is recorded (starting) before it exists, and held at the
	// session gate until its pid is registered live: a harness that outlives
	// this supervisor is still known, and the tree is not reused until it is
	// confirmed stopped.
	host, _ := os.Hostname()
	run := factory.Run{Session: fmt.Sprintf("open-%s-%d", lf.Item, lf.Epoch), Launcher: "interactive", Dir: lf.Worktree,
		Driver: fmt.Sprintf("%s:%d:%s", host, os.Getpid(), rand.Text()[:8])}
	if err := f.LaunchInteractive(actor, lf.Item, lf.Epoch, run); err != nil {
		finishLaunch(f, actor, lf)
		return fmt.Errorf("launch %s: %w", command[0], err)
	}
	stopped := func(why string) {
		if err := f.SetOwnRunState(actor, lf.Item, lf.Epoch, factory.RunStopped, 0, why); err != nil {
			fmt.Fprintf(os.Stderr, "satelle: the session's end could not be recorded: %v\n", err)
		}
	}
	held, release, err := os.Pipe()
	if err != nil {
		stopped("did not start")
		finishLaunch(f, actor, lf)
		return err
	}
	cmd := exec.Command("/bin/sh", append([]string{"-c", driver.SessionGate, "satelle-session"}, command...)...)
	cmd.ExtraFiles = []*os.File{held}
	cmd.Dir = lf.Worktree
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// The launch identity: hooks and agent commands run under it check it
	// against the worktree's lease, so a stale or foreign child never acts
	// on a lease that is not its own. SATELLE_BIN pins the hook shim to this
	// same binary, the one that claimed the lease, whatever the parent's
	// environment says.
	cmd.Env = driver.ApplyEnv(os.Environ(), append(env, "SATELLE_ITEM="+lf.Item, fmt.Sprintf("SATELLE_EPOCH=%d", lf.Epoch)))
	if self, err := os.Executable(); err == nil {
		cmd.Env = append(cmd.Env, "SATELLE_BIN="+self)
	}
	err = cmd.Start()
	held.Close()
	if err != nil {
		release.Close()
		stopped("did not start")
		finishLaunch(f, actor, lf)
		return fmt.Errorf("launch %s: %w", command[0], err)
	}
	if err := f.SetOwnRunState(actor, lf.Item, lf.Epoch, factory.RunLive, cmd.Process.Pid, ""); err != nil {
		release.Close() // the harness exits at the gate, unstarted
		_ = cmd.Wait()
		stopped("could not be registered")
		finishLaunch(f, actor, lf)
		return fmt.Errorf("launch %s: the session could not be registered: %w", command[0], err)
	}
	_, _ = release.WriteString("go\n")
	release.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(factory.LeaseSeconds * time.Second / 3)
	defer tick.Stop()
	var runErr error
wait:
	for {
		select {
		case <-tick.C:
			renewed, err := f.Renew(actor, lf.Item, lf.Epoch)
			if err != nil {
				fmt.Fprintf(os.Stderr, "satelle: lease renewal failed: %v\n", err)
				continue
			}
			_ = worktree.Update(filepath.Join(lf.Project, "runtime"), lf.Item, lf.Epoch, func(l *worktree.Lease) { l.Until = renewed.Lease.Until })
		case <-ctx.Done():
			// The harness got the interrupt too; wait for it to end.
		case runErr = <-done:
			break wait
		}
	}
	stopped("exited")
	if finishLaunch(f, actor, lf) {
		fmt.Printf("released %s (epoch %d): the session ended without satelle done\n", lf.Item, lf.Epoch)
	}
	if runErr != nil {
		return fmt.Errorf("%s: %w", command[0], runErr)
	}
	return nil
}

// finishLaunch ends a launched session's lease: it releases the lease if it
// is still this epoch's (the ledger fences an older one) and removes the
// lease file only while it is still this epoch's, so a late exit of an old
// child never touches its successor's lease. It reports whether it released.
func finishLaunch(f interface {
	Snapshot() (*factory.State, error)
	Release(string, string, uint64) error
}, actor string, lf worktree.Lease) bool {
	released := false
	if s, err := f.Snapshot(); err == nil {
		if it := s.Items[lf.Item]; it != nil && it.Lease != nil && it.Lease.Epoch == lf.Epoch && it.Lease.Owner == actor {
			released = f.Release(actor, lf.Item, lf.Epoch) == nil
			if !released {
				return false
			} // retain the worktree pointer for offline recovery
		}
	}
	_ = worktree.Remove(filepath.Join(lf.Project, "runtime"), lf.Item, lf.Epoch)
	return released
}

// leased is what the agent commands act on: the lease found from the working
// directory, its ledger and the item as the hub has it.
type leased struct {
	lease   worktree.Lease
	f       *replica.Store
	actor   string
	state   *factory.State
	item    *factory.Item
	control string
}

func findLease(g globals, what string) (*leased, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	l, err := worktree.Locate(cwd)
	if err != nil {
		return nil, refused(fmt.Errorf("%s acts on the lease of the story worktree it runs in: %w", what, err))
	}
	// A session the driver launched acts as its lease holder (the agent
	// principal), named by the lease file its launch identity matches.
	who := g.actor
	if who == "" && os.Getenv("SATELLE_ITEM") == l.Item && os.Getenv("SATELLE_EPOCH") == fmt.Sprint(l.Epoch) {
		who = l.Holder
	}
	f, actor, err := openLedger(filepath.Join(l.Project, "runtime"), who)
	if err != nil {
		return nil, err
	}
	s, err := f.Snapshot()
	if err != nil {
		return nil, err
	}
	// A process satelle open launched carries its identity; it acts only on
	// that lease (an old child after a reopen, or a child in another story's
	// worktree, is refused before anything is recorded).
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		if epoch := os.Getenv("SATELLE_EPOCH"); item != l.Item || epoch != fmt.Sprint(l.Epoch) {
			return nil, refused(fmt.Errorf("this process was launched for %s epoch %s, but %s is the worktree of %s epoch %d; a stale or foreign session does not act on it",
				item, epoch, l.Worktree, l.Item, l.Epoch))
		}
	}
	it := s.Items[l.Item]
	if it == nil || it.Git == nil {
		return nil, refused(fmt.Errorf("the ledger has no story branch for %s", l.Item))
	}
	switch b := gitx.Branch(l.Worktree); {
	case l.ReadOnly && b != "":
		return nil, refused(fmt.Errorf("%s is on branch %s, not the detached read checkout of %s", l.Worktree, b, l.Item))
	case l.ReadOnly:
	case l.Branch != it.Git.Branch:
		return nil, refused(fmt.Errorf("the lease file names branch %s, but the ledger's story branch of %s is %s", l.Branch, l.Item, it.Git.Branch))
	case b != it.Git.Branch:
		return nil, refused(fmt.Errorf("%s is on %q, not the item branch %s; check it out again", l.Worktree, b, it.Git.Branch))
	}
	// Once a session is bound, the commands run in its worktree are its acts (SPEC 8.2).
	if it.Lease != nil && it.Lease.Epoch == l.Epoch && it.Lease.Session != "" {
		f.Origin.Session = it.Lease.Session
	}
	return &leased{lease: l, f: f, actor: actor, state: s, item: it, control: filepath.Dir(l.Project)}, nil
}

// station is the item's station in the applied policy, with its effective mode.
func (x *leased) station() (kernel.Station, kernel.Mode, error) {
	if x.state.Policy == nil {
		return kernel.Station{}, kernel.Observe, errors.New("no applied policy")
	}
	pol, err := policy.Load(x.control, x.state.Policy.Revision)
	if err != nil {
		return kernel.Station{}, kernel.Observe, fmt.Errorf("applied policy %s: %w", x.state.Policy.Revision, err)
	}
	flow := pol.Workflows[x.item.Workflow]
	st := flow.Stations[x.item.Station]
	return st, kernel.EffectiveMode(pol.Mode, flow.Mode, st.Mode), nil
}

func contextCommand(args []string, g globals) error {
	if len(args) != 0 {
		return errors.New("usage: satelle context")
	}
	x, err := findLease(g, "satelle context")
	if err != nil {
		return err
	}
	if x.state.Policy == nil {
		return refused(errors.New("no policy is applied, so there is no station context (satelle policy apply REV)"))
	}
	pol, err := policy.Load(x.control, x.state.Policy.Revision)
	if err != nil {
		return fmt.Errorf("applied policy %s: %w", shortRev(x.state.Policy.Revision), err)
	}
	if _, ok := pol.Workflows[x.item.Workflow].Stations[x.item.Station]; !ok {
		return refused(fmt.Errorf("%s stands at %s/%s, which the applied policy %s does not declare", x.item.ID, x.item.Workflow, x.item.Station, shortRev(x.state.Policy.Revision)))
	}
	brief := driver.Brief{Factory: cmp.Or(pol.Name, x.state.Policy.Name), Policy: pol, Control: x.control, Item: x.item, Station: x.item.Station,
		Worktree: x.lease.Worktree, Situation: driver.Reprint, Interactive: x.item.Lease != nil && x.item.Lease.Interactive,
		Round: x.state.SessionRound(x.item.ID, x.item.Station, x.lease.Epoch), LeaseSeconds: factory.LeaseSeconds,
		Retries: x.state.RetriesAt(x.item.ID, x.item.Station),
		Records: driver.StationRecords(x.state, x.f.Blob, x.item.ID, pol.Workflows[x.item.Workflow].Stations[x.item.Station].Reads)}
	_, err = io.WriteString(os.Stdout, brief.Prompt())
	return err
}

func commitCommand(args []string, g globals) error {
	fs := flag.NewFlagSet("commit", flag.ContinueOnError)
	msg := fs.String("m", "", "the commit message")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || strings.TrimSpace(*msg) == "" {
		return errors.New("usage: satelle commit -m MESSAGE (commits the staged paths on the item branch)")
	}
	x, err := findLease(g, "commit")
	if err != nil {
		return err
	}
	if err := x.state.CheckCachedLease(x.actor, x.lease.Item, x.lease.Epoch, time.Now()); err != nil {
		return refused(err)
	}
	staged, err := gitx.Staged(x.lease.Worktree)
	if err != nil {
		return err
	}
	if len(staged) == 0 {
		return refused(errors.New("nothing is staged; git add the paths to commit"))
	}
	st, mode, err := x.station()
	if err != nil {
		return err
	}
	if !st.Worktree {
		return refused(fmt.Errorf("station %s declares no worktree: its work does not write the tree", x.item.Station))
	}
	outside, reasons := outsideScope(st.Scope, x.item.Station, staged)
	if len(outside) > 0 {
		evidence := boundedPaths(outside)
		maps.Copy(evidence, map[string]any{"command": "commit", "rule": "outside-scope", "reasons": sample(reasons, 5, 512),
			"policy": x.state.Policy.Revision, "mode": string(mode), "epoch": x.lease.Epoch})
		_, oerr := x.f.Observe(factory.OpWouldRefuse, x.item.ID, evidence, false)
		if mode == kernel.Enforce {
			return refused(errors.Join(fmt.Errorf("%d staged paths outside the scope of station %s: %s", len(outside), x.item.Station, strings.Join(sample(reasons, 3, 512), " ")), oerr))
		}
		if oerr != nil {
			// Observe never blocks the work it observes (SPEC 10.1).
			fmt.Fprintf(os.Stderr, "satelle: observe: the observation was not recorded: %v\n", oerr)
		}
		fmt.Fprintf(os.Stderr, "satelle: observe: would refuse %d paths (%s) outside the scope of %s; committing anyway\n",
			len(outside), strings.Join(sample(outside, 5, 256), ", "), x.item.Station)
	}
	if _, err := gitx.Run(x.lease.Worktree, "commit", "--quiet", "-m", *msg); err != nil {
		return err
	}
	head, err := gitx.Commit(x.lease.Worktree, "HEAD")
	if err != nil {
		return err
	}
	fmt.Printf("committed %s on %s (%d paths); not pushed: satelle push\n", shortRev(head), x.lease.Branch, len(staged))
	return nil
}

// maxReasons is how many distinct reasons a commit observation keeps.
const maxReasons = 5

// outsideScope returns every staged path outside the station's scope (all
// of them are counted and hashed) and at most maxReasons distinct reasons:
// once five are kept no more are collected, so a large change costs one
// scope check per path.
func outsideScope(scope kernel.Scope, station string, staged []string) (outside, reasons []string) {
	for _, p := range staged {
		why := scope.Outside(station, p)
		if why == "" {
			continue
		}
		outside = append(outside, p)
		if len(reasons) < maxReasons && !slices.Contains(reasons, why) {
			reasons = append(reasons, why)
		}
	}
	return outside, reasons
}

// boundedPaths summarizes paths for an observation: how many, a digest of
// the whole list and a bounded sample, so the evidence stays within the
// observation limit however much was staged.
func boundedPaths(paths []string) map[string]any {
	h := sha256.New()
	for _, p := range paths {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return map[string]any{"count": len(paths), "digest": "sha256:" + hex.EncodeToString(h.Sum(nil)), "paths": sample(paths, 20, 256)}
}

// sample is at most n of items, each cut to max bytes.
func sample(items []string, n, max int) []string {
	out := make([]string, 0, min(n, len(items)))
	for _, s := range items[:min(n, len(items))] {
		if len(s) > max {
			s = s[:max] + "…"
		}
		out = append(out, s)
	}
	return out
}

func pushCommand(args []string, g globals) error {
	if len(args) != 0 {
		return errors.New("usage: satelle push (pushes the item branch, and only it)")
	}
	x, err := findLease(g, "push")
	if err != nil {
		return err
	}
	if x.lease.ReadOnly {
		return refused(fmt.Errorf("station %s reads a checkout of main and has no story branch to push; satelle attach its records, then satelle done", x.item.Station))
	}
	// The destination is the ledger's story branch (findLease checked that
	// the worktree is on it), never a ref of the caller's choosing.
	branch, id, epoch, wt := x.item.Git.Branch, x.item.ID, x.lease.Epoch, x.lease.Worktree
	head, err := gitx.Commit(wt, "HEAD")
	if err != nil {
		return err
	}
	// The lease is checked even when there is nothing new to push.
	if _, err := x.f.CheckLease(x.actor, id, epoch); err != nil {
		return refused(err)
	}
	from := x.item.Git.Pushed
	remote, err := gitx.RemoteTip(wt, "origin", branch)
	if err != nil {
		return err
	}
	if remote, err = catchUp(wt, branch, from, remote, head); err != nil {
		return err
	}
	switch {
	case remote == from && head == from:
		fmt.Printf("%s is already pushed at %s\n", branch, shortRev(head))
		return nil
	case remote == from:
	case remote == head && x.item.Git.Pending == head:
		// This lease's own push landed before it was confirmed.
		if err := x.f.PushConfirmed(x.actor, id, epoch, head); err != nil {
			return err
		}
		fmt.Printf("confirmed %s on origin %s (pushed earlier, now recorded)\n", shortRev(head), branch)
		return nil
	default:
		// The remote moved without a recorded push: never adopted.
		return diverged(x, branch, from, remote)
	}
	if err := x.f.Push(x.actor, id, epoch, from, head); err != nil {
		return refused(err)
	}
	if err := gitx.PushWithLease(wt, "origin", branch, from, head); err != nil {
		remote, rerr := gitx.RemoteTip(wt, "origin", branch)
		if rerr != nil || remote == from {
			return fmt.Errorf("git push failed and the remote branch is where the hub recorded it; retry satelle push: %w", err)
		}
		if remote != head {
			return diverged(x, branch, from, remote)
		}
	}
	if err := x.f.PushConfirmed(x.actor, id, epoch, head); err != nil {
		return err
	}
	fmt.Printf("pushed %s to origin %s (recorded; from %s)\n", shortRev(head), branch, shortRev(from))
	return nil
}

// catchUp fast-forwards origin's story branch to the recorded tip when
// origin is behind it: the hub recorded a push (during a hub outage, say)
// that never reached origin, so origin's tip is an ancestor of the recorded
// tip, or the branch is missing. Origin holds nothing the recorded tip
// lacks, so this is no divergence and no fault: the recorded tip is pushed
// (with a lease on origin's tip) and the push goes on from it to head. A
// head that is not the recorded tip and does not descend from it would
// replace the recorded tip with history cut elsewhere: nothing is pushed
// and the push is refused, naming the repair. It returns origin's tip as it
// now stands; any other remote is left to the caller (diverged when origin
// holds a commit the recorded tip does not contain).
func catchUp(wt, branch, from, remote, head string) (string, error) {
	if remote == from || from == "" || !gitx.HasCommit(wt, from) {
		return remote, nil
	}
	if remote != "" {
		// A remote tip that is not here cannot be in the recorded tip's
		// history, which is: an error reads as not behind.
		if behind, err := gitx.IsAncestor(wt, remote, from); err != nil || !behind {
			return remote, nil
		}
	}
	was := "at " + shortRev(remote)
	if remote == "" {
		was = "missing"
	}
	if head != from {
		if on, err := gitx.IsAncestor(wt, from, head); err != nil || !on {
			return "", refused(fmt.Errorf("origin %s is %s, behind the recorded tip %s, but HEAD %s does not descend from the recorded tip; nothing was pushed: merge or rebase onto %s (git merge %s, or git rebase %s), then satelle push",
				branch, was, shortRev(from), shortRev(head), shortRev(from), from, from))
		}
	}
	if err := gitx.PushWithLease(wt, "origin", branch, remote, from); err != nil {
		now, rerr := gitx.RemoteTip(wt, "origin", branch)
		if rerr != nil || now != from {
			return "", fmt.Errorf("origin %s is %s, behind the recorded tip %s, and fast-forwarding it failed; retry satelle push: %w",
				branch, was, shortRev(from), err)
		}
	}
	if remote == "" {
		fmt.Printf("origin %s was missing (deleted, or a recorded push never reached it): recreated it at the recorded tip %s, no fault\n",
			branch, shortRev(from))
	} else {
		fmt.Printf("origin %s was %s, behind the recorded tip %s (a recorded push that never reached it): fast-forwarded it to %s, no fault\n",
			branch, was, shortRev(from), shortRev(from))
	}
	return from, nil
}

// diverged records a remote story branch that is not where the hub recorded
// it: a fault with cause diverged (observe: recorded, not held). The remote
// tip is kept on a new orphan/<id>-<epoch> branch, only when the fetched
// commit is the tip observed, and never over an earlier orphan branch.
func diverged(x *leased, branch, from, remote string) error {
	id, epoch, wt := x.item.ID, x.lease.Epoch, x.lease.Worktree
	orphan, kept := "", ""
	fetched, ferr := gitx.Fetch(wt, "origin", branch)
	switch {
	case ferr != nil:
		kept = fmt.Sprintf("not kept: the fetch failed (%v)", ferr)
	case fetched != remote:
		kept = fmt.Sprintf("not kept: the fetch returned %s, not the observed %s (the remote is moving)", shortRev(fetched), shortRev(remote))
	default:
		name, err := gitx.KeepRef(wt, fmt.Sprintf("orphan/%s-%d", id, epoch), fetched)
		if err != nil {
			kept = fmt.Sprintf("not kept: %v", err)
		} else {
			orphan, kept = name, "kept as "+name
		}
	}
	if err := x.f.PushDiverged(x.actor, id, epoch, remote, orphan); err != nil {
		return err
	}
	return refused(fmt.Errorf("%s diverged: origin is at %s, but the hub recorded %q; the remote tip is %s and nothing was pushed (fault diverged recorded)",
		branch, shortRev(remote), shortRev(from), kept))
}

func doneCommand(args []string, g globals) error {
	reason, cannot := cannotReason(args)
	if !cannot && len(args) != 0 || cannot && reason == "" {
		return errors.New("usage: satelle done (presents the pushed HEAD; gates run after it, not in this session) | satelle done --cannot REASON (this host cannot do the story's work: the story goes back to its station's queue and this host is not offered it there again)")
	}
	x, err := findLease(g, "done")
	if err != nil {
		return err
	}
	if cannot {
		return doneCannot(x, reason)
	}
	if x.lease.ReadOnly {
		return doneRecords(x)
	}
	changes, err := gitx.Status(x.lease.Worktree, nil)
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		var paths []string
		for _, c := range changes {
			paths = append(paths, c.XY+" "+c.Path)
		}
		return refused(fmt.Errorf("the worktree is not clean (%s); commit or remove the changes, push, then satelle done", strings.Join(paths, ", ")))
	}
	head, err := gitx.Commit(x.lease.Worktree, "HEAD")
	if err != nil {
		return err
	}
	remote, err := gitx.RemoteTip(x.lease.Worktree, "origin", x.item.Git.Branch)
	if err != nil {
		return err
	}
	if remote != head {
		return refused(fmt.Errorf("HEAD %s is not pushed (origin %s is at %s); satelle push first", shortRev(head), x.item.Git.Branch, shortRev(remote)))
	}
	p, err := x.f.Present(x.actor, x.item.ID, x.lease.Epoch, head)
	if err != nil {
		return refused(err)
	}
	_ = worktree.Remove(filepath.Join(x.lease.Project, "runtime"), x.item.ID, x.lease.Epoch)
	fmt.Printf("presented %s at %s (station %s, base %s, policy %s); the lease is released and the session may end: the driver runs the gates\n",
		x.item.ID, shortRev(p.Revision), p.Station, shortRev(p.Base), shortRev(p.Policy))
	return nil
}

func cannotReason(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	first := strings.TrimLeft(args[0], "-")
	if !strings.HasPrefix(args[0], "-") || first != "cannot" && !strings.HasPrefix(first, "cannot=") {
		return "", false
	}
	words := args[1:]
	if v, ok := strings.CutPrefix(first, "cannot="); ok {
		words = append([]string{v}, words...)
	}
	return strings.TrimSpace(strings.Join(words, " ")), true
}

func doneCannot(x *leased, reason string) error {
	c, err := x.f.Cannot(x.actor, x.item.ID, x.lease.Epoch, reason)
	if err != nil {
		return refused(err)
	}
	_ = worktree.Remove(filepath.Join(x.lease.Project, "runtime"), x.item.ID, x.lease.Epoch)
	fmt.Printf("returned %s to station %s's queue: host %s cannot do its work (%s); the lease is released, this host is not offered it at %s again, and the session may end\n",
		x.item.ID, c.Station, c.Host, c.Reason, c.Station)
	return nil
}
