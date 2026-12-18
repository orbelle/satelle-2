package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

var v1Units = []string{"satelle.service", "satelle-sync.service", "satelle-sync.timer", "satelle-follow.service"}

type Host struct {
	Home      string
	StateDir  string
	ConfigDir string
	CacheDir  string
	DataDir   string
	PathDirs  []string
	Self      string
	V1        string
	Systemctl []string
	Now       func() time.Time
}

func HostFromEnv(self string) (Host, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Host{}, err
	}
	env := func(key, def string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		return def
	}
	h := Host{
		Home:      home,
		StateDir:  env("SATELLE_HOME", filepath.Join(home, ".satelle")),
		ConfigDir: env("XDG_CONFIG_HOME", filepath.Join(home, ".config")),
		CacheDir:  env("XDG_CACHE_HOME", filepath.Join(home, ".cache")),
		DataDir:   env("XDG_DATA_HOME", filepath.Join(home, ".local", "share")),
		PathDirs:  append(filepath.SplitList(os.Getenv("PATH")), filepath.Join(home, ".local", "bin")),
		Self:      self,
		Systemctl: []string{"systemctl", "--user"},
		Now:       time.Now,
	}
	return h, nil
}

func ArchiveRoot(dataDir string) string { return filepath.Join(dataDir, "satelle", "1x-archive") }

type Binary struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Replace bool   `json:"replace,omitempty"`
	Archive string `json:"archive,omitempty"`
}

type Service struct {
	Unit    string `json:"unit"`
	File    string `json:"file"`
	Archive string `json:"archive,omitempty"`
	Note    string `json:"note,omitempty"`
}

type SettingsEdit struct {
	File    string   `json:"file"`
	Entries []string `json:"entries"`
	Backup  string   `json:"backup,omitempty"`
	body    []byte
}

const (
	LedgerSynced     = "synced"
	LedgerBehind     = "behind"
	LedgerAhead      = "ahead"
	LedgerUnreadable = "unreadable"
	LedgerOrphaned   = "orphaned"
	LedgerSatelle2   = "satelle-2"
)

type Project struct {
	Name     string   `json:"name"`
	Path     string   `json:"path"`
	Group    string   `json:"group"`
	Ledger   string   `json:"ledger,omitempty"`
	Archived string   `json:"archived,omitempty"`
	Unsynced []string `json:"unsynced,omitempty"`
	Behind   []string `json:"behind,omitempty"`
	Sync     string   `json:"sync,omitempty"`
	Err      string   `json:"error,omitempty"`
	Own      string   `json:"not_convertible,omitempty"`
}

type Checkout struct {
	Path    string   `json:"path"`
	Files   []string `json:"files,omitempty"`
	Stubbed []string `json:"stubbed,omitempty"`
}

type HostPlan struct {
	Binaries  []Binary       `json:"binaries"`
	Install   string         `json:"install,omitempty"`
	Services  []Service      `json:"services"`
	Settings  []SettingsEdit `json:"settings"`
	Caches    []string       `json:"caches"`
	State     string         `json:"state,omitempty"`
	StateTo   string         `json:"state_archive,omitempty"`
	Projects  []Project      `json:"projects"`
	Checkouts []Checkout     `json:"checkouts"`
	Archive   string         `json:"archive"`
	V1        string         `json:"v1,omitempty"`
	At        string         `json:"at"`
	Notes     []string       `json:"notes,omitempty"`
}

func (p *HostPlan) Empty() bool {
	return len(p.Binaries) == 0 && len(p.Services) == 0 && len(p.Settings) == 0 && len(p.Caches) == 0 && p.State == "" && len(p.Checkouts) == 0
}

type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

func (h Host) now() time.Time {
	if h.Now == nil {
		return time.Now().UTC()
	}
	return h.Now().UTC()
}

