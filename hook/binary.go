package hook

import (
	stdctx "context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// VersionPrefix is what the version 2 binary's "satelle version" prints first.
// A Satelle 1.x binary prints "satelle 1.…"; the shim runs a binary only after
// it printed this (SPEC 9.3: a hook must never run the wrong product).
const VersionPrefix = "satelle 2."

// PinFile is the machine-local file naming the binary the shims run, inside
// the ignored runtime directory (never tracked, never shared between machines).
func PinFile(root string) string { return filepath.Join(root, ".satelle", "runtime", "hook-binary") }

// verifiedFile caches the path the shim last confirmed to be version 2, so the
// normal path costs no extra process.
func verifiedFile(root string) string {
	return filepath.Join(root, ".satelle", "runtime", "hook-binary-ok")
}

// Binary is the binary the installed shims will run.
type Binary struct {
	Path    string // resolved path, empty when none is found
	Source  string // "pinned", "SATELLE_BIN" or "PATH"
	Version string // first line of "satelle version", empty when it did not answer
	V2      bool
}

// ResolveBinary finds what the shims would run for the repository at root and
// asks it for its version (one process, at install time only).
func ResolveBinary(root string) Binary {
	b := Binary{Source: "PATH"}
	name := "satelle"
	if pin, err := os.ReadFile(PinFile(root)); err == nil && strings.TrimSpace(string(pin)) != "" {
		name, b.Source = strings.TrimSpace(string(pin)), "pinned"
	} else if env := os.Getenv("SATELLE_BIN"); env != "" {
		name, b.Source = env, "SATELLE_BIN"
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return b
	}
	b.Path = p
	b.Version, b.V2 = Version(p)
	return b
}

// Version runs "path version" and reports its first line and whether it is a
// version 2 binary.
func Version(path string) (string, bool) {
	ctx, cancel := stdctx.WithTimeout(stdctx.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, path, "version").Output()
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line, strings.HasPrefix(line, VersionPrefix)
}

// Pin records path (absolute, a version 2 binary) as the binary the shims run.
func Pin(root, path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("the binary path must be absolute")
	}
	line, ok := Version(path)
	if !ok {
		if line == "" {
			line = "no answer to version"
		}
		return fmt.Errorf("%s is not Satelle 2 (%s)", path, line)
	}
	if err := os.MkdirAll(filepath.Dir(PinFile(root)), 0o755); err != nil {
		return err
	}
	os.Remove(verifiedFile(root))
	return os.WriteFile(PinFile(root), []byte(path+"\n"), 0o644)
}
