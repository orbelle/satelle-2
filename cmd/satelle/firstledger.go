package main

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hook"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/replica"
	"github.com/pelletier/go-toml/v2"
)

// legacyInstall is a Satelle 1.x install found where Satelle 2 expects its
// own: init, factory setup and factory doctor stop at it, change nothing and
// name what must be archived or removed first.
type legacyInstall struct {
	command string // the command that stopped, as the user typed it
	project string
	files   []string // relative to the checkout, in the order to show
}

func (l *legacyInstall) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s is a Satelle 1.x install (its satelle.toml has [workflows], [hook], [board] or [repo] and no name), so %s made no changes.\n", l.project, l.command)
	b.WriteString("Satelle 2 cannot be set up here until these are archived or removed (move them to an archive outside .satelle/, or delete them, in a commit; Satelle never removes them for you):\n")
	for _, f := range l.files {
		switch {
		case f == ".satelle/":
			b.WriteString("  .satelle/   the 1.x substrate, settings and runtime\n")
		case f == ".claude/settings.json":
			b.WriteString("  .claude/settings.json   its 1.x \"satelle hook ... --harness\" entries (keep your own settings)\n")
		default:
			fmt.Fprintf(&b, "  %s   1.x hooks\n", f)
		}
	}
	b.WriteString("Then: satelle init for a new factory, or commit the Satelle 2 substrate and run satelle init --first-ledger (satelle help start).\n")
	b.WriteString("This repository awaits migration: satelle migrate repo --plan shows the Satelle 2 substrate it would write and the 1.x files it would remove, and satelle migrate repo writes them on a branch with a pull request.")
	return b.String()
}

// legacyKeys are the top-level tables of a Satelle 1.x satelle.toml; a
// Satelle 2 satelle.toml has none of them and always has a name.
var legacyKeys = []string{"workflows", "hook", "board", "repo"}

// findLegacy reports the Satelle 1.x install whose .satelle/ is project, or
// nil when project's satelle.toml is not a 1.x file (or is absent or not TOML).
func findLegacy(project, command string) *legacyInstall {
	data, err := os.ReadFile(filepath.Join(project, "satelle.toml"))
	if err != nil {
		return nil
	}
	var top map[string]any
	if toml.Unmarshal(data, &top) != nil {
		return nil
	}
	if _, named := top["name"]; named {
		return nil
	}
	if !slices.ContainsFunc(legacyKeys, func(k string) bool { _, ok := top[k]; return ok }) {
		return nil
	}
	return &legacyInstall{command: command, project: project, files: append([]string{".satelle/"}, legacyHookFiles(filepath.Dir(project))...)}
}

// legacyHook matches a Satelle 1.x hook command ("satelle hook gate
// --harness claude"); Satelle 2's shims run "hook-v2 claude EVENT".
var legacyHook = regexp.MustCompile(`\bsatelle hook [a-z][a-z-]* --harness\b`)

// legacyHookFiles are the files under root that register 1.x hooks:
// .claude/settings.json and any file under .grok/, .cursor/ or .agents/.
func legacyHookFiles(root string) []string {
	var out []string
	consider := func(rel string) {
		path := filepath.Join(root, rel)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return
		}
		if data, err := os.ReadFile(path); err == nil && legacyHook.Match(data) {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	consider(filepath.Join(".claude", "settings.json"))
	for _, dir := range []string{".grok", ".cursor", ".agents"} {
		_ = filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if rel, err := filepath.Rel(root, p); err == nil {
					consider(rel)
				}
			}
			return nil
		})
	}
	return out
}

