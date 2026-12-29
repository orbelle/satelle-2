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
	mends  func(value []byte) ([]byte, error)
}

type rule struct {
	file  string
	text  string
	needs string
	runs  string
}

type Hook struct {
	Event string
	Calls string
}

type Briefing struct {
	Path    string
	Taken   []Hook
	Changed bool
	Mended  string
	Needs   string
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

func Briefed() (programs []string) {
	for _, name := range slices.Sorted(maps.Keys(adapters)) {
		if adapters[name].hooks != nil || adapters[name].rule != nil {
			programs = append(programs, name)
		}
	}
	return programs
}

func readWithin(root, file, missing string) (path string, data []byte, err error) {
	path = filepath.Join(root, file)
	at := root
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return path, nil, err
	}
	for _, name := range strings.Split(file, "/") {
		at = filepath.Join(at, name)
		if _, err := os.Lstat(at); errors.Is(err, os.ErrNotExist) {
			return path, []byte(missing), nil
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

func (h *hooks) read(root string) (path string, data []byte, err error) {
	return readWithin(root, h.file, "{}\n")
}

func (h *hooks) replaced(path string, data []byte, event string, known func([]string) bool) (made string, taken []Hook, err error) {
	return rewritten(path, data, func(value []byte) ([]byte, []Hook, error) { return h.change(value, event, known) })
}

func (h *hooks) mended(path string, data []byte) (made string, err error) {
	made, _, err = rewritten(path, data, func(value []byte) ([]byte, []Hook, error) {
		changed, err := h.mends(value)
		return changed, nil, err
	})
	return made, err
}

func rewritten(path string, data []byte, change func(value []byte) ([]byte, []Hook, error)) (made string, taken []Hook, err error) {
	start, end, err := keyAt(path, data, "hooks")
	if err != nil {
		return "", nil, err
	}
	value := []byte("{}")
	if start != 0 {
		value = data[start:end]
	}
	changed, taken, err := change(value)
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

func (r *rule) rewritten(path, data string) (made string, err error) {
	lines := strings.Split(strings.TrimSpace(r.text), "\n")
	first, last := lines[0], lines[len(lines)-1]
	inside, placed := false, false
	for line := range strings.Lines(data) {
		said := strings.TrimRight(line, "\r\n")
		switch {
		case said == first && inside:
			return "", r.endless(path, first, last)
		case said == first:
			inside = true
			if !placed {
				made += r.text
				placed = true
			}
		case inside:
			inside = said != last
		default:
			made += line
		}
	}
	switch {
	case inside:
		return "", r.endless(path, first, last)
	case placed:
		return made, nil
	case made == "":
		return r.text, nil
	}
	return strings.TrimSuffix(made, "\n") + "\n\n" + r.text, nil
}

func (r *rule) endless(path, first, last string) error {
	return fmt.Errorf("%s has the line %q without the line %q further down, and it is left as it is", path, first, last)
}

func (r *rule) install(root string) (b Briefing, err error) {
	b.Needs = r.needs
	var data []byte
	if b.Path, data, err = readWithin(root, r.file, ""); err != nil {
		return b, err
	}
	made, err := r.rewritten(b.Path, string(data))
	if err != nil {
		return b, err
	}
	h := adapters[r.runs].hooks
	settings, before, err := h.read(root)
	if err != nil {
		return b, err
	}
	after, err := h.mended(settings, before)
	if err != nil {
		return b, err
	}
	if made != string(data) {
		if err := replaceKept(b.Path, made); err != nil {
			return b, err
		}
		b.Changed = true
	}
	if after != string(before) {
		if err := replaceKept(settings, after); err != nil {
			return b, err
		}
		b.Mended = settings
	}
	return b, nil
}

func InstallBrief(dir, program string, known func(words []string) bool) (b Briefing, err error) {
	h, r := adapters[program].hooks, adapters[program].rule
	if h == nil && r == nil {
		return b, fmt.Errorf("%s has no hooks and no file of instructions that Satelle knows", program)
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
	if r != nil {
		return r.install(root)
	}
	var data []byte
	if b.Path, data, err = h.read(root); err != nil {
		return b, err
	}
	made, taken, err := h.replaced(b.Path, data, h.event, known)
	if err != nil || made == string(data) {
		return b, err
	}
	b.Taken, b.Changed = taken, true
	return b, replaceKept(b.Path, made)
}

func (h *hooks) lacksBrief(dir string) (path string, lacks bool) {
	path, data, err := h.read(dir)
	if err != nil {
		return path, false
	}
	made, taken, err := h.replaced(path, data, h.event, func([]string) bool { return true })
	return path, err == nil && made != string(data) && len(taken) == 0
}

func (r *rule) lacksBrief(dir string) (path string, lacks bool) {
	path, data, err := readWithin(dir, r.file, "")
	return path, err == nil && !strings.Contains(string(data), "satelle brief")
}

func DeadHooks(dir string, known func(words []string) bool) (notes []string) {
	for _, program := range Briefed() {
		h := adapters[program].hooks
		if h == nil {
			continue
		}
		path, data, err := h.read(dir)
		var dead []Hook
		if err == nil {
			_, dead, err = h.replaced(path, data, "", known)
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("it was not checked whether a hook calls a command that this program does not have, or gives a session the brief: %v", err))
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