func (h Host) Plan() (*HostPlan, error) {
	at := h.now()
	p := &HostPlan{At: at.Format(time.RFC3339), Archive: filepath.Join(ArchiveRoot(h.DataDir), at.Format("20060102T150405Z"))}
	h.findBinaries(p)
	for _, unit := range v1Units {
		file := filepath.Join(h.ConfigDir, "systemd", "user", unit)
		if _, err := os.Lstat(file); err == nil {
			p.Services = append(p.Services, Service{Unit: unit, File: file})
		}
	}
	projects, ledgers, orphans := h.projects()
	edits, err := h.settingsEdits(projects)
	if err != nil {
		return nil, err
	}
	p.Settings = edits
	p.Caches = h.caches()
	if info, err := os.Stat(h.StateDir); err == nil && info.IsDir() {
		p.State = h.StateDir
		p.StateTo = filepath.Join(p.Archive, "state")
		if !sameDevice(h.StateDir, nearestExisting(p.Archive)) {
			p.StateTo = h.StateDir + ".1x-archive-" + at.Format("20060102T150405Z")
			p.Notes = append(p.Notes, fmt.Sprintf("the archive %s is on another filesystem than %s, so the state directory moves beside it instead", p.Archive, h.StateDir))
		}
	}
	p.planBinaryArchives()
	for _, path := range projects {
		if !isDir(path) {
			continue
		}
		pr := Project{Name: filepath.Base(path), Path: path, Ledger: ledgers[path]}
		switch {
		case IsSatelle2Repo(path):
			pr.Group = LedgerSatelle2
		case p.V1 == "":
			pr.Group, pr.Err = LedgerUnreadable, "no Satelle 1.x binary to read its sync state with (pass --v1-bin PATH)"
		default:
			rows, err := syncState(p.V1, path)
			if err != nil {
				pr.Group, pr.Err = LedgerUnreadable, err.Error()
				break
			}
			pr.Group, pr.Unsynced, pr.Behind = classify(rows)
		}
		if pr.Group != LedgerSatelle2 {
			pr.Own = notConvertible(path, p.V1)
		}
		p.Projects = append(p.Projects, pr)
	}
	p.Projects = append(p.Projects, orphans...)
	for i := range p.Projects {
		pr := &p.Projects[i]
		pr.Archived = h.archivedPath(p, pr.Ledger)
		switch pr.Group {
		case LedgerAhead:
			pr.Sync = p.syncFromArchive(pr.Path, "push")
		case LedgerBehind:
			pr.Sync = p.syncFromArchive(pr.Path, "pull")
		}
	}
	p.Checkouts = h.checkouts(projects)
	return p, nil
}

func IsSatelle2Repo(root string) bool {
	data, err := os.ReadFile(filepath.Join(root, ".satelle", "satelle.toml"))
	if err != nil || IsLegacySettings(data) {
		return false
	}
	var top map[string]any
	if toml.Unmarshal(data, &top) != nil {
		return false
	}
	_, named := top["name"]
	_, members := top["members"]
	return named || members
}

type ledgerRow struct {
	Item  string `json:"item"`
	State string `json:"state"`
}

func classify(rows []ledgerRow) (string, []string, []string) {
	var ahead, behind []string
	for _, r := range rows {
		switch {
		case r.State == "ahead" || r.State == "local only" || strings.HasPrefix(r.State, "diverged"):
			ahead = append(ahead, r.Item+" ("+r.State+")")
		case r.State == "behind" || r.State == "store only":
			behind = append(behind, r.Item+" ("+r.State+")")
		}
	}
	switch {
	case len(ahead) > 0:
		return LedgerAhead, ahead, behind
	case len(behind) > 0:
		return LedgerBehind, nil, behind
	}
	return LedgerSynced, nil, nil
}

func (h Host) archivedPath(p *HostPlan, ledger string) string {
	if ledger == "" || p.State == "" {
		return ""
	}
	rel, err := filepath.Rel(p.State, ledger)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	return filepath.Join(p.StateTo, rel)
}

func (p *HostPlan) planBinaryArchives() {
	used := map[string]int{}
	for i := range p.Binaries {
		b := &p.Binaries[i]
		name := filepath.Base(b.Path)
		used[name]++
		if used[name] > 1 {
			name = fmt.Sprintf("%s.%d", name, used[name])
		}
		b.Archive = filepath.Join(p.Archive, "bin", name)
	}
}

