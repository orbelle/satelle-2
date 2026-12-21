package factory

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
	"github.com/pelletier/go-toml/v2"
)

// StoryKind is the item kind raised by satelle story new.
const StoryKind = "story"

// IntakeRole may raise stories (SPEC 18). init grants it to the owner.
const IntakeRole = kernel.RoleIntake

// Origin and state values a story file may carry.
const (
	OriginBootstrap = "bootstrap"
	StateDone       = "done"
)

// StoryFile is a story file (appendix A.2): TOML front matter between +++
// lines, then Markdown. Every ## section becomes a field named
// kernel.SectionField(heading) (## Intent is intent, ## Acceptance criteria is
// acceptance-criteria); which sections a kind needs is substrate
// (.satelle/kinds/<kind>.toml), checked by the fields builtin, not here.
type StoryFile struct {
	// ID is minted by the ledger and written back into the file by story
	// new once the story is raised. A file carrying an ID that the ledger
	// holds is a duplicate; any other ID is refused (ErrIDNotMinted): no
	// file chooses its own ID.
	ID       string `toml:"id"`
	Title    string `toml:"title"`
	Member   string `toml:"member"`
	Workflow string `toml:"workflow"`
	// Origin marks where the story came from, e.g. "bootstrap" (SPEC 20).
	Origin string `toml:"origin"`
	// State and Revision let the owner record a bootstrap story for work
	// that already landed: state = "done" and the landed commit.
	State    string `toml:"state"`
	Revision string `toml:"revision"`
	// Tags and Category label the story; the allowed values are substrate.
	Tags     []string `toml:"tags"`
	Category string   `toml:"category"`
	// Risk is the story's own risk (low, medium or high): it raises the
	// effective risk an agent must be allowed at every station, and never
	// lowers it below the station's (SPEC 22.3 decision 1).
	Risk string `toml:"risk"`

	// Source is where the file was read from: a repository-relative path,
	// an absolute path outside the repository, or "-" for stdin.
	Source string `toml:"-"`
	// Superseding names the open story this one is raised to replace
	// (story new --superseding ID): it is raised even at the factory's
	// limit on open work. It is a flag of the command, never front matter.
	Superseding string `toml:"-" json:",omitempty"`
	FollowUpOf  string `toml:"-" json:",omitempty"`
	Park        bool   `toml:"-" json:",omitempty"`
	overLimit   string
	// Sections maps each ## section's field name to its text.
	Sections map[string]string `toml:"-"`
	Body     string            `toml:"-"`
}

// ErrIDNotMinted refuses a story file whose id the ledger did not mint: a
// malformed id, or one naming no item the ledger holds. Only story new mints
// story IDs, so an agent writing a file cannot choose or impersonate one.
var ErrIDNotMinted = errors.New("story ids are minted by Satelle; remove the id line from the front matter and run satelle story new again")

func idNotMinted(id string) error { return fmt.Errorf("id %q: %w", id, ErrIDNotMinted) }

// StoryKeys are the front-matter keys a story file may use.
const StoryKeys = "id, title, member, workflow, origin, state, revision, tags, category, risk"

var (
	nameShape     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	headingShape  = regexp.MustCompile(`^##[ \t]+(.+?)[ \t#]*$`)
	revisionShape = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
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
	if err := toml.NewDecoder(strings.NewReader(front)).DisallowUnknownFields().Decode(&st); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return StoryFile{}, fmt.Errorf("story front matter: unknown keys (known: %s): %s", StoryKeys, strict.String())
		}
		return StoryFile{}, fmt.Errorf("story front matter: %w", err)
	}
	var keys map[string]any
	if err := toml.Unmarshal([]byte(front), &keys); err == nil {
		if id, ok := keys["id"]; ok && id == "" {
			return StoryFile{}, fmt.Errorf("story front matter: %w", idNotMinted(""))
		}
	}
	st.Title = strings.TrimSpace(st.Title)
	if st.Member == "" {
		st.Member = "self"
	}
	if err := st.check(); err != nil {
		return StoryFile{}, fmt.Errorf("story front matter: %w", err)
	}
	st.Body = strings.TrimSpace(body)
	if sections := parseSections(st.Body); len(sections) > 0 {
		st.Sections = sections
	}
	return st, nil
}

