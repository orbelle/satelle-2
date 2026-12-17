package hook

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
)

type SandboxRules struct {
	AllowWrite []string `json:"allowWrite,omitempty"`
	DenyRead   []string `json:"denyRead,omitempty"`
}

type ManifestSandbox struct {
	Keys []string `json:"keys,omitempty"`
	SandboxRules
}

var sandboxScalars = []struct {
	key   string
	value bool
}{{"enabled", true}, {"allowUnsandboxedCommands", false}}

var committedDenyRead = []string{"./.satelle/runtime/hub.token", "./.satelle/runtime/tokens"}

var committedReadDeny = []string{"Read(/.satelle/runtime/hub.token)", "Read(/.satelle/runtime/tokens/**)"}

func CommittedSandbox() SandboxRules {
	return SandboxRules{DenyRead: slices.Clone(committedDenyRead)}
}

func HostSandbox(b Boundary, hub policy.HubSettings) SandboxRules {
	deny := b.Credentials()
	if hub.TokenFile != "" {
		deny = append(deny, resolveExisting(rooted(b.Control, hub.TokenFile)))
	}
	return SandboxRules{AllowWrite: sandboxPaths(b.Roots()), DenyRead: sandboxPaths(deny)}
}

func sandboxPaths(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = p
		if filepath.IsAbs(p) {
			out[i] = "/" + filepath.ToSlash(p)
		}
	}
	return out
}

func (r SandboxRules) block() map[string]any {
	sb := map[string]any{}
	for _, s := range sandboxScalars {
		sb[s.key] = s.value
	}
	fs := map[string]any{}
	if len(r.AllowWrite) > 0 {
		fs["allowWrite"] = toAny(r.AllowWrite)
	}
	if len(r.DenyRead) > 0 {
		fs["denyRead"] = toAny(r.DenyRead)
	}
	if len(fs) > 0 {
		sb["filesystem"] = fs
	}
	return sb
}

func (r SandboxRules) readDeny() []string {
	var out []string
	for _, p := range r.DenyRead {
		if strings.HasPrefix(p, "//") {
			out = append(out, "Read("+p+")", "Read("+p+"/**)")
		}
	}
	return out
}

func toAny(s []string) []any {
	out := make([]any, len(s))
	for i, v := range s {
		out[i] = v
	}
	return out
}

func mergeSandbox(cfg map[string]any, want SandboxRules, name string) (*ManifestSandbox, []string, error) {
	sb := object(cfg, "sandbox")
	m := &ManifestSandbox{}
	var skipped []string
	for _, s := range sandboxScalars {
		switch v, ok := sb[s.key]; {
		case !ok:
			sb[s.key] = s.value
			m.Keys = append(m.Keys, s.key)
		case v == s.value:
			skipped = append(skipped, "sandbox."+s.key)
		default:
			return nil, nil, fmt.Errorf("%s already sets sandbox.%s to %v, which Satelle did not write; containment needs %v: remove it or run satelle uninstall first", name, s.key, v, s.value)
		}
	}
	appendAll := func(parent map[string]any, key string, values []string) []string {
		var added []string
		for _, v := range values {
			if slices.Contains(strs(parent[key]), v) {
				skipped = append(skipped, "sandbox "+key+" "+v)
				continue
			}
			parent[key] = append(array(parent[key]), v)
			added = append(added, v)
		}
		return added
	}
	if len(want.AllowWrite)+len(want.DenyRead) > 0 {
		fs := object(sb, "filesystem")
		m.AllowWrite = appendAll(fs, "allowWrite", want.AllowWrite)
		m.DenyRead = appendAll(fs, "denyRead", want.DenyRead)
	}
	return m, skipped, nil
}

func removeSandbox(cfg map[string]any, m *ManifestSandbox) {
	sb, ok := cfg["sandbox"].(map[string]any)
	if !ok || m == nil {
		return
	}
	for _, s := range sandboxScalars {
		if slices.Contains(m.Keys, s.key) && sb[s.key] == s.value {
			delete(sb, s.key)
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
