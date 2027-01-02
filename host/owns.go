package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"mvdan.cc/sh/v3/syntax"
)

const (
	ownsFile       = "owns.toml"
	ChangesCommand = "may-change"
	unknownText    = "$_"
	runsFor        = "SATELLE_RUNS_FOR"
)

type owned struct {
	Repositories []string
	Commands     []string
	Reads        []string
	Steps        map[string][]string
}

type ownsSaid struct {
	Longest *engine.Duration `toml:"longest_exception"`
	Owns    []owned
}

func (s ownsSaid) longest() time.Duration {
	if s.Longest == nil {
		return 0
	}
	return time.Duration(*s.Longest)
}

func ownsIn(dir string) (file ownsSaid, err error) {
	if err := decode(filepath.Join(dir, ownsFile), &file); errors.Is(err, os.ErrNotExist) {
		return ownsSaid{}, nil
	} else if err != nil {
		return ownsSaid{}, err
	}
	if file.Longest != nil && *file.Longest <= 0 {
		return ownsSaid{}, fmt.Errorf("%s: longest_exception is %s: it is how long an exception may last at most, so it is more than nothing", ownsFile, file.Longest)
	}
	listed := map[string]int{}
	for i, o := range file.Owns {
		if err := o.fault(i+1, listed); err != nil {
			return ownsSaid{}, fmt.Errorf("%s: entry %d %w", ownsFile, i+1, err)
		}
	}
	return file, nil
}

func (o owned) fault(entry int, listed map[string]int) error {
	blank := func(text string) bool { return strings.TrimSpace(text) == "" }
	switch {
	case len(o.Repositories) == 0:
		return errors.New("names no repository")
	case slices.ContainsFunc(o.Repositories, blank):
		return errors.New("has an empty name in repositories")
	case len(o.Commands) == 0:
		return errors.New("names no command")
	case slices.ContainsFunc(o.Commands, blank):
		return errors.New("has an empty text in commands")
	case slices.ContainsFunc(o.Reads, blank):
		return errors.New("has an empty text in reads")
	case o.Steps != nil && len(o.Steps) == 0:
		return errors.New("has steps without a workflow")
	}
	for _, flow := range slices.Sorted(maps.Keys(o.Steps)) {
		if len(o.Steps[flow]) == 0 {
			return fmt.Errorf("names workflow %q without a step", flow)
		}
	}
	for _, command := range slices.Concat(o.Commands, o.Reads) {
		words := strings.Join(listedWords(command), " ")
		if before := listed[words]; before != 0 {
			return fmt.Errorf("lists %q, which entry %d lists already", words, before)
		}
		listed[words] = entry
	}
	return nil
}

func listedWords(command string) []string { return withoutFolder(strings.Fields(command)) }

func withoutFolder(words []string) []string {
	return append([]string{path.Base(words[0])}, words[1:]...)
}

func ownerOf(all []owned, call []string) (owner owned, command, written string) {
	most := 0
	for _, o := range all {
		for i, listed := range slices.Concat(o.Commands, o.Reads) {
			words := listedWords(listed)
			if len(words) <= most || len(words) > len(call) || !slices.Equal(words, call[:len(words)]) {
				continue
			}
			most, owner, command, written = len(words), o, "", ""
			if i < len(o.Commands) {
				command, written = strings.Join(words, " "), listed
			}
		}
	}
	return owner, command, written
}

func callsIn(command string) (calls [][]string, err error) {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, err
	}
	syntax.Walk(file, func(node syntax.Node) bool {
		call, ok := node.(*syntax.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		words := make([]string, len(call.Args))
		for i, arg := range call.Args {
			words[i] = wordText(arg.Parts, false)
		}
		found, fault := callsOf(words)
		calls, err = append(calls, found...), errors.Join(err, fault)
		return true
	})
	return calls, err
}

