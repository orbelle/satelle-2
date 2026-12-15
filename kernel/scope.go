package kernel

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ScopePattern compiles a scope glob: ** crosses directories, * and ? do not,
// and a trailing / means everything beneath that directory.
func ScopePattern(glob string) *regexp.Regexp {
	if strings.HasSuffix(glob, "/") {
		glob += "**"
	}
	var re strings.Builder
	re.WriteString("(?s)^")
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case strings.HasPrefix(glob[i:], "**/"):
			re.WriteString("(.*/)?")
			i += 2
		case strings.HasPrefix(glob[i:], "**"):
			re.WriteString(".*")
			i++
		case c == '*':
			re.WriteString("[^/]*")
		case c == '?':
			re.WriteString("[^/]")
		default:
			_, n := utf8.DecodeRuneInString(glob[i:])
			re.WriteString(regexp.QuoteMeta(glob[i : i+n]))
			i += n - 1
		}
	}
	re.WriteString("$")
	return regexp.MustCompile(re.String())
}

// MatchScope matches a station scope glob against a slash-separated path
// relative to the work tree, with ScopePattern (the one scope matcher).
func MatchScope(glob, rel string) bool {
	return ScopePattern(glob).MatchString(path.Clean(rel))
}

// Outside reports why a station's scope does not allow writing rel ("" when
// it does): a scope.deny glob matches, or scope.write is declared and no glob
// of it matches. A station with no scope allows everything.
func (s Scope) Outside(station, rel string) string {
	for _, g := range s.Deny {
		if MatchScope(g, rel) {
			return fmt.Sprintf("Station %s denies writes to %s (scope.deny %s).", station, rel, g)
		}
	}
	if len(s.Write) == 0 {
		return ""
	}
	for _, g := range s.Write {
		if MatchScope(g, rel) {
			return ""
		}
	}
	return fmt.Sprintf("Station %s allows writes only to %s; %s is outside it.", station, strings.Join(s.Write, ", "), rel)
}
