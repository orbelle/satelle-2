package hook

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/worktree"
)

const (
	OrchestratorPrincipal = "orchestrator"
	PrincipalEnv          = "SATELLE_PRINCIPAL"
	TokenFileEnv          = "SATELLE_TOKEN_FILE"
	LocalSettingsFile     = ".claude/settings.local.json"
)

var orchestratorEnvKeys = []string{RoleEnv, OrchestratorRevisionEnv, SettingsEnv, PrincipalEnv, TokenFileEnv, "SATELLE_ITEM", "SATELLE_EPOCH"}

func OrchestratorTokenFile(root string) string {
	return filepath.Join(root, ".satelle", "runtime", "credentials", OrchestratorPrincipal)
}

func joinedCheckout(root string) bool {
	hub, err := policy.LoadHubSettings(root)
	return err == nil && hub.Hub != ""
}

func OrchestratorTokenMissing(root string) (string, bool) {
	path := OrchestratorTokenFile(root)
	if !joinedCheckout(root) {
		return path, false
	}
	_, err := os.Stat(path)
	return path, err != nil
}

func OrchestratorSessionEnv(root string, p *policy.Policy, harness string) map[string]string {
	env := map[string]string{
		RoleEnv:                 OrchestratorRole,
		OrchestratorRevisionEnv: p.Revision,
		SettingsEnv:             OrchestratorPathFor(root, p.Revision, harness),
		PrincipalEnv:            OrchestratorPrincipal,
		"SATELLE_ITEM":          "",
		"SATELLE_EPOCH":         "",
	}
	if path, missing := OrchestratorTokenMissing(root); joinedCheckout(root) && !missing {
		env[TokenFileEnv] = path
	}
	return env
}

func OrchestratorEnviron(env map[string]string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = append(out, k+"="+env[k])
	}
	return out
}

func LocalSettingsPath(root string) string {
	return filepath.Join(root, filepath.FromSlash(LocalSettingsFile))
}

func OrchestratorLocalSettings(root string, p *policy.Policy) (string, error) {
	if _, _, ok := worktree.ReadPointer(root); ok {
		return "", nil
	}
	path := LocalSettingsPath(root)
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("refusing to write through the link %s", path)
	}
	cfg := map[string]any{}
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
		if err := json.Unmarshal(b, &cfg); err != nil {
			return "", fmt.Errorf("%s: %w; it is left as it is", path, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	credentials, err := hostCredentials(root)
	if err != nil {
		return "", err
	}
	cfg["autoMode"] = OrchestratorAutoMode(p, root)
	env, _ := cfg["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	for _, k := range orchestratorEnvKeys {
		delete(env, k)
	}
	for k, v := range OrchestratorSessionEnv(root, p, "claude") {
		env[k] = v
	}
	cfg["env"] = env
	perms, _ := cfg["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	perms["defaultMode"] = "auto"
	deny := strsAny(perms["deny"])
	for _, rule := range slices.Concat(kernel.NeverPermissionsDeny(), credentials) {
		if !slices.Contains(deny, rule) {
			deny = append(deny, rule)
		}
	}
	perms["deny"] = toAny(deny)
	cfg["permissions"] = perms
	b, err := marshal(cfg)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return path, writeFile(path, b)
}

func strsAny(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
