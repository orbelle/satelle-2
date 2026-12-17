package kernel

import (
	"strings"
	"testing"
)

// overlapProcess is a policy declaring members a and b with the given
// constitution texts, keyed by path relative to .satelle/; each text starts
// on line 1.
func overlapProcess(files map[string]string) Process {
	p := Process{Repository: Repository{Members: map[string]Member{"self": {}, "a": {}, "b": {}}}, Constitutions: map[string]Constitution{}}
	for name, text := range files {
		member, _ := ConstitutionMember(name)
		p.Constitutions[name] = Constitution{File: ".satelle/" + name, Member: member, Text: text, Line: 1, Size: len(text)}
	}
	return p
}

const rule = "Every change lands through a reviewed pull request, never a direct push."

// AC1: a member's bullet or sentence that equals one of the factory's after
// lower-casing and collapsing whitespace and punctuation is advised as
// constitution-overlap, naming both files, both lines and the text.
func TestConstitutionOverlapWithTheFactory(t *testing.T) {
	p := overlapProcess(map[string]string{
		"constitution.md":           "# Factory\n\nIntro.\n\n- " + rule + "\n",
		"members/a/constitution.md": "# A\n\nA is the press.\nIt prints.\n\n* every  change LANDS through a reviewed\n  pull-request; never a direct push\n",
	})
	ds := p.ConstitutionOverlaps()
	if len(ds) != 1 {
		t.Fatalf("want one overlap, got %v", ds)
	}
	d := ds[0]
	if d.Severity != SeverityWarning || d.Code() != "constitution-overlap" || d.File != ".satelle/members/a/constitution.md" || d.Location != "line 6" {
		t.Fatalf("overlap: %+v", d)
	}
	for _, want := range []string{".satelle/constitution.md line 5", "every  change LANDS through a reviewed pull-request; never a direct push", "remove it here"} {
		if !strings.Contains(d.String(), want) {
			t.Fatalf("missing %q in %s", want, d)
		}
	}
	// A sentence inside a paragraph repeats too, reported on its own line.
	p = overlapProcess(map[string]string{
		"constitution.md":           rule + "\n",
		"members/a/constitution.md": "A is the press, the repository that prints.\n" + rule + " It prints.\n",
	})
	ds = p.ConstitutionOverlaps()
	if len(ds) != 1 || ds[0].Location != "line 2" || !strings.Contains(ds[0].Message, "line 1") {
		t.Fatalf("sentence: %v", ds)
	}
	// It is an advisory of Diagnose, with a key satelle advisory accept takes.
	if !strings.Contains(p.diagnoseConstitutions().Error(), "constitution-overlap") || ds[0].Key() != "constitution-overlap@.satelle/members/a/constitution.md:line 2" {
		t.Fatalf("diagnose: %v", p.diagnoseConstitutions())
	}
}

// AC2: two members holding the same normalised line are each advised that
// it belongs in the factory's constitution.
func TestConstitutionOverlapBetweenMembers(t *testing.T) {
	p := overlapProcess(map[string]string{
		"constitution.md":           "# Factory\n",
		"members/a/constitution.md": "# A\n\n- " + rule + "\n",
		"members/b/constitution.md": "# B\n\nB is the bindery.\n\n1. " + strings.ToUpper(rule) + "\n",
	})
	ds := p.ConstitutionOverlaps()
	if len(ds) != 2 {
		t.Fatalf("want an overlap on each member, got %v", ds)
	}
	for i, want := range []struct{ file, loc, other string }{
		{".satelle/members/a/constitution.md", "line 3", ".satelle/members/b/constitution.md line 5"},
		{".satelle/members/b/constitution.md", "line 5", ".satelle/members/a/constitution.md line 3"},
	} {
		d := ds[i]
		if d.File != want.file || d.Location != want.loc || !strings.Contains(d.Message, want.other) || !strings.Contains(d.Message, "belongs in the factory's constitution") {
			t.Fatalf("overlap %d: %s", i, d)
		}
	}
	// A line both members repeat from the factory is reported against the
	// factory's only.
	p.Constitutions["constitution.md"] = Constitution{File: ".satelle/constitution.md", Text: rule, Line: 1}
	for _, d := range p.ConstitutionOverlaps() {
		if !strings.Contains(d.Message, ".satelle/constitution.md line 1") {
			t.Fatalf("want the factory named: %s", d)
		}
	}
}

// AC3: no repeated line, or a factory with one constitution only, draws no
// constitution-overlap.
func TestNoConstitutionOverlap(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"distinct": {
			"constitution.md":           "# Factory\n\n- " + rule + "\n",
			"members/a/constitution.md": "# A\n\n- A is the press, the repository that prints the pages.\n",
			"members/b/constitution.md": "# B\n\n- B is the bindery, the repository that binds the pages.\n",
		},
		"factory only": {"constitution.md": "# Factory\n\n- " + rule + "\n- " + rule + "\n"},
		// Undeclared members and self are errors of their own, never delivered.
		"undelivered": {
			"constitution.md":              rule,
			"members/self/constitution.md": rule,
			"members/z/constitution.md":    rule,
		},
	} {
		if ds := overlapProcess(files).ConstitutionOverlaps(); len(ds) != 0 {
			t.Fatalf("%s: %v", name, ds)
		}
	}
}

// AC4: lines shorter than 40 characters once normalised, headings (ATX and
// setext), and front matter are not reported when they repeat.
func TestConstitutionOverlapIgnoresShortLinesAndHeadings(t *testing.T) {
	short := "Read the README.md first, always!" // 30 characters normalised
	if n := len(normalise(short)); n >= OverlapMin {
		t.Fatalf("short line is %d characters", n)
	}
	heading := "The rules every repository of the factory keeps"
	for name, text := range map[string]string{
		"short":          "- " + short + "\n",
		"atx heading":    "## " + heading + "\n",
		"setext heading": heading + "\n===\n\n" + heading + "\n---\n",
		"fenced code":    "```\n" + rule + "\n```\n",
	} {
		p := overlapProcess(map[string]string{"constitution.md": text, "members/a/constitution.md": text, "members/b/constitution.md": text})
		if ds := p.ConstitutionOverlaps(); len(ds) != 0 {
			t.Fatalf("%s: %v", name, ds)
		}
	}
	// Front matter is not in Text, so it cannot repeat: see the policy test
	// for a parsed file whose front matter matches.
}

func TestNormalise(t *testing.T) {
	if got := normalise("  Every-change, LANDS:\tthrough **review**.  "); got != "every change lands through review" {
		t.Fatalf("normalise: %q", got)
	}
}
