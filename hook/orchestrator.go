package hook

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

const OrchestratorFile = kernel.ClaudeOrchestratorFile

const RoleEnv, OrchestratorRole, OrchestratorRevisionEnv = "SATELLE_ROLE", "orchestrator", "SATELLE_ORCHESTRATOR_REVISION"

func RuntimeHarnessDir(root, rev string) string {
	return filepath.Join(root, ".satelle", "runtime", "harness", rev)
}

func OrchestratorPath(root, rev string) string {
	return filepath.Join(RuntimeHarnessDir(root, rev), OrchestratorFile)
}

func OrchestratorAutoMode(p *policy.Policy, control string) AutoMode {
	return AutoMode{
		Environment: p.OrchestratorEnvironment(control),
		Allow:       p.OrchestratorAllow(),
		SoftDeny:    p.OrchestratorSoftDeny(),
		HardDeny:    kernel.NeverHardDeny(),
	}
}

func orchestratorBytes(p *policy.Policy, control string) ([]byte, error) {
	if d := p.OrchestratorDiagnostics().Errors(); len(d) > 0 {
		return nil, errors.Join(errors.New("orchestrator settings cannot be generated"), d)
	}
	host, err := hostSandbox(control)
	if err != nil {
		return nil, err
	}
	return marshal(map[string]any{
		"autoMode":    OrchestratorAutoMode(p, control),
		"hooks":       handlers(AppliedEvents),
		"permissions": map[string]any{"deny": toAny(slices.Concat(kernel.NeverPermissionsDeny(), host.readDeny()))},
		"sandbox":     host.block(),
	})
}

func OrchestratorSettings(root string, p *policy.Policy) (string, error) {
	b, err := orchestratorBytes(p, root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(RuntimeHarnessDir(root, p.Revision), 0o755); err != nil {
		return "", err
	}
	path := OrchestratorPath(root, p.Revision)
	return path, writeFile(path, b)
}

const (
	SettingsCurrent = "current"
	SettingsStale   = "stale"
	SettingsMissing = "missing"
)

func OrchestratorState(root string, p *policy.Policy) (string, string) {
	path := OrchestratorPath(root, p.Revision)
	data, err := os.ReadFile(path)
	if err != nil {
		return SettingsMissing, path
	}
	want, err := orchestratorBytes(p, root)
	if err != nil || !bytes.Equal(data, want) {
		return SettingsStale, path
	}
	return SettingsCurrent, path
}
