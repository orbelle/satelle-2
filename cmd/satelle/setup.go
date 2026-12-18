package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/gitx"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
)

const (
	resultDone    = "done"
	resultAlready = "already done"
	resultPerson  = "needs a person"
	resultCommit  = "to commit"
	resultFailed  = "failed"
	resultSkipped = "skipped"
)

type setupRun struct {
	ctx     context.Context
	g       globals
	root    string
	clone   bool
	h       *factoryHost
	branch  string
	failed  bool
	person  bool
	left    []string
	refusal error
	ask     func(string) bool
}

func (r *setupRun) report(step, result, detail string) {
	switch result {
	case resultFailed:
		r.failed = true
	case resultPerson:
		r.person = true
	}
	var parts []string
	for line := range strings.Lines(detail) {
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	fmt.Printf("%s: %s: %s\n", step, result, strings.Join(parts, " "))
}

func (r *setupRun) reopen() error {
	h, err := openFactoryHost(r.g, r.root, "factory setup")
	if err != nil {
		return err
	}
	r.h = h
	return nil
}

func factorySetup(ctx context.Context, g globals, root string, clone bool) error {
	if item := os.Getenv("SATELLE_ITEM"); item != "" {
		return refused(fmt.Errorf("factory setup prepares a host, not an item's work; SATELLE_ITEM=%s says this runs under an item's lease", item))
	}
	h, err := openFactoryHost(g, root, "factory setup")
	if errors.As(err, new(*legacyInstall)) {
		return refused(err)
	}
	if err != nil {
		return err
	}
	r := &setupRun{ctx: ctx, g: g, root: root, clone: clone, h: h, ask: stdinAsker()}
	if r.programsMissing() {
		return exitStatus(1)
	}
	r.branch = factory.DefaultBranch
	if h.decl != nil {
		r.branch = cmp.Or(h.decl.Members["self"].Main, factory.DefaultBranch)
	}
	ok := r.ledger()
	if r.refusal != nil {
		return r.refusal
	}
	if ok {
		if err := r.reopen(); err != nil {
			return err
		}
		r.principals()
		r.applyPolicy()
		r.orchestrator()
		if err := r.reopen(); err != nil {
			return err
		}
		if r.programsMissing() {
			return exitStatus(1)
		}
	}
	if r.h.decl == nil {
		r.report("members", resultFailed, fmt.Sprintf("the policy at %s cannot be read (%v); run satelle factory doctor", cmp.Or(short(r.h.rev), "HEAD"), r.h.declErr))
	} else if r.h.membersErr != nil {
		r.report("members", resultFailed, fmt.Sprintf("%v; correct it, then run satelle factory setup again", r.h.membersErr))
	} else {
		for _, name := range r.h.placed() {
			if name == "self" {
				result, detail := r.h.setupSelf()
				r.report("member self", result, detail)
				continue
			}
			r.member(name, r.h.decl.Members[name])
		}
	}
	r.harness()
	r.harnessFiles()
	return r.doctor()
}

func (r *setupRun) programsMissing() bool {
	missing := slices.DeleteFunc(r.h.programChecks(), func(c hostCheck) bool { return c.Status == statusPass })
	if len(missing) == 0 {
		return false
	}
	r.report("programs", resultFailed, fmt.Sprintf("%d program(s) the gates of the policy at %s need are missing; setup stops before it prepares a driver", len(missing), cmp.Or(short(r.h.rev), "HEAD")))
	for _, c := range missing {
		fmt.Println("  " + checkLine(c))
	}
	return true
}

func (r *setupRun) ledger() bool {
	h := r.h
	switch {
	case h.hubErr != nil:
		r.report("ledger", resultFailed, fmt.Sprintf("%v; correct it, or move it aside and run satelle factory setup again", h.hubErr))
		return false
	case h.local.Hub != "" && h.stateErr != nil:
		r.report("ledger", resultFailed, fmt.Sprintf("this checkout has joined %s, but its replica cannot be read: %v (satelle pull --reset)", hub.HubURL(h.local.Hub), h.stateErr))
		return false
	case h.local.Hub != "":
		r.report("ledger", resultAlready, fmt.Sprintf("this checkout has joined the factory's hub %s as %s", hub.HubURL(h.local.Hub), cmp.Or(h.principal, "a signed-in principal")))
		return true
	case h.stateErr != nil:
		r.report("ledger", resultFailed, fmt.Sprintf("the ledger at %s cannot be read: %v", h.runtime, h.stateErr))
		return false
	case h.state != nil:
		r.report("ledger", resultAlready, fmt.Sprintf("this host holds the factory's ledger at %s (hub %s)", h.runtime, h.state.HubID))
		return true
	}
	s, err := readSettings(h.project)
	if err != nil || s == nil {
		r.report("ledger", resultFailed, fmt.Sprintf("%s/satelle.toml cannot be read: %v", h.project, err))
		return false
	}
	if s.Hub != "" {
		return r.join(hub.HubURL(s.Hub))
	}
	existing, err := existingLedger(h.control, h.project, s)
	if err != nil {
		r.refusal = err
		return false
	}
	if existing != "" {
		r.report("ledger", resultFailed, existing+"; setup creates no second ledger")
		return false
	}
	return r.firstLedger(s)
}

func (r *setupRun) join(url string) bool {
	h := r.h
	login := "satelle login " + url
	all, err := hub.LoadCredentials()
	if err != nil {
		r.report("ledger", resultFailed, fmt.Sprintf("satelle.toml names the factory's hub %s, but hubs.toml cannot be read: %v", url, err))
		return false
	}
	cred, err := hub.SelectCredential(all, hub.ResourceOf(url), "")
	if err == nil && !cred.Expires.IsZero() && !time.Now().Before(cred.Expires) && cred.RefreshToken == "" {
		err = fmt.Errorf("the sign-in to %s as %s expired", url, cred.Principal)
	}
	if err != nil {
		r.left = append(r.left, login+"   sign in to the factory's hub, then satelle factory setup again")
		r.report("ledger", resultPerson, fmt.Sprintf("satelle.toml names the factory's hub %s, so its ledger is there and setup creates none here; this host holds no sign-in to it (%v): %s", url, err, login))
		return false
	}
	if err := checkJoinPaths(h.runtime); err != nil {
		r.report("ledger", resultFailed, err.Error())
		return false
	}
	if err := replica.JoinLogin(r.ctx, h.runtime, url, cred.Principal, ""); err != nil {
		if errors.Is(err, hub.ErrAwaitingOwner) {
			r.left = append(r.left, "satelle hub seed "+url+"   the owner seeds the factory's ledger at its hub")
			r.report("ledger", resultPerson, fmt.Sprintf("%s awaits its owner and holds no ledger yet: the owner seeds it (satelle hub seed %s); setup creates none here", url, url))
			return false
		}
		r.report("ledger", resultFailed, fmt.Sprintf("joining %s as %s failed: %v", url, cred.Principal, err))
		return false
	}
	r.report("ledger", resultDone, fmt.Sprintf("joined the factory's hub %s as %s (the ledger is there; none created here)", url, cred.Principal))
	return true
}

func (r *setupRun) firstLedger(s *settings) bool {
	h := r.h
	settingsPath := filepath.Join(h.project, "satelle.toml")
	switch {
	case !tracked(h.control, settingsPath):
		r.report("ledger", resultFailed, settingsPath+" is not tracked: the first ledger starts from a committed substrate, so commit .satelle/ first")
		return false
	case strings.TrimSpace(s.Name) == "":
		r.report("ledger", resultFailed, settingsPath+" names no factory (name = \"...\")")
		return false
	}
	p, ds, err := validationChecks(h.control, r.branch, nil, nil)
	if err != nil || p == nil || ds.HasErrors() {
		var errs []string
		for _, d := range ds {
			if d.Severity == kernel.SeverityError {
				errs = append(errs, d.File+":"+d.Location+": "+d.Message)
			}
		}
		if err != nil {
			errs = append(errs, err.Error())
		}
		r.report("ledger", resultFailed, fmt.Sprintf("the substrate at control branch %s does not validate (%s); fix it in a process story: satelle validate --rev %s", r.branch, listNames(errs, 3), r.branch))
		return false
	}
	runBy, kind := setupRunner(p, "")
	owner, source, err := hostOwner(h.control, p, runBy, kind)
	if err != nil {
		r.report("ledger", resultFailed, err.Error())
		return false
	}
	if kind == "" {
		runBy, kind = owner.Name, kernel.KindPerson
	}
	owner.RunBy, owner.RunByKind = runBy, kind
	f, err := factory.InitOwned(h.runtime, s.Name, owner)
	if err != nil {
		r.report("ledger", resultFailed, err.Error())
		return false
	}
	state, err := f.Snapshot()
	if err != nil {
		r.report("ledger", resultFailed, err.Error())
		return false
	}
	r.report("ledger", resultDone, fmt.Sprintf("created the first ledger of factory %q at %s from control branch %s (%s): hub %s, owner %s (%s; roles %s), run by %s %s; this host is the hub until the owner seeds it at a hub URL (satelle hub seed URL)",
		s.Name, h.runtime, r.branch, short(p.Revision), state.HubID, owner.Name, source, strings.Join(factory.OwnerRoles, ", "), kind, runBy))
	if exec.Command("git", "-C", h.control, "check-ignore", "-q", "--", filepath.Join(h.runtime, "state.json")).Run() != nil {
		fmt.Println("warning: Git does not ignore .satelle/runtime/; add /runtime/ to .satelle/.gitignore in a process story, so the ledger is never committed")
	}
	return true
}

var markerHarness = map[string]string{"CLAUDECODE": "claude", "GEMINI_CLI": "gemini", "GROK_SESSION_ID": "grok"}

func setupRunner(p *policy.Policy, fallback string) (name, kind string) {
	if agent := cmp.Or(os.Getenv(principalEnv), os.Getenv("SATELLE_AGENT")); agent != "" {
		return agent, kernel.KindAgent
	}
	marker := agentSession()
	if marker == "" {
		if fallback == "" {
			return "", ""
		}
		return fallback, kernel.KindPerson
	}
	harness, known := markerHarness[marker]
	if !known {
		return "an agent session (" + marker + " is set)", kernel.KindAgent
	}
	var agents []string
	if p != nil {
		for _, name := range slices.Sorted(maps.Keys(p.Agents)) {
			if p.Agents[name].Harness == harness {
				agents = append(agents, name)
			}
		}
		if declared := slices.DeleteFunc(slices.Clone(agents), func(a string) bool { return p.Principals[a].Kind != kernel.KindAgent }); len(declared) > 0 {
			agents = declared
		}
	}
	if len(agents) == 1 {
		return agents[0], kernel.KindAgent
	}
	return "a " + harness + " session", kernel.KindAgent
}

func hostOwner(control string, p *policy.Policy, runBy, kind string) (factory.Owner, string, error) {
	owner, err := localOwner()
	if err != nil {
		return factory.Owner{}, "", err
	}
	gitName, _ := gitQuiet(control, "config", "user.name")
	source := fmt.Sprintf("OS user %s: git names no user.name", owner.OSUser)
	if name := principalName(gitName); name != "" {
		owner.Name, source = name, fmt.Sprintf("git identity %q", gitName)
	}
	if p != nil && p.Principals[owner.Name].Kind == kernel.KindAgent || kind == kernel.KindAgent && owner.Name == runBy {
		return factory.Owner{}, "", fmt.Errorf("the owner would be %s (%s), an agent principal; an agent never receives owner: set git config user.name to the person who owns the factory, then satelle factory setup", owner.Name, source)
	}
	return owner, source, nil
}

func principalName(gitName string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(gitName)) {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		case (r == '.' || r == '_' || r == '-') && b.Len() > 0:
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), "._-")
}