func (p *HostPlan) archivedV1() string {
	for _, b := range p.Binaries {
		if b.Path == p.V1 && b.Archive != "" {
			return b.Archive
		}
	}
	return p.V1
}

func (p *HostPlan) syncFromArchive(checkout, verb string) string {
	v1 := p.archivedV1()
	home := ""
	if p.StateTo != "" {
		home = "SATELLE_HOME=" + ShellQuote(p.StateTo) + " "
	}
	return fmt.Sprintf("cd %s && %s%s ledger %s", ShellQuote(checkout), home, ShellQuote(v1), verb)
}

func (h Host) findBinaries(p *HostPlan) {
	seen := map[string]bool{}
	for _, dir := range h.PathDirs {
		if dir == "" {
			continue
		}
		dir = filepath.Clean(dir)
		real := dir
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			real = r
		}
		for _, name := range []string{"satelle", "satelled"} {
			path := filepath.Join(dir, name)
			if seen[filepath.Join(real, name)] {
				continue
			}
			seen[filepath.Join(real, name)] = true
			info, err := os.Stat(path)
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			if self, err := filepath.EvalSymlinks(h.Self); err == nil {
				if real, err := filepath.EvalSymlinks(path); err == nil && real == self {
					continue
				}
			}
			if name == "satelled" {
				p.Binaries = append(p.Binaries, Binary{Path: path, Version: "satelled (the Satelle 1.x service)"})
				continue
			}
			if version, ok := v1Version(path); ok {
				p.Binaries = append(p.Binaries, Binary{Path: path, Version: version, Replace: p.Install == ""})
				if p.Install == "" {
					p.Install = path
				}
				if p.V1 == "" {
					p.V1 = path
				}
			}
		}
	}
	if h.V1 != "" {
		p.V1 = h.V1
	}
}

type v1Config struct {
	Projects struct {
		Paths []string `toml:"paths"`
	} `toml:"projects"`
}

func notConvertible(path, v1 string) string {
	if !IsLegacyRepo(path) {
		return ""
	}
	own, err := Repo{Root: path, V1: v1}.OwnProcess()
	if err != nil || len(own.Refused) == 0 {
		return ""
	}
	parts := make([]string, len(own.Losses))
	for i, ml := range own.Losses {
		parts[i] = ml.Member + ": " + countsLine(ml.Counts)
	}
	return fmt.Sprintf("its own 1.x process has no Satelle 2 counterpart (%s), so satelle migrate repo refuses it until --accept-loss names %s; cd %s && satelle migrate repo --plan lists it", strings.Join(parts, "; "), strings.Join(own.lostKinds(), ","), ShellQuote(path))
}

func (h Host) projects() ([]string, map[string]string, []Project) {
	var c v1Config
	var out []string
	ledgers := map[string]string{}
	add := func(p string) {
		if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, filepath.Clean(p)) {
			out = append(out, filepath.Clean(p))
		}
	}
	if readTOML(filepath.Join(h.StateDir, "config.toml"), &c) == nil {
		for _, p := range c.Projects.Paths {
			add(p)
		}
	}
	var orphans []Project
	entries, _ := os.ReadDir(h.StateDir)
	for _, e := range entries {
		ledger := filepath.Join(h.StateDir, e.Name(), "ledger")
		if !e.IsDir() || !isDir(ledger) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(h.StateDir, e.Name(), "repo.path"))
		path := strings.TrimSpace(string(data))
		if err == nil && filepath.IsAbs(path) && isDir(path) {
			add(path)
			if _, ok := ledgers[filepath.Clean(path)]; !ok {
				ledgers[filepath.Clean(path)] = ledger
			}
			continue
		}
		orphans = append(orphans, Project{Name: e.Name(), Path: ledger, Ledger: ledger, Group: LedgerOrphaned, Err: fmt.Sprintf("names no checkout on this host (repo.path %q)", path)})
	}
	return out, ledgers, orphans
}