// initFirstLedger is satelle init --first-ledger: the first ledger of a
// factory whose Satelle 2 substrate is tracked but has no ledger anywhere
// (moved from 1.x, or authored on a branch). It writes only the ignored
// runtime/ and never a tracked file; it refuses where a ledger or hub for
// the factory exists, so one factory never gets two ledgers.
func initFirstLedger(root string) error {
	const cmd = "init --first-ledger"
	project, err := findProject(root)
	if err != nil {
		return err
	}
	if project == "" {
		return errors.New("there is no .satelle/ here: init --first-ledger starts the ledger of a factory whose Satelle 2 substrate is already committed; for a new factory run satelle init")
	}
	if l := findLegacy(project, cmd); l != nil {
		return refused(l)
	}
	control := filepath.Dir(project)
	settingsPath := filepath.Join(project, "satelle.toml")
	s, err := readSettings(project)
	if err != nil {
		return err
	}
	if s == nil {
		return fmt.Errorf("%s has no satelle.toml, so it holds no Satelle 2 substrate; init --first-ledger made no changes", project)
	}
	if !tracked(control, settingsPath) {
		return fmt.Errorf("%s is not tracked: init --first-ledger starts a ledger from a committed substrate, so commit .satelle/ first; init --first-ledger made no changes", settingsPath)
	}
	if existing := existingLedger(control, project, s); existing != "" {
		return refused(fmt.Errorf("%s, so init --first-ledger made no changes: a factory has one ledger. Check this host with satelle factory doctor", existing))
	}
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("%s names no factory (name = \"...\"); init --first-ledger made no changes", settingsPath)
	}
	p, ds, err := validationChecks(control, "HEAD", nil, nil)
	if err != nil {
		return fmt.Errorf("the substrate at HEAD cannot be read (%v); init --first-ledger made no changes", err)
	}
	if p == nil || ds.HasErrors() {
		var errs []string
		for _, d := range ds {
			if d.Severity == kernel.SeverityError {
				errs = append(errs, d.File+":"+d.Location+": "+d.Message)
			}
		}
		return fmt.Errorf("the substrate at HEAD does not validate (%s), so init --first-ledger made no changes; fix it in a commit: satelle validate --rev HEAD", listNames(errs, 3))
	}
	owner, err := localOwner()
	if err != nil {
		return err
	}
	runtimeDir := filepath.Join(project, "runtime")
	f, err := factory.InitOwned(runtimeDir, s.Name, owner)
	if err != nil {
		return err
	}
	state, err := f.Snapshot()
	if err != nil {
		return err
	}
	fmt.Printf("Created the first ledger of factory %q at %s from the substrate at %s: ledger schema %d, hub %s, owner %s (person: %s). No tracked file changed.\n",
		s.Name, runtimeDir, short(p.Revision), state.Schema, state.HubID, owner.Name, strings.Join(factory.OwnerRoles, ", "))
	if exec.Command("git", "-C", control, "check-ignore", "-q", "--", filepath.Join(runtimeDir, "state.json")).Run() != nil {
		fmt.Println("warning: Git does not ignore .satelle/runtime/; add /runtime/ to .satelle/.gitignore in a process story, so the ledger is never committed")
	}
	fmt.Println("This host is the factory's hub until the owner seeds the ledger at a hub URL (satelle hub seed URL).")
	fmt.Println("Next, in this order:")
	for _, line := range firstSteps(p, owner) {
		fmt.Println("  " + line)
	}
	return nil
}

