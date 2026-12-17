package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/pelletier/go-toml/v2"
)

// constitutionFile reports whether name, relative to .satelle/, is a
// constitution file: constitution.md or members/<member>/constitution.md.
func constitutionFile(name string) bool {
	_, ok := kernel.ConstitutionMember(name)
	return ok
}

// policyFile is every file a policy revision carries: the TOML declarations
// and the constitution files.
func policyFile(name string) bool { return processFile(name) || constitutionFile(name) }

// underConstitution reports a path below a constitution file's name, which
// makes that name a directory, and returns the constitution's name.
func underConstitution(name string) (string, bool) {
	for i := 0; i < len(name); i++ {
		if name[i] == '/' && constitutionFile(name[:i]) {
			return name[:i], true
		}
	}
	return "", false
}

// notRegular refuses a constitution that is a symlink or a directory: its
// text would come from outside the reviewed file.
func notRegular(name, what string) kernel.Diagnostic {
	return kernel.Diagnostic{
		Severity: kernel.SeverityError, File: ".satelle/" + name, Location: "file",
		Message:     "constitution is " + what + ", not a regular file",
		Consequence: "the policy cannot be loaded, since a constitution must be the reviewed file's own text",
		Suggestion:  "replace it with a regular Markdown file, or remove it",
	}
}

// constitutionFront is the TOML front matter a constitution may carry.
type constitutionFront struct {
	Title   string `toml:"title"`
	Summary string `toml:"summary"`
}

// ParseConstitution reads a constitution file: optional TOML front matter
// between +++ lines (title and summary, no other key), then Markdown.
// Without front matter, or without a title in it, the first heading is the
// title. A front matter error is kept in Invalid for Diagnose to report, so
// one bad file does not hide the policy's other diagnostics.
func ParseConstitution(name string, data []byte) kernel.Constitution {
	member, _ := kernel.ConstitutionMember(name)
	sum := sha256.Sum256(data)
	c := kernel.Constitution{File: ".satelle/" + name, Member: member, Size: len(data), Digest: hex.EncodeToString(sum[:])}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	whole := text
	if rest, ok := strings.CutPrefix(text, "+++\n"); ok {
		front, body, found := strings.Cut(rest, "\n+++\n")
		if !found {
			if front, found = strings.CutSuffix(rest, "\n+++"); !found {
				c.Invalid = "front matter has no closing +++ line"
				return c
			}
		}
		var f constitutionFront
		if err := toml.NewDecoder(strings.NewReader(front)).DisallowUnknownFields().Decode(&f); err != nil {
			var strict *toml.StrictMissingError
			if errors.As(err, &strict) {
				c.Invalid = "front matter has unknown keys (known: title, summary): " + strings.TrimSpace(strict.String())
			} else {
				c.Invalid = fmt.Sprintf("front matter: %v", err)
			}
			return c
		}
		c.Title, c.Summary, text = strings.TrimSpace(f.Title), strings.TrimSpace(f.Summary), body
	}
	// Text's first line in the file: after the front matter and any blank
	// lines, so constitution-overlap can name the file's own line numbers.
	lead := len(whole) - len(strings.TrimLeftFunc(text, unicode.IsSpace))
	c.Line = 1 + strings.Count(whole[:lead], "\n")
	c.Text = strings.TrimSpace(text)
	if c.Title == "" {
		c.Title = firstHeading(c.Text)
	}
	return c
}

// firstHeading is the text of the first ATX heading (# Title) in markdown,
// outside fenced code, or "".
func firstHeading(markdown string) string {
	fenced := false
	for line := range strings.SplitSeq(markdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		heading := strings.TrimLeft(trimmed, "#")
		if level := len(trimmed) - len(heading); level <= 6 && (heading == "" || heading[0] == ' ' || heading[0] == '\t') {
			return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(heading), "#"))
		}
	}
	return ""
}

// Format renders constitutions for a reader: each under a heading naming its
// file, with its title and summary, factory's first.
func Format(cs []kernel.Constitution) string {
	var b bytes.Buffer
	for i, c := range cs {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "## %s\n\n", c.File)
		if c.Title != "" {
			fmt.Fprintf(&b, "Title: %s\n", c.Title)
		}
		if c.Summary != "" {
			fmt.Fprintf(&b, "Summary: %s\n", c.Summary)
		}
		if c.Title != "" || c.Summary != "" {
			b.WriteString("\n")
		}
		if c.Text != "" {
			b.WriteString(c.Text)
			b.WriteString("\n")
		}
	}
	return b.String()
}
