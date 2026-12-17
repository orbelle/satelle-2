package kernel

import (
	"fmt"
	"strings"
)

// Constitution sizes (SPEC 22.2 decision 3): a constitution is in every
// prompt, so one above MaxConstitution is an error and one above
// LongConstitution an advisory.
const (
	MaxConstitution  = 8 << 10
	LongConstitution = 4 << 10
)

// FactoryConstitution is the factory's constitution, relative to .satelle/.
const FactoryConstitution = "constitution.md"

// Constitution is one constitution file read from the policy: the factory's
// (.satelle/constitution.md) or a member's
// (.satelle/members/<member>/constitution.md). It is substrate: the kernel
// never interprets the text, it checks the file (its size, its front matter,
// lines repeated across files) and delivers it.
type Constitution struct {
	// File is the file's path in the control repository, such as
	// .satelle/constitution.md.
	File string
	// Member is the member the file belongs to, "" for the factory's.
	Member string
	// Title and Summary come from the TOML front matter; without front
	// matter, Title is the text of the first heading.
	Title, Summary string
	// Text is the Markdown after the front matter.
	Text string
	// Line is the file's line on which Text begins, after the front matter
	// and blank lines; zero (a record from before it was kept) reads as 1.
	Line int `json:",omitempty"`
	// Size is the file's size in bytes, front matter included.
	Size int
	// Digest is the SHA-256 of the file's bytes, in hex: two revisions of a
	// file differ exactly when their digests do, whatever the parsed fields
	// make of the difference (the weakening builtin compares it).
	Digest string `json:",omitempty"`
	// Invalid is the front matter's error, reported by Diagnose.
	Invalid string `json:",omitempty"`
}

// ConstitutionPath is the file, relative to .satelle/, holding member's
// constitution: the factory's for "" and for self (the control repository
// itself, so a single-repository factory has only the factory's).
func ConstitutionPath(member string) string {
	if member == "" || member == "self" {
		return FactoryConstitution
	}
	return "members/" + member + "/" + FactoryConstitution
}

// ConstitutionMember is the inverse of ConstitutionPath for a path relative
// to .satelle/: "" for the factory's, the member's name for
// members/<member>/constitution.md; ok is false for any other path.
func ConstitutionMember(name string) (member string, ok bool) {
	if name == FactoryConstitution {
		return "", true
	}
	parts := strings.Split(name, "/")
	if len(parts) == 3 && parts[0] == "members" && parts[1] != "" && parts[1] != "." && parts[1] != ".." && parts[2] == FactoryConstitution {
		return parts[1], true
	}
	return "", false
}

// Composed returns the constitutions a session of member receives, in order:
// the factory's, then the member's own (SPEC 22.2 decision 3). A member's
// adds to the factory's and never replaces it; "" and self have only the
// factory's. A file the policy lacks is left out.
func (p Process) Composed(member string) []Constitution {
	var out []Constitution
	if c, ok := p.Constitutions[FactoryConstitution]; ok {
		out = append(out, c)
	}
	if name := ConstitutionPath(member); name != FactoryConstitution {
		if c, ok := p.Constitutions[name]; ok {
			out = append(out, c)
		}
	}
	return out
}

// ConstitutionPrompt is the constitution section of every driven prompt
// (SPEC 22.2 decision 4): the performer's, the judge's, the approver's and,
// when it is built, the screener's (15.2). It holds the constitutions a
// session of member receives (Composed: the factory's, then the member's
// own), each under a heading naming its file, inside one "## Constitution"
// section. The policy is the one loaded at the applied revision, so an
// unapplied edit never reaches a prompt. A constitution with nothing to say
// (empty, or unreadable front matter, which validate reports) gets no
// heading; with none left the section is "", so a prompt carries no empty
// heading. Another member's constitution is never included.
func (p Process) ConstitutionPrompt(member string) string {
	var cs []Constitution
	for _, c := range p.Composed(member) {
		if c.Invalid == "" && (c.Text != "" || c.Title != "" || c.Summary != "") {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Constitution\n\n")
	switch {
	case len(cs) == 2:
		fmt.Fprintf(&b, "The factory's constitution, then member %s's, at the applied policy: what the repository is, its boundaries and its standing rules.\n", cs[1].Member)
	case cs[0].Member != "":
		fmt.Fprintf(&b, "Member %s's constitution, at the applied policy: what the repository is, its boundaries and its standing rules.\n", cs[0].Member)
	default:
		b.WriteString("The factory's constitution, at the applied policy: what the repository is, its boundaries and its standing rules.\n")
	}
	for _, c := range cs {
		fmt.Fprintf(&b, "\n### %s\n", c.File)
		if c.Title != "" || c.Summary != "" {
			b.WriteString("\n")
		}
		if c.Title != "" {
			fmt.Fprintf(&b, "Title: %s\n", c.Title)
		}
		if c.Summary != "" {
			fmt.Fprintf(&b, "Summary: %s\n", c.Summary)
		}
		if c.Text != "" {
			fmt.Fprintf(&b, "\n%s\n", c.Text)
		}
	}
	return b.String()
}

// diagnoseConstitutions checks the constitution files the policy carries:
// each names a declared member, parses and fits the size limit; a policy
// with workflows and no factory constitution is advised. Files that are not
// regular are refused when the policy is loaded.
func (p Process) diagnoseConstitutions() Diagnostics {
	var out Diagnostics
	if _, ok := p.Constitutions[FactoryConstitution]; !ok && len(p.Workflows) != 0 {
		out = append(out, warning(".satelle/"+FactoryConstitution, "file", "no-constitution: the factory has no constitution",
			"agents get no order-zero context: what the repository is, its boundaries and its standing rules",
			"add .satelle/constitution.md through a process item (satelle help constitution)"))
	}
	for _, name := range names(p.Constitutions) {
		c, file := p.Constitutions[name], ".satelle/"+name
		switch _, declared := p.Members[c.Member]; {
		case c.Member == "self":
			out = append(out, diagnostic(file, "file", "member self is the control repository, whose constitution is .satelle/constitution.md",
				"this file is never delivered to any session", "move its text into .satelle/constitution.md and remove .satelle/members/self/"))
		case c.Member != "" && !declared:
			out = append(out, diagnostic(file, "file", fmt.Sprintf("member %q is not declared in satelle.toml", c.Member),
				"this constitution is never delivered to any session", "declare the member under [members] in satelle.toml, or remove .satelle/members/"+c.Member+"/"))
		}
		if c.Invalid != "" {
			out = append(out, diagnostic(file, "front matter", c.Invalid,
				"the constitution cannot be read, so sessions would go without it", "use TOML front matter between +++ lines with only title and summary, or none"))
		}
		switch {
		case c.Size > MaxConstitution:
			out = append(out, diagnostic(file, "file", fmt.Sprintf("constitution is %d bytes, above the %d byte limit", c.Size, MaxConstitution),
				"it is carried in every prompt and would crowd out the work", "shorten it below 8 KB, moving detail into principles it names"))
		case c.Size > LongConstitution:
			out = append(out, warning(file, "file", fmt.Sprintf("long-constitution: constitution is %d bytes, above %d", c.Size, LongConstitution),
				"it is carried in every prompt, so its length costs every session", "shorten it below 4 KB, moving detail into principles it names"))
		}
	}
	return append(out, p.ConstitutionOverlaps()...)
}