func syncState(v1, dir string) ([]ledgerRow, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, v1, "ledger", "status", "--json")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s ledger status --json failed: %v %s", v1, err, firstLine(stderr.String()))
	}
	var rows []ledgerRow
	if err := json.Unmarshal(stdout.Bytes(), &rows); err != nil {
		return nil, fmt.Errorf("%s ledger status --json printed no status rows: %v", v1, err)
	}
	return rows, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func (h Host) caches() []string {
	var out []string
	if entries, err := os.ReadDir(h.CacheDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "satelle-") && !strings.HasPrefix(name, "satelle-2") {
				out = append(out, filepath.Join(h.CacheDir, name))
			}
		}
	}
	if entries, err := os.ReadDir(h.StateDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			for _, name := range []string{"cache.db", "cache.db-wal", "cache.db-shm"} {
				path := filepath.Join(h.StateDir, e.Name(), name)
				if _, err := os.Lstat(path); err == nil {
					out = append(out, path)
				}
			}
		}
	}
	return out
}

func (h Host) checkouts(projects []string) []Checkout {
	candidates := slices.Clone(projects)
	for _, path := range projects {
		var local v1Repos
		if readTOML(filepath.Join(path, ".satelle", "repos.local.toml"), &local) == nil {
			for _, r := range local.Repos {
				if r.Path != "" {
					candidates = append(candidates, r.Path)
				}
			}
		}
	}
	if entries, err := os.ReadDir(h.StateDir); err == nil {
		for _, e := range entries {
			if data, err := os.ReadFile(filepath.Join(h.StateDir, e.Name(), "repo.path")); err == nil {
				if p := strings.TrimSpace(string(data)); filepath.IsAbs(p) {
					candidates = append(candidates, p)
				}
			}
		}
	}
	seen := map[string]bool{}
	var out []Checkout
	for _, c := range candidates {
		c = filepath.Clean(c)
		real, err := filepath.EvalSymlinks(c)
		if err != nil || seen[real] {
			continue
		}
		seen[real] = true
		if info, err := os.Stat(c); err != nil || !info.IsDir() {
			continue
		}
		files := HookFiles(c)
		if len(files) == 0 {
			continue
		}
		stubbed := Stubbed(c)
		co := Checkout{Path: c, Stubbed: stubbed}
		for _, f := range files {
			if !slices.Contains(stubbed, f) {
				co.Files = append(co.Files, f)
			}
		}
		out = append(out, co)
	}
	slices.SortFunc(out, func(a, b Checkout) int { return strings.Compare(a.Path, b.Path) })
	return out
}

func v1Lines(projects []string, rel string) map[string]bool {
	lines := map[string]bool{}
	add := func(data []byte) {
		for _, l := range strings.Split(string(data), "\n") {
			if l = strings.TrimSpace(l); l != "" && l != "$defaults" {
				lines[l] = true
			}
		}
	}
	for _, p := range projects {
		for _, file := range sourceFiles(p, rel) {
			if data, err := os.ReadFile(file); err == nil {
				add(data)
			}
		}
		if out, err := exec.Command("git", "-C", p, "show", "refs/remotes/origin/main:.satelle/"+rel).Output(); err == nil {
			add(out)
		}
	}
	return lines
}

func sourceFiles(project, rel string) []string {
	files := []string{filepath.Join(project, ".satelle", rel)}
	parts, _ := filepath.Glob(filepath.Join(project, ".satelle", "repos", "*", rel))
	return append(files, parts...)
}

