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
