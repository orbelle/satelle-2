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

	"github.com/orbelle/satelle/v2/internal/v1x"
)

type Repo struct {
	Root    string
	State   string
	Live    string
	DataDir string
	Members map[string]string
}

type History struct {
	Events      int       `json:"events"`
	RaisedBy    string    `json:"raised_by,omitempty"`
	Raised      time.Time `json:"raised"`
	Last        time.Time `json:"last"`
	Statuses    []string  `json:"statuses,omitempty"`
	Attachments int       `json:"attachments,omitempty"`
}

func (h History) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d 1.x events", h.Events)
	if !h.Raised.IsZero() {
		fmt.Fprintf(&b, ", raised %s", h.Raised.UTC().Format("2006-01-02"))
		if h.RaisedBy != "" {
			b.WriteString(" by " + h.RaisedBy)
		}
	}
	if !h.Last.IsZero() {
		fmt.Fprintf(&b, ", last %s", h.Last.UTC().Format("2006-01-02"))
	}
	if len(h.Statuses) > 0 {
		b.WriteString(", statuses " + strings.Join(h.Statuses, " > "))
	}
	if h.Attachments > 0 {
		fmt.Fprintf(&b, ", %d attachments", h.Attachments)
	}
	return b.String()
}

type V1Story struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Member   string   `json:"member"`
	Repo     string   `json:"v1_repo,omitempty"`
	Workflow string   `json:"v1_workflow,omitempty"`
	Category string   `json:"category"`
	Tags     []string `json:"tags,omitempty"`
	Body     string   `json:"-"`
	Criteria []string `json:"-"`
	History  History  `json:"history"`
	File     string   `json:"ledger_file"`
	original v1Item
}

func (s V1Story) Record() ([]byte, bool, error) {
	it := v1x.Item{Summary: v1x.Summary{ID: s.ID, Kind: cmpOr(s.original.kind, "story"), Title: s.original.title, Status: s.Status,
		Category: s.original.category, Tags: s.original.tags, Body: s.Body, Criteria: s.Criteria}, Events: slices.Clone(s.original.events)}
	verified := it.Verify() == nil
	data, err := it.History(verified)
	return data, verified, err
}

type RepoPlan struct {
	Root    string    `json:"root"`
	Ledger  string    `json:"ledger"`
	Source  string    `json:"source"`
	Stories []V1Story `json:"stories"`
	Closed  int       `json:"closed"`
	Unread  []string  `json:"unread,omitempty"`
}

type v1Fields struct {
	Kind     *string   `json:"kind"`
	Title    *string   `json:"title"`
	Body     *string   `json:"body"`
	Criteria *[]string `json:"criteria"`
	Status   *string   `json:"status"`
	Tags     *[]string `json:"tags"`
	Category *string   `json:"category"`
	Workflow *string   `json:"workflow"`
	Repo     *string   `json:"repo"`
}

type v1Item struct {
	kind, title, body, status, category, workflow, repo string
	criteria, tags                                      []string
	history                                             History
	events                                              []v1x.Event
}

func (it *v1Item) apply(f v1Fields) {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&it.kind, f.Kind)
	set(&it.title, f.Title)
	set(&it.body, f.Body)
	set(&it.category, f.Category)
	set(&it.workflow, f.Workflow)
	set(&it.repo, f.Repo)
	if f.Criteria != nil {
		it.criteria = slices.Clone(*f.Criteria)
	}
	if f.Tags != nil {
		it.tags = slices.Clone(*f.Tags)
	}
}

func (it *v1Item) entered(status string) {
	it.status = status
	if status != "" && (len(it.history.Statuses) == 0 || it.history.Statuses[len(it.history.Statuses)-1] != status) {
		it.history.Statuses = append(it.history.Statuses, status)
	}
}

func foldV1(data []byte) (v1Item, error) {
	var it v1Item
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	n := 0
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var e v1x.Event
		if err := json.Unmarshal(line, &e); err != nil {
			return it, fmt.Errorf("event %d: %w", n+1, err)
		}
		if n == 0 && e.Kind != "item.created" {
			return it, fmt.Errorf("the chain starts with %q, not item.created", e.Kind)
		}
		n++
		it.events = append(it.events, e)
		switch e.Kind {
		case "item.created", "item.updated":
			var f v1Fields
			if len(e.Payload) > 0 {
				if err := json.Unmarshal(e.Payload, &f); err != nil {
					return it, fmt.Errorf("event %d (%s): %w", n, e.Kind, err)
				}
			}
			it.apply(f)
			if e.Kind == "item.created" {
				it.history.RaisedBy, it.history.Raised = e.Actor, e.At
				if f.Status != nil {
					it.entered(*f.Status)
				}
			}
		case "item.transitioned":
			var m struct {
				To string `json:"to"`
			}
			if err := json.Unmarshal(e.Payload, &m); err != nil {
				return it, fmt.Errorf("event %d (%s): %w", n, e.Kind, err)
			}
			it.entered(m.To)
		case "attachment.added":
			it.history.Attachments++
		}
		it.history.Last = e.At
	}
	if err := sc.Err(); err != nil {
		return it, err
	}
	if n == 0 {
		return it, fmt.Errorf("no events")
	}
	it.history.Events = n
	return it, nil
}

