package kernel

import (
	"strings"
	"testing"
)

// Moved from package hook with the matcher (stage 4: the hook, satelle
// commit and the tripwire share it).
func TestMatchScope(t *testing.T) {
	for _, tc := range []struct {
		glob, path string
		want       bool
	}{
		{"**", "a/b/c", true}, {"src/**", "src/a/b.go", true}, {"src/**", "src", false}, {"*.md", "a.md", true}, {"*.md", "d/a.md", false},
		{"**/*.md", "d/e/a.md", true}, {"**/*.md", "a.md", true}, {".satelle/**", ".satelle/runtime/state.json", true},
		{"docs/", "docs/x/y", true}, {"a?c", "abc", true}, {"a?c", "a/c", false}, {"a.b", "aXb", false},
	} {
		if got := MatchScope(tc.glob, tc.path); got != tc.want {
			t.Errorf("MatchScope(%q, %q) = %v", tc.glob, tc.path, got)
		}
	}
}

func TestScopeOutside(t *testing.T) {
	s := Scope{Write: []string{"src/**", "*.md"}, Deny: []string{"src/secret/**"}}
	for path, want := range map[string]string{"src/a.go": "", "README.md": "", "src/secret/k": "denies", "docs/a.md": "only", "main.go": "only"} {
		got := s.Outside("code", path)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("%s: %q", path, got)
		}
	}
	if got := (Scope{}).Outside("code", "anything"); got != "" {
		t.Errorf("no scope allows everything: %q", got)
	}
}
