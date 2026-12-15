package kernel

import (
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
