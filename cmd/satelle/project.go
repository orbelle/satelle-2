package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/pelletier/go-toml/v2"
)

const projectIgnores = `/runtime/
/runtime.local.bak/
/.runtime-restore/
/hooks/
/logs/
/deployed.version
*.local.toml
.env
.env.*
*.log
*.db
*.db-*
*.sqlite
*.sqlite-*
*.sqlite3
*.sqlite3-*
`

// Discovery never crosses into the parent of a Git checkout. A nested
// repository may be unrelated, even if a factory lives above it.
func findProject(start string) (string, error) {
	physical, err := filepath.EvalSymlinks(start)
	if err != nil {
		return "", err
	}
	for dir := physical; ; dir = filepath.Dir(dir) {
		project := filepath.Join(dir, ".satelle")
		info, err := os.Lstat(project)
		if err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("%s must be a real directory", project)
			}
			// An ancestor .satelle without a satelle.toml is not a Satelle 2
			// install (Satelle 1.x keeps a machine runtime directory like that
			// under the home folder): it is neither discovered nor a reason for
			// init to refuse. The start directory's own .satelle always counts.
			if _, serr := os.Stat(filepath.Join(project, "satelle.toml")); dir == physical || serr == nil {
				return project, nil
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return "", nil
}

// initProject is a blank install (SPEC 4.1): satelle.toml, the ignore rules
// and this machine's ledger, recording the person running init as owner.
// It writes no workflow, gate, skill, agent or request policy.
func initProject(root string) error {
	existing, err := findProject(root)
	if err != nil {
		return err
	}
	if existing != "" {
		return initBlocked(root, existing)
	}
	owner, err := localOwner()
	if err != nil {
		return err
	}
	name := filepath.Base(root)
	origin := gitOrigin(root)
	project := filepath.Join(root, ".satelle")
	if err := os.Mkdir(project, 0700); err != nil {
		return err
	}
	// Keep the ignore rules in the shared directory, before writing any state.
	if err := os.WriteFile(filepath.Join(project, ".gitignore"), []byte(projectIgnores), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte(blankSettings(name, origin)), 0644); err != nil {
		return err
	}
	f, err := factory.InitOwned(filepath.Join(project, "runtime"), name, owner)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	fmt.Printf("Initialised %s: no workflow yet, mode observe; Satelle records and refuses nothing.\n", project)
	fmt.Printf("  satelle.toml  name %q, member self%s\n", name, map[bool]string{true: " (no origin remote)", false: " " + origin}[origin == ""])
	fmt.Printf("  runtime/      ledger schema %d, hub %s, owner %s (person: %s)\n", s.Schema, s.HubID, owner.Name, strings.Join(factory.OwnerRoles, ", "))
	fmt.Println("Next: satelle story new FILE, satelle status --json")
	return nil
}

// initBlocked explains why init refused: what the existing .satelle/ holds
// and what to do about it. init never writes into an existing .satelle/.
func initBlocked(root, project string) error {
	if l := findLegacy(project, "init"); l != nil {
		return refused(l)
	}
	where := project
	if filepath.Dir(project) != root {
		where = project + " (above this directory)"
	}
	settings := false
	if _, err := os.Stat(filepath.Join(project, "satelle.toml")); err == nil {
		settings = true
	}
	state, stateErr := factory.ReadSnapshot(filepath.Join(project, "runtime"))
	if factory.IsNewerLedger(stateErr) {
		return stateErr
	}
	if settings && stateErr == nil && state.Schema == factory.Schema {
		return fmt.Errorf("%s is already initialised (ledger schema %d, hub %s); nothing to do: try satelle status --json or satelle help start", where, state.Schema, state.HubID)
	}
	// A clone of an existing factory carries satelle.toml but not runtime/
	// (ignored): it is a new host for that factory, never a new factory with
	// a second ledger (SPEC 4.1).
	if settings && errors.Is(stateErr, os.ErrNotExist) {
		if hubSettings, err := os.ReadFile(filepath.Join(project, "hub.local.toml")); err == nil && len(hubSettings) > 0 {
			return fmt.Errorf("%s belongs to an existing factory and this checkout has already joined its hub (.satelle/hub.local.toml), so init made no changes; check this host with satelle factory doctor", where)
		}
		if tracked(filepath.Dir(project), filepath.Join(project, "satelle.toml")) {
			return fmt.Errorf(`%s is an existing factory's control checkout on a new host (satelle.toml is tracked; there is no ledger here), so init made no changes: init creates a new factory with a new ledger and a new satelle.toml.
Set this host up instead:
  satelle factory setup   does every step from what the repository declares: it joins the hub satelle.toml names (after satelle login URL),
    or on the factory's first host creates the first ledger, grants the declared [principals], applies the policy at the control branch,
    clones the members, installs the harness rules and runs the doctor, one line per step
  Join a hub satelle.toml does not name: satelle login URL (or satelle hub join URL --token-file FILE), then satelle factory setup
  First ledger by hand: satelle init --first-ledger   creates it here from the tracked substrate, you as owner, and prints the next commands`, where)
		}
	}
	var held []string
	if entries, err := os.ReadDir(project); err == nil {
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			held = append(held, name)
		}
	}
	ledger := ""
	switch {
	case stateErr == nil:
		ledger = fmt.Sprintf(" runtime/ holds a schema %d ledger; it stays readable with satelle -dir %s status.", state.Schema, filepath.Join(project, "runtime"))
	case !errors.Is(stateErr, os.ErrNotExist):
		ledger = fmt.Sprintf(" runtime/'s ledger is unreadable: %v.", stateErr)
	}
	if !settings {
		ledger += " There is no satelle.toml, so this is not a schema 3 install."
	}
	return fmt.Errorf(`%s already exists, so init made no changes. It holds: %s.%s
init only creates a new .satelle/. To start a schema 3 install here:
  1. move the old directory aside: mv %s %s.old   (if it is tracked, also: git rm -r --cached %s)
  2. run satelle init
  3. copy back what you keep (stories, notes); process files are rewritten as policy (satelle help start)`,
		where, listNames(held, 5), ledger, project, project, project)
}

