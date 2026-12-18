package migrate

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/v1x"
)

type Repo struct {
	Root     string
	From     string
	StateDir string
	DataDir  string
	Members  []string
	Applied  bool
	Carried  func(v1id string) string
}

type Story struct {
	V1ID     string   `json:"v1_id"`
	Status   string   `json:"status"`
	Title    string   `json:"title"`
	Member   string   `json:"member"`
	V1Repo   string   `json:"v1_repo,omitempty"`
	Category string   `json:"category,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Events   int      `json:"events"`
	Verified bool     `json:"verified"`
	Summary  string   `json:"history_summary"`
	Carried  string   `json:"carried_as,omitempty"`
	item     v1x.Item
	created  time.Time
}

type Skipped struct {
	V1ID  string `json:"v1_id"`
	Title string `json:"title"`
	Why   string `json:"why"`
}

type RepoPlan struct {
	Root    string    `json:"root"`
	From    string    `json:"v1_checkout"`
	Ledger  string    `json:"v1_ledger"`
	Archive string    `json:"host_archive,omitempty"`
	Applied bool      `json:"policy_applied"`
	Drafts  string    `json:"drafts,omitempty"`
	Stories []Story   `json:"stories"`
	Skipped []Skipped `json:"skipped,omitempty"`
	Closed  int       `json:"closed"`
	Other   int       `json:"other_kinds"`
}

const PortedByAgent = "It writes and removes no process file: an agent ports the factory's workflows, gates, skills and principles by reviewing the 1.x .satelle against the Satelle 2 substrate (satelle help start)."

func DraftDir(root string) string {
	return filepath.Join(root, ".satelle", "runtime", "migrate", "1x-stories")
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func samePath(p string) string {
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

func (r Repo) Plan() (*RepoPlan, error) {
	root, err := filepath.Abs(r.Root)
	if err != nil {
		return nil, err
	}
	from, err := filepath.Abs(cmpOr(r.From, root))
	if err != nil {
		return nil, err
	}
	p := &RepoPlan{Root: root, From: from, Applied: r.Applied, Stories: []Story{}}
	if !r.Applied {
		p.Drafts = DraftDir(root)
	}
	p.Ledger, p.Archive = r.findLedger(from)
	if p.Ledger == "" {
		where := []string{r.StateDir}
		for _, rec := range ReadRecords(r.DataDir) {
			if rec.StateTo != "" {
				where = append(where, rec.StateTo)
			}
		}
		return nil, &Refusal{Reason: fmt.Sprintf("no Satelle 1.x ledger names %s: none of %s holds a project whose repo.path is it; --from names the 1.x checkout when the 1.x factory was elsewhere", from, strings.Join(where, ", "))}
	}
	items, err := readLedger(p.Ledger)
	if err != nil {
		return nil, err
	}
	members := r.Members
	if len(members) == 0 {
		members = v1Members(from)
	}
	for _, it := range items {
		s, closed, why := story(it, members)
		switch {
		case s.V1ID == "":
			p.Other++
		case why != "":
			p.Skipped = append(p.Skipped, Skipped{V1ID: s.V1ID, Title: s.Title, Why: why})
		case closed:
			p.Closed++
		default:
			if r.Carried != nil {
				s.Carried = r.Carried(s.V1ID)
			}
			p.Stories = append(p.Stories, s)
		}
	}
	slices.SortStableFunc(p.Stories, func(a, b Story) int {
		if c := a.created.Compare(b.created); c != 0 {
			return c
		}
		return strings.Compare(a.V1ID, b.V1ID)
	})
	return p, nil
}

func (r Repo) findLedger(from string) (string, string) {
	type place struct{ state, archive string }
	places := []place{{r.StateDir, ""}}
	records := ReadRecords(r.DataDir)
	for i := len(records) - 1; i >= 0; i-- {
		if rec := records[i]; rec.StateTo != "" {
			places = append(places, place{rec.StateTo, rec.Archive})
		}
	}
	want := samePath(from)
	for _, pl := range places {
		if pl.state == "" {
			continue
		}
		best, most := "", -1
		entries, _ := os.ReadDir(pl.state)
		for _, e := range entries {
			ledger := filepath.Join(pl.state, e.Name(), "ledger")
			if !e.IsDir() || !isDir(ledger) {
				continue
			}
			data, err := os.ReadFile(filepath.Join(pl.state, e.Name(), "repo.path"))
			if err != nil || samePath(strings.TrimSpace(string(data))) != want {
				continue
			}
			files, _ := filepath.Glob(filepath.Join(ledger, "*.jsonl"))
			if len(files) > most {
				best, most = ledger, len(files)
			}
		}
		if best != "" {
			return best, pl.archive
		}
	}
	return "", ""
}

func v1Members(from string) []string {
	var repos v1Repos
	_ = readTOML(filepath.Join(from, ".satelle", "repos.toml"), &repos)
	return append([]string{"self"}, slices.Sorted(maps.Keys(repos.Repos))...)
}

func readLedger(dir string) ([]v1x.Item, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	var out []v1x.Item
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		it := v1x.Item{Summary: v1x.Summary{ID: strings.TrimSuffix(filepath.Base(file), ".jsonl")}}
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 0, 1<<20), v1x.MaxLine)
		for n := 1; sc.Scan(); n++ {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			var e v1x.Event
			if err := json.Unmarshal(line, &e); err != nil {
				return nil, fmt.Errorf("%s line %d: %w", file, n, err)
			}
			it.Events = append(it.Events, e)
		}
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if len(it.Events) > 0 && it.Events[0].Item != "" {
			it.Summary.ID = it.Events[0].Item
		}
		out = append(out, it)
	}
	return out, nil
}

type v1Fields struct {
	Kind, Title, Body, Category, Status, Repo, To *string
	Criteria, Tags                                *[]string
	Terminal                                      bool
}

func fieldsOf(payload json.RawMessage) v1Fields {
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(payload, &raw)
	var f v1Fields
	text := func(key string) *string {
		var v string
		if json.Unmarshal(raw[key], &v) != nil {
			return nil
		}
		return &v
	}
	list := func(key string) *[]string {
		var v []string
		if json.Unmarshal(raw[key], &v) != nil || raw[key] == nil {
			return nil
		}
		return &v
	}
	f.Kind, f.Title, f.Body, f.Category, f.Status, f.Repo, f.To = text("kind"), text("title"), text("body"), text("category"), text("status"), text("repo"), text("to")
	f.Criteria, f.Tags = list("criteria"), list("tags")
	_ = json.Unmarshal(raw["terminal"], &f.Terminal)
	return f
}

var idShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

func story(it v1x.Item, members []string) (Story, bool, string) {
	sum := &it.Summary
	var repo string
	closed := false
	var transitions []string
	counts := map[string]int{}
	var created time.Time
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	for _, e := range it.Events {
		f := fieldsOf(e.Payload)
		switch e.Kind {
		case "item.created", "item.updated":
			set(&sum.Kind, f.Kind)
			set(&sum.Title, f.Title)
			set(&sum.Body, f.Body)
			set(&sum.Category, f.Category)
			set(&sum.Status, f.Status)
			set(&repo, f.Repo)
			if f.Criteria != nil {
				sum.Criteria = *f.Criteria
			}
			if f.Tags != nil {
				sum.Tags = *f.Tags
			}
			if e.Kind == "item.created" {
				created = e.At
				transitions = append(transitions, fmt.Sprintf("- %s raised (%s)", stamp(e.At), cmpOr(sum.Status, "no status")))
			}
		case "item.transitioned":
			from := sum.Status
			set(&sum.Status, f.To)
			closed = f.Terminal
			transitions = append(transitions, fmt.Sprintf("- %s %s to %s", stamp(e.At), cmpOr(from, "no status"), cmpOr(sum.Status, "no status")))
		default:
			counts[e.Kind]++
		}
	}
	if len(it.Events) > 0 {
		sum.HeadHash = it.Events[len(it.Events)-1].Hash
	}
	if sum.Kind != factory.StoryKind && (sum.Kind != "" || !strings.HasPrefix(sum.ID, "sto_")) {
		return Story{}, false, ""
	}
	named := Story{V1ID: sum.ID, Title: it.Title()}
	if !idShape.MatchString(sum.ID) {
		return named, false, fmt.Sprintf("id %q is not a plain name", sum.ID)
	}
	if closed || factory.ImportedState(sum.Status) != factory.StateOpen {
		return named, true, ""
	}
	member := memberOf(repo, members)
	if member == "" {
		return named, false, fmt.Sprintf("its 1.x repo %q names no member of this factory (%s)", repo, strings.Join(members, ", "))
	}
	verr := it.Verify()
	s := Story{V1ID: sum.ID, Status: cmpOr(sum.Status, "none"), Title: it.Title(), Member: member, V1Repo: repo,
		Category: sum.Category, Tags: sum.Tags, Events: len(it.Events), Verified: verr == nil, item: it, created: created}
	s.Summary = historySummary(s, verr, transitions, counts)
	return s, false, ""
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "(no time)"
	}
	return t.UTC().Format(time.RFC3339)
}

func memberOf(repo string, members []string) string {
	repo = strings.TrimSuffix(strings.TrimSpace(repo), ".git")
	if repo == "" || repo == "self" {
		if slices.Contains(members, "self") {
			return "self"
		}
		return ""
	}
	for _, m := range members {
		if repo == m || strings.HasSuffix(repo, "/"+m) || strings.HasSuffix(repo, ":"+m) {
			return m
		}
	}
	return ""
}

const maxTransitions = 20

func historySummary(s Story, verr error, transitions []string, counts map[string]int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Carried from Satelle 1.x story %s, status %s, %d events", s.V1ID, s.Status, s.Events)
	if s.V1Repo != "" {
		fmt.Fprintf(&b, ", repo %s", s.V1Repo)
	}
	if verr == nil {
		b.WriteString("; its hash chain verifies.\n")
	} else {
		fmt.Fprintf(&b, "; its hash chain does not verify (%v).\n", verr)
	}
	if len(transitions) > maxTransitions {
		fmt.Fprintf(&b, "- %d earlier moves\n", len(transitions)-maxTransitions)
		transitions = transitions[len(transitions)-maxTransitions:]
	}
	for _, t := range transitions {
		b.WriteString(t + "\n")
	}
	if len(counts) > 0 {
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(counts)) {
			parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
		}
		fmt.Fprintf(&b, "- also recorded: %s\n", strings.Join(parts, ", "))
	}
	return strings.TrimSpace(b.String())
}

func (p *RepoPlan) Pending() []Story {
	var out []Story
	for _, s := range p.Stories {
		if s.Carried == "" {
			out = append(out, s)
		}
	}
	return out
}

func (p *RepoPlan) Print(w io.Writer) {
	fmt.Fprintf(w, "Satelle 1.x ledger of %s: %s", p.From, p.Ledger)
	if p.Archive != "" {
		fmt.Fprintf(w, " (archived by satelle migrate host in %s)", p.Archive)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "open 1.x stories it carries into the Satelle 2 inbox of %s, each unconfirmed (%d):\n", p.Root, len(p.Stories))
	for _, s := range p.Stories {
		line := fmt.Sprintf("  %s   %s   member %s   %s", s.V1ID, s.Status, s.Member, s.Title)
		if s.Carried != "" {
			line += "   (already carried as " + s.Carried + ")"
		}
		fmt.Fprintln(w, line)
	}
	if len(p.Skipped) > 0 {
		fmt.Fprintln(w, "1.x items it does not carry:")
		for _, s := range p.Skipped {
			fmt.Fprintf(w, "  %s   %s: %s\n", s.V1ID, s.Title, s.Why)
		}
	}
	fmt.Fprintf(w, "closed 1.x stories stay in the 1.x history: %d; 1.x items of other kinds are not carried: %d\n", p.Closed, p.Other)
	fmt.Fprintln(w, PortedByAgent)
	if !p.Applied {
		fmt.Fprintf(w, "No Satelle 2 policy is applied in %s yet: the process must be ported and applied (satelle policy apply) before the stories are raised. Until then satelle migrate repo writes them as story drafts under %s; run it again once the policy is applied to raise them.\n", p.Root, p.Drafts)
	}
}

func (p *RepoPlan) WriteDrafts() ([]string, error) {
	if err := os.MkdirAll(p.Drafts, 0o755); err != nil {
		return nil, err
	}
	var out []string
	for _, s := range p.Pending() {
		path := filepath.Join(p.Drafts, s.V1ID+".md")
		if err := os.WriteFile(path, storyDraft(s), 0o644); err != nil {
			return out, err
		}
		out = append(out, path)
	}
	return out, nil
}

func (p *RepoPlan) Imports(put func([]byte) (string, error)) ([]factory.Import, error) {
	var out []factory.Import
	for _, s := range p.Pending() {
		history, err := s.item.History(s.Verified)
		if err != nil {
			return nil, err
		}
		sum, err := put(history)
		if err != nil {
			return nil, err
		}
		out = append(out, factory.Import{V1ID: s.V1ID, Title: s.Title, Body: s.item.Body(), Criteria: s.item.Criteria(),
			Member: s.Member, Status: s.Status, History: sum, Unverified: !s.Verified, Inbox: true, Summary: s.Summary})
	}
	return out, nil
}

var labelShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._/-]*$`)

