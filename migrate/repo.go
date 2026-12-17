package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Repo struct {
	Root    string
	V1      string
	V1Home  string
	Ignores string
	Accept  []string
	Now     func() time.Time
}

type Member struct {
	Name     string            `json:"name"`
	Origin   string            `json:"origin"`
	Main     string            `json:"main"`
	Workflow string            `json:"default_workflow,omitempty"`
	Checkout string            `json:"checkout,omitempty"`
	Commands map[string]string `json:"commands,omitempty"`
	Suggest  map[string]string `json:"suggested_commands,omitempty"`
	Source   string            `json:"suggested_from,omitempty"`
	code     bool
}

type FileChange struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	Body []byte `json:"-"`
}

type Unconverted struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

type MemberChange struct {
	Member   string       `json:"member"`
	Checkout string       `json:"checkout"`
	Origin   string       `json:"origin"`
	Main     string       `json:"main"`
	Base     string       `json:"base"`
	Remove   []string     `json:"remove"`
	Edit     []FileChange `json:"edit,omitempty"`
}

type RepoPlan struct {
	Root        string         `json:"root"`
	Name        string         `json:"name"`
	Origin      string         `json:"origin"`
	Main        string         `json:"main"`
	Base        string         `json:"base"`
	Branch      string         `json:"branch"`
	Members     []Member       `json:"members"`
	Write       []FileChange   `json:"write"`
	Remove      []string       `json:"remove"`
	Edit        []FileChange   `json:"edit,omitempty"`
	Stories     []FileChange   `json:"stories,omitempty"`
	MemberRepos []MemberChange `json:"member_repositories,omitempty"`
	Unconverted []Unconverted  `json:"cannot_convert,omitempty"`
	Stubbed     []string       `json:"stubbed,omitempty"`
	Loss        []LostFile     `json:"removed_without_counterpart,omitempty"`
	Losses      []MemberLoss   `json:"own_process,omitempty"`
	Accepted    []string       `json:"accepted_loss,omitempty"`
	Refused     []string       `json:"refused_loss,omitempty"`
	NoV1        bool           `json:"no_v1_binary,omitempty"`
}

