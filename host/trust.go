package host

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

type trust struct {
	file string
	key  string
}

func (t *trust) read(home string) (path string, data []byte, err error) {
	path = filepath.Join(home, t.file)
	if data, err = os.ReadFile(path); errors.Is(err, os.ErrNotExist) {
		return path, []byte("{}\n"), nil
	}
	return path, data, err
}

func (t *trust) list(path string, data []byte) (folders []string, start, end int, err error) {
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || object == nil {
		return nil, 0, 0, fmt.Errorf("%s is not plain JSON, and it is left as it is", path)
	}
	read := json.NewDecoder(bytes.NewReader(data))
	read.Token()
	for read.More() {
		key, _ := read.Token()
		var value json.RawMessage
		if err := read.Decode(&value); err != nil {
			return nil, 0, 0, err
		}
		if key == t.key {
			end = int(read.InputOffset())
			start = end - len(value)
		}
	}
	if start != 0 && json.Unmarshal(data[start:end], &folders) != nil {
		return nil, 0, 0, fmt.Errorf("%s of %s is no list of folders, and it is left as it is", t.key, path)
	}
	return folders, start, end, nil
}

func (t *trust) holds(home, dir string) (bool, error) {
	path, data, err := t.read(home)
	if err != nil {
		return false, err
	}
	folders, _, _, err := t.list(path, data)
	return slices.Contains(folders, dir), err
}

func (t *trust) add(home, dir string) error {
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
	before, after, added := "", "", "["+string(name)+"]"
	switch {
	case len(folders) != 0:
		inner := strings.TrimRight(strings.TrimSuffix(string(data[start:end]), "]"), " \t\r\n")
		before, after = string(data[:start])+inner, string(data[start:end])[len(inner):]+string(data[end:])
		added = ", " + string(name)
	case start != 0:
		before, after = string(data[:start]), string(data[end:])
	default:
		at := bytes.IndexByte(data, '{') + 1
		before, after = string(data[:at]), string(data[at:])
		added = "\n  \"" + t.key + "\": " + added
		if strings.TrimSpace(after) != "}" {
			added += ","
		} else {
			added += "\n"
		}
	}
	return replaceKept(path, before+added+after)
}

func (t *trust) record(dir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	recording.Lock()
	defer recording.Unlock()
	return t.add(home, dir)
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
