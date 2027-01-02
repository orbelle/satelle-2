package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

type adapter struct {
	Args     func(AgentSession) []string
	Stdin    func(AgentSession) string
	GoesOn   func(args []string, id, file, prompt string) (again []string, stdin string)
	InWords  bool
	apart    bool
	Told     func(AgentSession) string
	Out      func([]byte, *Answer)
	Limit    func(said string, now time.Time) (until time.Time, reached bool)
	session  string
	Markers  []string
	levels   []string
	outranks []string
	sets     []string
	Install  string
	SignIn   string
	Trust    *Trust
	Records  func(dir string) error
	automode *automode
	AtWork   *atWork
	Stores   stores
	toolless *toolless
}

type toolless struct {
	sets []string
	most int
}

type atWork struct {
	Most  int
	Ends  func(io.Reader) (bool, error)
	Gives func(words string) any
}

type AgentSession struct {
	ID           string
	Item         string
	Model        string
	Effort       string
	Dir          string
	Reader       bool
	Checkout     string
	Facts        string
	Attached     string
	Repositories string
	Git          string
	Prompt       string
	File         string
	Writes       []string
	Commands     []string
	Applied      string
	Reads        []string
	Notes        []string
	Asks         string
	Gives        string
	Config       Config
	Trusted      []string
	Answers      []string
	Branches     bool
	Actions      bool
	Raises       *engine.Raises
	Proposes     bool
	Criteria     []string
	Lacks        bool
	Misses       bool
	Tags         []string
	NoTools      bool
}

type Answer struct {
	Verdict engine.Verdict
	Reason  string
	Session string
	Refused []string
	Fault   string
	Calls   map[string]string
	limited bool
	Began   bool
	unbegun bool
	Until   time.Time
	Word    string
	Because []string
	Ran     string
	Branch  engine.Chosen
	Action  json.RawMessage
	stories json.RawMessage
	joins   json.RawMessage
	Rulings json.RawMessage
	Did     string
	Lacks   string
	Tags    json.RawMessage

	Missed   *string
	Commands []string
	Dir      string
}

var Adapters = map[string]adapter{"claude": Claude, "grok": Grok, "agy": Agy}

const reasonOf = "all of the reply that the next step gets; with the verdict failed it holds each finding in full, with the file and the line where it has one, and does not point to text elsewhere in the reply"

const reasonSchema = `"reason":{"type":"string","description":"` + reasonOf + `"}`

const VerdictSchema = `{"type":"object","properties":{"verdict":{"type":"string","enum":["passed","failed","cannot"]},` + reasonSchema + `},"required":["verdict","reason"],"additionalProperties":false}`

func (a *Answer) Judged(raw json.RawMessage) {
	var v struct {
		Verdict engine.Verdict
		Reason  string
		Answer  string
		Because []string
		Branch  string
		Why     string `json:"branch_reason"`
		Action  json.RawMessage
		Stories json.RawMessage
		Joins   json.RawMessage
		Rulings json.RawMessage `json:"criteria"`
		Lacks   string
		Missed  *string
		Tags    json.RawMessage
	}
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	if string(v.Action) != "null" {
		a.Action, a.Reason, a.Tags = v.Action, v.Reason, v.Tags
	}
	if v.Verdict == "" && v.Answer != "" || slices.Contains([]engine.Verdict{engine.Passed, engine.Failed, engine.Cannot}, v.Verdict) {
		a.Verdict = v.Verdict
		a.Reason, a.Lacks, a.Missed, a.Tags = v.Reason, v.Lacks, v.Missed, v.Tags
		a.Word, a.Because = v.Answer, v.Because
		a.stories, a.joins, a.Rulings = v.Stories, v.Joins, v.Rulings
		a.Branch = engine.Chosen{Name: strings.TrimSpace(v.Branch), Reason: strings.TrimSpace(v.Why)}
	}
}

const wordOf = "nothing when there was nothing to do, and the task then ends at this step"

const LacksOf = "with the verdict cannot: what this machine lacks for the work, or left out; the work then goes to another machine"

const MissedOf = "with the verdict cannot, when the cause is that a command of the step was called by a wrong path or name, and was refused or not found: that call as it was written; otherwise empty. It is not something that the machine lacks"

const TagsOf = "tags that the story then has, each with the reason for it, or left out; a step or gate that goes by such a tag comes when the story gets there"

const becauseOf = "the ID of each story that made it so"

const (
	BranchOf       = "the branch that the story starts from and lands on, or empty to keep the present one"
	BranchReasonOf = "why it is not the default, or empty"
)

