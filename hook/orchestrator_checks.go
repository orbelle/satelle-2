package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"
)

type Widening struct {
	Path, Key string
}

func (w Widening) String() string {
	return fmt.Sprintf("%s sets %s, which can widen what the orchestrator may do beyond its generated rules; Satelle edits no such file", w.Path, w.Key)
}

func WideningSettings(root, harness string) []Widening {
	switch harness {
	case "agy":
		return agyWidening(root)
	case "grok":
		return grokWidening(root)
	}
	return nil
}

func agyWidening(root string) []Widening {
	var out []Widening
	for d := root; ; {
		out = append(out, agyWorkspaceSettings(filepath.Join(d, ".antigravity", "settings.json"))...)
		if hooks := filepath.Join(d, ".agents", "hooks.json"); fileExists(hooks) {
			out = append(out, Widening{hooks, "hooks"})
		}
		parent := filepath.Dir(d)
		if parent == d {
			return out
		}
		d = parent
	}
}

func agyWorkspaceSettings(path string) []Widening {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Permissions struct {
			Allow []string `json:"allow"`
		} `json:"permissions"`
		ToolPermission json.RawMessage `json:"toolPermission"`
		AgentMode      json.RawMessage `json:"agentMode"`
		Hooks          json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return []Widening{{path, fmt.Sprintf("content agy may read but Satelle cannot decode (%v)", err)}}
	}
	var out []Widening
	if len(doc.Permissions.Allow) > 0 {
		out = append(out, Widening{path, "permissions.allow"})
	}
	for _, f := range []struct {
		key string
		raw json.RawMessage
	}{{"toolPermission", doc.ToolPermission}, {"agentMode", doc.AgentMode}, {"hooks", doc.Hooks}} {
		if len(f.raw) > 0 && string(f.raw) != "null" {
			out = append(out, Widening{path, f.key})
		}
	}
	return out
}

func grokWidening(root string) []Widening {
	var out []Widening
	path := filepath.Join(root, ".grok", "config.toml")
	if b, err := os.ReadFile(path); err == nil {
		var doc struct {
			Permission struct {
				Allow []string `toml:"allow"`
			} `toml:"permission"`
		}
		if err := toml.Unmarshal(b, &doc); err != nil {
			out = append(out, Widening{path, fmt.Sprintf("content grok may read but Satelle cannot decode (%v)", err)})
		} else if len(doc.Permission.Allow) > 0 {
			out = append(out, Widening{path, "[permission] allow"})
		}
	}
	local := filepath.Join(root, ".claude", "settings.local.json")
	if b, err := os.ReadFile(local); err == nil {
		var doc struct {
			Permissions struct {
				Allow []string `json:"allow"`
			} `json:"permissions"`
		}
		if json.Unmarshal(b, &doc) == nil && len(doc.Permissions.Allow) > 0 {
			out = append(out, Widening{local, "permissions.allow"})
		}
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

const GrokModeFile = "grok-mode.json"

func GrokModeRecordPath(root string) string {
	return filepath.Join(root, ".satelle", "runtime", "harness", GrokModeFile)
}

type GrokModeRecord struct {
	FlagWins []string `json:"flag_wins"`
}

func GrokFlagWins(root, version string) bool {
	b, err := os.ReadFile(GrokModeRecordPath(root))
	if err != nil {
		return false
	}
	var r GrokModeRecord
	return json.Unmarshal(b, &r) == nil && version != "" && slices.Contains(r.FlagWins, version)
}

func GrokUserConfig(home string) string {
	if dir := os.Getenv("GROK_HOME"); dir != "" {
		return filepath.Join(dir, "config.toml")
	}
	return filepath.Join(home, ".grok", "config.toml")
}

func GrokModeWarnings(root, home, version string) []string {
	path := GrokUserConfig(home)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		UI struct {
			PermissionMode string `toml:"permission_mode"`
			Yolo           bool   `toml:"yolo"`
		} `toml:"ui"`
	}
	if toml.Unmarshal(b, &doc) != nil {
		return nil
	}
	var keys []string
	if m := doc.UI.PermissionMode; m == "always-approve" || m == "bypassPermissions" {
		keys = append(keys, fmt.Sprintf("[ui] permission_mode = %q", m))
	}
	if doc.UI.Yolo {
		keys = append(keys, "[ui] yolo = true")
	}
	if len(keys) == 0 || GrokFlagWins(root, version) {
		return nil
	}
	shown := version
	if shown == "" {
		shown = "the installed grok"
	}
	var out []string
	for _, k := range keys {
		out = append(out, fmt.Sprintf("warning: %s sets %s, which may override the requested --permission-mode auto (grok's docs say always-approve takes precedence when both are requested); unverified for %s until satelle doctor --live records in %s that the flag wins; Satelle never edits %s", path, k, shown, GrokModeRecordPath(root), path))
	}
	return out
}
