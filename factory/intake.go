package factory

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

// StoryKind is the item kind raised by satelle story new.
const StoryKind = "story"

// IntakeRoles may raise stories. owner is accepted beside intake because a
// blank install grants its person owner and operator only (SPEC 4.1).
var IntakeRoles = []string{"intake", "owner"}

// StoryFile is a story file (appendix A.2): TOML front matter between +++
// lines, then Markdown whose ## Intent and ## Acceptance sections are fields.
type StoryFile struct {
	Title    string `toml:"title"`
	Member   string `toml:"member"`
	Workflow string `toml:"workflow"`
	// Origin marks where the story came from, e.g. "bootstrap" (SPEC 20).
	Origin string `toml:"origin"`

	Intent, Acceptance, Body string `toml:"-"`
}

var (
	nameShape    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	headingShape = regexp.MustCompile(`^##[ \t]+(.+?)[ \t#]*$`)
)

// ParseStory reads a story file. Unknown front-matter keys are refused so a
// misspelt key cannot silently vanish; member defaults to self.
func ParseStory(data []byte) (StoryFile, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "+++\n") {
		return StoryFile{}, errors.New("story file must start with a +++ line opening its TOML front matter")
	}
	rest := text[len("+++\n"):]
	front, body, found := strings.Cut(rest, "\n+++\n")
	if !found {
		if front, found = strings.CutSuffix(rest, "\n+++"); !found {
			return StoryFile{}, errors.New("story file front matter has no closing +++ line")
		}
		body = ""
	}
	var st StoryFile
	md, err := toml.Decode(front, &st)
	if err != nil {
		return StoryFile{}, fmt.Errorf("story front matter: %w", err)
	}
	if extra := md.Undecoded(); len(extra) != 0 {
		keys := make([]string, len(extra))
		for i, k := range extra {
			keys[i] = k.String()
		}
		return StoryFile{}, fmt.Errorf("story front matter: unknown keys %s (known: title, member, workflow, origin)",
			strings.Join(keys, ", "))
	}
	st.Title = strings.TrimSpace(st.Title)
	if st.Title == "" {
		return StoryFile{}, errors.New("story front matter: title is required")
	}
	if st.Member == "" {
		st.Member = "self"
	}
	for key, v := range map[string]string{"member": st.Member, "workflow": st.Workflow, "origin": st.Origin} {
		if v != "" && !nameShape.MatchString(v) {
			return StoryFile{}, fmt.Errorf("story front matter: %s %q must be a plain name", key, v)
		}
	}
	st.Body = strings.TrimSpace(body)
	sections := map[string]*strings.Builder{}
	var current *strings.Builder
	for _, line := range strings.Split(st.Body, "\n") {
		if m := headingShape.FindStringSubmatch(line); m != nil {
			current = nil
			if name := strings.ToLower(m[1]); name == "intent" || name == "acceptance" {
				if sections[name] != nil {
					return StoryFile{}, fmt.Errorf("story file has two ## %s sections", m[1])
				}
				current = &strings.Builder{}
				sections[name] = current
			}
			continue
		}
		if current != nil {
			current.WriteString(line)
			current.WriteString("\n")
		}
	}
	if b := sections["intent"]; b != nil {
		st.Intent = strings.TrimSpace(b.String())
	}
	if b := sections["acceptance"]; b != nil {
		st.Acceptance = strings.TrimSpace(b.String())
	}
	return st, nil
}

// Fields are the item fields a story carries; field gates check them.
func (st StoryFile) Fields() map[string]string {
	fields := map[string]string{"title": st.Title}
	for k, v := range map[string]string{"intent": st.Intent, "acceptance": st.Acceptance, "body": st.Body, "origin": st.Origin} {
		if v != "" {
			fields[k] = v
		}
	}
	return fields
}

// Render writes the story back as a story file (used by tests and tools).
func (st StoryFile) Render() []byte {
	var b bytes.Buffer
	b.WriteString("+++\n")
	if err := toml.NewEncoder(&b).Encode(struct {
		Title    string `toml:"title"`
		Member   string `toml:"member,omitempty"`
		Workflow string `toml:"workflow,omitempty"`
		Origin   string `toml:"origin,omitempty"`
	}{st.Title, st.Member, st.Workflow, st.Origin}); err != nil {
		panic(err) // strings only
	}
	b.WriteString("+++\n")
	b.WriteString(st.Body)
	b.WriteString("\n")
	return b.Bytes()
}

func requireIntake(auth kernel.Authority, actor string) error {
	p, ok := auth[actor]
	if actor == "" || !ok {
		return fmt.Errorf("principal %q is not declared; a person adds principals at the hub", actor)
	}
	for _, role := range IntakeRoles {
		if slices.Contains(p.Roles, role) {
			return nil
		}
	}
	return fmt.Errorf("principal %q holds neither intake nor owner; story new needs role intake", actor)
}

// NewStory raises a story: it mints sto_<8 hex> and records story.new with
// the raiser's actor kind, session and host. With no applied policy the
// story waits unplaced (no workflow station) until a policy places it; its
// acceptance is frozen from here (SPEC 11).
func (f *Factory) NewStory(actor string, st StoryFile) (Result, error) {
	if strings.TrimSpace(st.Title) == "" {
		return Result{}, errors.New("story title is required")
	}
	if st.Member == "" {
		st.Member = "self"
	}
	var r Result
	err := f.update(func(s *State) error {
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; story new needs a ledger created by satelle init")
		}
		if err := requireIntake(s.Authority, actor); err != nil {
			return err
		}
		id, err := ledger.NewID(ledger.Prefixes[StoryKind], func(id string) bool { return s.Items[id] != nil })
		if err != nil {
			return err
		}
		it := &Item{ID: id, Kind: StoryKind, Member: st.Member, Workflow: st.Workflow, Fields: st.Fields()}
		s.Items[id] = it
		s.record(actor, "story.new", id, "", mustJSON(map[string]string{
			"member": st.Member, "workflow": st.Workflow, "fields": digest(it.Fields)}))
		r = Result{ID: id, Item: it}
		return nil
	})
	return r, err
}

// Stories lists the kernel stories in the order they were raised.
func (s *State) Stories() []*Item {
	raised := map[string]uint64{}
	for _, e := range s.Events {
		if e.Operation == "story.new" {
			raised[e.Subject] = e.Sequence
		}
	}
	var out []*Item
	for _, it := range s.Items {
		if it.Kind == StoryKind {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if raised[out[i].ID] != raised[out[j].ID] {
			return raised[out[i].ID] < raised[out[j].ID]
		}
		return out[i].ID < out[j].ID
	})
	return out
}