// DeriveSections discards client-supplied field values at the wire boundary.
func (st *StoryFile) DeriveSections() { st.Sections = parseSections(st.Body) }

// parseSections reads the ## sections of a story body into fields; the body
// itself is kept whole. It never refuses a file: a heading inside a fenced
// code block is text, a heading whose field would shadow front-matter
// metadata (title, tags, ...) stays body text only, and a repeated heading
// gathers every occurrence, in order, into its one field. Whether the result
// has the sections a kind needs is the fields gate's to say.
func parseSections(body string) map[string]string {
	sections := map[string][]string{}
	var order []string
	current := ""
	fence := ""
	for _, line := range strings.Split(body, "\n") {
		if t := strings.TrimSpace(line); strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			switch {
			case fence == "":
				fence = t[:3]
			case strings.HasPrefix(t, fence):
				fence = ""
			}
		}
		if m := headingShape.FindStringSubmatch(line); m != nil && fence == "" {
			current = kernel.SectionField(m[1])
			if current == "" || slices.Contains(kernel.ReservedFields, current) {
				current = ""
				continue
			}
			if _, seen := sections[current]; !seen {
				order = append(order, current)
			}
			sections[current] = append(sections[current], "")
			continue
		}
		if current != "" {
			parts := sections[current]
			parts[len(parts)-1] += line + "\n"
		}
	}
	out := map[string]string{}
	for _, name := range order {
		var texts []string
		for _, part := range sections[name] {
			if text := strings.TrimSpace(part); text != "" {
				texts = append(texts, text)
			}
		}
		if len(texts) > 0 {
			out[name] = strings.Join(texts, "\n\n")
		}
	}
	return out
}

// check is what every story must satisfy, from a file or from a caller of
// NewStory: a title, plain names, a well-formed id, and state = "done" only
// for a bootstrap story with its landed revision.
func (st StoryFile) check() error {
	if strings.TrimSpace(st.Title) == "" {
		return errors.New("title is required")
	}
	for key, v := range map[string]string{"member": st.Member, "workflow": st.Workflow, "origin": st.Origin} {
		if v != "" && !nameShape.MatchString(v) {
			return fmt.Errorf("%s %q must be a plain name", key, v)
		}
	}
	if st.Category != "" && !kernel.ValidLabel(st.Category) {
		return fmt.Errorf("category %q must be a plain name", st.Category)
	}
	if st.Risk != "" && kernel.Level(st.Risk, "") < 0 {
		return fmt.Errorf("risk %q must be low, medium or high", st.Risk)
	}
	for i, tag := range st.Tags {
		switch {
		case !kernel.ValidLabel(tag):
			return fmt.Errorf("tag %q must be a plain name (letters, digits and . _ - : /)", tag)
		case slices.Contains(st.Tags[:i], tag):
			return fmt.Errorf("tag %q is given twice", tag)
		}
	}
	if st.ID != "" {
		if _, ok := ledger.ParseID(st.ID); !ok {
			return idNotMinted(st.ID)
		}
	}
	switch {
	case st.State != "" && st.State != StateDone:
		return fmt.Errorf("state %q: only \"done\" may be given, for a bootstrap story", st.State)
	case st.State == StateDone && st.Origin != OriginBootstrap:
		return errors.New("state = \"done\" is only for origin = \"bootstrap\" (work that landed before Satelle recorded it)")
	case st.State == StateDone && st.Revision == "":
		return errors.New("state = \"done\" needs revision, the landed commit")
	case st.Revision != "" && st.State != StateDone:
		return errors.New("revision is only given with state = \"done\"")
	case st.Revision != "" && !revisionShape.MatchString(st.Revision):
		return fmt.Errorf("revision %q must be a hex commit ID", st.Revision)
	}
	return nil
}

// Fields are the item fields a story carries; field gates check them. Its
// tags and category are kept on the item itself (Item.FieldValues).
func (st StoryFile) Fields() map[string]string {
	fields := map[string]string{"title": st.Title}
	for k, v := range st.Sections {
		fields[k] = v
	}
	for k, v := range map[string]string{"body": st.Body, "origin": st.Origin} {
		if v != "" {
			fields[k] = v
		}
	}
	return fields
}