func (r *setupRun) openLedger() (*replica.Store, string, error) {
	f, actor, err := openLedger(r.h.runtime, r.g.actor)
	if err != nil {
		return nil, "", err
	}
	return f, actor, nil
}

func (r *setupRun) principals() {
	f, actor, err := r.openLedger()
	if err != nil {
		r.report("principals", resultFailed, err.Error())
		return
	}
	state, err := f.Snapshot()
	if err != nil {
		r.report("principals", resultFailed, err.Error())
		return
	}
	p, source, problem := r.declaringPolicy(state)
	if problem != "" {
		r.report("principals", resultFailed, problem+"; nothing granted")
		return
	}
	declared := p.Principals
	if len(declared) == 0 {
		r.report("principals", resultSkipped, fmt.Sprintf("%s declares no [principals]; declare each agent principal with its kind and roles in a process story", source))
		return
	}
	var granted, held, failed []string
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		want := declared[name].Principal()
		have, ok := state.Authority[name]
		if ok && have.Person == want.Person && !slices.ContainsFunc(want.Roles, func(role string) bool { return !slices.Contains(have.Roles, role) }) {
			held = append(held, name)
			continue
		}
		if ok && have.Person == want.Person {
			for _, role := range have.Roles {
				if !slices.Contains(want.Roles, role) {
					want.Roles = append(want.Roles, role)
				}
			}
		}
		if err := f.AddPrincipal(actor, name, want); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", name, err))
			continue
		}
		granted = append(granted, fmt.Sprintf("%s (%s %s)", name, declared[name].Kind, strings.Join(want.Roles, ",")))
	}
	switch {
	case len(failed) > 0:
		r.report("principals", resultFailed, fmt.Sprintf("granting as %s failed for %s; a person with role owner runs satelle factory setup", actor, strings.Join(failed, "; ")))
	case len(granted) > 0:
		detail := fmt.Sprintf("granted %s by %s from satelle.toml [principals] of %s", strings.Join(granted, ", "), actor, source)
		if len(held) > 0 {
			detail += "; already held: " + strings.Join(held, ", ")
		}
		r.report("principals", resultDone, detail)
	default:
		r.report("principals", resultAlready, fmt.Sprintf("%s hold their declared roles", strings.Join(held, ", ")))
	}
}

