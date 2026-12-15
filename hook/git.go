package hook

import (
	"os/exec"
	"strings"
)

// gitOut runs git in dir and returns trimmed stdout, or "" on any failure: a
// hook must never fail because git is missing or the directory is no repository.
func gitOut(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