const verdictInWords = "- how to answer: end the reply with one JSON object and nothing more: {\"verdict\": \"passed\", \"failed\" or \"cannot\", \"reason\": \"why\"}; \"reason\" is " + reasonOf + "\n"

const actionSchema = `{"type":"object","description":"takes the place of the verdict: what the operator is asked to do, to decide or to allow, before the step runs again with the answer",` +
	`"properties":{"kind":{"type":"string","enum":["do","decide","allow"]},"title":{"type":"string"},"reason":{"type":"string","description":"why no agent can do it; for allow: why you may not do it by yourself"},` +
	`"steps":{"type":"array","items":{"type":"string"},"description":"for do: at least one"},"links":{"type":"array","items":{"type":"string"},"description":"for do, or left out"},` +
	`"command":{"type":"string","description":"for do or allow, or left out: what to copy and run, and for allow the command that will be run"},"value":{"type":"string","description":"for do, or left out: the name of the value to give back"},` +
	`"act":{"type":"string","description":"for allow: exactly what is allowed"},"target":{"type":"string","description":"for allow: what the act is applied to"},` +
	`"refused":{"type":"string","description":"for allow: what happens if it is refused"},` +
	`"options":{"type":"array","description":"for decide: at least two, and exactly one is recommended","items":{"type":"object","properties":{"title":{"type":"string"},` +
	`"follows":{"type":"string","description":"what follows from it"},"recommended":{"type":"boolean"}},"required":["title","follows"],"additionalProperties":false}},` +
	`"moves":{"type":"array","description":"left out unless an answer itself moves the item: the answer, and a step to which the workflow has a route","items":{"type":"object","properties":{"answer":{"type":"string"},` +
	`"to":{"type":"string"}},"required":["answer","to"],"additionalProperties":false}}},` +
	`"required":["kind","title","reason"],"additionalProperties":false}`

const (
	StoriesSchema = `{"type":"array","description":"with the verdict passed: the new stories that this step raises, or left out",` +
		`"items":{"type":"object","properties":{"title":{"type":"string","description":"one line that names the story"},"text":{"type":"string","description":"what it asks for, with its criteria"},` +
		`"category":{"type":"string"},"tags":{"type":"array","items":{"type":"string"}},"repository":{"type":"string"},"source":{"type":"string"},"source_name":{"type":"string"},"link":{"type":"string"}},` +
		`"required":["title"],"additionalProperties":false}}`
	JoinsSchema = `{"type":"array","description":"with the verdict passed: the IDs of open stories that already do what is asked, or left out","items":{"type":"string"}}`
)

const proposalSchema = `"only":{"type":"string","description":"for do or decide, and left out unless nobody but the operator can deal with it: what only they have for it, in one line; it is a proposal"},`

func (s AgentSession) ActionSchema() string {
	if !s.Proposes {
		return actionSchema
	}
	return strings.Replace(actionSchema, `"steps":`, proposalSchema+`"steps":`, 1)
}

func (s AgentSession) CriteriaSchema() string {
	about := "the verdict on each criterion of the text"
	if s.Actions {
		about += "; beside an action it does not count"
	}
	verdicts, _ := json.Marshal(engine.Rulings)
	var each []string
	for _, name := range s.Criteria {
		quoted, _ := json.Marshal(name)
		each = append(each, string(quoted)+`:{"type":"object","properties":{"verdict":{"type":"string","enum":`+string(verdicts)+
			`},"shown_by":{"type":"string","description":"what shows it: tests, a command with its output or a place in the product"}},"required":["verdict","shown_by"],"additionalProperties":false}`)
	}
	names, _ := json.Marshal(s.Criteria)
	return `{"type":"object","description":"` + about + `","properties":{` + strings.Join(each, ",") + `},"required":` + string(names) + `,"additionalProperties":false}`
}

func (s AgentSession) tagsSchema() string {
	tags, _ := json.Marshal(s.Tags)
	return `{"type":"array","description":"` + TagsOf + `","items":{"type":"object","properties":{"tag":{"type":"string","enum":` + string(tags) +
		`},"reason":{"type":"string"}},"required":["tag","reason"],"additionalProperties":false}}`
}

func (a *Answer) tagged() (tags []engine.Tagging, err error) {
	if len(a.Tags) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(a.Tags, &tags); err != nil {
		return nil, fmt.Errorf("the tags of the answer cannot be read, and none is added: %w", err)
	}
	return tags, nil
}