type RepoResult struct {
	Branch string   `json:"branch"`
	PRs    []string `json:"pull_requests"`
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v %s", strings.Join(args, " "), err, firstLine(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func defaultBranch(dir string) (main, base string) {
	if out, err := git(dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil && strings.HasPrefix(out, "origin/") {
		main = strings.TrimPrefix(out, "origin/")
		return main, "refs/remotes/origin/" + main
	}
	for _, m := range []string{"main", "master"} {
		if _, err := git(dir, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+m); err == nil {
			return m, "refs/remotes/origin/" + m
		}
	}
	if out, err := git(dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && out != "HEAD" {
		return out, "HEAD"
	}
	return "main", "HEAD"
}

func showAt(dir, rev, rel string) ([]byte, error) {
	out, err := exec.Command("git", "-C", dir, "show", rev+":"+rel).Output()
	return out, err
}

func trackedAt(dir, rev, prefix string) []string {
	out, err := git(dir, "ls-tree", "-r", "--name-only", rev, "--", prefix)
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func (r Repo) now() time.Time {
	if r.Now == nil {
		return time.Now().UTC()
	}
	return r.Now().UTC()
}

func (r Repo) begin() (*RepoPlan, *v1Settings, []string, error) {
	root, err := filepath.Abs(r.Root)
	if err != nil {
		return nil, nil, nil, err
	}
	if !IsLegacyRepo(root) {
		if Awaiting(root) {
			return nil, nil, nil, &Refusal{Reason: fmt.Sprintf("%s has no Satelle 1.x .satelle/satelle.toml but still carries 1.x hook files (%s); remove them in a commit", root, strings.Join(HookFiles(root), ", "))}
		}
		return nil, nil, nil, &Refusal{Reason: fmt.Sprintf("%s is not governed by Satelle 1.x: its .satelle/satelle.toml is absent or a Satelle 2 one, so there is nothing to migrate", root)}
	}
	if _, err := git(root, "rev-parse", "--show-toplevel"); err != nil {
		return nil, nil, nil, fmt.Errorf("%s is not a Git checkout: %w", root, err)
	}
	p := &RepoPlan{Root: root, Name: filepath.Base(root), Branch: "satelle-2-migration-" + r.now().Format("20060102T150405Z")}
	p.Main, p.Base = defaultBranch(root)
	if data, err := showAt(root, p.Base, ".satelle/satelle.toml"); err != nil || !IsLegacySettings(data) {
		return nil, nil, nil, &Refusal{Reason: fmt.Sprintf("%s at %s (%s) has no Satelle 1.x .satelle/satelle.toml: it was migrated there already, or the 1.x substrate is not committed", root, p.Main, p.Base)}
	}
	var settings v1Settings
	_ = readTOML(filepath.Join(root, ".satelle", "satelle.toml"), &settings)
	p.Origin = settings.Repo.Origin
	if out, err := git(root, "remote", "get-url", "origin"); err == nil && p.Origin == "" {
		p.Origin = out
	}
	var repos, local v1Repos
	_ = readTOML(filepath.Join(root, ".satelle", "repos.toml"), &repos)
	_ = readTOML(filepath.Join(root, ".satelle", "repos.local.toml"), &local)
	targets := slices.Sorted(maps.Keys(repos.Repos))
	self := Member{Name: "self", Origin: p.Origin, Main: p.Main, Commands: map[string]string{"validate": "satelle validate --rev HEAD", "land": "sh {scripts}/land.sh"}}
	if len(targets) == 0 {
		self.code, self.Workflow, self.Checkout = true, "delivery", root
	} else {
		self.Workflow = "substrate"
	}
	p.Members = append(p.Members, self)
	for _, name := range targets {
		t := repos.Repos[name]
		m := Member{Name: name, Origin: t.Origin, Main: cmpOr(t.Base, "main"), Workflow: "delivery", code: true}
		if l, ok := local.Repos[name]; ok && l.Path != "" {
			m.Checkout = l.Path
		} else if sibling := filepath.Join(filepath.Dir(root), name); isDir(filepath.Join(sibling, ".git")) || isFile(filepath.Join(sibling, ".git")) {
			m.Checkout = sibling
		}
		if m.Checkout != "" && !isDir(m.Checkout) {
			p.Unconverted = append(p.Unconverted, Unconverted{"member " + name, fmt.Sprintf("its checkout %s is not on this host, so no commands are suggested for it and its own 1.x files are not removed", m.Checkout)})
			m.Checkout = ""
		} else if m.Checkout == "" {
			p.Unconverted = append(p.Unconverted, Unconverted{"member " + name, "no checkout on this host (repos.local.toml names none), so no commands are suggested for it and its own 1.x files are not removed"})
		}
		p.Members = append(p.Members, m)
	}
	return p, &settings, targets, nil
}

func (r Repo) OwnProcess() (*RepoPlan, error) {
	p, _, _, err := r.begin()
	if err != nil {
		return nil, err
	}
	r.removals(p)
	r.assess(p)
	return p, nil
}

func (r Repo) Plan() (*RepoPlan, error) {
	p, settings, targets, err := r.begin()
	if err != nil {
		return nil, err
	}
	root := p.Root
	codeCommands := []string{"test"}
	vetEverywhere, codeMembers := true, 0
	for i := range p.Members {
		m := &p.Members[i]
		if !m.code {
			continue
		}
		if m.Commands == nil {
			m.Commands = map[string]string{}
		}
		if m.Checkout != "" {
			m.Suggest, m.Source = detectCommands(m.Checkout)
		}
		m.Commands["pr"] = "sh {scripts}/pr.sh"
		if _, ok := m.Commands["test"]; !ok {
			why := "the 1.x factory declared no test command for it, and none is inferred into satelle.toml"
			if s, ok := m.Suggest["test"]; ok {
				why += fmt.Sprintf(" (the plan suggests %q from its %s)", s, m.Source)
			}
			p.Unconverted = append(p.Unconverted, Unconverted{"members." + m.Name + ".commands.test", why + "; add it on the migration branch before merging (satelle validate --rev HEAD reports it)"})
		}
		codeMembers++
		if _, ok := m.Commands["vet"]; !ok {
			vetEverywhere = false
		}
	}
	if codeMembers > 0 && vetEverywhere {
		codeCommands = append(codeCommands, "vet")
	}
	if err := r.substrate(p, root, codeCommands, settings, targets); err != nil {
		return nil, err
	}
	r.removals(p)
	p.Stubbed = Stubbed(root)
	r.unconverted(p, root, settings)
	r.stories(p, root, targets)
	r.assess(p)
	return p, nil
}

func (r Repo) removals(p *RepoPlan) {
	root := p.Root
	p.Remove = trackedAt(root, p.Base, ".satelle")
	remove, edit := hookChanges(root, p.Base, HookFiles(root))
	p.Remove = append(p.Remove, remove...)
	p.Edit = edit
	for _, m := range p.Members[1:] {
		if m.Checkout == "" {
			continue
		}
		mainName, base := defaultBranch(m.Checkout)
		mc := MemberChange{Member: m.Name, Checkout: m.Checkout, Origin: m.Origin, Main: mainName, Base: base}
		mc.Remove = trackedAt(m.Checkout, base, ".satelle")
		rm, ed := hookChanges(m.Checkout, base, HookFiles(m.Checkout))
		mc.Remove = append(mc.Remove, rm...)
		mc.Edit = ed
		if len(mc.Remove) > 0 || len(mc.Edit) > 0 {
			p.MemberRepos = append(p.MemberRepos, mc)
		}
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

var makeTarget = regexp.MustCompile(`(?m)^([A-Za-z][A-Za-z0-9_-]*)\s*:`)

func detectCommands(dir string) (map[string]string, string) {
	switch {
	case isFile(filepath.Join(dir, "go.mod")):
		return map[string]string{"test": "go test -race -count=1 ./...", "vet": "go vet ./...", "build": "go build ./..."}, "go.mod"
	case isFile(filepath.Join(dir, "Cargo.toml")):
		return map[string]string{"test": "cargo test", "build": "cargo build"}, "Cargo.toml"
	case isFile(filepath.Join(dir, "package.json")):
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		data, _ := os.ReadFile(filepath.Join(dir, "package.json"))
		_ = json.Unmarshal(data, &pkg)
		out := map[string]string{}
		if _, ok := pkg.Scripts["test"]; ok {
			out["test"] = "npm test"
		}
		if _, ok := pkg.Scripts["lint"]; ok {
			out["vet"] = "npm run lint"
		}
		if _, ok := pkg.Scripts["build"]; ok {
			out["build"] = "npm run build"
		}
		return out, "package.json scripts"
	case isFile(filepath.Join(dir, "Makefile")):
		data, _ := os.ReadFile(filepath.Join(dir, "Makefile"))
		out := map[string]string{}
		for _, m := range makeTarget.FindAllStringSubmatch(string(data), -1) {
			switch m[1] {
			case "test", "build":
				out[m[1]] = "make " + m[1]
			case "vet", "lint":
				if _, ok := out["vet"]; !ok {
					out["vet"] = "make " + m[1]
				}
			}
		}
		return out, "Makefile targets"
	case isFile(filepath.Join(dir, "pyproject.toml")):
		return map[string]string{"test": "python -m pytest"}, "pyproject.toml"
	}
	return map[string]string{}, ""
}

func (r Repo) substrate(p *RepoPlan, root string, codeCommands []string, settings *v1Settings, targets []string) error {
	add := func(rel, why string, body []byte) {
		p.Write = append(p.Write, FileChange{Path: ".satelle/" + rel, Why: why, Body: body})
	}
	ignores := r.Ignores
	if ignores == "" {
		ignores = "/runtime/\n*.local.toml\n"
	}
	add(".gitignore", "machine state stays out of Git", []byte(ignores))
	add("satelle.toml", "the factory, its members and their commands", []byte(settingsTOML(p.Name, p.Members)))
	add("workflows/delivery.toml", "the delivery workflow (jidoka-delivery pack, runnable stations)", []byte(deliveryWorkflow(codeCommands)))
	for _, c := range packCopies {
		data, err := packFile(c.pack, c.file)
		if err != nil {
			return err
		}
		data = withoutComments(c.file, data)
		switch c.file {
		case "gates.toml":
			if !slices.Contains(codeCommands, "vet") {
				data = withoutGate(data, "vet")
			}
			data = append(bytes.TrimRight(data, "\n"), '\n')
			data = append(data, kaikakuGates...)
		case "agents.toml":
			data = append(bytes.TrimRight(data, "\n"), '\n')
			data = append(data, "constitution = [\"gemini\", \"grok\"]\n"...)
		}
		add(c.file, c.why, data)
	}
	var carried []principle
	carried = append(carried, readPrinciples(filepath.Join(root, ".satelle", "principles"), "")...)
	for _, t := range targets {
		carried = append(carried, readPrinciples(filepath.Join(root, ".satelle", "repos", t, "principles"), t+"-")...)
	}
	written := map[string]bool{}
	for _, w := range p.Write {
		written[w.Path] = true
	}
	var list []string
	for _, pr := range carried {
		path := "principles/" + pr.file
		if written[".satelle/"+path] {
			path = "principles/v1-" + pr.file
		}
		add(path, "principle carried from Satelle 1.x", pr.body)
		list = append(list, fmt.Sprintf("- %s (%s): %s", pr.title, path, cmpOr(pr.description, "carried from Satelle 1.x")))
	}
	about, summary := r.about(root)
	body := "## What this repository is\n\n" + about + "\n"
	if len(targets) > 0 {
		body += "\n## Members\n\n"
		for _, m := range p.Members[1:] {
			body += fmt.Sprintf("- %s: %s\n", m.Name, cmpOr(m.Origin, "no origin recorded in 1.x"))
		}
	}
	if len(list) > 0 {
		body += "\n## Principles\n\nCarried from Satelle 1.x; each is a file under .satelle/:\n\n" + strings.Join(list, "\n") + "\n"
	}
	add("constitution.md", fmt.Sprintf("the factory constitution, carried from the 1.x principles (%d)", len(carried)), constitution(p.Name, summary, body))
	for _, t := range targets {
		data, err := os.ReadFile(filepath.Join(root, ".satelle", "repos", t, "constitution.md"))
		if err != nil {
			p.Unconverted = append(p.Unconverted, Unconverted{"constitution of member " + t, "1.x has no .satelle/repos/" + t + "/constitution.md to carry; write .satelle/members/" + t + "/constitution.md by a process story"})
			continue
		}
		fm := splitFrontMatter(string(data))
		add("members/"+t+"/constitution.md", "member "+t+"'s constitution, carried from 1.x", constitution(t, fm.description, withoutFirstHeading(fm.body)))
	}
	return nil
}

func (r Repo) about(root string) (string, string) {
	for _, rel := range []string{".satelle/constitution.md", ".satelle/README.md", "README.md"} {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			continue
		}
		fm := splitFrontMatter(string(data))
		body := strings.TrimSpace(withoutFirstHeading(fm.body))
		if body == "" {
			continue
		}
		return body + "\n\n(Carried from " + rel + " of the Satelle 1.x substrate.)", fm.description
	}
	return filepath.Base(root) + " was governed by Satelle 1.x and is now a Satelle 2 factory.", ""
}

var unconvertedReasons = map[string]string{
	"workflows":     "1.x workflows (states and typed transitions) have no Satelle 2 form; stories run on the delivery workflow (jidoka-delivery pack) and process changes on the substrate workflow (kaikaku pack)",
	"skills":        "1.x skills name 1.x commands and states; the packs' skills are written instead; carry any guidance a skill held into a Satelle 2 skill by a process story",
	"agents.toml":   "the 1.x agent bindings are replaced by the jidoka-delivery pack's pool (claude performs; gemini and grok review): check its launch commands",
	"queues":        "1.x queues and tasks have no Satelle 2 form; Satelle 2 lands approved stories through a release train workflow: add the release-train pack (satelle help release)",
	"auto-mode.md":  "Satelle 2 never edits user-level settings; satelle install --harness claude writes the harness rules",
	"session.md":    "1.x session guidance: Satelle 2 gives each session the constitutions and the station's skill",
	"doctor.toml":   "1.x doctor settings have no Satelle 2 counterpart",
	"init.toml":     "1.x init settings have no Satelle 2 counterpart",
	"volatile.toml": "1.x volatile settings have no Satelle 2 counterpart",
	"packs.toml":    "1.x pack records: Satelle 2 packs are copied substrate with no record file",
	"runs":          "1.x run records stay in the 1.x history",
	"checks":        "1.x check scripts: name them as member commands and check gates by a process story",
	"history":       "1.x story history is not migrated (satelle story export-1x, a later story)",
}

func (r Repo) unconverted(p *RepoPlan, root string, settings *v1Settings) {
	add := func(what, key string) {
		why, ok := unconvertedReasons[key]
		if !ok {
			why = "no Satelle 2 counterpart"
		}
		p.Unconverted = append(p.Unconverted, Unconverted{what, why})
	}
	carried := map[string]bool{"satelle.toml": true, "repos.toml": true, "repos.local.toml": true, "principles": true, "constitution.md": true, "README.md": true, "repos": true, "runtime": true, ".gitignore": true}
	entries, _ := os.ReadDir(filepath.Join(root, ".satelle"))
	for _, e := range entries {
		if carried[e.Name()] {
			continue
		}
		add(".satelle/"+e.Name(), e.Name())
	}
	parts, _ := os.ReadDir(filepath.Join(root, ".satelle", "repos"))
	for _, part := range parts {
		if !part.IsDir() {
			continue
		}
		sub, _ := os.ReadDir(filepath.Join(root, ".satelle", "repos", part.Name()))
		for _, e := range sub {
			if e.Name() == "constitution.md" || e.Name() == "principles" || e.Name() == "satelle.toml" {
				continue
			}
			add(".satelle/repos/"+part.Name()+"/"+e.Name(), e.Name())
		}
	}
	if len(settings.Dispatch) > 0 {
		p.Unconverted = append(p.Unconverted, Unconverted{"[dispatch] in .satelle/satelle.toml", "Satelle 2 runs member commands with the host environment; set what a command needs in the command itself"})
	}
	if len(settings.Hook.Inject) > 0 {
		p.Unconverted = append(p.Unconverted, Unconverted{"[hook] inject in .satelle/satelle.toml", "Satelle 2 gives every session the factory's and the member's constitutions; injected files are carried only where they are principles or constitutions"})
	}
}

type v1Story struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Criteria []string `json:"criteria"`
	Status   string   `json:"status"`
	Category string   `json:"category"`
	Workflow string   `json:"workflow"`
	Tags     []string `json:"tags"`
	Repo     string   `json:"repo"`
}

var labelShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._/-]*$`)

var idShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

func (r Repo) stories(p *RepoPlan, root string, targets []string) {
	if r.V1 == "" {
		p.Unconverted = append(p.Unconverted, Unconverted{"open 1.x stories", "no Satelle 1.x binary on this host or in a host migration archive to read them with (pass --v1-bin PATH)"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.V1, "story", "list", "--open", "--json")
	cmd.Dir = root
	cmd.Env = os.Environ()
	if r.V1Home != "" {
		cmd.Env = append(cmd.Env, "SATELLE_HOME="+r.V1Home)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var list []v1Story
	if err := cmd.Run(); err != nil {
		p.Unconverted = append(p.Unconverted, Unconverted{"open 1.x stories", fmt.Sprintf("%s story list --open --json failed: %v %s", r.V1, err, firstLine(stderr.String()))})
		return
	}
	if err := json.Unmarshal(stdout.Bytes(), &list); err != nil {
		p.Unconverted = append(p.Unconverted, Unconverted{"open 1.x stories", fmt.Sprintf("%s story list --open --json printed no story list: %v", r.V1, err)})
		return
	}
	for _, s := range list {
		if s.Kind != "" && s.Kind != "story" || !idShape.MatchString(s.ID) {
			continue
		}
		member := "self"
		for _, t := range targets {
			if s.Repo == t || strings.HasSuffix(strings.TrimSuffix(s.Repo, ".git"), "/"+t) {
				member = t
			}
		}
		p.Stories = append(p.Stories, FileChange{Path: ".satelle/stories/inbox/" + s.ID + ".md", Why: fmt.Sprintf("1.x story %s (%s): %s", s.ID, s.Status, cut(s.Title, 60)), Body: storyDraft(s, member)})
	}
}

var storyCategories = []string{"feature", "fix", "chore", "docs", "process"}

func storyDraft(s v1Story, member string) []byte {
	tags := []string{"v1:" + s.ID}
	if s.Status != "" && labelShape.MatchString("v1-status:"+s.Status) {
		tags = append(tags, "v1-status:"+s.Status)
	}
	category := s.Category
	switch {
	case slices.Contains(storyCategories, category):
	case category == "bug" || category == "defect":
		category = "fix"
	default:
		if category != "" && labelShape.MatchString("v1-category:"+category) {
			tags = append(tags, "v1-category:"+category)
		}
		category = "feature"
	}
	for _, t := range s.Tags {
		if labelShape.MatchString(t) && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	quoted := make([]string, len(tags))
	for i, t := range tags {
		quoted[i] = tomlQuote(t)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "+++\ntitle = %s\nmember = %s\ncategory = %s\ntags = [%s]\n+++\n", tomlQuote(strings.TrimSpace(s.Title)), tomlQuote(member), tomlQuote(category), strings.Join(quoted, ", "))
	fmt.Fprintf(&b, "## Description\n%s\n", cmpOr(strings.TrimSpace(s.Body), "Exported from Satelle 1.x story "+s.ID+", which had no description."))
	b.WriteString("\n## Acceptance criteria\n")
	if len(s.Criteria) == 0 {
		b.WriteString("1. Given the 1.x story " + s.ID + " had no criteria, when it is revised, then its criteria are written here.\n")
	}
	for i, c := range s.Criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, strings.Join(strings.Fields(c), " "))
	}
	return []byte(b.String())
}

func hookChanges(dir, base string, files []string) ([]string, []FileChange) {
	var remove []string
	var edit []FileChange
	match := func(s string) bool { return LegacyHook.MatchString(s) || strings.Contains(s, StubMarker) }
	for _, rel := range files {
		data, err := showAt(dir, base, rel)
		if err != nil {
			continue
		}
		if rel == piExtension {
			remove = append(remove, rel)
			continue
		}
		n, err := parseJSON(data)
		if err != nil || n.kind != jsonObject {
			remove = append(remove, rel)
			continue
		}
		pruned := n.prune(match)
		if len(pruned) == 0 {
			continue
		}
		if n.empty() || len(n.keys) == 1 && n.keys[0] == "version" {
			remove = append(remove, rel)
			continue
		}
		edit = append(edit, FileChange{Path: rel, Why: fmt.Sprintf("%d 1.x hook entries removed; every other setting kept", len(pruned)), Body: n.encode()})
	}
	return remove, edit
}

func (p *RepoPlan) Print(w io.Writer) {
	fmt.Fprintf(w, "Satelle 1.x repository %s becomes the Satelle 2 factory %s.\n", p.Root, p.Name)
	p.printLossSummary(w)
	fmt.Fprintf(w, "The change is written on branch %s from %s (%s) and offered as a pull request; nothing is written to %s.\n", p.Branch, p.Main, p.Base, p.Main)
	fmt.Fprintln(w, "members:")
	for _, m := range p.Members {
		line := fmt.Sprintf("  %s   %s   main %s", m.Name, cmpOr(m.Origin, "(no origin)"), m.Main)
		if m.Workflow != "" {
			line += "   default workflow " + m.Workflow
		}
		fmt.Fprintln(w, line)
		for _, k := range sortedKeys(m.Commands) {
			fmt.Fprintf(w, "    %s = %s\n", k, m.Commands[k])
		}
		for _, k := range sortedKeys(m.Suggest) {
			if _, declared := m.Commands[k]; !declared {
				fmt.Fprintf(w, "    # %s = %s   (suggested from %s; not written to satelle.toml: the 1.x factory did not declare it)\n", k, tomlQuote(m.Suggest[k]), m.Source)
			}
		}
	}
	fmt.Fprintln(w, "Satelle 2 substrate it writes:")
	for _, f := range p.Write {
		fmt.Fprintf(w, "  %s   %s\n", f.Path, f.Why)
	}
	if len(p.Stories) > 0 {
		fmt.Fprintln(w, "open 1.x stories, exported as Satelle 2 story drafts in the inbox:")
		for _, f := range p.Stories {
			fmt.Fprintf(w, "  %s   %s\n", f.Path, f.Why)
		}
	}
	fmt.Fprintln(w, "1.x files it removes:")
	for _, f := range p.Remove {
		fmt.Fprintf(w, "  %s\n", f)
	}
	for _, f := range p.Edit {
		fmt.Fprintf(w, "  %s: %s\n", f.Path, f.Why)
	}
	for _, mc := range p.MemberRepos {
		fmt.Fprintf(w, "member %s (%s): its own 1.x files, removed on branch %s from %s with a pull request of its own:\n", mc.Member, mc.Checkout, p.Branch, mc.Main)
		for _, f := range mc.Remove {
			fmt.Fprintf(w, "  %s\n", f)
		}
		for _, f := range mc.Edit {
			fmt.Fprintf(w, "  %s: %s\n", f.Path, f.Why)
		}
	}
	if len(p.Loss) > 0 {
		fmt.Fprintf(w, "%s (the factory's own 1.x process):\n", lossHeading)
		printLossFiles(w, p.Loss, p.lossMembers(), "", "  ")
	}
	if len(p.Unconverted) > 0 {
		fmt.Fprintln(w, "what it cannot convert:")
		for _, u := range p.Unconverted {
			fmt.Fprintf(w, "  %s: %s\n", u.What, u.Why)
		}
	}
}

func (p *RepoPlan) nextSteps() []string {
	var steps []string
	if len(p.Stubbed) > 0 {
		steps = append(steps, "git checkout -- "+strings.Join(p.Stubbed, " ")+"   (the hook stubs host migration wrote; the merged branch removes these hooks)")
	}
	steps = append(steps,
		"git pull   (on "+p.Main+", once the pull request is merged)",
		"satelle validate --rev HEAD",
		"satelle init --first-ledger   then the principal grants it prints",
		"satelle policy apply "+p.Main,
		"satelle factory setup --clone",
		"satelle factory doctor")
	if len(p.Stories) > 0 {
		steps = append(steps, "satelle story new FILE   for each draft under .satelle/stories/inbox/ you raise, after revising it")
	}
	return steps
}

func (r Repo) Apply(p *RepoPlan, w io.Writer) (*RepoResult, error) {
	if refusal := p.refusal(); refusal != nil {
		return nil, refusal
	}
	res := &RepoResult{Branch: p.Branch}
	var body strings.Builder
	p.Print(&body)
	body.WriteString("\nAfter merging, in the control checkout:\n")
	for _, s := range p.nextSteps() {
		body.WriteString("  " + s + "\n")
	}
	body.WriteString("\nWritten by satelle migrate repo.\n")
	writes := append(slices.Clone(p.Write), p.Stories...)
	writes = append(writes, p.Edit...)
	url, err := branchAndPR(p.Root, p.Origin, p.Main, p.Base, p.Branch, p.Remove, writes,
		"Move "+p.Name+" from Satelle 1.x to Satelle 2", body.String(), w)
	if url != "" {
		res.PRs = append(res.PRs, url)
	}
	if err != nil {
		return res, err
	}
	for _, mc := range p.MemberRepos {
		var mb strings.Builder
		fmt.Fprintf(&mb, "Removes member %s's own Satelle 1.x files; the factory %s governs it with Satelle 2 (%s).\n", mc.Member, p.Name, strings.Join(res.PRs, " "))
		var lost bytes.Buffer
		printLossFiles(&lost, p.Loss, p.lossMembers(), mc.Checkout, "  ")
		if lost.Len() > 0 {
			fmt.Fprintf(&mb, "\n%s (accepted with --accept-loss %s):\n%s", lossHeading, strings.Join(p.Accepted, ","), lost.String())
		}
		mb.WriteString("\nWritten by satelle migrate repo.\n")
		mbody := mb.String()
		url, err := branchAndPR(mc.Checkout, mc.Origin, mc.Main, mc.Base, p.Branch, mc.Remove, mc.Edit,
			"Remove the Satelle 1.x files of "+mc.Member, mbody, w)
		if url != "" {
			res.PRs = append(res.PRs, url)
		}
		if err != nil {
			return res, err
		}
	}
	fmt.Fprintln(w, "After merging, in the control checkout:")
	for _, s := range p.nextSteps() {
		fmt.Fprintln(w, "  "+s)
	}
	return res, nil
}

func branchAndPR(dir, origin, main, base, branch string, remove []string, writes []FileChange, title, body string, w io.Writer) (string, error) {
	tmp, err := os.MkdirTemp("", "satelle-migrate-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	wt := filepath.Join(tmp, "worktree")
	if _, err := git(dir, "worktree", "add", "-q", "-b", branch, wt, base); err != nil {
		return "", err
	}
	defer func() { _, _ = git(dir, "worktree", "remove", "--force", wt) }()
	if len(remove) > 0 {
		if _, err := git(wt, append([]string{"rm", "-r", "-q", "--ignore-unmatch", "--"}, remove...)...); err != nil {
			return "", err
		}
	}
	for _, f := range writes {
		path := filepath.Join(wt, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(f.Path, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(path, f.Body, mode); err != nil {
			return "", err
		}
		if _, err := git(wt, "add", "-f", "--", f.Path); err != nil {
			return "", err
		}
	}
	if _, err := git(wt, "commit", "-q", "-m", title); err != nil {
		return "", err
	}
	fmt.Fprintf(w, "%s: committed on branch %s\n", dir, branch)
	if _, err := git(wt, "push", "-q", "-u", "origin", branch); err != nil {
		return "", fmt.Errorf("the branch %s is committed in %s but was not pushed: %w; push it and open a pull request into %s by hand", branch, dir, err, main)
	}
	fmt.Fprintf(w, "%s: pushed %s\n", dir, branch)
	url, err := openPR(wt, origin, branch, main, title, body)
	if err != nil {
		return "", fmt.Errorf("the branch %s is pushed from %s, but no pull request was opened: %w; open one into %s by hand", branch, dir, err, main)
	}
	fmt.Fprintf(w, "%s: pull request %s\n", dir, url)
	return url, nil
}

func openPR(dir, origin, branch, main, title, body string) (string, error) {
	var cmd *exec.Cmd
	switch {
	case strings.Contains(origin, "github.com"):
		cmd = exec.Command("gh", "pr", "create", "--head", branch, "--base", main, "--title", title, "--body", body)
	case strings.Contains(origin, "dev.azure.com") || strings.Contains(origin, "visualstudio.com"):
		cmd = exec.Command("az", "repos", "pr", "create", "--source-branch", branch, "--target-branch", main, "--title", title, "--description", body, "--query", "pullRequestId", "--output", "tsv")
	default:
		return "", errors.New("origin " + cmpOr(origin, "(none)") + " is neither on GitHub (gh) nor on Azure DevOps (az)")
	}
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %v %s", strings.Join(cmd.Args[:3], " "), err, firstLine(stderr.String()))
	}
	return cmpOr(lastLine(string(out)), "opened"), nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