func (r *setupRun) declaringPolicy(state *factory.State) (*policy.Policy, string, string) {
	if state.Policy != nil {
		source := "the applied policy " + short(state.Policy.Revision)
		p, err := policy.Load(r.h.control, state.Policy.Revision)
		if err != nil {
			return nil, source, fmt.Sprintf("%s cannot be read in %s (%v); git fetch origin, then satelle factory setup again", source, r.h.control, err)
		}
		return p, source, errorList(source, p.DiagnosePrincipals())
	}
	p, ds, err := validationChecks(r.h.control, r.branch, nil, nil)
	if err != nil || p == nil {
		return nil, "", fmt.Sprintf("the substrate at control branch %s cannot be read (%v)", r.branch, err)
	}
	source := fmt.Sprintf("control branch %s (%s), the policy setup applies first", r.branch, short(p.Revision))
	return p, source, errorList(source, ds)
}

func errorList(source string, ds kernel.Diagnostics) string {
	var errs []string
	for _, d := range ds {
		if d.Severity == kernel.SeverityError {
			errs = append(errs, d.File+":"+d.Location+": "+d.Message)
		}
	}
	if len(errs) == 0 {
		return ""
	}
	return fmt.Sprintf("%s does not validate (%s); correct it in a process story", source, listNames(errs, 3))
}

