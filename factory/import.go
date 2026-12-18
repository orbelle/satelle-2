package factory

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	OpStoryImport  = "story.import"
	OriginV1       = "v1"
	FieldV1ID      = "v1-id"
	FieldV1Status  = "v1-status"
	FieldV1History = "v1-history"
	TagV1Prefix    = "v1:"
	StateCancelled = "cancelled"
	StateOpen      = "open"
)

type ImportAttachment struct {
	Name      string `json:"name"`
	SHA256    string `json:"sha256"`
	V1SHA256  string `json:"v1_sha256,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

type Import struct {
	V1ID        string             `json:"v1_id"`
	Title       string             `json:"title"`
	Body        string             `json:"body,omitempty"`
	Criteria    []string           `json:"criteria,omitempty"`
	Member      string             `json:"member"`
	Status      string             `json:"status"`
	History     string             `json:"history"`
	Attachments []ImportAttachment `json:"attachments,omitempty"`
	Unverified  bool               `json:"unverified,omitempty"`
	Unconfirmed bool               `json:"unconfirmed,omitempty"`
	Summary     string             `json:"history_summary,omitempty"`
	Category    string             `json:"category,omitempty"`
	Tags        []string           `json:"tags,omitempty"`
}

type ImportedError struct{ V1ID, ID string }

func (e ImportedError) Error() string {
	return fmt.Sprintf("1.x item %s is already imported as %s", e.V1ID, e.ID)
}

func ImportedState(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case StateDone:
		return StateDone
	case StateCancelled, "canceled":
		return StateCancelled
	}
	return StateOpen
}

func (s *State) ImportedAs(v1id string) string {
	for _, id := range slices.Sorted(maps.Keys(s.Items)) {
		it := s.Items[id]
		if it.Kind == StoryKind && (it.Fields["origin"] == OriginV1 && it.Fields[FieldV1ID] == v1id || slices.Contains(it.Tags, TagV1Prefix+v1id)) {
			return id
		}
	}
	return ""
}

func (s *State) CheckImport(actor, member string) error {
	if !s.Blank {
		return errors.New("this ledger runs the v2 compiled substrate; story import needs a ledger created by satelle init")
	}
	if err := requirePerson(s.Authority, actor, OwnerRole, "importing 1.x stories"); err != nil {
		return err
	}
	p := s.Policy
	if p == nil {
		return fmt.Errorf("no policy is applied; story import needs an applied policy that declares member %q (satelle policy apply)", member)
	}
	if _, ok := p.Members[member]; !ok {
		return fmt.Errorf("member %q is not declared in the applied policy %s (members: %s)",
			member, short(p.Revision), strings.Join(slices.Sorted(maps.Keys(p.Members)), ", "))
	}
	return nil
}

func (s *State) ImportStart(member string) (string, string, error) {
	workflow, err := s.Policy.workflowFor(StoryKind, member, "", "")
	if err != nil {
		return "", "", err
	}
	if workflow == "" {
		return "", "", fmt.Errorf("no workflow of the applied policy carries stories for member %q; an open 1.x story is placed at its start", member)
	}
	return workflow, s.Policy.Workflows[workflow].Start, nil
}

func (in Import) check() error {
	switch {
	case strings.TrimSpace(in.V1ID) == "":
		return errors.New("a 1.x item needs its id")
	case strings.TrimSpace(in.Title) == "":
		return fmt.Errorf("1.x item %s has no title", in.V1ID)
	case !nameShape.MatchString(in.Member):
		return fmt.Errorf("member %q must be a plain name", in.Member)
	case !ValidBlobDigest(in.History):
		return fmt.Errorf("1.x item %s: history %q is not a blob digest", in.V1ID, in.History)
	case in.Category != "" && !kernel.ValidLabel(in.Category):
		return fmt.Errorf("1.x item %s: category %q must be a plain name", in.V1ID, in.Category)
	}
	for i, tag := range in.Tags {
		if !kernel.ValidLabel(tag) || slices.Contains(in.Tags[:i], tag) {
			return fmt.Errorf("1.x item %s: tag %q must be a plain name, given once", in.V1ID, tag)
		}
	}
	for _, a := range in.Attachments {
		if !ValidBlobDigest(a.SHA256) {
			return fmt.Errorf("1.x item %s: attachment %q: %q is not a blob digest", in.V1ID, a.Name, a.SHA256)
		}
	}
	return nil
}

const importDefaultCriteria = "Acceptance criteria"

func importDefaultShape(shape kernel.Shape) kernel.Shape {
	if shape.Criteria == "" {
		shape.Criteria = importDefaultCriteria
	}
	return shape
}

func (in Import) body(shape kernel.Shape) string {
	body := strings.TrimSpace(in.Body)
	if len(in.Criteria) == 0 {
		return body
	}
	if _, ok := parseSections(body)[kernel.SectionField(shape.Criteria)]; ok {
		return body
	}
	var b strings.Builder
	if body != "" {
		b.WriteString(body + "\n\n")
	}
	b.WriteString("## " + shape.Criteria + "\n")
	for i, c := range in.Criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, strings.TrimSpace(c))
	}
	return strings.TrimSpace(b.String())
}

type ImportOutcome struct {
	V1ID    string `json:"v1_id"`
	ID      string `json:"id"`
	State   string `json:"state"`
	Already bool   `json:"already,omitempty"`
}

func (f *Factory) ImportStory(actor string, in Import) (Result, error) {
	out, err := f.ImportStories(actor, []Import{in})
	if err != nil {
		return Result{}, err
	}
	if out[0].Already {
		return Result{}, ImportedError{V1ID: out[0].V1ID, ID: out[0].ID}
	}
	s, err := f.Snapshot()
	if err != nil {
		return Result{}, err
	}
	return Result{ID: out[0].ID, Item: cloneItem(s.Items[out[0].ID])}, nil
}

func (f *Factory) ImportStories(actor string, ins []Import) ([]ImportOutcome, error) {
	if len(ins) == 0 {
		return nil, errors.New("story import: no 1.x items")
	}
	ins = slices.Clone(ins)
	for i := range ins {
		ins[i].Title, ins[i].V1ID = strings.TrimSpace(ins[i].Title), strings.TrimSpace(ins[i].V1ID)
		if err := ins[i].check(); err != nil {
			return nil, fmt.Errorf("story import: %w", err)
		}
	}
	var out []ImportOutcome
	err := f.update(func(s *State) error {
		out = make([]ImportOutcome, 0, len(ins))
		for _, in := range ins {
			o, err := s.importStory(actor, in)
			if err != nil {
				return fmt.Errorf("1.x item %s: %w", in.V1ID, err)
			}
			out = append(out, o)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *State) importStory(actor string, in Import) (ImportOutcome, error) {
	if err := s.CheckImport(actor, in.Member); err != nil {
		return ImportOutcome{}, err
	}
	state := ImportedState(in.Status)
	if id := s.ImportedAs(in.V1ID); id != "" {
		return ImportOutcome{V1ID: in.V1ID, ID: id, State: state, Already: true}, nil
	}
	inbox := in.Unconfirmed && state == StateOpen
	workflow := ""
	if state == StateOpen && !inbox {
		var err error
		if workflow, _, err = s.ImportStart(in.Member); err != nil {
			return ImportOutcome{}, err
		}
	}
	id := in.V1ID
	if ledger.CheckPrefix(StoryKind, s.Prefix(StoryKind), id) != nil || s.Items[id] != nil {
		var err error
		if id, err = s.newID(s.Prefix(StoryKind)); err != nil {
			return ImportOutcome{}, err
		}
	}
	shape := importDefaultShape(s.Policy.Shapes[StoryKind])
	st := StoryFile{Title: in.Title, Member: in.Member, Origin: OriginV1, Body: in.body(shape)}
	st.DeriveSections()
	fields := st.Fields()
	fields[FieldV1ID] = in.V1ID
	if in.Status != "" {
		fields[FieldV1Status] = in.Status
	}
	if in.Summary != "" {
		fields[FieldV1History] = in.Summary
	}
	it := &Item{ID: id, Kind: StoryKind, Member: in.Member, Fields: fields, Category: in.Category, Tags: slices.Clone(in.Tags)}
	s.Items[id] = it
	attachments := in.Attachments
	if attachments == nil {
		attachments = []ImportAttachment{}
	}
	evidence := map[string]any{"member": in.Member, "origin": OriginV1, "v1_id": in.V1ID, "v1_status": in.Status,
		"state": state, "fields": digest(fields), "history": in.History, "attachments": attachments}
	if in.Unverified {
		evidence["unverified"] = true
	}
	if inbox {
		evidence["state"], evidence["unconfirmed"] = InboxUnconfirmed, true
	}
	if in.Summary != "" {
		evidence["history_summary"] = in.Summary
	}
	s.record(actor, OpStoryImport, id, "", mustJSON(evidence))
	if inbox {
		s.markUnconfirmed(actor, it)
		return ImportOutcome{V1ID: in.V1ID, ID: id, State: InboxUnconfirmed}, nil
	}
	it.Criteria = Criteria(shape, fields)
	switch state {
	case StateDone:
		it.Done = true
	case StateCancelled:
		it.Cancelled = true
	default:
		s.placeNaming(actor, it, workflow, true)
		s.parkItem(actor, it, fmt.Sprintf("imported from 1.x (%s, status %s) parked at its start; satelle unpark %s lets serve work it", in.V1ID, cmpOr(in.Status, "none"), id))
	}
	return ImportOutcome{V1ID: in.V1ID, ID: id, State: state}, nil
}
