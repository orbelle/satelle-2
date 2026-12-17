package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AC6: a driver binary named satelle-2 beside a 1.x satelle gives its
// sessions a PATH whose first satelle is the driver's binary.
func TestSessionPATH(t *testing.T) {
	control := t.TempDir()
	host := t.TempDir()
	if got := SessionPATH(control, filepath.Join(host, "satelle"), "/usr/bin"); got != host+string(os.PathListSeparator)+"/usr/bin" {
		t.Fatalf("a binary named satelle: %q", got)
	}
	bin := filepath.Join(host, "satelle-2")
	for range 2 { // idempotent
		got := SessionPATH(control, bin, host+string(os.PathListSeparator)+"/usr/bin")
		first, rest, _ := strings.Cut(got, string(os.PathListSeparator))
		if first != filepath.Join(control, ".satelle", "runtime", "bin") || rest != host+string(os.PathListSeparator)+"/usr/bin" {
			t.Fatalf("AC6: PATH %q", got)
		}
		if target, err := os.Readlink(filepath.Join(first, "satelle")); err != nil || target != bin {
			t.Fatalf("AC6: link %q %v", target, err)
		}
	}
	other := filepath.Join(host, "satelle-2.new")
	first, _, _ := strings.Cut(SessionPATH(control, other, ""), string(os.PathListSeparator))
	if target, _ := os.Readlink(filepath.Join(first, "satelle")); target != other {
		t.Fatalf("AC6: the link still names %q after the driver's binary changed", target)
	}
}

// AC6: UseSatelle puts the driver's satelle first on this process's PATH, so
// a command gate (gate.Command inherits PATH, drops SATELLE_BIN) runs it,
// and applying it twice, or once more for the session, adds nothing.
func TestUseSatelleAC6(t *testing.T) {
	control := t.TempDir()
	host := t.TempDir()
	bin := filepath.Join(host, "satelle-2")
	t.Setenv("PATH", host+string(os.PathListSeparator)+"/usr/bin")
	for range 2 {
		if err := UseSatelle(control, bin); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(control, ".satelle", "runtime", "bin")
	want := link + string(os.PathListSeparator) + host + string(os.PathListSeparator) + "/usr/bin"
	if got := os.Getenv("PATH"); got != want {
		t.Fatalf("AC6: PATH %q, want %q", got, want)
	}
	if got := SessionPATH(control, bin, os.Getenv("PATH")); got != want {
		t.Fatalf("AC6: the session PATH repeats the link directory: %q", got)
	}
}