// existingLedger names the ledger or hub this factory already has as seen
// from this checkout ("" when none): a hub this checkout or the repository's
// main worktree has joined, a hub satelle.toml names, or a local ledger or
// joined replica under runtime/ in either.
func existingLedger(control, project string, s *settings) string {
	projects := []string{project}
	if main := mainWorktree(control); main != "" && !sameDir(main, control) {
		projects = append(projects, filepath.Join(main, ".satelle"))
	}
	for _, p := range projects {
		if joined := joinedHub(p); joined != "" {
			return joined
		}
	}
	if s.Hub != "" {
		return fmt.Sprintf("satelle.toml names the factory's hub %s, so its ledger is there: join it with satelle login %s, then satelle factory setup", s.Hub, s.Hub)
	}
	for _, p := range projects {
		dir := filepath.Join(p, "runtime")
		if !holdsLedger(dir) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, "replica")); err == nil {
			return fmt.Sprintf("%s holds a replica of the factory's hub ledger (%s), so its ledger is at that hub: restore %s and check this host with satelle factory doctor",
				dir, filepath.Join(dir, "replica"), filepath.Join(p, "hub.local.toml"))
		}
		state, _, err := replica.Peek(dir)
		if err != nil {
			return fmt.Sprintf("%s already holds a ledger (unreadable: %v)", dir, err)
		}
		return fmt.Sprintf("%s already holds this factory's ledger (hub %s)", dir, state.HubID)
	}
	return ""
}

// joinedHub says the checkout whose .satelle/ is project has joined a hub
// ("" when its hub.local.toml is absent or empty), naming the hub.
func joinedHub(project string) string {
	path := filepath.Join(project, "hub.local.toml")
	data, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return ""
	}
	url := "named in " + path
	if hs, err := policy.LoadHubSettings(filepath.Dir(project)); err == nil && hs.Hub != "" {
		url = hs.Hub
	}
	return fmt.Sprintf("the checkout at %s has joined the factory's hub %s (%s), so its ledger is there", filepath.Dir(project), url, path)
}

