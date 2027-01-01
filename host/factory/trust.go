package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Trust struct {
	File string
	Key  string
}

func (t *Trust) read(home string) (path string, data []byte, err error) {
	path = filepath.Join(home, t.File)
	if data, err = os.ReadFile(path); errors.Is(err, os.ErrNotExist) {
		return path, []byte("{}\n"), nil
	}
	return path, data, err
}

func keyAt(path string, data []byte, name string) (start, end int, err error) {
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || object == nil {
		return 0, 0, fmt.Errorf("%s is not plain JSON, and it is left as it is", path)
	}
	read := json.NewDecoder(bytes.NewReader(data))
	read.Token()
	for read.More() {
		key, _ := read.Token()
		var value json.RawMessage
		if err := read.Decode(&value); err != nil {
			return 0, 0, err
		}
		if key == name {
			end = int(read.InputOffset())
			start = end - len(value)
		}
	}
	return start, end, nil
}

func withMember(data []byte, name, value string) string {
	at := bytes.IndexByte(data, '{') + 1
	before, after := string(data[:at]), string(data[at:])
	added := "\n  \"" + name + "\": " + value
	if strings.TrimSpace(after) != "}" {
		added += ","
	} else {
		added += "\n"
	}
	return before + added + after
}

func (t *Trust) list(path string, data []byte) (folders []string, start, end int, err error) {
	if start, end, err = keyAt(path, data, t.Key); err != nil {
		return nil, 0, 0, err
	}
	if start != 0 && json.Unmarshal(data[start:end], &folders) != nil {
		return nil, 0, 0, fmt.Errorf("%s of %s is no list of folders, and it is left as it is", t.Key, path)
	}
	return folders, start, end, nil
}

func (t *Trust) Holds(home, dir string) (bool, error) {
	path, data, err := t.read(home)
	if err != nil {
		return false, err
	}
	folders, _, _, err := t.list(path, data)
	return slices.Contains(folders, dir), err
}

func (t *Trust) Add(home, dir string) error {
	path, data, err := t.read(home)
	if err != nil {
		return err
	}
	folders, start, end, err := t.list(path, data)
	if err != nil || slices.Contains(folders, dir) {
		return err
	}
	name, err := json.Marshal(dir)
	if err != nil {
		return err
	}
	made := ""
	switch {
	case len(folders) != 0:
		inner := strings.TrimRight(strings.TrimSuffix(string(data[start:end]), "]"), " \t\r\n")
		made = string(data[:start]) + inner + ", " + string(name) + string(data[start:end])[len(inner):] + string(data[end:])
	case start != 0:
		made = string(data[:start]) + "[" + string(name) + "]" + string(data[end:])
	default:
		made = withMember(data, t.Key, "["+string(name)+"]")
	}
	return replaceKept(path, made)
}

func (t *Trust) record(dir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	recording.Lock()
	defer recording.Unlock()
	return t.Add(home, dir)
}

func replaceKept(path, text string) error {
	mode := os.FileMode(0o600)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	part, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(part.Name())
	_, err = part.WriteString(text)
	if err := errors.Join(err, part.Chmod(mode), part.Sync(), part.Close()); err != nil {
		return err
	}
	return os.Rename(part.Name(), path)
}
