package engine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Set struct {
	Source        string
	Workflows     map[string]Workflow
	Gates         map[string]Gate
	Queues        map[string]Queue
	Rules         Rules
	Depends       Depends
	Epics         *Epics  `json:",omitempty"`
	Offers        *Offers `json:",omitempty"`
	Groups        []Group
	Waiting       *Waiting                       `json:",omitempty"`
	Items         *Items                         `json:",omitempty"`
	Inbox         *Inbox                         `json:",omitempty"`
	People        map[string][]string            `json:",omitempty"`
	Roles         map[string][]string            `json:",omitempty"`
	Repositories  []string                       `json:",omitempty"`
	Own           []string                       `json:",omitempty"`
	Trial         *Trials                        `json:",omitempty"`
	Actions       *Actions                       `json:",omitempty"`
	Applies       *Applies                       `json:",omitempty"`
	Commit        Commit                         `json:"-"`
	CanRun        *CanRun                        `json:",omitempty"`
	MachinesRun   map[string][]string            `json:",omitempty"`
	MaxStories    map[string]int                 `json:",omitempty"`
	HeavyGates    map[string]int                 `json:",omitempty"`
	MachinesLeave map[string]map[string]Duration `json:",omitempty"`
	MachineTypes  map[string]string              `json:",omitempty"`
	Schedules     map[string]Schedule            `json:",omitempty"`
	Principles    map[string]Principle           `json:",omitempty"`
	Requests      *Requests                      `json:",omitempty"`
	Criteria      *Criteria                      `json:",omitempty"`
	StandIn       *StandIn                       `json:",omitempty"`
	From          map[string]string              `json:"-"`
}

type Offers struct {
	Tag     string
	Scripts map[string]string
}

func (s *Set) Words(tags []string) (words []string) {
	if s == nil || s.Offers == nil {
		return nil
	}
	for _, tag := range tags {
		if word, is := strings.CutPrefix(tag, s.Offers.Tag+":"); is && word != "" {
			words = append(words, word)
		}
	}
	slices.Sort(words)
	return slices.Compact(words)
}

type Requests struct {
	Workflow string
	Talk     *Talk               `json:",omitempty"`
	Branches map[string][]string `json:",omitempty"`
	Taken    string              `json:",omitempty"`
	Declined string              `json:",omitempty"`
}

type Talk struct {
	Agent string
	Skill string
	Turns int
	Talks int
}

type Principle struct {
	Text string
}

type Actions struct {
	First  string `json:",omitempty"`
	Dealt  int
	AtOnce *int `toml:"at_once" json:",omitempty"`
	Do     *ActionReview
	Decide *ActionReview
	Allow  *ActionReview `json:",omitempty"`

	AllowAtOnce *int `toml:"allow_at_once" json:",omitempty"`
}

type ActionReview struct {
	Agent    string
	Skill    string
	Refusals int
}

func (a *Actions) Of(kind string) *ActionReview {
	switch {
	case a == nil:
		return nil
	case kind == CallDo:
		return a.Do
	case kind == CallAllow:
		return a.Allow
	}
	return a.Decide
}

func (a *Actions) OrchestratorFirst() bool { return a != nil && a.First == ForOrchestrator }

func (a *Actions) room(kind string, open, allows int) bool {
	under := func(n int, most *int) bool { return most == nil || n < *most }
	return a == nil || under(open, a.AtOnce) && (kind != CallAllow || under(allows, a.AllowAtOnce))
}

type Applies struct {
	Workflow     string
	By           []string
	Manage       bool   `json:",omitempty"`
	Orchestrator bool   `json:",omitempty"`
	Repository   string `toml:"-"`
	Branch       string `toml:"-"`
}

type Workflow struct {
	Name    string
	Start   string
	Stuck   string
	Waits   string `json:",omitempty"`
	Steps   map[string]Step
	Routes  []Route
	Look    *Look  `json:",omitempty"`
	Urgent  bool   `json:",omitempty"`
	Message string `json:",omitempty"`
}

type Look struct {
	Gate     string
	After    Duration `json:",omitempty"`
	Finished int      `json:",omitempty"`
	To       map[string]string
}