// DigestFormat is the version of the content representation Digest hashes.
// Format 1 (before tags and categories) hashed the Go struct of the day;
// HasDigest still recognises it, so stories raised then stay identified.
const DigestFormat = 2

// Digest identifies the story's content: everything but the written-back ID
// and where it was read from, so the same story is not raised twice. It
// hashes an explicit, versioned representation (format 2): the front matter
// and the body as written, from which every section is derived.
func (st StoryFile) Digest() string {
	if st.Member == "" {
		st.Member = "self"
	}
	tags := st.Tags
	if tags == nil {
		tags = []string{}
	}
	return digest(storyContent{Format: DigestFormat, Title: st.Title, Member: st.Member, Workflow: st.Workflow,
		Origin: st.Origin, State: st.State, Revision: st.Revision, Tags: tags, Category: st.Category, Risk: st.Risk, Body: st.Body})
}

// storyContent is the format 2 content representation: explicit JSON keys,
// so a change to StoryFile never changes a story's digest.
type storyContent struct {
	Format   int      `json:"format"`
	Title    string   `json:"title"`
	Member   string   `json:"member"`
	Workflow string   `json:"workflow"`
	Origin   string   `json:"origin"`
	State    string   `json:"state"`
	Revision string   `json:"revision"`
	Tags     []string `json:"tags"`
	Category string   `json:"category"`
	// Risk is omitted when empty, so a story without one keeps the digest
	// it was raised with before the key existed.
	Risk string `json:"risk,omitempty"`
	Body string `json:"body"`
}

// legacyDigest is the format 1 digest a story without tags, category or risk
// was raised with before format 2: the JSON of the StoryFile struct of that
// day, whose Intent and Acceptance were its ## Intent and ## Acceptance
// sections (headings compared in lower case, the first of each). A labelled
// story, or one with a risk, cannot have been raised then, so it has none.
func (st StoryFile) legacyDigest() (string, bool) {
	if len(st.Tags) > 0 || st.Category != "" || st.Risk != "" {
		return "", false
	}
	if st.Member == "" {
		st.Member = "self"
	}
	sections := map[string]*strings.Builder{}
	var current *strings.Builder
	for _, line := range strings.Split(st.Body, "\n") {
		if m := headingShape.FindStringSubmatch(line); m != nil {
			current = nil
			if name := strings.ToLower(m[1]); (name == "intent" || name == "acceptance") && sections[name] == nil {
				current = &strings.Builder{}
				sections[name] = current
			}
			continue
		}
		if current != nil {
			current.WriteString(line + "\n")
		}
	}
	text := func(name string) string {
		if b := sections[name]; b != nil {
			return strings.TrimSpace(b.String())
		}
		return ""
	}
	return digest(struct {
		ID, Title, Member, Workflow, Origin, State, Revision, Source string
		Intent, Acceptance, Body                                     string
	}{"", st.Title, st.Member, st.Workflow, st.Origin, st.State, st.Revision, "", text("intent"), text("acceptance"), st.Body}), true
}

// HasDigest reports whether sum is this story's content digest in any
// format: format 2, or format 1 for a story without tags or category. Every
// comparison of a file with a recorded digest uses it.
func (st StoryFile) HasDigest(sum string) bool {
	if sum == "" {
		return false
	}
	if st.Digest() == sum {
		return true
	}
	legacy, ok := st.legacyDigest()
	return ok && legacy == sum
}

// Finished is "done" or "cancelled" for a finished item, else "".
func (it *Item) Finished() string {
	switch {
	case it.Cancelled:
		return "cancelled"
	case it.Done:
		return StateDone
	}
	return ""
}

// Holds reports whether the story file st is still the story it was raised
// as: it carries its id or, carrying none, content matching the digest
// recorded at raising. story done writes back, and story archive deletes,
// only a file that holds its story; the error says what the file holds
// instead (another story, or content changed since it was raised).
func (st StoryFile) Holds(it *Item) error {
	switch {
	case st.ID != "" && st.ID != it.ID:
		return fmt.Errorf("now holds story %s, not %s", st.ID, it.ID)
	case st.ID == "" && it.SourceDigest != "" && !st.HasDigest(it.SourceDigest):
		return fmt.Errorf("no longer holds the story raised from it as %s (its content changed)", it.ID)
	}
	return nil
}

