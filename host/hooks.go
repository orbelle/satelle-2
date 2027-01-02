package host

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

type hooks struct {
	file, dir string
	key       string
	each      []hook
	whole     string
	loads     func(path string) error
	apart     *hooks
	change    rewriting
}

type rewriting func(value []byte, wanted hook, known func(words []string) bool) (made []byte, taken []Hook, err error)

var hooked = map[string]*hooks{}

type hook struct {
	name, event, matcher, handler string
	calls                         []string
	again                         bool
	key                           string
	change                        rewriting
	form                          func(input []byte, brief string) string
}

type Hook struct {
	Event string
	Calls string
}

type Briefing struct {
	Path    string
	Taken   []Hook
	Changed bool
	Again   bool
}

type Installed struct {
	Briefing
	Program string
	Hooks   []string
	Ignored *Ignoring
	Err     error
}

const (
	briefName = "brief"
	ownsName  = "owns"
)

const (
	installsAll = "satelle install hooks"
	isMissing   = "missing"
	isOld       = "old"
)

var errSwitchedOff = errors.New(`switched off there with "enabled": false`)

const (
	inProgram = `\$\w+|\$\{\w+\}`
	bareWord  = "[^\\s\"'\\\\`;&|<>()*?\\[\\]{}#!$]"
	oneQuoted = `'[^']*'`
)

var (
	plainCall = regexp.MustCompile(`^\s*((?:` + bareWord + `|` + inProgram + `|"(?:[^"\\` + "`" + `$]|` + inProgram + `)*"|` + oneQuoted + `)+)` +
		`((?:[ \t]+(?:` + bareWord + `|"[^"\\` + "`" + `$]*"|` + oneQuoted + `)+)*)\s*$`)
	plainWord  = regexp.MustCompile(`(?:[^\s"']|"[^"]*"|'[^']*')+`)
	assignment = regexp.MustCompile(`^\w+=`)
	quotes     = strings.NewReplacer(`"`, "", `'`, "")
)

func callOf(command string) (words []string, ours bool) {
	m := plainCall.FindStringSubmatch(command)
	if m == nil || assignment.MatchString(m[1]) || path.Base(quotes.Replace(m[1])) != "satelle" {
		return nil, false
	}
	for _, word := range plainWord.FindAllString(m[2], -1) {
		words = append(words, quotes.Replace(word))
	}
	return words, true
}

func Briefed() []string { return having(briefName) }

func Asking() []string { return having(ownsName) }

func having(name string) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(hooked)), func(program string) bool {
		_, _, has := hooked[program].holding(name)
		return !has
	})
}

func BriefFor(program string, input []byte, brief string) (string, error) {
	if h := hooked[program]; h != nil {
		if _, one, _ := h.holding(briefName); one.form != nil {
			return one.form(input, brief), nil
		}
	}
	return "", fmt.Errorf("%s has no hook that takes the brief in a form of its own", program)
}

func (h *hooks) read(root string) (path string, data []byte, err error) {
	path = filepath.Join(root, h.file)
	at := root
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return path, nil, err
	}
	for _, name := range strings.Split(h.file, "/") {
		at = filepath.Join(at, name)
		if _, err := os.Lstat(at); errors.Is(err, os.ErrNotExist) {
			return path, []byte("{}\n"), nil
		}
		real, err := filepath.EvalSymlinks(at)
		if err != nil {
			return path, nil, err
		}
		if within, err := filepath.Rel(root, real); err != nil || !filepath.IsLocal(within) {
			return path, nil, fmt.Errorf("%s is a link to a place outside of %s, and it is left as it is", at, root)
		}
	}
	data, err = os.ReadFile(path)
	return path, data, err
}

func (h *hooks) rewritten(path string, data []byte, wanted hook, known func([]string) bool) (made string, taken []Hook, err error) {
	key, change := cmp.Or(wanted.key, h.key), h.change
	if wanted.change != nil {
		change = wanted.change
	}
	start, end, err := keyAt(path, data, key)
	if err != nil {
		return "", nil, err
	}
	value := []byte("{}")
	if start != 0 {
		value = data[start:end]
	}
	changed, taken, err := change(value, wanted, known)
	switch {
	case err != nil:
		return "", nil, fmt.Errorf("%s is left as it is, for its %s: %w", path, key, err)
	case bytes.Equal(changed, value):
		return string(data), nil, nil
	case start == 0:
		return withMember(data, key, string(changed)), taken, nil
	}
	return string(data[:start]) + string(changed) + string(data[end:]), taken, nil
}

