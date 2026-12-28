package host

import (
	"bytes"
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
	file   string
	event  string
	change func(value []byte, event string, known func(words []string) bool) (made []byte, taken []Hook, err error)
	text   string
	loads  func(path string) error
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

func briefs() map[string]*hooks {
	all := maps.Clone(ownFiles)
	for name, a := range adapters {
		if a.hooks != nil {
			all[name] = a.hooks
		}
	}
	return all
}

func Briefed() []string { return slices.Sorted(maps.Keys(briefs())) }

func (h *hooks) read(root string) (path string, data []byte, err error) {
	path = filepath.Join(root, h.file)
	at := root
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return path, nil, err
	}
	for _, name := range strings.Split(h.file, "/") {
		at = filepath.Join(at, name)
		if _, err := os.Lstat(at); errors.Is(err, os.ErrNotExist) {
			return path, nil, nil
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

func (h *hooks) rewritten(path string, data []byte, event string, known func([]string) bool) (made string, taken []Hook, err error) {
	if h.change == nil {
		if data != nil && string(data) != h.text {
			return "", nil, fmt.Errorf("%s is not as this program writes it, and it is left as it is: move it away first", path)
		}
		return h.text, nil, h.loads(path)
	}
	if data == nil {
		data = []byte("{}\n")
	}
	start, end, err := keyAt(path, data, "hooks")
	if err != nil {
		return "", nil, err
	}
	value := []byte("{}")
	if start != 0 {
		value = data[start:end]
	}
	changed, taken, err := h.change(value, event, known)
	switch {
	case err != nil:
		return "", nil, fmt.Errorf("hooks of %s cannot be read, and it is left as it is: %w", path, err)
	case bytes.Equal(changed, value):
		return string(data), nil, nil
	case start == 0:
		return withMember(data, "hooks", string(changed)), taken, nil
	}
	return string(data[:start]) + string(changed) + string(data[end:]), taken, nil
}

func InstallBrief(dir, program string, known func(words []string) bool) (b Briefing, err error) {
	h := briefs()[program]
	if h == nil {
		return b, fmt.Errorf("%s has no hooks that Satelle knows", program)
	}
	root, err := checkoutOf(dir)
	if err != nil {
		return b, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return b, err
	}
	if within, err := filepath.Rel(filepath.Join(root, folder, "runtime"), dir); err == nil && filepath.IsLocal(within) {
		return b, fmt.Errorf("%s is a work folder of the factory %s and not its checkout: run this in the checkout that is to be changed", dir, root)
	}
	var data []byte
	if b.Path, data, err = h.read(root); err != nil {
		return b, err
	}
	made, taken, err := h.rewritten(b.Path, data, h.event, known)
	if err != nil || made == string(data) {
		return b, err
	}
	b.Taken, b.Changed = taken, true
	return b, replaceKept(b.Path, made)
}

func DeadHooks(dir string, known func(words []string) bool) (notes []string) {
	all := briefs()
	for _, program := range Briefed() {
		h := all[program]
		if h.change == nil {
			continue
		}
		path, data, err := h.read(dir)
		var dead []Hook
		if err == nil {
			_, dead, err = h.rewritten(path, data, "", known)
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("it was not checked whether a hook calls a command that this program does not have: %v", err))
		}
		for _, hook := range dead {
			notes = append(notes, fmt.Sprintf("%s: the hook of %s calls %s, which this program does not have: satelle %s install brief replaces it", h.file, hook.Event, hook.Calls, program))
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

func sameJSON(a, b []byte) bool {
	var first, second any
	return json.Unmarshal(a, &first) == nil && json.Unmarshal(b, &second) == nil && reflect.DeepEqual(first, second)
}