var storyCategories = []string{"feature", "fix", "chore", "docs", "process"}

func storyDraft(s Story) []byte {
	tags := []string{"v1:" + s.V1ID}
	if labelShape.MatchString("v1-status:" + s.Status) {
		tags = append(tags, "v1-status:"+s.Status)
	}
	category := s.Category
	switch {
	case slices.Contains(storyCategories, category):
	case category == "bug" || category == "defect":
		category = "fix"
	default:
		if category != "" && labelShape.MatchString("v1-category:"+category) {
			tags = append(tags, "v1-category:"+category)
		}
		category = "feature"
	}
	for _, t := range s.Tags {
		if labelShape.MatchString(t) && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	quoted := make([]string, len(tags))
	for i, t := range tags {
		quoted[i] = tomlQuote(t)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "+++\ntitle = %s\nmember = %s\ncategory = %s\ntags = [%s]\n+++\n", tomlQuote(strings.TrimSpace(s.Title)), tomlQuote(s.Member), tomlQuote(category), strings.Join(quoted, ", "))
	fmt.Fprintf(&b, "## Description\n%s\n", cmpOr(strings.TrimSpace(s.item.Body()), "Carried from Satelle 1.x story "+s.V1ID+", which had no description."))
	b.WriteString("\n## Acceptance criteria\n")
	criteria := s.item.Criteria()
	if len(criteria) == 0 {
		b.WriteString("1. Given the 1.x story " + s.V1ID + " had no criteria, when it is revised, then its criteria are written here.\n")
	}
	for i, c := range criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, strings.Join(strings.Fields(c), " "))
	}
	fmt.Fprintf(&b, "\n## %s\n%s\n", factory.ImportSummaryHeading, s.Summary)
	return []byte(b.String())
}

func tomlQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
