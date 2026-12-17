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

	"github.com/orbelle/satelle/v2/kernel"
)

type Harness = kernel.Harness

var Registry = kernel.Harnesses

func Lookup(name string) (Harness, bool) { return kernel.LookupHarness(name) }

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
