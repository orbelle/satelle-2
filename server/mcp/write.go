package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/server/intake"
)

const Host = "mcp"

var CreateStoryArgs = []string{"factory", "title", "sections", "member", "workflow", "tags", "category", "park"}

var ReviseStoryArgs = []string{"factory", "id", "title", "sections", "member", "workflow", "tags", "category", "why"}

type TemplateSection struct {
	Heading  string `json:"heading"`
	Required bool   `json:"required"`
	Template string `json:"template"`
	Criteria bool   `json:"criteria"`
}

type Template struct {
	Factory         string            `json:"factory"`
	Shaped          bool              `json:"shaped"`
	Sections        []TemplateSection `json:"sections"`
	Criteria        string            `json:"criteria"`
	Categories      []string          `json:"categories"`
	RequireCategory bool              `json:"require_category"`
	Tags            []string          `json:"tags"`
	Members         []string          `json:"members"`
	DefaultMember   string            `json:"default_member"`
	Services        []MemberServices  `json:"services"`
}

type MemberServices struct {
	Member   string   `json:"member"`
	Services []string `json:"services"`
}

func TemplateOf(name string, s *factory.State) Template {
	sections, shape := intake.Sections(s)
	t := Template{Factory: name, Shaped: shape != nil && len(shape.Sections) > 0, Sections: []TemplateSection{},
		Categories: []string{}, Tags: []string{}, Members: intake.Members(s)}
	if t.Members == nil {
		t.Members = []string{}
	}
	if def, err := intake.Member(s, ""); err == nil {
		t.DefaultMember = def
	}
	t.Services = []MemberServices{}
	for _, m := range t.Members {
		if services := s.Policy.MemberServices(m); len(services) != 0 {
			t.Services = append(t.Services, MemberServices{Member: m, Services: slices.Clone(services)})
		}
	}
	if t.Shaped {
		t.Criteria = shape.Criteria
	}
	if shape != nil {
		t.Categories = append(t.Categories, shape.Categories...)
		t.Tags = append(t.Tags, shape.Tags...)
		t.RequireCategory = shape.RequireCategory
	}
	for _, sec := range sections {
		t.Sections = append(t.Sections, TemplateSection{Heading: sec.Heading, Required: sec.Required, Template: strings.TrimSpace(sec.Template),
			Criteria: t.Criteria != "" && kernel.SectionField(sec.Heading) == kernel.SectionField(t.Criteria)})
	}
	return t
}

func StoryTemplate() Tool {
	return Tool{
		Name:  "story_template",
		Title: "Story template",
		Description: "A factory's story shape from its applied policy: each section's heading, whether it is required, its template, and which section holds the acceptance criteria; " +
			"Intent and Acceptance when no shape applies. Also the shape's categories, require_category and tags, the declared members, and each member's services: a story of a member with services carries exactly one tag service:<name> of them, so create_story passes the start gate first time.",
		InputSchema: object(map[string]any{"factory": factoryArg}, "factory"),
		Run: func(_ context.Context, c Call) (any, error) {
			var args struct {
				Factory string `json:"factory"`
			}
			if err := c.Bind(&args); err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			return TemplateOf(place.Factory, s), nil
		},
	}
}

type Raised struct {
	ID       string   `json:"id"`
	Revision int      `json:"revision"`
	State    string   `json:"state"`
	Inbox    string   `json:"inbox"`
	Station  string   `json:"station"`
	Member   string   `json:"member"`
	Findings []string `json:"findings"`
	Warning  string   `json:"warning,omitempty"`
}

type createArgs struct {
	Factory  string            `json:"factory"`
	Title    string            `json:"title"`
	Sections map[string]string `json:"sections"`
	Member   string            `json:"member"`
	Workflow string            `json:"workflow"`
	Tags     []string          `json:"tags"`
	Category string            `json:"category"`
	Park     bool              `json:"park"`
	ID       string            `json:"id"`
	Why      string            `json:"why"`
	given    map[string]bool
}

func bindArgs(tool string, allowed []string, raw json.RawMessage) (createArgs, error) {
	var args createArgs
	var keys map[string]json.RawMessage
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return args, errors.New("name a factory, a title and the sections")
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		return args, fmt.Errorf("arguments: %w", err)
	}
	args.given = map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if !slices.Contains(allowed, k) {
			return args, fmt.Errorf("unknown argument %q: %s takes %s", k, tool, strings.Join(allowed, ", "))
		}
		args.given[k] = true
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, fmt.Errorf("arguments: %w", err)
	}
	return args, nil
}