var closedStatuses = []string{"done", "cancelled", "canceled"}

func v1Terminals(root string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	var files []string
	for _, pattern := range []string{".satelle/workflows/*.toml", ".satelle/repos/*/workflows/*.toml"} {
		found, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		files = append(files, found...)
	}
	for _, file := range files {
		var w struct {
			Name   string `toml:"name"`
			States map[string]struct {
				Terminal bool `toml:"terminal"`
			} `toml:"states"`
		}
		if readTOML(file, &w) != nil || len(w.States) == 0 {
			continue
		}
		name := cmpOr(w.Name, strings.TrimSuffix(filepath.Base(file), ".toml"))
		states := out[name]
		if states == nil {
			states = map[string]bool{}
			out[name] = states
		}
		for state, s := range w.States {
			states[state] = states[state] || s.Terminal
		}
	}
	return out
}

func closed(terminals map[string]map[string]bool, workflow, status string) bool {
	if states, ok := terminals[workflow]; ok {
		if terminal, known := states[status]; known {
			return terminal
		}
	}
	return slices.Contains(closedStatuses, strings.ToLower(strings.TrimSpace(status)))
}

func samePath(a, b string) bool {
	clean := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		return filepath.Clean(p)
	}
	return clean(a) == clean(b)
}

func projectLedger(state, root string) string {
	entries, err := os.ReadDir(state)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		dir := filepath.Join(state, e.Name())
		ledger := filepath.Join(dir, "ledger")
		if !e.IsDir() || !isDir(ledger) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "repo.path"))
		if err == nil && samePath(strings.TrimSpace(string(data)), root) {
			return ledger
		}
	}
	return ""
}

func (r Repo) ledger(root string) (string, string, error) {
	var looked []string
	try := func(state string) string {
		if state == "" {
			return ""
		}
		looked = append(looked, state)
		return projectLedger(state, root)
	}
	if r.State != "" {
		if l := try(r.State); l != "" {
			return l, "the 1.x state directory given with --v1-state " + r.State, nil
		}
		return "", "", &Refusal{Reason: fmt.Sprintf("no Satelle 1.x ledger in %s names %s (its repo.path)", r.State, root)}
	}
	if l := try(r.Live); l != "" {
		return l, "the 1.x state directory " + r.Live, nil
	}
	if r.DataDir != "" {
		records := ReadRecords(r.DataDir)
		for i := len(records) - 1; i >= 0; i-- {
			rec := records[i]
			if l := try(rec.StateTo); l != "" {
				return l, fmt.Sprintf("the archive %s named by the host record %s", rec.StateTo, RecordPath(rec.Archive)), nil
			}
		}
	}
	return "", "", &Refusal{Reason: fmt.Sprintf("no Satelle 1.x ledger names %s (looked in %s and every archive a satelle migrate host record names); pass --v1-state DIR to read another 1.x state directory",
		root, cmpOr(strings.Join(looked, ", "), "no state directory"))}
}

func V1Members(root string) map[string]string {
	var repos v1Repos
	_ = readTOML(filepath.Join(root, ".satelle", "repos.toml"), &repos)
	out := map[string]string{"self": ""}
	for name, t := range repos.Repos {
		out[name] = t.Origin
	}
	return out
}

func trimRepo(s string) string {
	return strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/"), ".git")
}

func memberFor(members map[string]string, repo string) string {
	repo = trimRepo(repo)
	if repo == "" || repo == "self" {
		return "self"
	}
	names := slices.Sorted(maps.Keys(members))
	for _, name := range names {
		if name == repo {
			return name
		}
	}
	for _, name := range names {
		if origin := trimRepo(members[name]); origin != "" && origin == repo {
			return name
		}
	}
	for _, name := range names {
		if strings.HasSuffix(repo, "/"+name) {
			return name
		}
	}
	return "self"
}