// StoryFromItem is the story file the ledger holds for a raised story, for
// satelle story export: front matter id, title, member, workflow, origin,
// category and tags, and the body as it was raised, from which every section
// field and the criteria are derived again. An item raised with no body (a
// jidoka correction story) gets each section field as its ## section: the
// kind's declared sections first, in order, under their declared headings,
// then the rest by name, with the criteria numbered 1., 2., ... as AC1, AC2.
func StoryFromItem(it *Item, shape kernel.Shape) StoryFile {
	st := StoryFile{ID: it.ID, Title: it.Fields["title"], Member: cmpOr(it.Member, "self"), Workflow: it.Workflow,
		Origin: it.Fields["origin"], Category: it.Category, Tags: slices.Clone(it.Tags), Risk: it.Risk, Body: it.Fields["body"]}
	if st.Body == "" {
		st.Body = renderSections(it, shape)
	}
	if sections := parseSections(st.Body); len(sections) > 0 {
		st.Sections = sections
	}
	return st
}

// renderSections writes an item's section fields as ## sections.
func renderSections(it *Item, shape kernel.Shape) string {
	headings := map[string]string{}
	var order []string
	for _, sec := range shape.Sections {
		if f := kernel.SectionField(sec.Heading); f != "" && headings[f] == "" {
			headings[f] = sec.Heading
			order = append(order, f)
		}
	}
	var rest []string
	for f := range it.Fields {
		if headings[f] == "" && !slices.Contains(kernel.ReservedFields, f) {
			rest = append(rest, f)
		}
	}
	slices.Sort(rest)
	criteria := ""
	if shape.Criteria != "" {
		criteria = kernel.SectionField(shape.Criteria)
	}
	var parts []string
	for _, f := range append(order, rest...) {
		text := strings.TrimSpace(it.Fields[f])
		if f == criteria && len(it.Criteria) > 0 {
			var items []string
			for i, c := range it.Criteria {
				items = append(items, fmt.Sprintf("%d. %s", i+1, c.Text))
			}
			text = strings.Join(items, "\n")
		}
		if text == "" {
			continue
		}
		heading := headings[f]
		if heading == "" {
			heading = strings.ReplaceAll(f, "-", " ")
			heading = strings.ToUpper(heading[:1]) + heading[1:]
		}
		parts = append(parts, "## "+heading+"\n"+text)
	}
	return strings.Join(parts, "\n\n")
}

// Render writes the story back as a story file (used by tests and tools).
func (st StoryFile) Render() []byte {
	var b bytes.Buffer
	b.WriteString("+++\n")
	if err := toml.NewEncoder(&b).Encode(struct {
		ID       string   `toml:"id,omitempty"`
		Title    string   `toml:"title"`
		Member   string   `toml:"member,omitempty"`
		Workflow string   `toml:"workflow,omitempty"`
		Origin   string   `toml:"origin,omitempty"`
		State    string   `toml:"state,omitempty"`
		Revision string   `toml:"revision,omitempty"`
		Category string   `toml:"category,omitempty"`
		Tags     []string `toml:"tags,omitempty"`
		Risk     string   `toml:"risk,omitempty"`
	}{st.ID, st.Title, st.Member, st.Workflow, st.Origin, st.State, st.Revision, st.Category, st.Tags, st.Risk}); err != nil {
		panic(err) // strings only
	}
	b.WriteString("+++\n")
	b.WriteString(st.Body)
	b.WriteString("\n")
	return b.Bytes()
}

// WithID writes id into a story file's front matter as its first key, keeping
// the rest of the file byte for byte. story new uses it after raising.
func WithID(data []byte, id string) ([]byte, error) {
	if _, ok := ledger.ParseID(id); !ok {
		return nil, fmt.Errorf("id %q is not <prefix>_<8 hex>", id)
	}
	text := string(data)
	nl := "\n"
	if strings.HasPrefix(text, "+++\r\n") {
		nl = "\r\n"
	} else if !strings.HasPrefix(text, "+++\n") {
		return nil, errors.New("story file must start with a +++ line opening its TOML front matter")
	}
	return []byte("+++" + nl + "id = \"" + id + "\"" + nl + text[len("+++"+nl):]), nil
}