func bindCreate(raw json.RawMessage) (createArgs, error) {
	return bindArgs("create_story", CreateStoryArgs, raw)
}

func StoryFileOf(s *factory.State, args createArgs) (factory.StoryFile, error) {
	title := intake.Normal(args.Title)
	if title == "" {
		return factory.StoryFile{}, errors.New("name a title")
	}
	sections, _ := intake.Sections(s)
	for _, heading := range slices.Sorted(maps.Keys(args.Sections)) {
		if !slices.ContainsFunc(sections, func(sec kernel.Section) bool { return sec.Heading == heading }) {
			return factory.StoryFile{}, fmt.Errorf("section %q is not declared by the story shape (declared: %s)", heading, intake.Headings(sections))
		}
	}
	member, err := intake.Member(s, intake.Normal(args.Member))
	if err != nil {
		return factory.StoryFile{}, err
	}
	texts := make([]intake.Text, 0, len(sections))
	for _, sec := range sections {
		texts = append(texts, intake.Text{Heading: sec.Heading, Text: intake.Normal(args.Sections[sec.Heading])})
	}
	body, err := intake.Compose(texts)
	if err != nil {
		return factory.StoryFile{}, err
	}
	var tags []string
	for _, tag := range args.Tags {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return factory.StoryFile{Title: title, Member: member, Workflow: intake.Normal(args.Workflow), Tags: tags,
		Category: intake.Normal(args.Category), Source: "-", Body: body, Park: args.Park}, nil
}

func (c Call) caller(place Place) hub.Caller {
	return hub.Caller{Principal: place.Principal, Origin: factory.Origin{Host: Host, Session: c.Grant.ID},
		Live: func() error { return c.Live(place.Factory) }}
}

func outcome(place Place, id, member, warning string) Raised {
	out := Raised{ID: id, Member: member, Findings: []string{}, Warning: warning}
	if place.Current != nil {
		if after, err := place.Current(); err == nil {
			o := intake.Outcome(after, id)
			out.State, out.Station, out.Inbox, out.Revision = o.State, o.Station, o.Inbox, o.Revision
			out.Findings = append(out.Findings, o.Findings...)
		}
	}
	return out
}

func CreateStory() Tool {
	return Tool{
		Name:  "create_story",
		Title: "Create story",
		Description: "Raise a story in a factory (story.new) as the principal your account is bound to there; needs scope satelle.write and role intake. " +
			"sections maps each heading story_template returns to its text; a section may not hold a ## heading outside a fence or an unclosed fence. " +
			"Raising never queues a story: it waits unconfirmed in the inbox, and no driver claims it, until confirm_story (role orchestrator, operator or owner) confirms it; the answer names id, state, inbox state and any shape findings. Nothing links a replacement to the story it replaces: the owner cancels the old one with satelle story cancel OLD --superseded-by NEW.",
		Write: true,
		InputSchema: object(map[string]any{
			"factory":  factoryArg,
			"title":    str("The story's title."),
			"sections": map[string]any{"type": "object", "description": "Each section's text by its heading, as story_template lists them.", "additionalProperties": map[string]any{"type": "string"}},
			"member":   str("A member the applied policy declares; may be left out when it declares exactly one, or before any policy is applied (then self)."),
			"workflow": str("A workflow of the applied policy (optional; the member's default otherwise)."),
			"tags":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags (optional)."},
			"category": str("A category of the story shape (optional unless the shape requires one)."),
			"park":     map[string]any{"type": "boolean", "description": "Submit the story parked: it waits in the inbox until a person unparks it (optional)."},
		}, "factory", "title", "sections"),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindCreate(c.Arguments)
			if err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			st, err := StoryFileOf(s, args)
			if err != nil {
				return nil, err
			}
			if place.Apply == nil {
				return nil, fmt.Errorf("factory %q takes no writes here", place.Factory)
			}
			result, err := place.Apply(ctx, c.caller(place), hub.Command{Op: "story.new", Story: &st})
			if err != nil {
				return nil, fmt.Errorf("refused by the hub: %w", err)
			}
			return outcome(place, result.ID, st.Member, result.Warning), nil
		},
	}
}

