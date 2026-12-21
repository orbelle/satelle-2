// Package release holds what a published Satelle 2 release is made of: the
// platforms it ships, the asset names install.sh downloads, the stamps a
// release binary carries, and the version and tag checks the release
// workflow runs before it builds (docs/RUN.md, Install a release).
package release

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Repository is the public GitHub repository releases are published to.
const Repository = "orbelle/satelle-2"

// Platform is one GOOS/GOARCH pair a release ships a binary for.
type Platform struct{ OS, Arch string }

func (p Platform) String() string { return p.OS + "/" + p.Arch }

// Platforms are the binaries every release ships. Windows is not among them:
// the driver does not build there.
var Platforms = []Platform{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}}

// Asset is the release asset name of the satelle binary for p, the name
// install.sh asks for: satelle-<os>-<arch>.
func Asset(p Platform) string { return "satelle-" + p.OS + "-" + p.Arch }

// Guard is the upgrade guard's name beside an installed satelle; GuardScript
// is its source in the repository's scripts directory.
const (
	Guard       = "satelle-upgrade-guard"
	GuardScript = "upgrade-guard.sh"
)

// GuardAsset is the release asset name of the upgrade guard for p:
// satelle-upgrade-guard-<os>-<arch>.
func GuardAsset(p Platform) string { return Guard + "-" + p.OS + "-" + p.Arch }

// Sums is the checksum file over every asset of a release.
const Sums = "SHA256SUMS"

// Installer is the install script asset (scripts/install.sh in the repository).
const Installer = "install.sh"

func Assets() []string {
	var names []string
	for _, p := range Platforms {
		names = append(names, Asset(p))
	}
	for _, p := range Platforms {
		names = append(names, GuardAsset(p))
	}
	return append(names, Installer, Sums)
}

// BuildRelease is what a release binary's "satelle version" prints last; any
// other build (make build, go build) prints "dev".
const BuildRelease = "release"

// LDFlags are the linker flags that stamp a release binary with its version,
// commit and build kind (main.Version, main.Commit, main.Build).
func LDFlags(version, commit string) string {
	return fmt.Sprintf("-s -w -X main.Version=%s -X main.Commit=%s -X main.Build=%s", version, commit, BuildRelease)
}

var versionLine = regexp.MustCompile(`(?m)^satelle-hub\.version:[ \t]*(\S*)[ \t]*$`)

func Tag(v string) string { return "v" + v }

func CheckTag(dir, tag, commit string) error {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "refs/tags/"+tag+"^{commit}")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	tagged := strings.TrimSpace(string(out))
	if err != nil || tagged == "" || tagged == commit {
		return nil
	}
	return fmt.Errorf("tag %s already exists on %.12s: version %s is already published from another commit, so %.12s cannot take it", tag, tagged, strings.TrimPrefix(tag, "v"), commit)
}