func (s AgentSession) Schema() string {
	schema := s.answerSchema()
	if s.Lacks {
		schema = strings.Replace(schema, `"properties":{`, `"properties":{"lacks":{"type":"string","description":"`+LacksOf+`"},`, 1)
	}
	if len(s.Tags) != 0 {
		schema = strings.Replace(schema, `"properties":{`, `"properties":{"tags":`+s.tagsSchema()+`,`, 1)
	}
	if s.Misses {
		schema = requiring(schema, "missed", `{"type":"string","description":"`+MissedOf+`"}`)
	}
	if len(s.Criteria) == 0 {
		return schema
	}
	return requiring(schema, "criteria", s.CriteriaSchema())
}

func requiring(schema, name, of string) string {
	const required = `"required":[`
	at := strings.LastIndex(schema, required) + len(required)
	schema = schema[:at] + `"` + name + `",` + schema[at:]
	return strings.Replace(schema, `"properties":{`, `"properties":{"`+name+`":`+of+`,`, 1)
}

func (s AgentSession) answerSchema() string {
	schema := s.verdictSchema()
	if s.Raises != nil {
		schema = strings.Replace(schema, reasonSchema, reasonSchema+`,"stories":`+StoriesSchema+`,"joins":`+JoinsSchema, 1)
	}
	if !s.Actions {
		return schema
	}
	return strings.NewReplacer(reasonSchema, reasonSchema+`,"action":`+s.ActionSchema(), `"required":["verdict",`, `"required":[`).Replace(schema)
}

func (s AgentSession) verdictSchema() string {
	if s.Branches {
		return strings.NewReplacer(reasonSchema+`}`, reasonSchema+`,"branch":{"type":"string","description":"`+BranchOf+
			`"},"branch_reason":{"type":"string","description":"`+BranchReasonOf+`"}}`,
			`"required":["verdict","reason"]`, `"required":["verdict","reason","branch","branch_reason"]`).Replace(VerdictSchema)
	}
	if len(s.Answers) == 0 {
		return VerdictSchema
	}
	words, _ := json.Marshal(s.Answers)
	if s.Actions {
		return strings.Replace(VerdictSchema, reasonSchema+`}`, reasonSchema+`,"answer":{"type":"string","enum":`+string(words)+
			`,"description":"`+wordOf+`"}}`, 1)
	}
	return strings.NewReplacer(reasonSchema+`}`, reasonSchema+`,"answer":{"type":"string","enum":`+string(words)+
		`},"because":{"type":"array","items":{"type":"string"},"description":"`+becauseOf+`"}}`,
		`"required":["verdict","reason"]`, `"required":["verdict","reason","answer","because"]`).Replace(VerdictSchema)
}

func (s AgentSession) InWords() string {
	words := s.answerWords()
	if s.Lacks {
		words = strings.TrimSuffix(words, "\n") + `; the object can also hold "lacks", a string, ` + LacksOf + "\n"
	}
	if len(s.Tags) != 0 {
		words = strings.TrimSuffix(words, "\n") + `; the object can also hold "tags", which fits this JSON schema: ` + s.tagsSchema() + "\n"
	}
	if s.Misses {
		words = strings.TrimSuffix(words, "\n") + `; the object also holds "missed", a string, ` + MissedOf + "\n"
	}
	if len(s.Criteria) == 0 {
		return words
	}
	return strings.TrimSuffix(words, "\n") + `; the object also holds "criteria", which fits this JSON schema: ` + s.CriteriaSchema() + "\n"
}

func (a *Answer) criteria() (list []engine.Criterion, err error) {
	if len(a.Rulings) == 0 {
		return nil, nil
	}
	read := json.NewDecoder(bytes.NewReader(a.Rulings))
	if t, err := read.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("criteria of the answer cannot be read: %s is no object", a.Rulings)
	}
	for read.More() {
		var said struct {
			Verdict engine.Ruling
			Shown   string `json:"shown_by"`
		}
		name, err := read.Token()
		if err := errors.Join(err, read.Decode(&said)); err != nil {
			return nil, fmt.Errorf("criteria of the answer cannot be read: %w", err)
		}
		list = append(list, engine.Criterion{Name: fmt.Sprint(name), Verdict: said.Verdict, Shown: said.Shown})
	}
	return list, nil
}

