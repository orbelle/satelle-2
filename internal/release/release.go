// Package release holds what a published Satelle 2 release is made of: the
// platforms it ships, the asset names install.sh downloads, the stamps a
// release binary carries, and the version and tag checks the release
// workflow runs before it builds (docs/RUN.md, Install a release).
package release

import (
	"errors"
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

// Sums is the checksum file over every asset of a release.
const Sums = "SHA256SUMS"

// Installer is the install script asset (scripts/install.sh in the repository).
const Installer = "install.sh"

// BuildRelease is what a release binary's "satelle version" prints last; any
// other build (make build, go build) prints "dev".
const BuildRelease = "release"

// LDFlags are the linker flags that stamp a release binary with its version,
// commit and build kind (main.Version, main.Commit, main.Build).
func LDFlags(version, commit string) string {
	return fmt.Sprintf("-s -w -X main.Version=%s -X main.Commit=%s -X main.Build=%s", version, commit, BuildRelease)
}

var versionLine = regexp.MustCompile(`(?m)^satelle-hub\.version:[ \t]*(\S*)[ \t]*$`)
var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// Version reads the release version from the content of .version (its
// satelle-hub.version line). A release version is plain X.Y.Z: a suffix such
// as -dev marks a build that is not a release.
func Version(dotVersion []byte) (string, error) {
	m := versionLine.FindAllSubmatch(dotVersion, -1)
	if len(m) != 1 {
		return "", errors.New(".version must hold exactly one satelle-hub.version line")
	}
	v := string(m[0][1])
	if !semver.MatchString(v) {
		return "", fmt.Errorf("satelle-hub.version %q in .version is not a release version X.Y.Z: raise it to the next release (for example 2.2.0) before dispatching the release", v)
	}
	return v, nil
}

// Tag is the Git tag of version v.
func Tag(v string) string { return "v" + v }

// CheckTag fails when tag already exists in the Git repository at dir: a
// release never moves or reuses a tag, so the version must be raised.
func CheckTag(dir, tag string) error {
	cmd := exec.Command("git", "-C", dir, "tag", "--list", tag)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("listing tags: %w", err)
	}
	if strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("tag %s already exists: the version in .version must be raised before a release is published", tag)
	}
	return nil
}
