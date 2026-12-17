package hook

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
)

const PushEnv = "SATELLE_PUSH"

const PushByDriver = "driver"

func DriverPushes() bool { return os.Getenv(PushEnv) == PushByDriver }

func launchEnv() map[string]any { return map[string]any{PushEnv: PushByDriver} }

var sandboxPlaceholderNames = []string{".bash_profile", ".bashrc", ".gitconfig", ".gitmodules", ".idea", ".mcp.json",
	".profile", ".ripgreprc", ".vscode", ".zprofile", ".zshrc"}

var sandboxPlaceholderPaths = []string{".claude/settings.json", ".claude/settings.local.json"}

func SandboxPlaceholder(root, rel string) bool {
	rel = strings.TrimSuffix(filepath.ToSlash(rel), "/")
	fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return false
	}
	if fi.Mode()&(fs.ModeDevice|fs.ModeCharDevice) != 0 {
		return true
	}
	protected := slices.Contains(sandboxPlaceholderNames, path.Base(rel)) ||
		slices.ContainsFunc(sandboxPlaceholderPaths, func(p string) bool { return rel == p || strings.HasSuffix(rel, "/"+p) })
	if !protected {
		return false
	}
	switch {
	case fi.Mode().IsRegular():
		return fi.Size() == 0
	case fi.IsDir():
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(rel)))
		return err == nil && len(entries) == 0
	}
	return false
}

func BuildCaches(getenv func(string) string, commands []string) []string {
	var out []string
	add := func(p string) {
		if filepath.IsAbs(p) && !slices.Contains(out, filepath.Clean(p)) {
			out = append(out, filepath.Clean(p))
		}
	}
	caches := func(set map[string]string) {
		xdg, gocache := set["XDG_CACHE_HOME"], set["GOCACHE"]
		if gocache == "" {
			switch home := getenv("HOME"); {
			case xdg != "":
				gocache = filepath.Join(xdg, "go-build")
			case home != "":
				gocache = filepath.Join(home, ".cache", "go-build")
			}
		}
		add(gocache)
		add(xdg)
	}
	base := map[string]string{"XDG_CACHE_HOME": getenv("XDG_CACHE_HOME"), "GOCACHE": getenv("GOCACHE")}
	caches(base)
	for _, c := range commands {
		set := map[string]string{"XDG_CACHE_HOME": base["XDG_CACHE_HOME"], "GOCACHE": base["GOCACHE"]}
		words := strings.Fields(c)
		if len(words) > 0 && words[0] == "env" {
			words = words[1:]
		}
		assigned := false
		for _, w := range words {
			name, value, ok := strings.Cut(w, "=")
			if !ok || strings.HasPrefix(w, "-") || name == "" {
				break
			}
			if _, known := set[name]; known {
				set[name], assigned = strings.Trim(value, `"'`), true
			}
		}
		if assigned {
			caches(set)
		}
	}
	sort.Strings(out)
	return out
}

func memberCommands(p *policy.Policy) []string {
	if p == nil {
		return nil
	}
	var out []string
	for _, m := range p.Members {
		for _, c := range m.Commands {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

func withBuildCaches(r SandboxRules, p *policy.Policy) SandboxRules {
	for _, c := range sandboxPaths(BuildCaches(os.Getenv, memberCommands(p))) {
		if !slices.Contains(r.AllowWrite, c) {
			r.AllowWrite = append(r.AllowWrite, c)
		}
	}
	return r
}

func ensureBuildCaches(p *policy.Policy) {
	for _, c := range BuildCaches(os.Getenv, memberCommands(p)) {
		_ = os.MkdirAll(c, 0o755)
	}
}
