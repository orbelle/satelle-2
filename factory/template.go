package factory

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

// Shape returns the applied shape of kind and the revision it came from;
// nil when no policy is applied or it declares none.
func (p *AppliedPolicy) Shape(kind string) (*kernel.Shape, string) {
	if p == nil {
		return nil, ""
	}
	if k, ok := p.Shapes[kind]; ok {
		return &k, p.Revision
	}
	return nil, p.Revision
}

func (p *AppliedPolicy) MemberServices(member string) []string {
	if p == nil {
		return nil
	}
	return p.Services[member]
}

// ShapeKinds lists the kinds the applied policy declares a shape for.
func (p *AppliedPolicy) ShapeKinds() []string {
	if p == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(p.Shapes))
}

// StoryTemplate is the fill-in file for an item of kind: its sections as the
// shape declares them, with each section's template text, and the front
// matter with comments naming what each part must hold. policy is the
// applied revision the shape came from. A nil shape gives the minimal story
// file the kernel reads with no shape declared.
func StoryTemplate(kind string, shape *kernel.Shape, policy string) []byte {
	return MemberStoryTemplate(kind, shape, policy, "self", nil)
}

func MemberStoryTemplate(kind string, shape *kernel.Shape, policy, member string, services []string) []byte {
	var b strings.Builder
	front := fmt.Sprintf("title = \"\"\nmember = %q\n", member)
	b.WriteString("+++\n")
	if shape == nil {
		// No substrate says what a story holds: only the generic front
		// matter, and no section or wording of any process.
		fmt.Fprintf(&b, "# A %s file. No applied policy declares a shape for kind %s (.satelle/kinds/%s.toml),\n", kind, kind, kind)
		b.WriteString("# so no sections are prescribed. Write the body in Markdown after the closing +++;\n")
		b.WriteString("# each ## heading you write becomes a field named after it. Then: satelle story new FILE\n")
		b.WriteString(front)
		if len(services) != 0 {
			fmt.Fprintf(&b, "tags = []        # %s\n", serviceTagNote(services))
		}
		b.WriteString("+++\n")
		return []byte(b.String())
	}
	fmt.Fprintf(&b, "# A %s as the applied policy %s declares it (.satelle/kinds/%s.toml).\n", kind, short(policy), kind)
	if d := strings.TrimSpace(shape.Description); d != "" {
		fmt.Fprintf(&b, "# %s\n", strings.ReplaceAll(d, "\n", "\n# "))
	}
	if kind == StoryKind {
		b.WriteString("# Fill in the title, the labels and every section, then raise it: satelle story new FILE\n")
	} else {
		fmt.Fprintf(&b, "# satelle story new raises stories only; this build has no intake for kind %s.\n", kind)
	}
	b.WriteString("# Each ## section becomes a field (its heading in lower case with hyphens).\n")
	for _, s := range shape.Sections {
		var notes []string
		if s.Required {
			notes = append(notes, "required")
		} else {
			notes = append(notes, "optional, delete it if unused")
		}
		if s.Matches != "" {
			notes = append(notes, "must match "+s.Matches)
		}
		if kernel.SectionField(s.Heading) == kernel.SectionField(shape.Criteria) {
			notes = append(notes, "one numbered item per criterion, addressed AC1, AC2, ... in the ledger")
			if shape.Criterion != "" {
				notes = append(notes, "each must match "+shape.Criterion)
			}
		}
		fmt.Fprintf(&b, "#   %s: %s\n", s.Heading, strings.Join(notes, "; "))
	}
	b.WriteString(front)
	category := "any plain name"
	if len(shape.Categories) > 0 {
		category = "one of: " + strings.Join(shape.Categories, ", ")
	}
	if shape.RequireCategory {
		category += " (required)"
	}
	fmt.Fprintf(&b, "category = \"\"   # %s\n", category)
	tags := "plain names, such as surface:cli"
	if len(shape.Tags) > 0 {
		tags = "any of: " + strings.Join(shape.Tags, ", ")
	}
	if len(services) != 0 {
		tags = serviceTagNote(services) + "; and " + tags
	}
	fmt.Fprintf(&b, "tags = []        # %s\n", tags)
	b.WriteString("+++\n")
	for i, s := range shape.Sections {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "## %s\n", s.Heading)
		if t := strings.TrimSpace(s.Template); t != "" {
			b.WriteString(t + "\n")
		}
	}
	return []byte(b.String())
}

func serviceTagNote(services []string) string {
	return "service:<one of " + strings.Join(services, ", ") + ">, exactly one"
}
