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
			return project, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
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
		return fmt.Errorf("%s already exists; no changes made; use -server for a shared authority or -dir for an explicit local installation", existing)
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
	root, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	project, err := findProject(root)
	if err != nil {
		return "", "", err
	}
	if project == "" {
		return "", "", errors.New("no .satelle project found; use init, -dir or -server")
	}
	dir := filepath.Join(project, "runtime")
	if op != "diagnose" {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return "", "", fmt.Errorf("no local authority at %s; use -server or specify -dir explicitly", dir)
		}
		if err != nil {
			return "", "", err
		}
		if !info.IsDir() {
			return "", "", fmt.Errorf("%s must be a real directory", dir)
		}
	}
	return dir, filepath.Join(project, "factory.json"), nil
}