// WithDone writes state = "done" and revision = "REV" into a story file's
// front matter, replacing those keys where present and otherwise adding them
// at the end of the front matter; the rest is kept byte for byte.
func WithDone(data []byte, revision string) ([]byte, error) {
	if !revisionShape.MatchString(revision) {
		return nil, fmt.Errorf("revision %q must be a hex commit ID", revision)
	}
	before, err := ParseStory(data)
	if err != nil {
		return nil, err
	}
	out, err := withDone(data, revision)
	if err != nil {
		return nil, err
	}
	// The result must parse to the same story, done at revision: a line inside
	// a multiline value, or any surprise, leaves the file untouched.
	after, err := ParseStory(out)
	if err != nil {
		return nil, fmt.Errorf("the edited front matter does not parse: %w", err)
	}
	want := before
	want.State, want.Revision = StateDone, revision
	if !reflect.DeepEqual(after, want) {
		return nil, errors.New("the edit would change more than state and revision")
	}
	return out, nil
}

func withDone(data []byte, revision string) ([]byte, error) {
	text := string(data)
	nl := "\n"
	if strings.HasPrefix(text, "+++\r\n") {
		nl = "\r\n"
	} else if !strings.HasPrefix(text, "+++\n") {
		return nil, errors.New("story file must start with a +++ line opening its TOML front matter")
	}
	lines := strings.SplitAfter(text, "\n")
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], "\r\n") == "+++" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, errors.New("story file front matter is not closed by a +++ line")
	}
	set := map[string]string{"state": StateDone, "revision": revision}
	var out []string
	out = append(out, lines[0])
	inString := "" // the multiline string delimiter we are inside, if any
	for _, l := range lines[1:end] {
		wasIn := inString != ""
		for _, delim := range []string{`"""`, "'''"} {
			n := strings.Count(l, delim)
			switch {
			case inString == delim && n%2 == 1:
				inString = ""
			case inString == "" && n%2 == 1:
				inString = delim
			}
		}
		key, _, _ := strings.Cut(l, "=")
		if v, ok := set[strings.TrimSpace(key)]; ok && !wasIn && !strings.HasPrefix(strings.TrimSpace(l), "#") {
			out = append(out, strings.TrimSpace(key)+" = \""+v+"\""+nl)
			delete(set, strings.TrimSpace(key))
			continue
		}
		out = append(out, l)
	}
	for _, k := range []string{"state", "revision"} {
		if v, ok := set[k]; ok {
			out = append(out, k+" = \""+v+"\""+nl)
		}
	}
	out = append(out, lines[end:]...)
	return []byte(strings.Join(out, "")), nil
}

func requireIntake(auth kernel.Authority, actor string) error {
	p, ok := auth[actor]
	if actor == "" || !ok {
		return fmt.Errorf("principal %q is not declared; a person adds principals at the hub", actor)
	}
	if !slices.Contains(p.Roles, IntakeRole) && !slices.Contains(p.Roles, OrchestratorRole) {
		return fmt.Errorf("principal %q lacks role intake, which story new needs; the owner grants it with satelle principal add %s --kind %s --roles %s",
			actor, actor, map[bool]string{true: "person", false: "agent"}[p.Person], strings.Join(append(slices.Clone(p.Roles), IntakeRole), ","))
	}
	return nil
}

// requirePerson checks that actor is a person principal holding role.
func requirePerson(auth kernel.Authority, actor, role, act string) error {
	p, ok := auth[actor]
	switch {
	case actor == "" || !ok:
		return fmt.Errorf("principal %q is not declared; %s needs a person with role %s", actor, act, role)
	case !p.Person:
		return fmt.Errorf("principal %q is an agent; %s is a person's act (role %s)", actor, act, role)
	case !slices.Contains(p.Roles, role):
		return fmt.Errorf("principal %q lacks role %s, which %s needs", actor, role, act)
	}
	return nil
}