func wordText(parts []syntax.WordPart, quoted bool) string {
	var text strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			text.WriteString(unescaped(p.Value, quoted))
		case *syntax.SglQuoted:
			text.WriteString(p.Value)
		case *syntax.DblQuoted:
			text.WriteString(wordText(p.Parts, true))
		default:
			text.WriteString(unknownText)
		}
	}
	return text.String()
}

func unescaped(literal string, quoted bool) string {
	var text strings.Builder
	for i := 0; i < len(literal); i++ {
		if literal[i] == '\\' && i+1 < len(literal) && (!quoted || strings.IndexByte("$`\"\\", literal[i+1]) >= 0) {
			i++
		}
		text.WriteByte(literal[i])
	}
	return text.String()
}

func callsOf(words []string) (calls [][]string, err error) {
	words = withoutFolder(words)
	calls = [][]string{words}
	if words[0] != "sh" && words[0] != "bash" {
		return calls, nil
	}
	rest, given := words[1:], false
	for len(rest) != 0 && len(rest[0]) > 1 && strings.ContainsAny(rest[0][:1], "-+") {
		option := rest[0]
		rest = rest[1:]
		if option == "--" {
			break
		}
		if strings.HasPrefix(option, "--") {
			continue
		}
		given = given || option[0] == '-' && strings.Contains(option, "c")
		if last := option[len(option)-1]; (last == 'o' || last == 'O') && len(rest) != 0 {
			rest = rest[1:]
		}
	}
	if len(rest) == 0 {
		return calls, nil
	}
	inner := callsOf
	if given {
		inner = func(words []string) ([][]string, error) { return callsIn(words[0]) }
	}
	found, err := inner(rest)
	return append(calls, found...), err
}

func (o owned) allows(repository, workflow, step string) bool {
	return slices.Contains(o.Repositories, repository) && (o.Steps == nil || slices.Contains(o.Steps[workflow], step))
}

func (o owned) refuses(command string, ofStep bool) string {
	names, one := "repository "+o.Repositories[0], "an item of "+strings.Join(o.Repositories, " or ")
	if len(o.Repositories) > 1 {
		names = "the repositories " + strings.Join(o.Repositories, ", ")
	}
	var at []string
	for _, flow := range slices.Sorted(maps.Keys(o.Steps)) {
		at = append(at, "step "+strings.Join(o.Steps[flow], " or ")+" of workflow "+flow)
	}
	if len(at) != 0 {
		one += " at " + strings.Join(at, ", or at ")
	}
	said := fmt.Sprintf("%s is not run: it belongs to %s, and only the agent of %s runs it. "+
		`Raise the change there: satelle request --title "TITLE" "TEXT", where TEXT names the repository and what is to change.`, command, names, one)
	if ofStep {
		said += " An agent of a step cannot run that itself: it writes the change into the reason of its verdict."
	}
	return said
}

func MayChange(ctx context.Context, in io.Reader, out io.Writer, item []string) error {
	if of := os.Getenv(runsFor); len(item) == 0 && of != "" {
		item = strings.Split(of, "\n")
	}
	command, refuse, err := commandIn(in)
	refusal := ""
	if err == nil {
		refusal, err = judgesChange(ctx, command, item)
	}
	if err != nil {
		return fmt.Errorf("whether another repository owns this command was not judged, and it goes on: %s", strings.ReplaceAll(strings.TrimSpace(err.Error()), "\n", "; "))
	}
	if refusal == "" {
		return nil
	}
	return json.NewEncoder(out).Encode(refuse(refusal))
}

func commandIn(in io.Reader) (command string, refuse func(why string) any, err error) {
	var call struct {
		Input struct{ Command string } `json:"tool_input"`
		Tool  struct {
			Args struct{ CommandLine string }
		} `json:"toolCall"`
	}
	if err := json.NewDecoder(in).Decode(&call); err != nil {
		return "", nil, fmt.Errorf("the call cannot be read: %w", err)
	}
	if line := call.Tool.Args.CommandLine; line != "" {
		return line, func(why string) any { return map[string]string{"decision": "deny", "reason": why} }, nil
	}
	return call.Input.Command, func(why string) any {
		return map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": beforeCommand, "permissionDecision": "deny", "permissionDecisionReason": why,
		}}
	}, nil
}