type Step struct {
	Agent      string
	Skill      string
	Principles []string `json:",omitempty"`
	Command    string
	Prime      bool     `json:",omitempty"`
	NoPlace    bool     `toml:"no_place" json:",omitempty"`
	OnlyReads  bool     `toml:"only_reads" json:",omitempty"`
	Trials     int      `json:",omitempty"`
	Labels     []string `toml:"-" json:",omitempty"`
	LabelWait  Duration `toml:"-" json:",omitempty"`
	Role       string   `toml:"-" json:",omitempty"`
	Person     string
	Question   string `json:",omitempty"`
	Yes        string `json:",omitempty"`
	No         string `json:",omitempty"`
	Writes     []string
	Commands   []string
	Branches   []string `json:",omitempty"`
	Secrets    []string `json:",omitempty"`
	Needs      []string
	Gates      [][]string
	BeforePush []string `toml:"before_push" json:",omitempty"`
	Queue      string
	Pass       string
	Fail       string
	Stuck      string
	Hold       *Hold
	Limit      Duration
	Memory     *Memory  `json:",omitempty"`
	AgentWait  Duration `toml:"agent_wait" json:",omitempty"`
	When       When
	End        bool
	Park       bool
	For        string       `json:",omitempty"`
	Answers    []StepAnswer `json:",omitempty"`
	Carried    string
	Raises     *Raises  `json:",omitempty"`
	Stories    *Awaited `json:",omitempty"`
	Criteria   bool     `json:",omitempty"`
	IssueAfter Duration `toml:"issue_after" json:",omitempty"`

	Orchestrates bool     `json:",omitempty"`
	PrimeOffers  []string `toml:"prime_offers" json:",omitempty"`
	AddsTags     []string `toml:"adds_tags" json:",omitempty"`
}

const briefly = Duration(2 * time.Minute)

func (s Step) light() bool { return s.NoPlace && s.Command != "" }

func (s Step) stay() Duration {
	if s.light() {
		return 0
	}
	return s.Limit
}

type Raises struct {
	Workflows []string
	Most      int
}

type Awaited struct {
	Done      []string
	Cancelled string
}

type Hold struct {
	Rounds int
	To     string
}

type Route struct {
	From  []string
	By    []string
	To    string
	Gates [][]string
	When  When
}

type Gate struct {
	Command     string
	Review      string
	Principles  []string `json:",omitempty"`
	Person      string
	Question    string `json:",omitempty"`
	Yes         string `json:",omitempty"`
	No          string `json:",omitempty"`
	Ask         string
	Answer      string
	Secrets     []string `json:",omitempty"`
	Labels      []string `toml:"-" json:",omitempty"`
	LabelWait   Duration `toml:"-" json:",omitempty"`
	Role        string   `toml:"-" json:",omitempty"`
	Apart       bool     `json:",omitempty"`
	Heavy       bool     `json:",omitempty"`
	NoPlace     bool     `toml:"no_place" json:",omitempty"`
	OnlyReads   bool     `toml:"only_reads" json:",omitempty"`
	Agents      []string
	Evidence    []string `json:",omitzero"`
	Combine     string
	OtherFamily bool `toml:"other_family"`
	Carry       bool
	CarryPaths  bool `toml:"carry_paths" json:",omitempty"`
	Limit       Duration
	Memory      *Memory  `json:",omitempty"`
	Every       Duration `json:",omitempty"`
	Room        Duration `json:",omitempty"`
	Criteria    bool     `json:",omitempty"`
	Satelle     bool     `json:",omitempty"`
	NoTools     bool     `toml:"no_tools" json:",omitempty"`
	AgentWait   Duration `toml:"agent_wait" json:",omitempty"`
	When        When

	Orchestrator bool     `json:",omitempty"`
	AddsTags     []string `toml:"adds_tags" json:",omitempty"`
}

func (g Gate) light() bool { return g.NoPlace && g.Command != "" }

func (g Gate) most(asked bool) Duration {
	switch {
	case g.light():
		return 0
	case g.Ask != "" && !asked:
		return cmp.Or(g.Limit, briefly)
	}
	return g.Limit
}

type Queue struct {
	Workflow string
	Start    string
	By       []string `json:",omitempty"`
	Min      int
	Max      int
	AtOnce   int `toml:"at_once"`
	Wait     Duration

	IssueAfter Duration `toml:"issue_after" json:",omitempty"`
}