var labelShape = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._/-]*$`)

var storyCategories = []string{"feature", "fix", "chore", "docs", "process"}

func storyLabels(id, category string, tags []string) (string, []string) {
	out := []string{"v1:" + id}
	add := func(t string) {
		if labelShape.MatchString(t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	switch {
	case slices.Contains(storyCategories, category):
	case category == "bug" || category == "defect":
		category = "fix"
	default:
		if category != "" {
			add("v1-category:" + category)
		}
		category = "feature"
	}
	for _, t := range tags {
		add(t)
	}
	return category, out
}

func (r Repo) Plan() (*RepoPlan, error) {
	root, err := filepath.Abs(r.Root)
	if err != nil {
		return nil, err
	}
	ledger, source, err := r.ledger(root)
	if err != nil {
		return nil, err
	}
	p := &RepoPlan{Root: root, Ledger: ledger, Source: source}
	members := r.Members
	if members == nil {
		members = V1Members(root)
	}
	terminals := v1Terminals(root)
	files, _ := filepath.Glob(filepath.Join(ledger, "*.jsonl"))
	slices.Sort(files)
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".jsonl")
		data, err := os.ReadFile(file)
		if err != nil {
			p.Unread = append(p.Unread, fmt.Sprintf("%s: %v", file, err))
			continue
		}
		it, err := foldV1(data)
		if err != nil {
			p.Unread = append(p.Unread, fmt.Sprintf("%s: %v", file, err))
			continue
		}
		if it.kind != "" && it.kind != "story" {
			continue
		}
		if closed(terminals, it.workflow, it.status) {
			p.Closed++
			continue
		}
		category, tags := storyLabels(id, it.category, it.tags)
		p.Stories = append(p.Stories, V1Story{ID: id, Title: cmpOr(strings.TrimSpace(it.title), id), Status: it.status, Member: memberFor(members, it.repo),
			Repo: it.repo, Workflow: it.workflow, Category: category, Tags: tags, Body: it.body, Criteria: it.criteria, History: it.history, File: file, original: it})
	}
	return p, nil
}

func (s V1Story) Draft() []byte {
	quoted := make([]string, len(s.Tags))
	for i, t := range s.Tags {
		quoted[i] = tomlQuote(t)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "+++\ntitle = %s\nmember = %s\ncategory = %s\ntags = [%s]\n+++\n", tomlQuote(s.Title), tomlQuote(s.Member), tomlQuote(s.Category), strings.Join(quoted, ", "))
	fmt.Fprintf(&b, "## Description\n%s\n", cmpOr(strings.TrimSpace(s.Body), "Carried from Satelle 1.x story "+s.ID+", which had no description."))
	b.WriteString("\n## Acceptance criteria\n")
	if len(s.Criteria) == 0 {
		b.WriteString("1. Given the 1.x story " + s.ID + " had no criteria, when it is revised, then its criteria are written here.\n")
	}
	for i, c := range s.Criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, strings.Join(strings.Fields(c), " "))
	}
	fmt.Fprintf(&b, "\n## Satelle 1.x history\n1.x story %s, status %s: %s.\n", s.ID, cmpOr(s.Status, "none"), s.History)
	return []byte(b.String())
}

func DraftDir(root string) string {
	return filepath.Join(root, ".satelle", "runtime", "migrate", "1x-stories")
}

func (p *RepoPlan) WriteDrafts(dir string) ([]string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var out []string
	for _, s := range p.Stories {
		path := filepath.Join(dir, s.ID+".md")
		if err := os.WriteFile(path, s.Draft(), 0o600); err != nil {
			return out, err
		}
		out = append(out, path)
	}
	return out, nil
}

const PortedByAgent = "It writes and removes no process file: an agent ports the factory's process by reviewing the 1.x .satelle against the Satelle 2 substrate, and the owner applies it (satelle help start, MOVING FROM SATELLE 1.x)."

func (p *RepoPlan) Print(w io.Writer) {
	fmt.Fprintf(w, "Satelle 1.x items of %s, read from %s (%s):\n", p.Root, p.Ledger, p.Source)
	if len(p.Stories) == 0 {
		fmt.Fprintln(w, "  no open 1.x story")
	}
	for _, s := range p.Stories {
		fmt.Fprintf(w, "  %s   %s   member %s   %s\n", s.ID, cmpOr(s.Status, "(no status)"), s.Member, cut(s.Title, 80))
	}
	if p.Closed > 0 {
		fmt.Fprintf(w, "%d finished 1.x stories (done or cancelled) stay in the 1.x history.\n", p.Closed)
	}
	for _, u := range p.Unread {
		fmt.Fprintf(w, "unreadable 1.x item: %s\n", u)
	}
	fmt.Fprintln(w, PortedByAgent)
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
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
