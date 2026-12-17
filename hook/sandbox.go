package hook

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/policy"
)

type SandboxRules struct {
	AllowWrite     []string `json:"allowWrite,omitempty"`
	DenyRead       []string `json:"denyRead,omitempty"`
	AllowedDomains []string `json:"allowedDomains,omitempty"`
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

func CommittedSandbox(p *policy.Policy) SandboxRules {
	return SandboxRules{DenyRead: slices.Clone(committedDenyRead), AllowedDomains: originHosts(p, "")}
}

func HostSandbox(p *policy.Policy, b Boundary, hub policy.HubSettings) SandboxRules {
	deny := b.Credentials()
	if hub.TokenFile != "" {
		deny = append(deny, resolveExisting(rooted(b.Control, hub.TokenFile)))
	}
	return SandboxRules{AllowWrite: b.Roots(), DenyRead: deny, AllowedDomains: originHosts(p, hub.Hub)}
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
	if len(r.AllowedDomains) > 0 {
		sb["network"] = map[string]any{"allowedDomains": toAny(r.AllowedDomains)}
	}
	return sb
}

func (r SandboxRules) readDeny() []string {
	var out []string
	for _, p := range r.DenyRead {
		if filepath.IsAbs(p) {
			out = append(out, "Read(/"+filepath.ToSlash(p)+")", "Read(/"+filepath.ToSlash(p)+"/**)")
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

func originHosts(p *policy.Policy, hub string) []string {
	var out []string
	add := func(h string) {
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	if p != nil {
		for _, m := range p.Members {
			add(originHost(m.Origin))
		}
	}
	add(originHost(hub))
	slices.Sort(out)
	return out
}

func originHost(origin string) string {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return ""
	}
	if strings.Contains(origin, "://") {
		u, err := url.Parse(origin)
		if err != nil {
			return ""
		}
		return u.Hostname()
	}
	if at := strings.Index(origin, "@"); at >= 0 {
		origin = origin[at+1:]
	}
	host, _, ok := strings.Cut(origin, ":")
	if !ok || strings.ContainsAny(host, "/\\") {
		return ""
	}
	return host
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
	if len(want.AllowedDomains) > 0 {
		m.AllowedDomains = appendAll(object(sb, "network"), "allowedDomains", want.AllowedDomains)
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
	drop("network", "allowedDomains", m.AllowedDomains)
	if len(sb) == 0 {
		delete(cfg, "sandbox")
	}
}
