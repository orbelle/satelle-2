package judge

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sh runs script with the launch's expanded arguments as $1...
func sh(script string, args ...string) []string {
	return append([]string{"/bin/sh", "-c", script, "sh"}, args...)
}

func TestHeadlessPassesASmallPromptInline(t *testing.T) {
	prompt := "Review this.\nLine two with 'quotes' and $dollars.\n"
	out, exit, err := Headless{}.Launch(t.Context(), Session{Dir: t.TempDir(), Prompt: prompt, PromptDir: t.TempDir(),
		Launch: sh(`printf %s "$1"`, "{prompt}")})
	if err != nil || exit != 0 || string(out) != prompt {
		t.Fatalf("inline prompt changed: %q %d %v", out, exit, err)
	}
}

func TestHeadlessPointsALargePromptAtAPrivateFile(t *testing.T) {
	dir := t.TempDir()
	prompt := strings.Repeat("diff line of a large change\n", (300<<10)/28+1)
	// The fake reviewer reads the file named on the pointer's file line and
	// prints its size, mode and digest, then the verdict.
	script := `f=$(printf '%s\n' "$1" | sed -n 's/^Prompt file: //p')
test -n "$f" || exit 3
test "${#1}" -lt 4096 || exit 4
printf '%s %s %s\n' "$(wc -c < "$f" | tr -d ' ')" "$(stat -c %a "$f")" "$(sha256sum < "$f" | cut -d' ' -f1)"
printf '%s\n' "$f"
echo APPROVED`
	out, exit, err := Headless{}.Launch(t.Context(), Session{Dir: t.TempDir(), Prompt: prompt, PromptDir: dir,
		Contract: verdictContract, Launch: sh(script, "{prompt}")})
	if err != nil || exit != 0 {
		t.Fatalf("launch failed: %s %d %v", out, exit, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	want := fmt.Sprintf("%d 600 %x", len(prompt), sha256.Sum256([]byte(prompt)))
	if len(lines) != 3 || lines[0] != want || lines[2] != "APPROVED" {
		t.Fatalf("got %q, want %q then the file and APPROVED", out, want)
	}
	if filepath.Dir(lines[1]) != dir || !filepath.IsAbs(lines[1]) {
		t.Fatalf("prompt file %s is not in %s", lines[1], dir)
	}
	if _, err := os.Stat(lines[1]); !os.IsNotExist(err) {
		t.Fatalf("prompt file left behind: %v", err)
	}
}

func TestHeadlessExpandsPromptFile(t *testing.T) {
	prompt := "small prompt\n"
	out, exit, err := Headless{}.Launch(t.Context(), Session{Dir: t.TempDir(), Prompt: prompt, PromptDir: t.TempDir(),
		Launch: sh(`stat -c %a "$1"; cat "$1"; cat`, "{prompt_file}")})
	// The prompt goes to the file only, not to stdin as well.
	if err != nil || exit != 0 || string(out) != "600\n"+prompt {
		t.Fatalf("prompt file: %q %d %v", out, exit, err)
	}
}

func TestPermanentLaunchFailures(t *testing.T) {
	long := exec.Command("/bin/true", strings.Repeat("x", 200<<10)).Run()
	missing := exec.Command("satelle-no-such-reviewer-binary").Run()
	absent := exec.Command(filepath.Join(t.TempDir(), "agy")).Run()
	failed := exec.Command("/bin/sh", "-c", "exit 1").Run()
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{long, true}, {fmt.Errorf("launcher hc: %w", long), true}, {missing, true}, {absent, true},
		{failed, false}, {errors.New("busy"), false}, {nil, false},
	} {
		if got := PermanentLaunch(tc.err); got != tc.want {
			t.Errorf("PermanentLaunch(%v) = %v", tc.err, got)
		}
	}
	if !strings.Contains(long.Error(), "argument list too long") {
		t.Fatalf("expected E2BIG, got %v", long)
	}
}