// NewStory raises a story: it mints sto_<8 hex> (or the prefix the applied
// policy declares for kind story) and records story.new with the raiser's
// actor kind, session and host and the story file's source and digest. A
// file already raised (same ID, path or content) is refused. With no applied
// policy, or none with a workflow for stories, the story waits unplaced;
// otherwise it is placed at its workflow's start station. A bootstrap story
// with state = "done" is recorded as landed by the owner and never placed.
// Acceptance is frozen from here (SPEC 11).
func (f *Factory) NewStory(actor string, st StoryFile) (Result, error) {
	if st.Member == "" {
		st.Member = "self"
	}
	if err := st.check(); err != nil {
		return Result{}, fmt.Errorf("story: %w", err)
	}
	var r Result
	now := f.now().UnixMilli()
	asked := st.FollowUpOf
	err := f.update(func(s *State) error {
		r, st.overLimit, st.FollowUpOf = Result{}, "", asked
		if !s.Blank {
			return errors.New("this ledger runs the v2 compiled substrate; story new needs a ledger created by satelle init")
		}
		if err := requireIntake(s.Authority, actor); err != nil {
			return err
		}
		if err := s.resolveFollowUp(actor, &st, now); err != nil {
			return err
		}
		if st.State == StateDone {
			if err := requirePerson(s.Authority, actor, "owner", "recording a bootstrap story as done"); err != nil {
				return err
			}
		}
		if st.ID != "" {
			// Only the ledger mints IDs: a file's id names a story already
			// raised (a duplicate) or nothing the ledger may accept.
			// Another kind's item (a request, a candidate) is no story the
			// file could name, and a foreign prefix is not a story id.
			if ledger.CheckPrefix(StoryKind, s.Prefix(StoryKind), st.ID) != nil {
				return idNotMinted(st.ID)
			}
			if other := s.Items[st.ID]; other.InInbox() {
				return fmt.Errorf("story %s (%q) is already raised and waits in the inbox; the file carries its id: use satelle story revise FILE --why REASON to revise it", st.ID, other.Fields["title"])
			} else if other != nil && other.Kind == StoryKind {
				return fmt.Errorf("story %s (%q) is already raised; the file carries its id", st.ID, other.Fields["title"])
			}
			return idNotMinted(st.ID)
		}
		// The first item by ID that names the file or its content: the
		// story's digests are computed once, not once per item, and the
		// items are not sorted (story sto_01d454b7).
		digest := st.Digest()
		legacy, hasLegacy := st.legacyDigest()
		bySource := st.Source != "" && st.Source != "-"
		first, sameSource := "", false
		for id, other := range s.Items {
			if first != "" && id > first {
				continue
			}
			switch {
			case bySource && other.Source == st.Source:
				first, sameSource = id, true
			case other.SourceDigest != "" && (other.SourceDigest == digest || hasLegacy && other.SourceDigest == legacy):
				first, sameSource = id, false
			}
		}
		if first != "" && sameSource {
			note := ""
			if finished := s.Items[first].Finished(); finished != "" {
				note = fmt.Sprintf(" (%s; its file may have been archived, and satelle story export %s writes it out again)", finished, first)
			}
			return fmt.Errorf("%s was already raised as %s%s; a path is raised once: use a new file name for a new story", st.Source, first, note)
		}
		if first != "" {
			return fmt.Errorf("the same story was already raised as %s", first)
		}
		if p := s.Policy; p != nil {
			if _, ok := p.Members[st.Member]; !ok {
				return fmt.Errorf("member %q is not declared in the applied policy %s (members: %s)",
					st.Member, short(p.Revision), strings.Join(slices.Sorted(maps.Keys(p.Members)), ", "))
			}
		}
		if err := kernel.CheckServiceTags(st.Member, s.Policy.MemberServices(st.Member), st.Tags); err != nil {
			return err
		}
		workflow := ""
		if st.State != StateDone {
			var err error
			if workflow, err = s.Policy.workflowFor(StoryKind, st.Member, st.Category, st.Workflow); err != nil {
				return err
			}
		}
		names := storyNames(st)
		if it := s.Items[st.Superseding]; it != nil {
			names = append(names, itemNames(it)...)
		}
		if cycle := s.dependencyCycle("", names, st.Fields(), st.Tags); cycle != nil {
			return cycleError(st.Source, cycle)
		}
		if err := s.checkOpenLimit(actor, &st); err != nil {
			return err
		}
		if st.Superseding != "" {
			if err := s.checkSupersedable(actor, st.Superseding, now); err != nil {
				return err
			}
		}
		var err error
		if r, err = s.raiseStory(actor, st, workflow); err != nil {
			return err
		}
		if st.Superseding != "" {
			s.cancelSuperseded(actor, st.Superseding, r.ID)
		}
		return nil
	})
	return r, err
}