// holdsLedger reports whether runtime directory dir holds a local ledger
// (state.json) or a joined replica (replica/, or .previous mid-publish),
// rather than only machine files such as hook-binary.
func holdsLedger(dir string) bool {
	for _, name := range []string{"state.json", "replica", ".previous"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// mainWorktree is the main working tree of the repository control belongs
// to, "" when Git cannot say.
func mainWorktree(control string) string {
	common, err := gitQuiet(control, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}

// firstSteps are the commands after a first ledger, in the order they run:
// the principal grants the stations and gates need, the first apply, then
// this host's setup.
func firstSteps(p *policy.Policy, owner factory.Owner) []string {
	agents := map[string][]string{} // agent -> roles
	why := map[string][]string{}    // agent -> the stations and gates that need them
	need := func(agent, role, reason string) {
		if !slices.Contains(agents[agent], role) {
			agents[agent] = append(agents[agent], role)
		}
		if !slices.Contains(why[agent], reason) {
			why[agent] = append(why[agent], reason)
		}
	}
	unrostered := map[string][]string{} // role -> approval and word gates no agent roster covers
	for _, wf := range slices.Sorted(maps.Keys(p.Workflows)) {
		for _, name := range slices.Sorted(maps.Keys(p.Workflows[wf].Stations)) {
			st := p.Workflows[wf].Stations[name]
			if st.Performed() && st.Role != "" {
				for _, agent := range p.Performers(st) {
					need(agent, st.Role, "station "+wf+"/"+name)
				}
			}
			for _, gate := range st.Gates {
				g := p.Gates[gate]
				if g.Kind != "approval" && g.Kind != "word" || g.Role == "" || slices.Contains(factory.OwnerRoles, g.Role) {
					continue
				}
				resolved, roster := p.ReviewRoster(st, g)
				if g.Kind != "approval" || resolved.Roster == "" || len(roster) == 0 {
					if !slices.Contains(unrostered[g.Role], gate) {
						unrostered[g.Role] = append(unrostered[g.Role], gate)
					}
					continue
				}
				for _, agent := range roster {
					need(agent, g.Role, "gate "+gate)
				}
			}
		}
	}
	var out []string
	for _, agent := range slices.Sorted(maps.Keys(agents)) {
		out = append(out, fmt.Sprintf("satelle principal add %s --kind agent --roles %s   (%s)", agent, strings.Join(agents[agent], ","), listNames(why[agent], 4)))
	}
	for _, role := range slices.Sorted(maps.Keys(unrostered)) {
		out = append(out, fmt.Sprintf("satelle principal add NAME --kind person --roles %s --os-user OS_USER   (gates %s; you, %s, hold %s)",
			role, strings.Join(unrostered[role], ", "), owner.Name, strings.Join(factory.OwnerRoles, ", ")))
	}
	main := factory.DefaultBranch
	if self, ok := p.Members["self"]; ok && self.Main != "" {
		main = self.Main
	}
	return append(out,
		"satelle validate --rev HEAD --plan   the substrate against these grants",
		"satelle policy apply "+main+"   the owner applies the first policy",
		"satelle factory setup --clone   member checkouts and harness rules on this host",
		"satelle factory doctor   checks the host")
}

// binaryCheck is the doctor's check of the satelle first on PATH: when it is
// not Satelle 2 (a 1.x binary), it names what would reach it (the harness
// hooks without a pin, check gates whose member command runs satelle) and
// what pins each.
func (h *factoryHost) binaryCheck() hostCheck {
	const c, subject = "binary", "satelle on PATH"
	var reach, fixes []string
	self, _ := os.Executable()
	self = cmp.Or(self, "PATH_OF_SATELLE_2")
	if hooked(h.control) {
		if pin, err := os.ReadFile(hook.PinFile(h.control)); err != nil || strings.TrimSpace(string(pin)) == "" {
			reach = append(reach, "the harness hooks of sessions a person starts (no pin in .satelle/runtime/hook-binary; driver sessions get SATELLE_BIN)")
			fixes = append(fixes, "pin the hooks: satelle install --harness claude --binary "+self)
		}
	}
	if h.decl != nil {
		var commands []string
		for _, name := range slices.Sorted(maps.Keys(h.decl.Members)) {
			for _, key := range slices.Sorted(maps.Keys(h.decl.Members[name].Commands)) {
				if runsSatelle(h.decl.Members[name].Commands[key]) {
					commands = append(commands, "members."+name+".commands."+key)
				}
			}
		}
		if len(commands) > 0 {
			reach = append(reach, "check gates running "+listNames(commands, 4))
			fixes = append(fixes, "pin the gates: name Satelle 2 by absolute path in those commands (a process story), or run satelle serve with Satelle 2 first on PATH")
		}
	}
	path, err := exec.LookPath("satelle")
	if err != nil {
		if len(reach) == 0 {
			return pass(c, subject, "no satelle on PATH, and nothing here runs it unpinned")
		}
		return warn(c, subject, "no satelle on PATH, so these find none: "+strings.Join(reach, "; "), strings.Join(fixes, "; "))
	}
	version, v2 := hook.Version(path)
	if v2 {
		return pass(c, subject, fmt.Sprintf("%s is %s", path, version))
	}
	what := "Satelle 1.x"
	if !strings.HasPrefix(version, "satelle 1.") {
		what = "not Satelle 2"
	}
	detail := fmt.Sprintf("%s is %s (%s)", path, what, cmp.Or(version, "its version probe failed"))
	if len(reach) == 0 {
		return warn(c, subject, detail+"; nothing here reaches it unpinned, but a person or script typing satelle does",
			"put Satelle 2 first on PATH, or run it by its path ("+self+")")
	}
	return warn(c, subject, detail+"; these would run it: "+strings.Join(reach, "; "), strings.Join(fixes, "; "))
}

// hooked reports whether the checkout's tracked harness settings run the
// Satelle 2 hook shim.
func hooked(control string) bool {
	data, err := os.ReadFile(filepath.Join(control, ".claude", "settings.json"))
	return err == nil && strings.Contains(string(data), "hook-v2")
}

// runsSatelle reports whether a member command runs a program named satelle
// found on PATH (not by an absolute or relative path).
func runsSatelle(command string) bool {
	for _, word := range strings.Fields(command) {
		if strings.Trim(word, `'"();&|`) == "satelle" {
			return true
		}
	}
	return false
}