func judgesChange(ctx context.Context, command string, item []string) (refusal string, err error) {
	if strings.TrimSpace(command) == "" {
		return "", nil
	}
	f, all, err := ownsApplied(ctx)
	if err != nil || f == nil {
		return "", err
	}
	defer f.Close()
	calls, err := callsIn(command)
	type use struct{ exception, written, refusal string }
	var uses []use
	var open []engine.Exception
	for _, words := range calls {
		owner, command, written := ownerOf(all, words)
		if command == "" || len(item) == 3 && owner.allows(item[0], item[1], item[2]) {
			continue
		}
		refusal = owner.refuses(command, len(item) != 0)
		if len(item) != 0 {
			return refusal, nil
		}
		if len(uses) == 0 {
			var unread error
			unheard := f.hearsExceptions(ctx)
			if open, unread = f.exceptedHere(); unread == nil && len(open) == 0 {
				unread = unheard
			}
			if unread != nil {
				return fmt.Sprintf("%s Whether an exception is open cannot be told: %v", refusal, veil(unread.Error())), nil
			}
		}
		i := slices.IndexFunc(open, func(x engine.Exception) bool { return slices.Contains(owner.Repositories, x.Repository) })
		if i < 0 {
			return refusal, nil
		}
		uses = append(uses, use{open[i].ID, written, refusal})
	}
	for _, u := range uses {
		if unkept := f.ranUnder(u.exception, u.written); unkept != nil {
			return fmt.Sprintf("%s Exception %s is open, and that this ran under it cannot be written, so it does not run: %v", u.refusal, u.exception, veil(unkept.Error())), nil
		}
	}
	return "", err
}

func (f *Factory) exceptedHere() (open []engine.Exception, err error) {
	all, err := f.exceptions()
	now := time.Now()
	open = slices.DeleteFunc(all, func(x engine.Exception) bool { return !x.Open(now) })
	if err != nil || len(open) == 0 {
		return nil, err
	}
	inside, _, _, err := f.inside()
	if err != nil || inside != "" {
		return nil, err
	}
	return open, nil
}

func (f *Factory) asksOwner(ctx context.Context, s setting, a engine.Action) (string, error) {
	if len(a.Commands) == 0 {
		return "", nil
	}
	return f.judgesOwned(ctx, s.config.source, s.place.name, a.Workflow, a.Step)
}

func (f *Factory) judgesOwned(ctx context.Context, source, repository, workflow, step string) (string, error) {
	dir, err := f.substrate(ctx, source)
	if err != nil || !exists(filepath.Join(dir, ownsFile)) {
		return "", err
	}
	program, err := os.Executable()
	if err != nil {
		return "", err
	}
	return strings.Join([]string{word(program), ChangesCommand, word(repository), word(workflow), word(step)}, " "), nil
}

func projectDir() (dir string, err error) {
	for _, program := range Asking() {
		dir = cmp.Or(dir, os.Getenv(hooked[program].dir))
	}
	if dir != "" {
		return dir, nil
	}
	return os.Getwd()
}

func ownsApplied(ctx context.Context) (_ *Factory, all []owned, err error) {
	dir, err := projectDir()
	if err != nil {
		return nil, nil, err
	}
	root, err := Find(dir)
	if err != nil {
		return nil, nil, err
	}
	f, applied, err := ruled(root)
	if errors.Is(err, errNothingApplied) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var said ownsSaid
	source, err := sourceOf(applied)
	if err == nil {
		dir, err = f.substrate(ctx, source)
	}
	if err == nil {
		said, err = ownsIn(dir)
	}
	if err != nil || len(said.Owns) == 0 {
		f.Close()
		return nil, nil, err
	}
	return f, said.Owns, nil
}