// raiseStory is also used for kernel-created follow-ups, atomically with
// the verdict that raised them. External intake checks belong in NewStory.
func (s *State) raiseStory(actor string, st StoryFile, workflow string) (Result, error) {
	sum := st.Digest()
	if st.ID != "" {
		return Result{}, idNotMinted(st.ID)
	}
	id, err := s.newID(s.Prefix(StoryKind))
	if err != nil {
		return Result{}, err
	}
	it := &Item{ID: id, Kind: StoryKind, Member: st.Member, Workflow: st.Workflow, Fields: st.Fields(),
		Source: st.Source, SourceDigest: sum, Tags: withFollowUpTag(st.Tags, st.FollowUpOf), Category: st.Category, Risk: st.Risk,
		FollowUpOf: st.FollowUpOf, Supersedes: st.Superseding}
	s.Items[id] = it
	raised := map[string]any{
		"member": st.Member, "workflow": st.Workflow, "fields": digest(it.Fields),
		"source": st.Source, "sha256": sum}
	if len(it.Tags) > 0 {
		raised["tags"] = it.Tags
	}
	if it.Category != "" {
		raised["category"] = it.Category
	}
	if st.Superseding != "" {
		raised["superseding"] = st.Superseding
	}
	if st.FollowUpOf != "" {
		raised["follow_up_of"] = st.FollowUpOf
	}
	if it.Risk != "" {
		raised["risk"] = it.Risk
	}
	unconfirmed := s.raisedUnconfirmed(actor, st)
	if unconfirmed {
		raised["unconfirmed"] = true
	}
	if st.overLimit != "" {
		raised["over_limit"] = st.overLimit
	}
	s.record(actor, "story.new", id, "", mustJSON(raised))
	if unconfirmed {
		s.markUnconfirmed(actor, it)
		it.Unconfirmed.OverLimit = st.overLimit
	}
	switch {
	case st.State == StateDone:
		markDone(s, actor, it, st.Revision)
	case st.Park:
		s.parkAtSubmission(actor, it)
	case workflow != "":
		s.submitInbox(actor, it, workflow)
	}
	return Result{ID: id, Item: it}, nil
}

// RecordDone records a bootstrap story that was raised before its work was
// known to have landed as done at revision. Only the owner (a person) may.
func (f *Factory) RecordDone(actor, id, revision string) (*Item, error) {
	if !revisionShape.MatchString(revision) {
		return nil, fmt.Errorf("revision %q must be a hex commit ID", revision)
	}
	var out *Item
	err := f.update(func(s *State) error {
		out = nil
		if err := requirePerson(s.Authority, actor, "owner", "recording a bootstrap story as done"); err != nil {
			return err
		}
		it := s.Items[id]
		switch {
		case it == nil || it.Kind == "":
			return fmt.Errorf("no kernel item %s", id)
		case it.Fields["origin"] != OriginBootstrap:
			return fmt.Errorf("%s is not a bootstrap story; only work that landed before Satelle recorded it is closed this way", id)
		case it.Done:
			return fmt.Errorf("%s is already done at %s", id, it.Revision)
		case it.Lease != nil:
			return fmt.Errorf("%s is leased", id)
		}
		markDone(s, actor, it, revision)
		out = cloneItem(it)
		return nil
	})
	return out, err
}

func markDone(s *State, actor string, it *Item, revision string) {
	it.Done, it.Revision = true, revision
	s.recordLanding(it.Member, revision, false)
	if flow, ok := s.Policy.Workflow(it.Workflow); ok && it.Station != "" {
		it.Route = Route(flow)
	}
	s.record(actor, OpStoryDone, it.ID, it.Station, mustJSON(map[string]string{
		"origin": OriginBootstrap, "revision": revision, "recorded_by": "owner"}))
}

// Stories lists the kernel stories in the order they were raised.
func (s *State) Stories() []*Item {
	raised := map[string]uint64{}
	for _, r := range s.IndexByOperation("story.new", OpStoryImport) {
		raised[r.Item] = r.Sequence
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