func v1Permissions(projects []string) map[string]bool {
	rules := map[string]bool{}
	for _, p := range projects {
		for _, file := range sourceFiles(p, "agy-permissions.json") {
			var doc struct{ Allow, Deny []string }
			if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &doc) == nil {
				for _, r := range append(doc.Allow, doc.Deny...) {
					rules[r] = true
				}
			}
		}
	}
	return rules
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func (h Host) settingsEdits(projects []string) ([]SettingsEdit, error) {
	isHook := LegacyHook.MatchString
	autoLines := v1Lines(projects, "auto-mode.md")
	agyRules := v1Permissions(projects)
	type target struct {
		file string
		edit func(n *jsonNode) []string
	}
	pruneHooks := func(n *jsonNode, key string) []string {
		var out []string
		h := n
		if key != "" {
			h = n.get(key)
		}
		if h == nil {
			return nil
		}
		for _, cmd := range h.prune(isHook) {
			out = append(out, "hook: "+cmd)
		}
		if key != "" && len(out) > 0 && h.empty() {
			n.delete(key)
		}
		return out
	}
	targets := []target{
		{filepath.Join(h.Home, ".claude", "settings.json"), func(n *jsonNode) []string {
			out := pruneHooks(n, "hooks")
			for _, l := range n.dropStrings(func(s string) bool { return !autoLines[strings.TrimSpace(s)] }, "autoMode", "environment") {
				out = append(out, "autoMode.environment: "+cut(l, 80))
			}
			return out
		}},
		{filepath.Join(h.Home, ".gemini", "antigravity-cli", "settings.json"), func(n *jsonNode) []string {
			out := pruneHooks(n, "hooks")
			for _, key := range []string{"allow", "deny"} {
				for _, r := range n.dropStrings(func(s string) bool { return !agyRules[s] }, "permissions", key) {
					out = append(out, "permissions."+key+": "+cut(r, 80))
				}
			}
			return out
		}},
		{filepath.Join(h.Home, ".gemini", "config", "hooks.json"), func(n *jsonNode) []string { return pruneHooks(n, "") }},
		{filepath.Join(h.Home, ".gemini", "antigravity-cli", "hooks.json"), func(n *jsonNode) []string { return pruneHooks(n, "") }},
		{filepath.Join(h.Home, ".agents", "hooks.json"), func(n *jsonNode) []string { return pruneHooks(n, "") }},
	}
	var out []SettingsEdit
	for _, t := range targets {
		data, err := os.ReadFile(t.file)
		if err != nil {
			continue
		}
		n, err := parseJSON(data)
		if err != nil || n.kind != jsonObject {
			continue
		}
		if entries := t.edit(n); len(entries) > 0 {
			out = append(out, SettingsEdit{File: t.file, Entries: entries, body: n.encode()})
		}
	}
	return out, nil
}

func sameDevice(a, b string) bool {
	var sa, sb syscall.Stat_t
	if syscall.Stat(a, &sa) != nil || syscall.Stat(b, &sb) != nil {
		return true
	}
	return sa.Dev == sb.Dev
}

