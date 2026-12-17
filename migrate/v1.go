package migrate

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

var LegacyHook = regexp.MustCompile(`\bsatelle hook [a-z][a-z-]* --harness\b`)

const StubMarker = "Satelle 1.x hook stub"

const StubMessage = StubMarker + ": Satelle 1.x is gone from this host and this repository awaits migration; run: satelle migrate repo --plan"

const StubCommand = `sh -c 'echo "` + StubMessage + `" >&2; exit 0'`

const piExtension = ".pi/extensions/satelle.ts"

const piOwned = "satelle-owned: pi extension"

const piStub = "// " + StubMessage + "\nexport default function () {\n\tconsole.error(" + `"` + StubMessage + `"` + ");\n}\n"

var legacyKeys = []string{"workflows", "hook", "board", "repo"}

func IsLegacySettings(data []byte) bool {
	var top map[string]any
	if toml.Unmarshal(data, &top) != nil {
		return false
	}
	if _, named := top["name"]; named {
		return false
	}
	return slices.ContainsFunc(legacyKeys, func(k string) bool { _, ok := top[k]; return ok })
}

func IsLegacyRepo(root string) bool {
	data, err := os.ReadFile(filepath.Join(root, ".satelle", "satelle.toml"))
	return err == nil && IsLegacySettings(data)
}

func HookFiles(root string) []string {
	var out []string
	consider := func(rel string) {
		path := filepath.Join(root, rel)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		text := string(data)
		if LegacyHook.MatchString(text) || strings.Contains(text, StubMarker) || filepath.ToSlash(rel) == piExtension && strings.Contains(text, piOwned) {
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
	consider(filepath.FromSlash(piExtension))
	return out
}

func Stubbed(root string) []string {
	var out []string
	for _, rel := range HookFiles(root) {
		if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))); err == nil && strings.Contains(string(data), StubMarker) {
			out = append(out, rel)
		}
	}
	return out
}

func Awaiting(root string) bool {
	return IsLegacyRepo(root) || len(HookFiles(root)) > 0
}

func v1Version(path string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return "", false
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line, strings.HasPrefix(line, "satelle 1.")
}

type v1Settings struct {
	Repo struct {
		Origin string `toml:"origin"`
	} `toml:"repo"`
	Hook struct {
		Inject []string `toml:"inject"`
	} `toml:"hook"`
	Workflows map[string]any `toml:"workflows"`
	Dispatch  map[string]any `toml:"dispatch"`
}

type v1Repos struct {
	Repos map[string]struct {
		Origin string `toml:"origin"`
		Base   string `toml:"base"`
		Path   string `toml:"path"`
	} `toml:"repos"`
}

func readTOML(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return toml.Unmarshal(data, out)
}
