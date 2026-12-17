package kernel

import (
	"fmt"
	"strings"
	"unicode"
)

// OverlapMin is the shortest normalised bullet or sentence
// constitution-overlap compares: shorter ones ("Read the README first.")
// repeat by chance, not by copying.
const OverlapMin = 40

// constitutionLine is one bullet, paragraph or sentence of a constitution.
type constitutionLine struct {
	// Line is the file line it starts on.
	Line int
	// Text is as written, its lines joined by one space.
	Text string
	// Norm is Text lower-cased, with each run of whitespace and punctuation
	// collapsed to one space.
	Norm string
}

// ConstitutionOverlaps advises constitution-overlap for each bullet or
// sentence of a member's constitution that repeats one of the factory's (a
// session receives both, SPEC 22.2 decision 3), or one of another member's
// (a rule spanning members belongs in the factory's). Lines are compared
// after normalising; headings, fenced code and lines shorter than OverlapMin
// are not. Each line is reported once, on the member's file: against the
// factory's when it repeats it, else against the first other member's.
func (p Process) ConstitutionOverlaps() Diagnostics {
	factory := map[string]constitutionLine{}
	if c, ok := p.Constitutions[FactoryConstitution]; ok && c.Invalid == "" {
		for _, l := range constitutionLines(c) {
			if _, seen := factory[l.Norm]; !seen {
				factory[l.Norm] = l
			}
		}
	}
	type at struct {
		file string
		line constitutionLine
	}
	var files []string
	lines := map[string][]constitutionLine{}
	shared := map[string][]at{}
	for _, name := range names(p.Constitutions) {
		c := p.Constitutions[name]
		if _, declared := p.Members[c.Member]; c.Member == "" || c.Member == "self" || !declared || c.Invalid != "" {
			continue
		}
		files = append(files, c.File)
		first := map[string]bool{}
		for _, l := range constitutionLines(c) {
			lines[c.File] = append(lines[c.File], l)
			if _, inFactory := factory[l.Norm]; !inFactory && !first[l.Norm] {
				first[l.Norm] = true
				shared[l.Norm] = append(shared[l.Norm], at{c.File, l})
			}
		}
	}
	var out Diagnostics
	for _, file := range files {
		reported := map[int]bool{}
		for _, l := range lines[file] {
			if reported[l.Line] {
				continue
			}
			if f, ok := factory[l.Norm]; ok {
				reported[l.Line] = true
				out = append(out, warning(file, fmt.Sprintf("line %d", l.Line),
					fmt.Sprintf("constitution-overlap: repeats .satelle/%s line %d: %q", FactoryConstitution, f.Line, l.Text),
					"a session of this member receives the rule twice, which costs start-up bytes and lets the two copies drift",
					"remove it here: the factory's constitution already gives it to every session"))
				continue
			}
			for _, other := range shared[l.Norm] {
				if other.file == file {
					continue
				}
				reported[l.Line] = true
				out = append(out, warning(file, fmt.Sprintf("line %d", l.Line),
					fmt.Sprintf("constitution-overlap: repeats %s line %d: %q; the line belongs in the factory's constitution", other.file, other.line.Line, l.Text),
					"a rule that spans members is kept in each member's constitution, so the copies can drift",
					"move it into .satelle/"+FactoryConstitution+" and remove it from each member's constitution"))
				break
			}
		}
	}
	return out
}

// constitutionLines splits c's Markdown into its bullets and paragraphs,
// and each of those into its sentences, keeping the ones at least
// OverlapMin long once normalised. Headings (ATX and setext) and fenced code
// are left out; front matter is not in Text.
func constitutionLines(c Constitution) []constitutionLine {
	var out []constitutionLine
	var block []string
	var starts []int
	flush := func() {
		if len(block) != 0 {
			out = append(out, blockLines(block, starts)...)
		}
		block, starts = nil, nil
	}
	fenced := false
	for i, raw := range strings.Split(c.Text, "\n") {
		t := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush()
			fenced = !fenced
			continue
		case fenced:
			continue
		case t == "" || atxHeading(t):
			flush()
			continue
		case underline(t):
			// A setext heading's underline makes the block above a heading;
			// --- after a blank line is a rule. Neither is a rule of text.
			block, starts = nil, nil
			continue
		}
		if item, ok := bulletItem(t); ok {
			flush()
			t = item
		}
		block = append(block, t)
		starts = append(starts, max(c.Line, 1)+i)
	}
	flush()
	return out
}

// blockLines is a bullet or paragraph whose lines start on file lines
// starts: the whole block, then each of its sentences when it has several.
func blockLines(block []string, starts []int) []constitutionLine {
	text := strings.Join(block, " ")
	lineAt := func(offset int) int {
		n, pos := starts[0], 0
		for i, l := range block {
			if offset < pos {
				break
			}
			n, pos = starts[i], pos+len(l)+1
		}
		return n
	}
	var out []constitutionLine
	add := func(offset int, s string) {
		s = strings.TrimSpace(s)
		if norm := normalise(s); len(norm) >= OverlapMin {
			out = append(out, constitutionLine{Line: lineAt(offset + strings.Index(text[offset:], s)), Text: s, Norm: norm})
		}
	}
	add(0, text)
	var sentences [][2]int
	begin := 0
	for i := 0; i < len(text); i++ {
		if strings.IndexByte(".!?", text[i]) >= 0 && (i+1 == len(text) || text[i+1] == ' ') {
			sentences = append(sentences, [2]int{begin, i + 1})
			begin = i + 1
		}
	}
	if begin < len(text) {
		sentences = append(sentences, [2]int{begin, len(text)})
	}
	if len(sentences) > 1 {
		for _, s := range sentences {
			add(s[0], text[s[0]:s[1]])
		}
	}
	return out
}

// normalise lower-cases s and collapses each run of whitespace and
// punctuation to one space, trimmed.
func normalise(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if gap && b.Len() != 0 {
				b.WriteByte(' ')
			}
			gap = false
			b.WriteRune(r)
		} else {
			gap = true
		}
	}
	return b.String()
}

// atxHeading reports a line that is an ATX heading (# to ######).
func atxHeading(t string) bool {
	rest := strings.TrimLeft(t, "#")
	level := len(t) - len(rest)
	return level >= 1 && level <= 6 && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}

// underline reports a line of only = or only - (a setext heading's
// underline or a thematic break).
func underline(t string) bool {
	return t != "" && (strings.Trim(t, "=") == "" || strings.Trim(t, "- ") == "" && strings.Count(t, "-") >= 2)
}

// bulletItem strips a list marker (-, *, + or 1. / 1)) from a line.
func bulletItem(t string) (string, bool) {
	for _, m := range []string{"- ", "* ", "+ "} {
		if rest, ok := strings.CutPrefix(t, m); ok {
			return strings.TrimSpace(rest), true
		}
	}
	digits := len(t) - len(strings.TrimLeft(t, "0123456789"))
	if digits > 0 && digits <= 9 && len(t) > digits+1 && (t[digits] == '.' || t[digits] == ')') && (t[digits+1] == ' ' || t[digits+1] == '\t') {
		return strings.TrimSpace(t[digits+1:]), true
	}
	return t, false
}