func InstallBrief(dir, program string, known func(words []string) bool) (Briefing, error) {
	return installHook(dir, program, briefName, known)
}

func InstallOwns(dir, program string) (Briefing, error) {
	return installHook(dir, program, ownsName, anyCall)
}

func anyCall([]string) bool { return true }

func installHook(dir, program, name string, known func(words []string) bool) (b Briefing, err error) {
	if !slices.Contains(having(name), program) {
		return b, fmt.Errorf("%s has no hook %s that Satelle knows, and nothing was written", program, name)
	}
	h, wanted, _ := hooked[program].holding(name)
	root, err := toChange(dir)
	if err != nil {
		return b, err
	}
	b, err = h.install(root, []hook{wanted}, known)
	b.Again = wanted.again
	return b, err
}

func InstallHooks(ctx context.Context, dir string, known func(words []string) bool) (all []Installed, err error) {
	root, err := toChange(dir)
	if err != nil {
		return nil, err
	}
	for _, program := range slices.Sorted(maps.Keys(hooked)) {
		for _, h := range hooked[program].files() {
			made := Installed{Program: program}
			for _, one := range h.each {
				made.Hooks = append(made.Hooks, one.name)
			}
			if made.Briefing, err = h.install(root, h.each, known); err != nil {
				made.Err = fmt.Errorf("the hooks of %s are not installed in %s: %w", program, made.Path, err)
			} else if made.Ignored, err = ignoredBy(ctx, made.Path); err != nil {
				made.Err = fmt.Errorf("it is not known whether git ignores %s: %w", made.Path, err)
			}
			all = append(all, made)
		}
	}
	return all, nil
}

func toChange(dir string) (root string, err error) {
	if root, err = checkoutOf(dir); err != nil {
		return "", err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return "", err
	}
	if within, err := filepath.Rel(filepath.Join(root, folder, "runtime"), dir); err == nil && filepath.IsLocal(within) {
		return "", fmt.Errorf("%s is a work folder of the factory %s and not its checkout: run this in the checkout that is to be changed", dir, root)
	}
	return root, nil
}

func (h *hooks) files() []*hooks {
	if h.apart == nil {
		return []*hooks{h}
	}
	return []*hooks{h, h.apart}
}

func (h *hooks) holding(name string) (*hooks, hook, bool) {
	for _, file := range h.files() {
		if at := slices.IndexFunc(file.each, func(one hook) bool { return one.name == name }); at >= 0 {
			return file, file.each[at], true
		}
	}
	return h, hook{}, false
}

func (h *hooks) install(root string, wanted []hook, known func(words []string) bool) (b Briefing, err error) {
	path, data, err := h.read(root)
	b.Path = path
	if err != nil {
		return b, err
	}
	if h.whole != "" {
		same := string(data) == h.whole
		if !same && exists(path) {
			return b, fmt.Errorf("%s holds another text than Satelle writes there, and it is left as it is: move it away, and run this again", path)
		}
		if h.loads != nil {
			if err := h.loads(path); err != nil {
				return b, err
			}
		}
		if same {
			return b, nil
		}
		if err := replaceKept(path, h.whole); err != nil {
			return b, err
		}
		b.Changed = true
		return b, nil
	}
	made, all := string(data), []Hook(nil)
	for _, one := range wanted {
		var taken []Hook
		if made, taken, err = h.rewritten(path, []byte(made), one, known); err != nil {
			return b, err
		}
		all = append(all, taken...)
	}
	if made == string(data) {
		return b, nil
	}
	if err := replaceKept(path, made); err != nil {
		return b, err
	}
	b.Taken, b.Changed = all, true
	return b, nil
}

func HookNotes(dir string, known func(words []string) bool) (notes []string) {
	uses := usedIn(dir)
	for _, program := range slices.Sorted(maps.Keys(hooked)) {
		used := uses(program)
		for _, h := range hooked[program].files() {
			notes = append(notes, h.notes(dir, program, used, known)...)
		}
	}
	return notes
}