func (r *setupRun) applyPolicy() {
	f, actor, err := r.openLedger()
	if err != nil {
		r.report("policy", resultFailed, err.Error())
		return
	}
	state, err := f.Snapshot()
	if err != nil {
		r.report("policy", resultFailed, err.Error())
		return
	}
	tips := policy.MainTips(r.h.control, r.branch)
	if state.Policy != nil {
		detail := fmt.Sprintf("policy %s is applied", short(state.Policy.Revision))
		if !slices.Contains(tips, state.Policy.Revision) && len(tips) > 0 {
			detail += fmt.Sprintf("; control branch %s is at %s, applied after review by the owner: satelle policy apply %s", r.branch, short(tips[0]), r.branch)
		}
		r.report("policy", resultAlready, detail)
		return
	}
	rep, err := f.ApplyPolicy(actor, r.branch, appliedSource(r.h.control, r.branch, nil, nil))
	switch {
	case errors.Is(err, factory.ErrPolicyUnchanged):
		r.report("policy", resultAlready, fmt.Sprintf("policy %s is applied", short(rep.Revision)))
	case err != nil:
		r.report("policy", resultFailed, fmt.Sprintf("applying control branch %s as %s failed: %v", r.branch, actor, err))
	default:
		r.report("policy", resultDone, fmt.Sprintf("applied policy %s from control branch %s by %s", short(rep.Revision), rep.Branch, actor))
	}
}

