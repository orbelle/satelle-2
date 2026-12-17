package hook

import (
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/policy"
)

var committedReadDeny = []string{"Read(/.satelle/runtime/hub.token)", "Read(/.satelle/runtime/tokens/**)"}

func credentialReadDeny(paths []string) []string {
	var out []string
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		abs := "/" + filepath.ToSlash(p)
		out = append(out, "Read("+abs+")", "Read("+abs+"/**)")
	}
	return out
}

func hostCredentials(root string) ([]string, error) {
	b, err := LoadBoundary(root, filepath.Join(root, ".satelle", "runtime"))
	if err != nil {
		return nil, err
	}
	hub, err := policy.LoadHubSettings(root)
	if err != nil {
		return nil, err
	}
	deny := b.Credentials()
	if hub.TokenFile != "" {
		deny = append(deny, resolveExisting(rooted(b.Control, hub.TokenFile)))
	}
	return credentialReadDeny(deny), nil
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

type ManifestSandbox struct {
	Keys       []string `json:"keys,omitempty"`
	AllowWrite []string `json:"allowWrite,omitempty"`
	DenyRead   []string `json:"denyRead,omitempty"`
}

var writtenSandboxScalars = map[string]bool{"enabled": true, "allowUnsandboxedCommands": false}

func removeSandbox(cfg map[string]any, m *ManifestSandbox) {
	sb, ok := cfg["sandbox"].(map[string]any)
	if !ok || m == nil {
		return
	}
	for _, key := range m.Keys {
		if want, known := writtenSandboxScalars[key]; known && sb[key] == want {
			delete(sb, key)
		}
	}
	drop := func(parentKey, key string, values []string) {
		parent, ok := sb[parentKey].(map[string]any)
		if !ok {
			return
		}
		var keep []any
		for _, v := range array(parent[key]) {
			if s, _ := v.(string); !slices.Contains(values, s) {
				keep = append(keep, v)
			}
		}
		if len(keep) == 0 {
			delete(parent, key)
		} else {
			parent[key] = keep
		}
		if len(parent) == 0 {
			delete(sb, parentKey)
		}
	}
	drop("filesystem", "allowWrite", m.AllowWrite)
	drop("filesystem", "denyRead", m.DenyRead)
	if len(sb) == 0 {
		delete(cfg, "sandbox")
	}
}