func usedIn(dir string) func(program string) bool {
	substrate := filepath.Join(dir, folder)
	if !exists(filepath.Join(substrate, configFile)) {
		return func(string) bool { return false }
	}
	agents, _ := agentsIn(substrate)
	machine := &Factory{Root: mainCheckout(dir)}
	return func(program string) bool {
		_, err := machine.finds(program)
		return err == nil || len(usersOf(program, agents)) != 0
	}
}

func (h *hooks) notes(dir, program string, used bool, known func(words []string) bool) (notes []string) {
	path, data, err := h.read(dir)
	say := func(format string, args ...any) { notes = append(notes, path+": "+fmt.Sprintf(format, args...)) }
	lacks, dead, off := map[string]string{}, []Hook(nil), false
	if err == nil && h.whole == "" {
		lacks, dead, off, err = h.lacking(path, data, known)
	}
	if err != nil {
		say("it was not checked whether a hook of %s is missing or old, or calls a command that this program does not have: %v", program, err)
		return notes
	}
	for _, call := range dead {
		does := installsAll + ", run in that checkout, takes it away"
		if off {
			does = "take it out by hand, because " + installsAll + " leaves the file as it is while the brief is switched off there"
		}
		say("the hook of %s calls %s, which this program does not have: %s", call.Event, call.Calls, does)
	}
	if !used {
		return notes
	}
	for _, one := range h.each {
		installs := installsAll
		if off {
			installs = fmt.Sprintf("satelle %s install %s", program, one.name)
		}
		switch {
		case h.whole != "" && !exists(path):
			lacks[one.name] = isMissing
		case h.whole != "" && string(data) != h.whole:
			say("the hook %s of %s may be old, because the file holds another text than this program writes there. %s leaves it as it is: move it away, and then run that command in that checkout", one.name, program, installsAll)
		}
		if how := lacks[one.name]; how != "" {
			say("the hook %s of %s is %s: %s, run in that checkout, puts it there", one.name, program, how, installs)
		}
	}
	return notes
}

func (h *hooks) lacking(path string, data []byte, known func(words []string) bool) (lacks map[string]string, dead []Hook, off bool, err error) {
	lacks = map[string]string{}
	looked := map[string]bool{}
	for _, one := range h.each {
		made, taken, err := h.rewritten(path, data, one, anyCall)
		switch {
		case errors.Is(err, errSwitchedOff):
			off = true
		case err != nil:
			return nil, nil, false, err
		case made != string(data) && len(taken) == 0:
			lacks[one.name] = isMissing
		case made != string(data):
			lacks[one.name] = isOld
		}
		if looked[one.key] {
			continue
		}
		looked[one.key] = true
		_, calls, err := h.rewritten(path, data, hook{key: one.key, change: one.change}, known)
		if err != nil {
			return nil, nil, false, err
		}
		dead = append(dead, calls...)
	}
	return lacks, dead, off, nil
}

type jsonField struct {
	name  string
	value json.RawMessage
}

func fieldsOf(data []byte) (fields []jsonField, err error) {
	read := json.NewDecoder(bytes.NewReader(data))
	if t, err := read.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("%.40s is no object", data)
	}
	for read.More() {
		name, err := read.Token()
		if err != nil {
			return nil, err
		}
		f := jsonField{name: fmt.Sprint(name)}
		if err := read.Decode(&f.value); err != nil {
			return nil, err
		}
		fields = append(fields, f)
	}
	return fields, nil
}

func objectOf(fields []jsonField) json.RawMessage {
	parts := make([]string, len(fields))
	for i, f := range fields {
		name, _ := json.Marshal(f.name)
		parts[i] = string(name) + ":" + string(f.value)
	}
	return json.RawMessage("{" + strings.Join(parts, ",") + "}")
}

func arrayOf(values []json.RawMessage) json.RawMessage {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = string(v)
	}
	return json.RawMessage("[" + strings.Join(parts, ",") + "]")
}

func sameJSON(a, b []byte) bool {
	var first, second any
	return json.Unmarshal(a, &first) == nil && json.Unmarshal(b, &second) == nil && reflect.DeepEqual(first, second)
}