func (s AgentSession) answerWords() string {
	words := s.verdictWords()
	if s.Raises != nil {
		words = strings.TrimSuffix(words, "\n") + `; the object can also hold "stories", which fits this JSON schema: ` + StoriesSchema + `, and "joins", which fits this one: ` + JoinsSchema + "\n"
	}
	if !s.Actions {
		return words
	} else {
		return strings.TrimSuffix(words, "\n") + `; in place of "verdict" the object can hold "action", which fits this JSON schema: ` + s.ActionSchema() + "\n"
	}
}

func (s AgentSession) verdictWords() string {
	if s.Branches {
		return strings.Replace(verdictInWords, `"why"}`, `"why", "branch": "`+BranchOf+`", "branch_reason": "`+BranchReasonOf+`"}`, 1)
	}
	if len(s.Answers) == 0 {
		return verdictInWords
	}
	words := make([]string, len(s.Answers))
	for i, word := range s.Answers {
		quoted, _ := json.Marshal(word)
		words[i] = string(quoted)
	}
	if s.Actions {
		return strings.Replace(verdictInWords, `"why"}`, `"why", "answer": `+strings.Join(words, " or ")+`, `+wordOf+`}`, 1)
	}
	return strings.Replace(verdictInWords, `"why"}`, `"why", "answer": `+strings.Join(words, " or ")+`, "because": [`+becauseOf+`]}`, 1)
}

func (a *Answer) judgedInWords(text string) {
	if object := lastAnswer(text); object != nil {
		a.Judged(object)
	}
}

func (a *Answer) refuse(what string) {
	said := []rune(Veil(strings.TrimSpace(what)))
	what = string(said[:min(len(said), 300)])
	if !slices.Contains(a.Refused, what) {
		a.Refused = append(a.Refused, what)
	}
}

func (s AgentSession) mode(reads, edits, runs string) string {
	switch {
	case len(s.Commands) != 0:
		return runs
	case len(s.Writes) != 0:
		return edits
	}
	return reads
}

func (s AgentSession) folders() (all []string) {
	for _, folder := range []string{filepath.Dir(s.File), s.Checkout, s.Dir, s.Facts, s.Repositories, s.Attached} {
		if folder != "" && !slices.ContainsFunc(all, func(in string) bool { return folder == in || strings.HasPrefix(folder, in+"/") }) {
			all = append(all, folder)
		}
	}
	return all
}

func (s AgentSession) option(flag, value string) []string {
	if value == "" {
		return nil
	}
	return []string{flag, value}
}

func (s AgentSession) rules(edits []string, before, command string) (rules []string) {
	for _, pattern := range s.Writes {
		for _, edit := range edits {
			rules = append(rules, edit+"("+before+pattern+")")
			if !strings.ContainsAny(pattern, "*?") {
				rules = append(rules, edit+"("+before+pattern+"/**)")
			}
		}
	}
	for _, c := range s.Commands {
		rules = append(rules, command+"("+CalledAs(c)+")", command+"("+CalledAs(c)+" *)")
	}
	return rules
}

func CalledAs(script string) string { return "step-" + filepath.Base(script) }

var recording sync.Mutex

func homeFile(path string) (real string, data []byte, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	path = filepath.Join(home, path)
	real, err = filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(path); err == nil {
			return "", nil, fmt.Errorf("%s is a link to nothing", path)
		}
		return path, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	data, err = os.ReadFile(real)
	return real, data, err
}

func inHome(path string, change func(data []byte) ([]byte, error)) error {
	recording.Lock()
	defer recording.Unlock()
	path, data, err := homeFile(path)
	if err != nil {
		return err
	}
	made, err := change(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if bytes.Equal(made, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return WriteSynced(path, made)
}

func table(in map[string]any, name string) (map[string]any, error) {
	if in[name] == nil {
		in[name] = map[string]any{}
	}
	of, ok := in[name].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s is no table", name)
	}
	return of, nil
}

func AgentAround() string {
	for name, a := range Adapters {
		if slices.ContainsFunc(a.Markers, func(m string) bool { return os.Getenv(m) != "" }) {
			return name
		}
	}
	return ""
}

var sessionID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func SessionNamed(id string) string {
	if !sessionID.MatchString(id) {
		return ""
	}
	return id
}

func sessionAround() (program, id string) {
	if program = AgentAround(); program == "" || Adapters[program].session == "" {
		return program, ""
	}
	return program, SessionNamed(os.Getenv(Adapters[program].session))
}

func WithoutMarkers(env []string) []string {
	for _, a := range Adapters {
		env = Without(env, a.Markers)
	}
	return env
}

func Without(env, names []string) []string {
	return slices.DeleteFunc(env, func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		return slices.Contains(names, name)
	})
}