// listNames shows at most max names and a count of the rest, so a directory
// with hundreds of entries never floods a message.
func listNames(names []string, max int) string {
	if len(names) <= max {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more (%d entries)", strings.Join(names[:max], ", "), len(names)-max, len(names))
}

// blankSettings is satelle.toml after a blank init (appendix A.1).
func blankSettings(name, origin string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name = %s\nmode = \"observe\"\n\n[members.self]\n", tomlString(name))
	if origin != "" {
		fmt.Fprintf(&b, "origin = %s\n", tomlString(origin))
	} else {
		b.WriteString("# origin: no remote named origin at init; add origin = \"<URL>\"\n")
	}
	return b.String()
}

func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, "\\u%04X", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func gitOrigin(root string) string {
	out, err := exec.Command("git", "-C", root, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// localOwner names the person running this process after their OS user.
func localOwner() (factory.Owner, error) {
	full := ""
	if u, err := user.Current(); err == nil {
		full = u.Username
	}
	for _, env := range []string{"USER", "USERNAME"} {
		if full == "" {
			full = os.Getenv(env)
		}
	}
	if full == "" {
		return factory.Owner{}, errors.New("cannot tell which OS user is running init")
	}
	name := full[strings.LastIndexAny(full, "\\/")+1:] // DOMAIN\user on Windows
	return factory.Owner{Name: name, OSUser: full, Origin: localOrigin()}, nil
}

// localOrigin is what a local command records about where it ran. Hooks bind
// harness sessions later; until then a launcher may set SATELLE_SESSION.
func localOrigin() factory.Origin {
	host, _ := os.Hostname()
	return factory.Origin{Host: host, Session: os.Getenv("SATELLE_SESSION")}
}

// settings is the part of satelle.toml read before policy loading exists.
// Unknown keys are left for the policy package (stage 2) to judge.
type settings struct {
	Name    string `toml:"name"`
	Hub     string `toml:"hub"`
	Mode    string `toml:"mode"`
	Members map[string]struct {
		Origin string `toml:"origin"`
	} `toml:"members"`
	Stories struct {
		KeepFiles *bool `toml:"keep_files"`
	} `toml:"stories"`
}

func (s *settings) keepStoryFiles() bool {
	return s.Stories.KeepFiles == nil || *s.Stories.KeepFiles
}

// readSettings returns nil when the project has no satelle.toml.
func readSettings(project string) (*settings, error) {
	data, err := os.ReadFile(filepath.Join(project, "satelle.toml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s settings
	if err := toml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("satelle.toml: %w", err)
	}
	return &s, nil
}

func projectPaths(op string) (string, string, error) {
	dir, declaration, _, err := governedPaths(op)
	return dir, declaration, err
}

func governedPaths(op string) (string, string, governed, error) {
	start, err := factoryStart()
	if err != nil {
		return "", "", governed{}, err
	}
	g, err := resolveFactory(start)
	if err != nil {
		return "", "", governed{}, err
	}
	dir := filepath.Join(g.project, "runtime")
	if op != "diagnose" {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return "", "", governed{}, fmt.Errorf("no local authority at %s; use -server or specify -dir explicitly", dir)
		}
		if err != nil {
			return "", "", governed{}, err
		}
		if !info.IsDir() {
			return "", "", governed{}, fmt.Errorf("%s must be a real directory", dir)
		}
	}
	return dir, filepath.Join(g.project, "factory.json"), g, nil
}

// tracked reports whether Git tracks path in the repository at root.
func tracked(root, path string) bool {
	return exec.Command("git", "-C", root, "ls-files", "--error-unmatch", "--", path).Run() == nil
}
