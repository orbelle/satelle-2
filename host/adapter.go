package host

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
	args     func(session) []string
	stdin    func(session) string
	goesOn   func(args []string, id, file, prompt string) (again []string, stdin string)
	inWords  bool
	apart    bool
	told     func(session) string
	out      func([]byte, *answer)
	limit    func(said string, now time.Time) (until time.Time, reached bool)
	session  string
	markers  []string
	levels   []string
	outranks []string
	sets     []string
	install  string
	signIn   string
	trust    *trust
	records  func(dir string) error
	automode *automode
	atWork   *atWork
	stores   stores
	toolless *toolless
}

type toolless struct {
	sets []string
	most int
}

type atWork struct {
	most  int
	ends  func(io.Reader) (bool, error)
	gives func(words string) any
}

type session struct {
	id           string
	item         string
	model        string
	effort       string
	dir          string
	reader       bool
	checkout     string
	facts        string
	attached     string
	repositories string
	git          string
	prompt       string
	file         string
	writes       []string
	commands     []string
	applied      string
	reads        []string
	notes        []string
	asks         string
	gives        string
	config       Config
	trusted      []string
	answers      []string
	branches     bool
	actions      bool
	raises       *engine.Raises
	proposes     bool
	criteria     []string
	lacks        bool
	misses       bool
	tags         []string
	noTools      bool
}

type answer struct {
	verdict engine.Verdict
	reason  string
	session string
	refused []string
	fault   string
	calls   map[string]string
	limited bool
	began   bool
	unbegun bool
	until   time.Time
	word    string
	because []string
	ran     string
	branch  engine.Chosen
	action  json.RawMessage
	stories json.RawMessage
	joins   json.RawMessage
	rulings json.RawMessage
	did     string
	lacks   string
	tags    json.RawMessage

	missed   *string
	commands []string
	dir      string
}

var adapters = map[string]adapter{"claude": claude, "grok": grok, "agy": agy}

const reasonOf = "all of the reply that the next step gets; with the verdict failed it holds each finding in full, with the file and the line where it has one, and does not point to text elsewhere in the reply"

const reasonSchema = `"reason":{"type":"string","description":"` + reasonOf + `"}`

const verdictSchema = `{"type":"object","properties":{"verdict":{"type":"string","enum":["passed","failed","cannot"]},` + reasonSchema + `},"required":["verdict","reason"],"additionalProperties":false}`

func (a *answer) judged(raw json.RawMessage) {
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
		a.action, a.reason, a.tags = v.Action, v.Reason, v.Tags
	}
	if v.Verdict == "" && v.Answer != "" || slices.Contains([]engine.Verdict{engine.Passed, engine.Failed, engine.Cannot}, v.Verdict) {
		a.verdict = v.Verdict
		a.reason, a.lacks, a.missed, a.tags = v.Reason, v.Lacks, v.Missed, v.Tags
		a.word, a.because = v.Answer, v.Because
		a.stories, a.joins, a.rulings = v.Stories, v.Joins, v.Rulings
		a.branch = engine.Chosen{Name: strings.TrimSpace(v.Branch), Reason: strings.TrimSpace(v.Why)}
	}
}

const wordOf = "nothing when there was nothing to do, and the task then ends at this step"

const lacksOf = "with the verdict cannot: what this machine lacks for the work, or left out; the work then goes to another machine"

const missedOf = "with the verdict cannot, when the cause is that a command of the step was called by a wrong path or name, and was refused or not found: that call as it was written; otherwise empty. It is not something that the machine lacks"

const tagsOf = "tags that the story then has, each with the reason for it, or left out; a step or gate that goes by such a tag comes when the story gets there"

const becauseOf = "the ID of each story that made it so"

const (
	branchOf       = "the branch that the story starts from and lands on, or empty to keep the present one"
	branchReasonOf = "why it is not the default, or empty"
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
	storiesSchema = `{"type":"array","description":"with the verdict passed: the new stories that this step raises, or left out",` +
		`"items":{"type":"object","properties":{"title":{"type":"string","description":"one line that names the story"},"text":{"type":"string","description":"what it asks for, with its criteria"},` +
		`"category":{"type":"string"},"tags":{"type":"array","items":{"type":"string"}},"repository":{"type":"string"},"source":{"type":"string"},"source_name":{"type":"string"},"link":{"type":"string"}},` +
		`"required":["title"],"additionalProperties":false}}`
	joinsSchema = `{"type":"array","description":"with the verdict passed: the IDs of open stories that already do what is asked, or left out","items":{"type":"string"}}`
)

const proposalSchema = `"only":{"type":"string","description":"for do or decide, and left out unless nobody but the operator can deal with it: what only they have for it, in one line; it is a proposal"},`