func nearestExisting(path string) string {
	for {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

func (p *HostPlan) Print(w io.Writer) {
	if p.Empty() {
		fmt.Fprintln(w, "No Satelle 1.x found on this host: no 1.x binary, service, global hook entry, cache, state directory or checkout with 1.x hook files.")
		return
	}
	fmt.Fprintln(w, "Satelle 1.x on this host, and what satelle migrate host does with each:")
	if len(p.Binaries) > 0 {
		fmt.Fprintln(w, "binaries (moved to the archive; satelle becomes Satelle 2):")
		for _, b := range p.Binaries {
			what := "removed"
			if b.Replace {
				what = "replaced by Satelle 2"
			}
			fmt.Fprintf(w, "  %s   %s: %s\n", b.Path, b.Version, what)
		}
	}
	if len(p.Services) > 0 {
		fmt.Fprintln(w, "services (stopped, disabled, unit files moved to the archive):")
		for _, s := range p.Services {
			fmt.Fprintf(w, "  %s   %s\n", s.Unit, s.File)
		}
	}
	if len(p.Settings) > 0 {
		fmt.Fprintln(w, "global agent settings (only these 1.x entries are removed; a backup goes to the archive):")
		for _, s := range p.Settings {
			fmt.Fprintf(w, "  %s\n", s.File)
			for _, e := range s.Entries {
				fmt.Fprintf(w, "    %s\n", e)
			}
		}
	}
	if len(p.Caches) > 0 {
		fmt.Fprintln(w, "caches (deleted):")
		for _, c := range p.Caches {
			fmt.Fprintf(w, "  %s\n", c)
		}
	}
	if p.State != "" {
		fmt.Fprintln(w, "state directory (moved to the dated archive, never deleted):")
		fmt.Fprintf(w, "  %s -> %s\n", p.State, p.StateTo)
	}
	p.printLedgers(w)
	if len(p.Checkouts) > 0 {
		fmt.Fprintln(w, "checkouts carrying 1.x hook files (each hook is replaced by a stub that allows the action and prints satelle migrate repo):")
		for _, c := range p.Checkouts {
			if len(c.Files) > 0 {
				fmt.Fprintf(w, "  %s: %s\n", c.Path, strings.Join(c.Files, ", "))
			}
			if len(c.Stubbed) > 0 {
				fmt.Fprintf(w, "  %s: awaiting migration (stubbed: %s)\n", c.Path, strings.Join(c.Stubbed, ", "))
			}
		}
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	fmt.Fprintf(w, "archive: %s\n", p.Archive)
}

func syncCommand(v1, path string) string {
	return fmt.Sprintf("cd %s && %s ledger push", ShellQuote(path), ShellQuote(v1))
}

func ShellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`;&|<>()*?[]#~!{}") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (p *HostPlan) group(name string) []Project {
	var out []Project
	for _, pr := range p.Projects {
		if pr.Group == name {
			out = append(out, pr)
		}
	}
	return out
}

func (p *HostPlan) printLedgers(w io.Writer) {
	if len(p.Projects) == 0 {
		return
	}
	fmt.Fprintln(w, "1.x ledgers (the state directory is archived whatever their sync state; nothing in it is deleted):")
	if g := p.group(LedgerSynced); len(g) > 0 {
		fmt.Fprintf(w, "  synced with their store (%d):\n", len(g))
		for _, pr := range g {
			fmt.Fprintf(w, "    factory %s (%s)\n", pr.Name, pr.Path)
		}
	}
	if g := p.group(LedgerAhead); len(g) > 0 {
		fmt.Fprintf(w, "  ahead of their store (%d), with unsynced 1.x changes kept only in the archive:\n", len(g))
		for _, pr := range g {
			fmt.Fprintf(w, "    factory %s (%s): %s; %s; sync it from the archive with: %s\n", pr.Name, pr.Path, strings.Join(pr.Unsynced, ", "), keptAt(pr), pr.Sync)
		}
	}
	if g := p.group(LedgerBehind); len(g) > 0 {
		fmt.Fprintf(w, "  behind their store (%d), the store holds what they lack:\n", len(g))
		for _, pr := range g {
			fmt.Fprintf(w, "    factory %s (%s): %s; sync it from the archive with: %s\n", pr.Name, pr.Path, strings.Join(pr.Behind, ", "), pr.Sync)
		}
	}
	if g := p.group(LedgerUnreadable); len(g) > 0 {
		fmt.Fprintf(w, "  unreadable by 1.x (%d), archived as they are:\n", len(g))
		for _, pr := range g {
			fmt.Fprintf(w, "    factory %s (%s): %s\n", pr.Name, pr.Path, firstLine(pr.Err))
		}
	}
	if g := p.group(LedgerSatelle2); len(g) > 0 {
		fmt.Fprintf(w, "  Satelle 2 factories registered with 1.x (%d), left as they are:\n", len(g))
		for _, pr := range g {
			fmt.Fprintf(w, "    factory %s (%s): a Satelle 2 factory\n", pr.Name, pr.Path)
		}
	}
	if g := p.group(LedgerOrphaned); len(g) > 0 {
		fmt.Fprintf(w, "  orphaned (%d): ledgers naming a checkout no longer on this host, archived with the rest; --json and the record list every path\n", len(g))
	}
	for _, pr := range p.Projects {
		if pr.Own != "" {
			fmt.Fprintf(w, "  factory %s (%s): not convertible by satelle migrate repo: %s\n", pr.Name, pr.Path, pr.Own)
		}
	}
}

func keptAt(pr Project) string {
	if pr.Archived == "" {
		return "kept only in the 1.x state directory"
	}
	return "kept only in the archive at " + pr.Archived
}

type HostRecord struct {
	*HostPlan
	Installed         string   `json:"installed,omitempty"`
	KeptOnlyInArchive []string `json:"kept_only_in_archive,omitempty"`
}

func RecordPath(archive string) string { return filepath.Join(archive, "record.json") }

func (h Host) Apply(p *HostPlan, w io.Writer) (*HostRecord, error) {
	if p.Empty() {
		p.Print(w)
		return nil, nil
	}
	if err := os.MkdirAll(p.Archive, 0o700); err != nil {
		return nil, err
	}
	rec := &HostRecord{HostPlan: p}
	h.stopServices(p, w)
	for i := range p.Checkouts {
		h.stubCheckout(&p.Checkouts[i], w)
	}
	for i := range p.Settings {
		s := &p.Settings[i]
		rel, err := filepath.Rel(h.Home, s.File)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel = strings.TrimPrefix(s.File, "/")
		}
		s.Backup = filepath.Join(p.Archive, "settings", rel)
		if err := copyFile(s.File, s.Backup); err != nil {
			return rec, fmt.Errorf("back up %s: %w", s.File, err)
		}
		if err := writeReplacing(s.File, s.body); err != nil {
			return rec, fmt.Errorf("write %s: %w", s.File, err)
		}
		fmt.Fprintf(w, "settings: removed %d 1.x entries from %s (backup %s)\n", len(s.Entries), s.File, s.Backup)
	}
	for _, c := range p.Caches {
		if err := os.RemoveAll(c); err != nil {
			p.Notes = append(p.Notes, fmt.Sprintf("cache %s not deleted: %v", c, err))
			continue
		}
		fmt.Fprintf(w, "cache: deleted %s\n", c)
	}
	if err := h.replaceBinaries(p, rec, w); err != nil {
		return rec, err
	}
	if p.State != "" {
		if err := os.MkdirAll(filepath.Dir(p.StateTo), 0o700); err != nil {
			return rec, err
		}
		if err := os.Rename(p.State, p.StateTo); err != nil {
			return rec, fmt.Errorf("archive the state directory %s: %w", p.State, err)
		}
		fmt.Fprintf(w, "state: moved %s to %s\n", p.State, p.StateTo)
	}
	for _, pr := range p.group(LedgerAhead) {
		rec.KeptOnlyInArchive = append(rec.KeptOnlyInArchive, fmt.Sprintf("factory %s (%s) has unsynced 1.x changes kept only in the archive at %s: %s; sync it from the archive with: %s", pr.Name, pr.Path, cmpOr(pr.Archived, p.StateTo), strings.Join(pr.Unsynced, ", "), pr.Sync))
	}
	p.printLedgers(w)
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return rec, err
	}
	if err := os.WriteFile(RecordPath(p.Archive), append(data, '\n'), 0o600); err != nil {
		return rec, err
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	fmt.Fprintf(w, "record: %s\n", RecordPath(p.Archive))
	if len(p.Checkouts) > 0 {
		fmt.Fprintln(w, "Next, in each checkout awaiting migration:")
		for _, c := range p.Checkouts {
			fmt.Fprintf(w, "  cd %s && satelle migrate repo --plan\n", ShellQuote(c.Path))
		}
	}
	return rec, nil
}

func (h Host) systemctl(args ...string) error {
	if len(h.Systemctl) == 0 {
		return errors.New("no systemctl")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.Systemctl[0], append(slices.Clone(h.Systemctl[1:]), args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v %s", strings.Join(h.Systemctl, " "), strings.Join(args, " "), err, firstLine(string(out)))
	}
	return nil
}

func (h Host) stopServices(p *HostPlan, w io.Writer) {
	if len(p.Services) == 0 {
		return
	}
	for i := range p.Services {
		s := &p.Services[i]
		if err := h.systemctl("disable", "--now", s.Unit); err != nil {
			s.Note = err.Error()
		}
		s.Archive = filepath.Join(p.Archive, "systemd", s.Unit)
		if err := moveFile(s.File, s.Archive); err != nil {
			s.Note = strings.TrimSpace(s.Note + "; unit file not moved: " + err.Error())
			fmt.Fprintf(w, "service: stopped %s; %s\n", s.Unit, s.Note)
			continue
		}
		fmt.Fprintf(w, "service: stopped and removed %s (unit file archived)\n", s.Unit)
	}
	units := make([]string, 0, len(p.Services))
	for _, s := range p.Services {
		units = append(units, s.Unit)
	}
	if err := h.systemctl("daemon-reload"); err != nil {
		p.Notes = append(p.Notes, err.Error())
	}
	_ = h.systemctl(append([]string{"reset-failed"}, units...)...)
}

func (h Host) stubCheckout(c *Checkout, w io.Writer) {
	var done []string
	for _, rel := range c.Files {
		path := filepath.Join(c.Path, filepath.FromSlash(rel))
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var body []byte
		if rel == piExtension {
			body = []byte(piStub)
		} else {
			n, err := parseJSON(data)
			if err != nil {
				fmt.Fprintf(w, "checkout %s: %s is not JSON, left as it is: %v\n", c.Path, rel, err)
				continue
			}
			if len(n.replace(LegacyHook.MatchString, StubCommand)) == 0 {
				continue
			}
			body = n.encode()
		}
		if err := writeReplacing(path, body); err != nil {
			fmt.Fprintf(w, "checkout %s: %s not stubbed: %v\n", c.Path, rel, err)
			continue
		}
		done = append(done, rel)
	}
	c.Stubbed = append(c.Stubbed, done...)
	if len(done) > 0 {
		fmt.Fprintf(w, "checkout %s: stubbed %s (awaiting migration)\n", c.Path, strings.Join(done, ", "))
	}
}

func (h Host) replaceBinaries(p *HostPlan, rec *HostRecord, w io.Writer) error {
	for i := range p.Binaries {
		b := &p.Binaries[i]
		if b.Archive == "" {
			b.Archive = filepath.Join(p.Archive, "bin", filepath.Base(b.Path))
		}
		if err := moveFile(b.Path, b.Archive); err != nil {
			return fmt.Errorf("archive %s: %w", b.Path, err)
		}
		fmt.Fprintf(w, "binary: moved %s (%s) to %s\n", b.Path, b.Version, b.Archive)
	}
	if p.Install == "" {
		return nil
	}
	if h.Self == "" {
		return errors.New("the running Satelle 2 binary is unknown, so satelle cannot be replaced")
	}
	if err := copyFile(h.Self, p.Install); err != nil {
		return fmt.Errorf("install Satelle 2 as %s: %w", p.Install, err)
	}
	if err := os.Chmod(p.Install, 0o755); err != nil {
		return err
	}
	rec.Installed = p.Install
	fmt.Fprintf(w, "binary: installed Satelle 2 (%s) as %s\n", h.Self, p.Install)
	return nil
}

func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	tmp := to + ".tmp-satelle"
	if err := os.WriteFile(tmp, data, info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, to)
}

func writeReplacing(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp := path + ".tmp-satelle"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func moveFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	err := os.Rename(from, to)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if info, lerr := os.Lstat(from); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, to); err != nil {
			return err
		}
		return os.Remove(from)
	}
	if err := copyFile(from, to); err != nil {
		return err
	}
	return os.Remove(from)
}

func ReadRecords(dataDir string) []HostRecord {
	paths, _ := filepath.Glob(filepath.Join(ArchiveRoot(dataDir), "*", "record.json"))
	slices.Sort(paths)
	var out []HostRecord
	for _, p := range paths {
		var r HostRecord
		if data, err := os.ReadFile(p); err == nil && json.Unmarshal(data, &r) == nil && r.HostPlan != nil {
			out = append(out, r)
		}
	}
	return out
}

func AwaitingCheckouts(dataDir string) []string {
	var out []string
	for _, r := range ReadRecords(dataDir) {
		for _, c := range r.Checkouts {
			if !slices.Contains(out, c.Path) && Awaiting(c.Path) {
				out = append(out, c.Path)
			}
		}
	}
	return out
}

func V1OnPath(dirs []string) string {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		path := filepath.Join(dir, "satelle")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			if _, ok := v1Version(path); ok {
				return path
			}
		}
	}
	return ""
}

func ArchivedV1(dataDir string) (string, string) {
	records := ReadRecords(dataDir)
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		for _, b := range r.Binaries {
			if b.Replace && b.Archive != "" && isFile(b.Archive) {
				state := ""
				if r.StateTo != "" && isDir(r.StateTo) {
					state = r.StateTo
				}
				return b.Archive, state
			}
		}
	}
	return "", ""
}