type Schedule struct {
	Workflow   string
	Every      Duration `json:",omitempty"`
	At         string   `json:",omitempty"`
	Zone       string   `json:",omitempty"`
	On         string
	Repository string

	WhenWaiting bool `toml:"when_waiting" json:",omitempty"`
}

type Rules struct {
	Default string
	Urgent  int      `json:",omitempty"`
	Faults  []string `json:",omitempty"`
	Help    []string `json:",omitempty"`
	Rule    []Rule
}

type Rule struct {
	Category   string
	Tag        string
	Repository string `json:",omitempty"`
	Workflow   string
	Urgent     bool `json:",omitempty"`
}

type Depends struct {
	Tag    string
	MetBy  []string `toml:"met_by"`
	Passes *int     `json:",omitempty"`
}

type Epics struct {
	Tag    string
	Titles map[string]string `json:",omitempty"`
}

type Group struct {
	Name   string
	Steps  []string
	Busy   int
	Over   int
	AtOnce int `toml:"at_once" json:",omitempty"`
}

type Waiting struct {
	Min        int
	Max        int
	Last       Duration
	Window     Duration
	Categories []string `json:",omitempty"`
	Tags       []string `json:",omitempty"`
}

type Items struct {
	IssueAfter Duration `toml:"issue_after" json:",omitempty"`
}

type Inbox struct {
	Name     string `json:",omitempty"`
	Workflow string
	Class    string `json:",omitempty"`
	Status   []InboxStatus
}

type InboxStatus struct {
	Name  string
	Steps []string
	New   bool
}

type When struct {
	Category   string
	Tag        string
	Repository string `json:",omitempty"`
	Paths      []string
}

const (
	Prior = "@prior"
	Any   = "*"

	ReviewGate = "@action"
)

const (
	ForPerson       = "person"
	ForOrchestrator = "orchestrator"
	ForHold         = "hold"
	ForReview       = "reviewing"
)

const (
	OnFactory = "factory"
	OnMachine = "machine"
)

type Duration time.Duration

func (d *Duration) UnmarshalText(b []byte) error {
	s := string(b)
	var whole time.Duration
	if days, rest, ok := strings.Cut(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			n = -1
		}
		whole, s = time.Duration(n)*24*time.Hour, cmp.Or(rest, "0s")
	}
	part, err := time.ParseDuration(s)
	if err != nil || part < 0 || whole < 0 {
		return fmt.Errorf("%q is not a length of time such as 90s, 15m or 5d", b)
	}
	*d = Duration(whole + part)
	return nil
}

func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

func (d Duration) String() string { return time.Duration(d).String() }

func (s *Set) Version() string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *Set) Choose(category string, tags []string, repository string) string {
	if r := s.rule(category, tags, repository); r != nil {
		return r.Workflow
	}
	return s.Rules.Default
}

func (s *Set) rule(category string, tags []string, repository string) *Rule {
	for i, r := range s.Rules.Rule {
		if (When{Category: r.Category, Tag: r.Tag, Repository: r.Repository}).unmet(category, tags, repository, nil) == "" {
			return &s.Rules.Rule[i]
		}
	}
	return nil
}

func (s *Set) bringsTo(workflow, repository string) (category string, tags []string) {
	for _, r := range s.Rules.Rule {
		tags := slices.DeleteFunc([]string{r.Tag}, func(tag string) bool { return tag == "" })
		if r.Workflow == workflow && s.Choose(r.Category, tags, repository) == workflow {
			return r.Category, tags
		}
	}
	return "", nil
}

func (s *Set) fixes(tag string) string {
	if s.Depends.Tag != "" && strings.HasPrefix(tag, s.Depends.Tag+":") {
		return "depends"
	}
	if slices.ContainsFunc(s.Rules.Rule, func(r Rule) bool { return r.Tag == tag }) {
		return "workflows.rule"
	}
	if s.Waiting != nil && slices.Contains(s.Waiting.Tags, tag) {
		return "waiting.tags"
	}
	for _, name := range slices.Sorted(maps.Keys(s.Workflows)) {
		for _, r := range s.Workflows[name].Routes {
			if r.When.Tag == tag {
				return fmt.Sprintf("the route to %s of workflow %s", r.To, name)
			}
		}
	}
	return ""
}

