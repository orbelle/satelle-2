package main

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/orbelle/satelle/v2/internal/release"
)

// releaseOptions are the inputs of one release build.
type releaseOptions struct {
	Root string // repository root: .version, scripts/install.sh, scripts/upgrade-guard.sh, ./cmd/satelle and its Git history
	Out  string // output directory; created, and must not hold an earlier build
	Only string // GOOS/GOARCH to build alone (local checks); empty builds every platform
	Main string
}

func buildRelease(o releaseOptions) (string, error) {
	dot, err := os.ReadFile(filepath.Join(o.Root, ".version"))
	if err != nil {
		return "", err
	}
	line, err := release.ReadLine(dot)
	if err != nil {
		return "", err
	}
	stamp, err := release.Describe(o.Root, line, o.Main)
	if err != nil {
		return "", err
	}
	if !stamp.OnMain {
		return "", fmt.Errorf("commit %.12s is not a landing of main (not on the first-parent history of %s): only a commit of main is published", stamp.Commit, cmp.Or(stamp.Main, "main"))
	}
	version := stamp.Version
	tag := release.Tag(version)
	if err := release.CheckTag(o.Root, tag, stamp.Commit); err != nil {
		return "", err
	}
	platforms := release.Platforms
	if o.Only != "" {
		platforms = nil
		for _, p := range release.Platforms {
			if p.String() == o.Only {
				platforms = append(platforms, p)
			}
		}
		if platforms == nil {
			return "", fmt.Errorf("-only %s is not a release platform", o.Only)
		}
	}
	if entries, err := os.ReadDir(o.Out); err == nil && len(entries) > 0 {
		return "", fmt.Errorf("%s is not empty: remove the earlier build first", o.Out)
	}
	if err := os.MkdirAll(o.Out, 0o755); err != nil {
		return "", err
	}
	out, err := filepath.Abs(o.Out)
	if err != nil {
		return "", err
	}
	var names []string
	for _, p := range platforms {
		name := release.Asset(p)
		fmt.Fprintln(os.Stderr, "Building", name, version)
		path := filepath.Join(out, name)
		cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false",
			"-ldflags", release.LDFlags(version, stamp.Commit), "-o", path, "./cmd/satelle")
		cmd.Dir = o.Root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+p.OS, "GOARCH="+p.Arch)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("building %s: %w", name, err)
		}
		if err := verify(path, "satelle", p.OS, p.Arch); err != nil {
			return "", err
		}
		names = append(names, name)
	}
	guard := filepath.Join(o.Root, "scripts", release.GuardScript)
	for _, p := range platforms {
		name := release.GuardAsset(p)
		if err := copyFile(guard, filepath.Join(out, name), 0o755); err != nil {
			return "", err
		}
		names = append(names, name)
	}
	if err := copyFile(filepath.Join(o.Root, "scripts", release.Installer), filepath.Join(out, release.Installer), 0o755); err != nil {
		return "", err
	}
	names = append(names, release.Installer)
	var sums strings.Builder
	for _, name := range names {
		sum, err := fileSum(filepath.Join(out, name))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sums, "%s  %s\n", sum, name)
	}
	return tag, os.WriteFile(filepath.Join(out, release.Sums), []byte(sums.String()), 0o644)
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func copyFile(from, to string, mode os.FileMode) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, data, mode); err != nil {
		return err
	}
	return os.Chmod(to, mode)
}

func buildVersion(root, main string) string {
	dot, err := os.ReadFile(filepath.Join(root, ".version"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "dist -version:", err)
		return "0.0.0-dev"
	}
	line, err := release.ReadLine(dot)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dist -version:", err)
		return "0.0.0-dev"
	}
	stamp, err := release.Describe(root, line, main)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dist -version: %v; building as %d.%d.0-dev\n", err, line.Major, line.Minor)
		return fmt.Sprintf("%d.%d.0-dev", line.Major, line.Minor)
	}
	return stamp.Version
}