func revisedFile(s *factory.State, args createArgs) (factory.StoryFile, error) {
	id := strings.TrimSpace(args.ID)
	if id == "" {
		return factory.StoryFile{}, errors.New("name the id of a story in the inbox")
	}
	it := s.Items[id]
	if err := intake.Frozen(it); err != nil {
		return factory.StoryFile{}, err
	}
	why := intake.Normal(args.Why)
	if why == "" {
		return factory.StoryFile{}, errors.New("say why: every revision records why it was made")
	}
	current := intake.Current(s, it)
	if !args.given["member"] {
		args.Member = current.Member
	}
	if !args.given["workflow"] {
		args.Workflow = current.Workflow
	}
	if !args.given["tags"] {
		args.Tags = current.Tags
	}
	if !args.given["category"] {
		args.Category = current.Category
	}
	st, err := StoryFileOf(s, args)
	if err != nil {
		return factory.StoryFile{}, err
	}
	st.ID = id
	return st, nil
}

func ReviseStory() Tool {
	return Tool{
		Name:  "revise_story",
		Title: "Revise story",
		Description: "Revise a story still in the inbox (story.revise) as the principal your account is bound to there; needs scope satelle.write and role intake or operator. " +
			"Give the whole revision: title and sections as for create_story, and why it is made; member, workflow, tags and category keep their current values when left out. " +
			"Acceptance is frozen once a story is placed: a placed story is refused, and a change is a new story raised with create_story, then the owner cancels the old one with satelle story cancel OLD --superseded-by NEW. " +
			"The answer names id, revision, state, inbox state, station and any findings.",
		Write: true,
		InputSchema: object(map[string]any{
			"factory":  factoryArg,
			"id":       str("The id of a story in the inbox (parked, returned or submitted)."),
			"title":    str("The story's title."),
			"sections": map[string]any{"type": "object", "description": "Each section's text by its heading, as story_template lists them.", "additionalProperties": map[string]any{"type": "string"}},
			"member":   str("A member the applied policy declares (optional; the story's current member otherwise)."),
			"workflow": str("A workflow of the applied policy (optional; the story's current workflow otherwise)."),
			"tags":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tags (optional; the story's current tags otherwise)."},
			"category": str("A category of the story shape (optional; the story's current category otherwise)."),
			"why":      str("Why this revision is made; recorded on the revision."),
		}, "factory", "id", "title", "sections", "why"),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindArgs("revise_story", ReviseStoryArgs, c.Arguments)
			if err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			st, err := revisedFile(s, args)
			if err != nil {
				return nil, err
			}
			if place.Apply == nil {
				return nil, fmt.Errorf("factory %q takes no writes here", place.Factory)
			}
			result, err := place.Apply(ctx, c.caller(place), hub.Command{Op: factory.OpStoryRevise, Item: st.ID, Evidence: intake.Normal(args.Why), Story: &st})
			if err != nil {
				return nil, fmt.Errorf("refused by the hub: %w", err)
			}
			return outcome(place, result.ID, st.Member, result.Warning), nil
		},
	}
}

var ConfirmStoryArgs = []string{"factory", "id"}

func ConfirmStory() Tool {
	return Tool{
		Name:  "confirm_story",
		Title: "Confirm story",
		Description: "Confirm an unconfirmed story (story.confirm) as the principal your account is bound to there; needs scope satelle.write and role orchestrator, operator or owner. " +
			"Raising never queues a story: every raised story, whoever raised it, waits in the inbox unconfirmed and no driver claims it until it is confirmed; confirm does: the ledger records who confirmed it, who raised it and when, and the kernel submits it to its start gates and queues it. The raiser may confirm their own story. " +
			"Its acceptance is frozen once it is placed. The answer names id, revision, state, inbox state, station and any findings.",
		Write: true,
		InputSchema: object(map[string]any{
			"factory": factoryArg,
			"id":      str("The id of an unconfirmed story in the inbox."),
		}, "factory", "id"),
		Run: func(ctx context.Context, c Call) (any, error) {
			args, err := bindArgs("confirm_story", ConfirmStoryArgs, c.Arguments)
			if err != nil {
				return nil, err
			}
			place, s, err := c.state(args.Factory)
			if err != nil {
				return nil, err
			}
			id := strings.TrimSpace(args.ID)
			it := s.Items[id]
			if it == nil || it.Kind != factory.StoryKind {
				return nil, errors.New("no story by that id in this factory's ledger")
			}
			if place.Apply == nil {
				return nil, fmt.Errorf("factory %q takes no writes here", place.Factory)
			}
			result, err := place.Apply(ctx, c.caller(place), hub.Command{Op: factory.OpStoryConfirm, Item: id})
			if err != nil {
				return nil, fmt.Errorf("refused by the hub: %w", err)
			}
			return outcome(place, result.ID, it.Member, result.Warning), nil
		},
	}
}
