package intake

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/kernel"
)

const (
	SelfMember        = "self"
	IntentHeading     = "Intent"
	AcceptanceHeading = "Acceptance"
	roundTripEnd      = "Satelle round trip end"
)

type Text struct {
	Heading string
	Text    string
}

func Sections(s *factory.State) ([]kernel.Section, *kernel.Shape) {
	var shape *kernel.Shape
	if s != nil {
		shape, _ = s.Policy.Shape(factory.StoryKind)
	}
	if shape == nil || len(shape.Sections) == 0 {
		return []kernel.Section{{Heading: IntentHeading}, {Heading: AcceptanceHeading}}, shape
	}
	return shape.Sections, shape
}

func Headings(sections []kernel.Section) string {
	out := make([]string, 0, len(sections))
	for _, sec := range sections {
		out = append(out, sec.Heading)
	}
	return strings.Join(out, ", ")
}

func Normal(raw string) string {
	return strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
}

func Members(s *factory.State) []string {
	if s == nil || s.Policy == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(s.Policy.Members))
}

func Member(s *factory.State, member string) (string, error) {
	if s == nil || s.Policy == nil {
		if member == "" {
			return SelfMember, nil
		}
		return member, nil
	}
	members := Members(s)
	switch {
	case member == "" && len(members) == 1:
		return members[0], nil
	case member == "":
		return "", fmt.Errorf("choose a member: the applied policy declares %s", strings.Join(members, ", "))
	case !slices.Contains(members, member):
		return "", fmt.Errorf("member %q is not declared in the applied policy (members: %s)", member, strings.Join(members, ", "))
	}
	return member, nil
}

func derived(body string) map[string]string {
	st := factory.StoryFile{Body: body}
	st.DeriveSections()
	return st.Sections
}

func Compose(texts []Text) (string, error) {
	var parts []string
	want := map[string]string{}
	for _, sec := range texts {
		if sec.Text == "" {
			continue
		}
		part := "## " + sec.Heading + "\n\n" + sec.Text
		field := kernel.SectionField(sec.Heading)
		alone := derived(part + "\n\n## " + roundTripEnd + "\n\nend")
		if len(alone) != 2 || alone[field] != sec.Text || alone[kernel.SectionField(roundTripEnd)] != "end" {
			return "", fmt.Errorf("section %q holds a ## heading outside a fence or an unclosed ``` or ~~~ fence: it would not read back as written", sec.Heading)
		}
		parts = append(parts, part)
		want[field] = sec.Text
	}
	body := strings.Join(parts, "\n\n")
	got := derived(body)
	for _, sec := range texts {
		field := kernel.SectionField(sec.Heading)
		if sec.Text != "" && got[field] != want[field] {
			return "", fmt.Errorf("section %q would not read back as written: a ## heading outside a fence or an unclosed fence", sec.Heading)
		}
	}
	if len(got) != len(want) {
		return "", errors.New("the story's sections would not read back as written: a ## heading outside a fence or an unclosed fence")
	}
	return body, nil
}

type Result struct {
	State, Station, Inbox string
	Revision              int
	Findings              []string
}

func Outcome(s *factory.State, id string) Result {
	it, err := frame.ItemOf(s, id, time.Now(), nil)
	if err != nil {
		return Result{}
	}
	out := Result{State: it.State, Station: it.Station}
	raw := s.Items[id]
	if raw != nil {
		out.Inbox, out.Revision = raw.InboxState(), raw.InboxRevision()
	}
	if raw != nil && raw.Returned != nil {
		for _, f := range raw.Returned.Findings {
			out.Findings = append(out.Findings, fmt.Sprintf("%s (%s): %s", f.Gate, f.Mode, f.Text))
		}
	}
	gates := slices.Clone(it.Gates)
	gates = append(gates, it.Unpresented...)
	for _, pr := range it.Presentations {
		gates = append(gates, pr.Gates...)
	}
	seen := map[uint64]bool{}
	for _, g := range gates {
		if seen[g.Seq] {
			continue
		}
		seen[g.Seq] = true
		for _, f := range g.Findings {
			line := fmt.Sprintf("%s (%s, %s): %s", g.Gate, g.Mode, g.Result, f.Text)
			if !slices.Contains(out.Findings, line) {
				out.Findings = append(out.Findings, line)
			}
		}
	}
	return out
}

func MayRevise(s *factory.State, principal string) error {
	pr, ok := s.Authority[principal]
	switch {
	case !ok || !pr.Person:
		return fmt.Errorf("principal %q is not a person: revising a story is a person's act", principal)
	case !slices.ContainsFunc(factory.ReviserRoles, func(r string) bool { return slices.Contains(pr.Roles, r) }):
		return fmt.Errorf("principal %q lacks role intake or operator, which revising a story needs", principal)
	}
	return nil
}

func Frozen(it *factory.Item) error {
	switch {
	case it == nil || it.Kind != factory.StoryKind:
		return errors.New("no story by that id in this factory's ledger")
	case it.InInbox():
		return nil
	case it.Finished() != "":
		return fmt.Errorf("story %s is %s: %s", it.ID, it.Finished(), Superseding(it.ID))
	}
	return fmt.Errorf("story %s is placed at %s: %s", it.ID, it.Station, Superseding(it.ID))
}

func Superseding(id string) string {
	return "acceptance is frozen once placed; raise the change as a new story (create_story or the new-story form), then the owner cancels this one with satelle story cancel " +
		id + " --superseded-by NEW"
}

func Current(s *factory.State, it *factory.Item) factory.StoryFile {
	var shape kernel.Shape
	if k, _ := s.Policy.Shape(factory.StoryKind); k != nil {
		shape = *k
	}
	return s.RaisedStory(it, shape)
}

func SectionText(st factory.StoryFile, heading string) string {
	return st.Sections[kernel.SectionField(heading)]
}

type Revision struct {
	Seq                      uint64
	Number                   int
	Op, At, Actor, Host, Why string
}

func Revisions(s *factory.State, id string) []Revision {
	var out []Revision
	for _, e := range s.ItemEvents(id) {
		var ev struct {
			Why      string `json:"why"`
			Revision int    `json:"revision"`
		}
		switch e.Operation {
		case "story.new":
			out = append(out, Revision{Seq: e.Sequence, Number: 1, Op: e.Operation, At: e.At, Actor: e.Actor, Host: e.Host, Why: "raised"})
		case factory.OpStoryRevise:
			_ = json.Unmarshal([]byte(e.Evidence), &ev)
			out = append(out, Revision{Seq: e.Sequence, Number: ev.Revision, Op: e.Operation, At: e.At, Actor: e.Actor, Host: e.Host, Why: ev.Why})
		}
	}
	return out
}