func (s session) actionSchema() string {
	if !s.proposes {
		return actionSchema
	}
	return strings.Replace(actionSchema, `"steps":`, proposalSchema+`"steps":`, 1)
}

func (s session) criteriaSchema() string {
	about := "the verdict on each criterion of the text"
	if s.actions {
		about += "; beside an action it does not count"
	}
	verdicts, _ := json.Marshal(engine.Rulings)
	var each []string
	for _, name := range s.criteria {
		quoted, _ := json.Marshal(name)
		each = append(each, string(quoted)+`:{"type":"object","properties":{"verdict":{"type":"string","enum":`+string(verdicts)+
			`},"shown_by":{"type":"string","description":"what shows it: tests, a command with its output or a place in the product"}},"required":["verdict","shown_by"],"additionalProperties":false}`)
	}
	names, _ := json.Marshal(s.criteria)
	return `{"type":"object","description":"` + about + `","properties":{` + strings.Join(each, ",") + `},"required":` + string(names) + `,"additionalProperties":false}`
}

func (s session) tagsSchema() string {
	tags, _ := json.Marshal(s.tags)
	return `{"type":"array","description":"` + tagsOf + `","items":{"type":"object","properties":{"tag":{"type":"string","enum":` + string(tags) +
		`},"reason":{"type":"string"}},"required":["tag","reason"],"additionalProperties":false}}`
}

func (a *answer) tagged() (tags []engine.Tagging, err error) {
	if len(a.tags) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(a.tags, &tags); err != nil {
		return nil, fmt.Errorf("the tags of the answer cannot be read, and none is added: %w", err)
	}
	return tags, nil
}

func (s session) schema() string {
	schema := s.answerSchema()
	if s.lacks {
		schema = strings.Replace(schema, `"properties":{`, `"properties":{"lacks":{"type":"string","description":"`+lacksOf+`"},`, 1)
	}
	if len(s.tags) != 0 {
		schema = strings.Replace(schema, `"properties":{`, `"properties":{"tags":`+s.tagsSchema()+`,`, 1)
	}
	if s.misses {
		schema = requiring(schema, "missed", `{"type":"string","description":"`+missedOf+`"}`)
	}
	if len(s.criteria) == 0 {
		return schema
	}
	return requiring(schema, "criteria", s.criteriaSchema())
}

func requiring(schema, name, of string) string {
	const required = `"required":[`
	at := strings.LastIndex(schema, required) + len(required)
	schema = schema[:at] + `"` + name + `",` + schema[at:]
	return strings.Replace(schema, `"properties":{`, `"properties":{"`+name+`":`+of+`,`, 1)
}

func (s session) answerSchema() string {
	schema := s.verdictSchema()
	if s.raises != nil {
		schema = strings.Replace(schema, reasonSchema, reasonSchema+`,"stories":`+storiesSchema+`,"joins":`+joinsSchema, 1)
	}
	if !s.actions {
		return schema
	}
	return strings.NewReplacer(reasonSchema, reasonSchema+`,"action":`+s.actionSchema(), `"required":["verdict",`, `"required":[`).Replace(schema)
}

func (s session) verdictSchema() string {
	if s.branches {
		return strings.NewReplacer(reasonSchema+`}`, reasonSchema+`,"branch":{"type":"string","description":"`+branchOf+
			`"},"branch_reason":{"type":"string","description":"`+branchReasonOf+`"}}`,
			`"required":["verdict","reason"]`, `"required":["verdict","reason","branch","branch_reason"]`).Replace(verdictSchema)
	}
	if len(s.answers) == 0 {
		return verdictSchema
	}
	words, _ := json.Marshal(s.answers)
	if s.actions {
		return strings.Replace(verdictSchema, reasonSchema+`}`, reasonSchema+`,"answer":{"type":"string","enum":`+string(words)+
			`,"description":"`+wordOf+`"}}`, 1)
	}
	return strings.NewReplacer(reasonSchema+`}`, reasonSchema+`,"answer":{"type":"string","enum":`+string(words)+
		`},"because":{"type":"array","items":{"type":"string"},"description":"`+becauseOf+`"}}`,
		`"required":["verdict","reason"]`, `"required":["verdict","reason","answer","because"]`).Replace(verdictSchema)
}

