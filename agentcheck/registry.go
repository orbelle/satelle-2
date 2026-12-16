// Package agentcheck is satelle doctor --agents (SPEC 3.4 Level 1, 8.2,
// 22.3): it checks that every agent agents.toml declares can run as
// configured on this host. It resolves each agent's program, reads its
// version and identity, expands its launch template as the driver or the
// judge runner would and, with a Live launcher, judges a live launch. It
// never calls a model itself, and it never installs, downloads or updates
// anything: for a missing program it names the vendor's install route.
//
// The package holds no process-group or shell code, so it builds on every
// platform (docs/PLATFORMS.md); the live launches are the driver's and the
// judge runner's own, supplied by the caller.
package agentcheck

import (
	"path/filepath"
	"regexp"
	"slices"
)

// Harness is one entry of the harness registry: the program the vendor
// installs, how it identifies itself, the vendor's documented install route
// and its sign-in command.
type Harness struct {
	Name, Program string
	// IdentityFlag is the flag whose first output line Identity matches:
	// --version, or --help where the version is a bare number (agy, pi).
	IdentityFlag string
	Identity     *regexp.Regexp
	// Install is the vendor's documented install route; doctor names it
	// and never runs it.
	Install string
	// SignIn is the harness's sign-in command.
	SignIn string
	// Hooks says this build runs the harness's hooks, so a live performer
	// probe's session is recorded by its hook (runtime/probes/NONCE.json).
	Hooks bool
}

// Registry is every harness Satelle knows. Install routes are the vendors'
// own documented installers (checked 2026-12-17).
var Registry = []Harness{
	{Name: "claude", Program: "claude", IdentityFlag: "--version", Identity: regexp.MustCompile(`\(Claude Code\)`),
		Install: "curl -fsSL https://claude.ai/install.sh | bash (https://docs.anthropic.com/en/docs/claude-code/setup)",
		SignIn:  "claude auth login", Hooks: true},
	{Name: "agy", Program: "agy", IdentityFlag: "--help", Identity: regexp.MustCompile(`^Usage of agy:`),
		Install: "curl -fsSL https://antigravity.google/cli/install.sh | bash (https://antigravity.google/docs/cli/install)",
		SignIn:  "agy login"},
	{Name: "grok", Program: "grok", IdentityFlag: "--version", Identity: regexp.MustCompile(`^grok \d`),
		Install: "curl -fsSL https://x.ai/cli/install.sh | bash (https://docs.x.ai/build/overview)",
		SignIn:  "grok login"},
	{Name: "pi", Program: "pi", IdentityFlag: "--help", Identity: regexp.MustCompile(`^pi - AI coding assistant`),
		Install: "npm install -g @mariozechner/pi-coding-agent",
		SignIn:  "pi auth login PROVIDER"},
	{Name: "cursor", Program: "cursor-agent", IdentityFlag: "--help", Identity: regexp.MustCompile(`(?i)cursor`),
		Install: "curl https://cursor.com/install -fsS | bash (https://cursor.com/cli)",
		SignIn:  "cursor-agent login"},
}

// Lookup returns the registered harness named name.
func Lookup(name string) (Harness, bool) {
	i := slices.IndexFunc(Registry, func(h Harness) bool { return h.Name == name })
	if i < 0 {
		return Harness{}, false
	}
	return Registry[i], true
}

// ProbeRecord is what a harness's hook writes when it runs in a live
// performer probe (SATELLE_PROBE set): the session it saw. It binds no
// lease and records nothing else.
type ProbeRecord struct {
	Nonce, Harness, Session, Event, Cwd, At string
}

// ProbeEnv names the probe's nonce in a probe session's environment.
const ProbeEnv = "SATELLE_PROBE"

// ProbePath is where the hook records probe nonce under runtime.
func ProbePath(runtime, nonce string) string {
	return filepath.Join(runtime, "probes", nonce+".json")
}

// ValidNonce reports whether nonce is safe as a file name.
func ValidNonce(nonce string) bool { return safeNonce.MatchString(nonce) }

var safeNonce = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