func (s *Set) brings(tag string) string {
	for _, name := range slices.Sorted(maps.Keys(s.Workflows)) {
		steps := s.Workflows[name].Steps
		for _, step := range slices.Sorted(maps.Keys(steps)) {
			if steps[step].When.Tag == tag {
				return fmt.Sprintf("step %s of workflow %s", step, name)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Gates)) {
		if s.Gates[name].When.Tag == tag {
			return "gate " + name
		}
	}
	return ""
}

func (w When) unmet(category string, tags []string, repository string, paths []string) string {
	switch {
	case w.Category != "" && w.Category != category:
		return "when category = " + w.Category
	case w.Tag != "" && !slices.Contains(tags, w.Tag):
		return "when tag = " + w.Tag
	case w.Repository != "" && w.Repository != repository:
		return "when repository = " + w.Repository
	case len(w.Paths) != 0 && !touches(w.Paths, paths):
		return "when paths = " + strings.Join(w.Paths, ", ")
	}
	return ""
}

func touches(patterns, paths []string) bool {
	for _, p := range patterns {
		glob := strings.NewReplacer(`\*\*/`, `(.*/)?`, `\*\*`, `.*`, `\*`, `[^/]*`, `\?`, `[^/]`).Replace(regexp.QuoteMeta(p))
		if slices.ContainsFunc(paths, regexp.MustCompile("^"+glob+"$").MatchString) {
			return true
		}
	}
	return false
}

const ownBranches = "satelle/"

func branchName(name string) bool {
	if name == "" || name == "@" || name == "HEAD" || name[0] == '-' || strings.HasSuffix(name, ".") || strings.HasPrefix(name, ownBranches) ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.ContainsAny(name, " ~^:?*[\\") ||
		strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func branchPattern(pattern string) bool {
	return branchName(strings.NewReplacer("**/", "x/", "**", "x", "*", "x", "?", "x").Replace(pattern))
}

func (w Workflow) covers(r Route, step string) bool {
	if slices.Contains(r.From, step) {
		return true
	}
	s := w.Steps[step]
	return slices.Contains(r.From, Any) && !s.End && !s.Park
}

func (w Workflow) gates() (names []string) {
	for _, s := range w.Steps {
		names = append(append(append(names, s.Needs...), s.BeforePush...), slices.Concat(s.Gates...)...)
	}
	for _, r := range w.Routes {
		names = append(names, slices.Concat(r.Gates...)...)
	}
	return names
}

func (w Workflow) Place() string { return cmp.Or(w.Waits, w.Start) }

func (w Workflow) Before(step string) bool {
	return w.before()[step]
}

func (w Workflow) before() map[string]bool {
	if w.Place() == w.Start {
		return nil
	}
	before := w.reach(w.Start, w.Place())
	maps.DeleteFunc(before, func(step string, _ bool) bool { return !w.has(step) || step == w.Place() })
	return before
}

func (w Workflow) has(step string) bool {
	s, ok := w.Steps[step]
	return ok && !s.End && !s.Park
}

func (w Workflow) begins(it *Item, a Action) bool {
	return a.begins() && a.Look == nil && a.Gate != ReviewGate && it.Request == nil && !w.Before(it.Step) && (a.Gate == "" || it.Step != w.Place())
}

func (w Workflow) reach(from, but string) map[string]bool {
	seen := map[string]bool{}
	var reach func(string)
	reach = func(name string) {
		if name == "" || name == Prior || name == but || seen[name] {
			return
		}
		seen[name] = true
		s := w.Steps[name]
		reach(s.Pass)
		reach(s.Fail)
		if s.Hold != nil {
			reach(s.Hold.To)
		}
		if s.Stories != nil {
			reach(s.Stories.Cancelled)
		}
		if !s.End && !s.Park {
			reach(cmp.Or(s.Stuck, w.Stuck))
		}
		for _, r := range w.Routes {
			if w.covers(r, name) {
				reach(r.To)
			}
		}
	}
	reach(from)
	return seen
}

func (s Step) works() bool { return s.Agent != "" || s.Command != "" || s.Person != "" }
