package kernel

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Shape is an item kind's declared shape (.satelle/kinds/<kind>.toml): the
// Markdown sections its file carries, which of them holds the numbered
// acceptance criteria, and the tags and categories it may use. It is
// substrate: the kernel compiles in no section name. A section becomes the
// field SectionField(Heading). The fields builtin, with shape = true, checks
// an item against its kind's shape (Checks).
type Shape struct {
	Description string
	Sections    []Section
	// Criteria is the heading of the section whose list items are the
	// acceptance criteria, addressed AC1, AC2, ... in the ledger.
	Criteria string
	// Criterion is a regular expression each criterion must match.
	Criterion string
	// Categories and Tags list the allowed values; empty allows any.
	Categories      []string
	Tags            []string
	RequireCategory bool `toml:"require_category"`
}

// Section is one Markdown section (## Heading) of an item file.
type Section struct {
	Heading  string
	Required bool
	// Matches is a regular expression the section's text must match.
	Matches string
	// Template is the fill-in text satelle story template prints.
	Template string
}

// ReservedFields are the item fields that are not sections: a section whose
// field would take one of these names is refused.
var ReservedFields = []string{"title", "body", "origin", "tags", "category"}

var (
	sectionSlug    = regexp.MustCompile(`[^a-z0-9]+`)
	labelShape     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._/-]*$`)
	criterionShape = regexp.MustCompile(`^AC[1-9][0-9]*$`)
	kindName       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	// A list item opens a criterion: "1." or "1)" (numbered), "-" or "*".
	listItem = regexp.MustCompile(`^\s{0,3}(?:[0-9]+[.)]|[-*])(?:\s+(.*))?$`)
)

// SectionField is the field a "## Heading" section becomes: the heading in
// lower case with each run of other characters replaced by one hyphen, so
// "## Acceptance criteria" is acceptance-criteria and "## Intent" is intent.
func SectionField(heading string) string {
	return strings.Trim(sectionSlug.ReplaceAllString(strings.ToLower(heading), "-"), "-")
}

// ValidLabel reports whether s may be a tag or a category: a plain name that
// may carry a key, such as priority:high or surface/cli.
func ValidLabel(s string) bool { return labelShape.MatchString(s) }

// CriterionID is the ledger address of the n-th criterion (1-based): AC1.
func CriterionID(n int) string { return "AC" + strconv.Itoa(n) }

// IsCriterionID reports whether id has the form AC<n>.
func IsCriterionID(id string) bool { return criterionShape.MatchString(id) }

// ParseCriteria splits a criteria section into its criteria, in order: each
// list item ("1.", "1)", "-" or "*") opens one, even with no text, and the
// lines up to the next item continue it. Text before the first item is not
// a criterion.
func ParseCriteria(text string) []string {
	var out []string
	open := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if m := listItem.FindStringSubmatch(line); m != nil {
			out = append(out, strings.TrimSpace(m[1]))
			open = true
			continue
		}
		if t := strings.TrimSpace(line); open && t != "" {
			out[len(out)-1] = strings.TrimSpace(out[len(out)-1] + " " + t)
		}
	}
	return out
}

// Checks are the field predicates the shape puts on an item whose field
// values are fields (with tags newline-separated and each criterion under its
// ID, AC1 ...): required sections present, sections and criteria matching
// their expressions, a category and tags from the allowed lists. An optional
// section, category or tag list that is absent is not checked.
func (k Shape) Checks(fields map[string]string) []Check {
	var out []Check
	has := func(f string) bool { return strings.TrimSpace(fields[f]) != "" }
	for _, s := range k.Sections {
		f := SectionField(s.Heading)
		if s.Required {
			out = append(out, Check{Field: f, Op: "present"})
		}
		if s.Matches != "" && (s.Required || has(f)) {
			out = append(out, Check{Field: f, Op: "matches", Value: s.Matches})
		}
	}
	if k.RequireCategory {
		out = append(out, Check{Field: "category", Op: "present"})
	}
	if len(k.Categories) > 0 && has("category") {
		out = append(out, Check{Field: "category", Op: "in", Value: strings.Join(k.Categories, ",")})
	}
	if len(k.Tags) > 0 && has("tags") {
		out = append(out, Check{Field: "tags", Op: "in", Value: strings.Join(k.Tags, ",")})
	}
	if k.Criteria != "" && (has(SectionField(k.Criteria)) || k.required(k.Criteria)) {
		// Every address the item has is checked, a blank one too: each must
		// have text, and the criterion expression applies to each.
		out = append(out, Check{Field: CriterionID(1), Op: "present"})
		for n := 1; ; n++ {
			id := CriterionID(n)
			if _, ok := fields[id]; !ok {
				break
			}
			if n > 1 {
				out = append(out, Check{Field: id, Op: "present"})
			}
			if k.Criterion != "" {
				out = append(out, Check{Field: id, Op: "matches", Value: k.Criterion})
			}
		}
	}
	return out
}

func (k Shape) required(heading string) bool {
	for _, s := range k.Sections {
		if SectionField(s.Heading) == SectionField(heading) {
			return s.Required
		}
	}
	return false
}

// diagnoseShapeGates refuses a station gate that checks its item kind's
// shape when the workflow's kind declares none: it would check nothing.
func (p Process) diagnoseShapeGates(file string, f Flow) Diagnostics {
	var out Diagnostics
	for _, name := range names(f.Stations) {
		for _, g := range f.Stations[name].Gates {
			if !p.Gates[g].Shape {
				continue
			}
			if _, ok := p.Shapes[f.Kind]; !ok {
				out = append(out, diagnostic(file, "stations."+name+".gates", fmt.Sprintf("gate %q checks the shape of kind %q, which no .satelle/kinds/%s.toml declares", g, f.Kind, f.Kind), "the shape part of the gate checks nothing", "declare the kind's shape in .satelle/kinds/"+f.Kind+".toml or drop shape = true"))
			}
		}
	}
	return out
}

// diagnoseShapes checks every kinds/<kind>.toml declaration.
func (p Process) diagnoseShapes() Diagnostics {
	var out Diagnostics
	for _, kind := range names(p.Shapes) {
		file, k := ".satelle/kinds/"+kind+".toml", p.Shapes[kind]
		if !kindName.MatchString(kind) {
			out = append(out, diagnostic(file, "file", fmt.Sprintf("kind %q is not a plain lowercase name", kind), "no item kind can carry this shape", "name the file after the kind, such as kinds/story.toml"))
		}
		seen := map[string]bool{}
		for i, s := range k.Sections {
			loc, f := fmt.Sprintf("sections[%d]", i), SectionField(s.Heading)
			switch {
			case f == "":
				out = append(out, diagnostic(file, loc+".heading", "section has no heading", "no ## heading of an item file maps to it", "set heading to the section's ## heading, such as \"Description\""))
			case slices.Contains(ReservedFields, f) || IsCriterionID(strings.ToUpper(f)):
				out = append(out, diagnostic(file, loc+".heading", fmt.Sprintf("section %q would be field %q, which is reserved", s.Heading, f), "the section would shadow an item field", "choose another heading (reserved: "+strings.Join(ReservedFields, ", ")+", AC<n>)"))
			case seen[f]:
				out = append(out, diagnostic(file, loc+".heading", fmt.Sprintf("section %q is declared twice (field %q)", s.Heading, f), "the shape is ambiguous", "declare each section once"))
			}
			seen[f] = true
			if s.Matches != "" {
				if _, err := regexp.Compile(s.Matches); err != nil {
					out = append(out, diagnostic(file, loc+".matches", fmt.Sprintf("invalid regular expression: %v", err), "the section cannot be checked", "use a valid Go regular expression"))
				}
			}
		}
		if k.Criteria != "" && !seen[SectionField(k.Criteria)] {
			out = append(out, diagnostic(file, "criteria", fmt.Sprintf("criteria names section %q, which is not declared", k.Criteria), "no criteria can be numbered", "name one of the declared section headings"))
		}
		if k.Criterion != "" {
			if k.Criteria == "" {
				out = append(out, diagnostic(file, "criterion", "criterion is set but criteria names no section", "the criterion expression would never be checked", "set criteria to the section holding the acceptance criteria"))
			}
			if _, err := regexp.Compile(k.Criterion); err != nil {
				out = append(out, diagnostic(file, "criterion", fmt.Sprintf("invalid regular expression: %v", err), "criteria cannot be checked", "use a valid Go regular expression"))
			}
		}
		for key, list := range map[string][]string{"categories": k.Categories, "tags": k.Tags} {
			seen := map[string]bool{}
			for i, v := range list {
				switch {
				case !ValidLabel(v):
					out = append(out, diagnostic(file, fmt.Sprintf("%s[%d]", key, i), fmt.Sprintf("%q is not a plain name", v), "items could not carry it", "use letters, digits and . _ - : /, starting with a letter or digit"))
				case seen[v]:
					out = append(out, diagnostic(file, fmt.Sprintf("%s[%d]", key, i), fmt.Sprintf("%q is listed twice", v), "the list is ambiguous", "list each value once"))
				}
				seen[v] = true
			}
		}
	}
	return out
}