func (r *setupRun) member(name string, m kernel.Member) {
	result, detail, left := r.h.setupMember(name, m, r.clone)
	r.left = append(r.left, left...)
	r.report("member "+name, result, detail)
}

func (r *setupRun) harness() {
	h := r.h
	if h.state == nil || h.state.Policy == nil || h.decl == nil {
		r.report("harness", resultSkipped, "no policy is applied in this checkout's ledger yet, so there are no harness rules to install")
		return
	}
	installed := map[string]bool{}
	for _, a := range h.decl.Agents {
		if a.Harness != "" {
			installed[a.Harness] = installed[a.Harness] || driver.Installed(a.Launch)
		}
	}
	if len(installed) == 0 {
		r.report("harness", resultSkipped, "the applied policy declares no agent harness")
		return
	}
	for _, name := range slices.Sorted(maps.Keys(installed)) {
		step := "harness " + name
		switch {
		case !installed[name]:
			r.report(step, resultSkipped, "no agent's launch program for it is installed here")
		case name != "claude":
			r.report(step, resultSkipped, "satelle install does not support it in this build")
		default:
			before := snapshotGenerated(h.control)
			_, _, rev, err := installHarness(h.control)
			if err != nil {
				r.report(step, resultFailed, fmt.Sprintf("satelle install --harness %s failed: %v", name, err))
				continue
			}
			result := resultAlready
			if !sameGenerated(before, snapshotGenerated(h.control)) {
				result = resultDone
			}
			r.report(step, result, fmt.Sprintf("satelle install --harness %s: rules from %s", name, short(rev)))
		}
	}
}

func sameGenerated(a, b map[string][]byte) bool {
	return maps.EqualFunc(a, b, func(x, y []byte) bool { return string(x) == string(y) })
}

const harnessBranch = "setup/harness-files"

func (r *setupRun) harnessFiles() {
	files := changedGenerated(r.h.control)
	if len(files) == 0 {
		r.report("harness files", resultAlready, "the generated harness files match the tracked ones")
		return
	}
	command := fmt.Sprintf("git switch -c %s && git add -- %s && git commit -m \"Commit the regenerated harness files\" && git push -u origin %s && gh pr create --base %s --fill",
		harnessBranch, strings.Join(files, " "), harnessBranch, r.branch)
	r.left = append(r.left, command)
	r.report("harness files", resultCommit, fmt.Sprintf("%s differ from the tracked ones; commit them on a branch and open a pull request (setup never pushes to %s): %s",
		strings.Join(files, ", "), r.branch, command))
}

func changedGenerated(control string) []string {
	var out []string
	for _, f := range generatedFiles(control) {
		rel, err := filepath.Rel(control, f)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		now, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		head, err := gitx.Raw(control, []string{"GIT_OPTIONAL_LOCKS=0"}, "show", "HEAD:"+rel)
		if err != nil || string(now) != string(head) {
			out = append(out, rel)
		}
	}
	return out
}

func (r *setupRun) doctor() error {
	after, err := openFactoryHost(r.g, r.root, "factory setup")
	if err != nil {
		return err
	}
	checks := after.doctor(r.ctx)
	result := resultDone
	if failed(checks) {
		result = resultFailed
	}
	fmt.Printf("doctor: %s: %s\n", result, strings.TrimPrefix(doctorSummary(checks), "factory doctor: "))
	for _, c := range checks {
		if c.Status != statusPass {
			fmt.Println("  " + checkLine(c))
		}
	}
	left := append(r.left, after.personSteps(checks)...)
	if len(left) > 0 {
		fmt.Println("For a person (setup runs none of these):")
		for _, s := range compactSteps(left) {
			fmt.Println("  " + s)
		}
	}
	switch {
	case r.failed:
		return exitStatus(1)
	case r.person || failed(checks):
		return exitStatus(2)
	}
	return nil
}
