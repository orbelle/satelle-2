package factory

import (
	"bytes"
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

type Hooks struct {
	File, dir string
	Key       string
	Each      []HookLine
	whole     string
	Change    func(value []byte, wanted HookLine, known func(words []string) bool) (made []byte, taken []Hook, err error)
}

var Hooked = map[string]*Hooks{}

type HookLine struct {
	Name, Event, matcher, Handler string
	Calls                         []string
}

type Hook struct {
	Event string
	Calls string
}

type Briefing struct {
	Path    string
	Taken   []Hook
	Changed bool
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
	return slices.DeleteFunc(slices.Sorted(maps.Keys(Hooked)), func(program string) bool {
		_, has := Hooked[program].named(name)
		return !has
	})
}

func (h *Hooks) read(root string) (path string, data []byte, err error) {
	path = filepath.Join(root, h.File)
	at := root
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return path, nil, err
	}
	for _, name := range strings.Split(h.File, "/") {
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

func (h *Hooks) rewritten(path string, data []byte, wanted HookLine, known func([]string) bool) (made string, taken []Hook, err error) {
	start, end, err := keyAt(path, data, h.Key)
	if err != nil {
		return "", nil, err
	}
	value := []byte("{}")
	if start != 0 {
		value = data[start:end]
	}
	changed, taken, err := h.Change(value, wanted, known)
	switch {
	case err != nil:
		return "", nil, fmt.Errorf("%s of %s cannot be read, and it is left as it is: %w", h.Key, path, err)
	case bytes.Equal(changed, value):
		return string(data), nil, nil
	case start == 0:
		return withMember(data, h.Key, string(changed)), taken, nil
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
	h := Hooked[program]
	if !slices.Contains(having(name), program) {
		return b, fmt.Errorf("%s has no hook %s that Satelle knows, and nothing was written", program, name)
	}
	wanted, _ := h.named(name)
	root, err := toChange(dir)
	if err != nil {
		return b, err
	}
	return h.install(root, []HookLine{wanted}, known)
}

func InstallHooks(ctx context.Context, dir string, known func(words []string) bool) (all []Installed, err error) {
	root, err := toChange(dir)
	if err != nil {
		return nil, err
	}
	for _, program := range slices.Sorted(maps.Keys(Hooked)) {
		h, made := Hooked[program], Installed{Program: program}
		for _, one := range h.Each {
			made.Hooks = append(made.Hooks, one.Name)
		}
		if made.Briefing, err = h.install(root, h.Each, known); err != nil {
			made.Err = fmt.Errorf("the hooks of %s are not installed in %s: %w", program, made.Path, err)
		} else if made.Ignored, err = ignoredBy(ctx, made.Path); err != nil {
			made.Err = fmt.Errorf("it is not known whether git ignores %s: %w", made.Path, err)
		}
		all = append(all, made)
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
	if within, err := filepath.Rel(filepath.Join(root, Folder, "runtime"), dir); err == nil && filepath.IsLocal(within) {
		return "", fmt.Errorf("%s is a work folder of the factory %s and not its checkout: run this in the checkout that is to be changed", dir, root)
	}
	return root, nil
}

func (h *Hooks) named(name string) (HookLine, bool) {
	at := slices.IndexFunc(h.Each, func(one HookLine) bool { return one.Name == name })
	if at < 0 {
		return HookLine{}, false
	}
	return h.Each[at], true
}

func (h *Hooks) install(root string, wanted []HookLine, known func(words []string) bool) (b Briefing, err error) {
	path, data, err := h.read(root)
	b.Path = path
	if err != nil {
		return b, err
	}
	if h.whole != "" {
		if string(data) == h.whole {
			return b, nil
		}
		if Exists(path) {
			return b, fmt.Errorf("%s holds another text than Satelle writes there, and it is left as it is: move it away, and run this again", path)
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

func (h *Hooks) lacksBrief(dir string) (path string, lacks bool) {
	path, data, err := h.read(dir)
	brief, has := h.named(briefName)
	if err != nil || !has {
		return path, false
	}
	made, taken, err := h.rewritten(path, data, brief, anyCall)
	return path, err == nil && made != string(data) && len(taken) == 0
}

func DeadHooks(dir string, known func(words []string) bool) (notes []string) {
	for _, program := range Briefed() {
		h := Hooked[program]
		path, data, err := h.read(dir)
		var dead []Hook
		if err == nil {
			_, dead, err = h.rewritten(path, data, HookLine{}, known)
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("it was not checked whether a hook calls a command that this program does not have, or gives a session the brief: %v", err))
		}
		for _, hook := range dead {
			notes = append(notes, fmt.Sprintf("%s: the hook of %s calls %s, which this program does not have: satelle %s install brief replaces it", h.File, hook.Event, hook.Calls, program))
		}
	}
	return notes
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

func SameJSON(a, b []byte) bool {
	var first, second any
	return json.Unmarshal(a, &first) == nil && json.Unmarshal(b, &second) == nil && reflect.DeepEqual(first, second)
}