func (s session) inWords() string {
	words := s.answerWords()
	if s.lacks {
		words = strings.TrimSuffix(words, "\n") + `; the object can also hold "lacks", a string, ` + lacksOf + "\n"
	}
	if len(s.tags) != 0 {
		words = strings.TrimSuffix(words, "\n") + `; the object can also hold "tags", which fits this JSON schema: ` + s.tagsSchema() + "\n"
	}
	if s.misses {
		words = strings.TrimSuffix(words, "\n") + `; the object also holds "missed", a string, ` + missedOf + "\n"
	}
	if len(s.criteria) == 0 {
		return words
	}
	return strings.TrimSuffix(words, "\n") + `; the object also holds "criteria", which fits this JSON schema: ` + s.criteriaSchema() + "\n"
}

func (a *answer) criteria() (list []engine.Criterion, err error) {
	if len(a.rulings) == 0 {
		return nil, nil
	}
	read := json.NewDecoder(bytes.NewReader(a.rulings))
	if t, err := read.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("criteria of the answer cannot be read: %s is no object", a.rulings)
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

func (s session) answerWords() string {
	words := s.verdictWords()
	if s.raises != nil {
		words = strings.TrimSuffix(words, "\n") + `; the object can also hold "stories", which fits this JSON schema: ` + storiesSchema + `, and "joins", which fits this one: ` + joinsSchema + "\n"
	}
	if !s.actions {
		return words
	} else {
		return strings.TrimSuffix(words, "\n") + `; in place of "verdict" the object can hold "action", which fits this JSON schema: ` + s.actionSchema() + "\n"
	}
}

func (s session) verdictWords() string {
	if s.branches {
		return strings.Replace(verdictInWords, `"why"}`, `"why", "branch": "`+branchOf+`", "branch_reason": "`+branchReasonOf+`"}`, 1)
	}
	if len(s.answers) == 0 {
		return verdictInWords
	}
	words := make([]string, len(s.answers))
	for i, word := range s.answers {
		quoted, _ := json.Marshal(word)
		words[i] = string(quoted)
	}
	if s.actions {
		return strings.Replace(verdictInWords, `"why"}`, `"why", "answer": `+strings.Join(words, " or ")+`, `+wordOf+`}`, 1)
	}
	return strings.Replace(verdictInWords, `"why"}`, `"why", "answer": `+strings.Join(words, " or ")+`, "because": [`+becauseOf+`]}`, 1)
}

func (a *answer) judgedInWords(text string) {
	if object := lastAnswer(text); object != nil {
		a.judged(object)
	}
}

func (a *answer) refuse(what string) {
	said := []rune(veil(strings.TrimSpace(what)))
	what = string(said[:min(len(said), 300)])
	if !slices.Contains(a.refused, what) {
		a.refused = append(a.refused, what)
	}
}

func (s session) mode(reads, edits, runs string) string {
	switch {
	case len(s.commands) != 0:
		return runs
	case len(s.writes) != 0:
		return edits
	}
	return reads
}

func (s session) folders() (all []string) {
	for _, folder := range []string{filepath.Dir(s.file), s.checkout, s.dir, s.facts, s.repositories, s.attached} {
		if folder != "" && !slices.ContainsFunc(all, func(in string) bool { return folder == in || strings.HasPrefix(folder, in+"/") }) {
			all = append(all, folder)
		}
	}
	return all
}

func (s session) option(flag, value string) []string {
	if value == "" {
		return nil
	}
	return []string{flag, value}
}

func (s session) rules(edits []string, before, command string) (rules []string) {
	for _, pattern := range s.writes {
		for _, edit := range edits {
			rules = append(rules, edit+"("+before+pattern+")")
			if !strings.ContainsAny(pattern, "*?") {
				rules = append(rules, edit+"("+before+pattern+"/**)")
			}
		}
	}
	for _, c := range s.commands {
		rules = append(rules, command+"("+calledAs(c)+")", command+"("+calledAs(c)+" *)")
	}
	return rules
}

func calledAs(script string) string { return "step-" + filepath.Base(script) }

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
	return writeSynced(path, made)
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

func agentAround() string {
	for name, a := range adapters {
		if slices.ContainsFunc(a.markers, func(m string) bool { return os.Getenv(m) != "" }) {
			return name
		}
	}
	return ""
}

var sessionID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func sessionNamed(id string) string {
	if !sessionID.MatchString(id) {
		return ""
	}
	return id
}

func sessionAround() (program, id string) {
	if program = agentAround(); program == "" || adapters[program].session == "" {
		return program, ""
	}
	return program, sessionNamed(os.Getenv(adapters[program].session))
}

func withoutMarkers(env []string) []string {
	for _, a := range adapters {
		env = without(env, a.markers)
	}
	return env
}

func without(env, names []string) []string {
	return slices.DeleteFunc(env, func(e string) bool {
		name, _, _ := strings.Cut(e, "=")
		return slices.Contains(names, name)
	})
}
