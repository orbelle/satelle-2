package factory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	leftFolder = "left"
	LeftEnd    = ".json"
	leastKept  = time.Hour
	keptFor    = 7 * 24 * time.Hour
	appends    = time.Second
)

var sessionName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

type Left struct {
	Program string
	Session string
	Home    string
	Dir     string
	Own     bool
	File    string
	Log     string
	Began   time.Time
	Swept   bool
	Told    bool

	Path string `json:"-"`
}

type stores struct {
	Variable string
	folder   string
	files    []string
	naming   func(home string, due map[string]*Left) (map[string][]string, error)
	prompts  func(home, dir string) (string, error)
	empties  func(home, dir string) error
	said     func(line []byte) string
	log      string
}

func (s stores) home(env []string, dir string) (string, error) {
	at := map[string]string{}
	for _, e := range env {
		name, value, _ := strings.Cut(e, "=")
		at[name] = value
	}
	home := at[s.Variable]
	if home == "" {
		if at["HOME"] == "" {
			return "", errors.New("HOME is not set")
		}
		home = filepath.Join(at["HOME"], s.folder)
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(dir, home)
	}
	return home, nil
}

func (f *Factory) LeftFile(id string) string {
	return filepath.Join(f.Root, Folder, "runtime", leftFolder, id+LeftEnd)
}

func (l *Left) Write() error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return WriteSynced(l.Path, data)
}

func ReadLeft(path string) (*Left, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	l := &Left{Path: path}
	return l, json.Unmarshal(data, l)
}

func (f *Factory) keepsLeft(program string, s AgentSession, file string, env []string) error {
	use := Adapters[program].Stores
	home, err := use.home(env, s.Dir)
	if err != nil {
		return err
	}
	l := &Left{Program: program, Home: home, Dir: s.Dir, File: file, Began: time.Now(), Path: f.LeftFile(s.ID)}
	if use.said == nil {
		l.Session = s.ID
	}
	if use.log != "" {
		l.Log = filepath.Join(filepath.Dir(s.File), use.log)
	}
	if real, err := filepath.EvalSymlinks(s.Dir); err == nil {
		l.Dir = real
	}
	if runtime, err := filepath.EvalSymlinks(f.Runtime()); err == nil {
		l.Own = strings.HasPrefix(l.Dir, runtime+string(filepath.Separator))
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), 0o700); err != nil {
		return err
	}
	return l.Write()
}

func (f *Factory) namesLeft(id, session string) error {
	l, err := ReadLeft(f.LeftFile(id))
	if errors.Is(err, fs.ErrNotExist) || err == nil && l.Session == session {
		return nil
	}
	if err != nil {
		return err
	}
	l.Session = session
	return l.Write()
}

func (l *Left) runs() bool {
	g := GroupIn(l.File)
	if !g.Alive() {
		return false
	}
	same, known := g.ours()
	return same || !known
}

func (f *Factory) DropLeft(ctx context.Context, now time.Time, tell func(string)) {
	c, err := f.Config(ctx)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(filepath.Dir(f.LeftFile("")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		tell("what the sessions of agents left is not known: " + err.Error())
	}
	var all []*Left
	due := map[[2]string][]*Left{}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != LeftEnd {
			continue
		}
		l, err := ReadLeft(f.LeftFile(strings.TrimSuffix(e.Name(), LeftEnd)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			tell("what a session of an agent left is not known: " + err.Error())
			continue
		}
		all = append(all, l)
		if _, known := Adapters[l.Program]; known && now.Sub(l.Began) >= c.Machine.SessionsKeptFor()-Moves && !l.runs() {
			at := [2]string{l.Program, l.Home}
			due[at] = append(due[at], l)
		}
	}
	for at, those := range due {
		use := Adapters[at[0]].Stores
		faults := use.sweep(at[1], those)
		for _, l := range those {
			before, err := *l, faults[l]
			l.Swept = err == nil
			if err == nil && (use.empties == nil || !l.Own || !Exists(l.Dir)) {
				all = slices.DeleteFunc(all, func(o *Left) bool { return o == l })
				if use.empties != nil && l.Own && !slices.ContainsFunc(all, l.beside) {
					err = use.empties(l.Home, l.Dir)
				}
				if err == nil {
					err = os.Remove(l.Path)
				}
				if err == nil {
					continue
				}
			}
			if err != nil && !l.Told {
				tell(fmt.Sprintf("what session %s of %s left stays: %v", l.Session, l.Program, err))
				l.Told = true
			}
			if *l == before {
				continue
			}
			if err := l.Write(); err != nil {
				tell("what a session of an agent left is not known: " + err.Error())
			}
		}
	}
}

func (l *Left) beside(o *Left) bool {
	return o.Program == l.Program && o.Home == l.Home && o.Dir == l.Dir
}

func (s stores) sweep(home string, due []*Left) map[*Left]error {
	faults := map[*Left]error{}
	add := func(l *Left, err error) { faults[l] = errors.Join(faults[l], err) }
	named := map[string]*Left{}
	for _, l := range due {
		if l.Swept {
			continue
		}
		if l.Log != "" {
			add(l, os.RemoveAll(l.Log))
		}
		if sessionName.MatchString(l.Session) {
			named[l.Session] = l
		}
	}
	if len(named) == 0 {
		return faults
	}
	naming := map[string][]string{}
	if s.naming != nil {
		var err error
		if naming, err = s.naming(home, named); err != nil {
			for _, l := range named {
				add(l, err)
			}
		}
	}
	prompts := map[string]map[string]bool{}
	for id, l := range named {
		paths := naming[id]
		for _, pattern := range s.files {
			found, err := expand(home, strings.ReplaceAll(pattern, "ID", id))
			add(l, err)
			paths = append(paths, found...)
		}
		for _, path := range paths {
			add(l, os.RemoveAll(path))
		}
		if s.prompts == nil {
			continue
		}
		path, err := s.prompts(home, l.Dir)
		add(l, err)
		if path != "" {
			if prompts[path] == nil {
				prompts[path] = map[string]bool{}
			}
			prompts[path][id] = true
		}
	}
	var rests []func()
	for path, ids := range prompts {
		rest, err := DropLines(path, ids)
		for id := range ids {
			add(named[id], err)
		}
		if rest != nil {
			rests = append(rests, func() {
				err := rest()
				for id := range ids {
					add(named[id], err)
				}
			})
		}
	}
	if len(rests) != 0 {
		time.Sleep(appends)
	}
	for _, rest := range rests {
		rest()
	}
	return faults
}

func expand(home, pattern string) (paths []string, err error) {
	paths = []string{home}
	for part := range strings.SplitSeq(pattern, "/") {
		var next []string
		for _, dir := range paths {
			if part != "*" {
				next = append(next, filepath.Join(dir, part))
				continue
			}
			entries, fault := os.ReadDir(dir)
			if !errors.Is(fault, fs.ErrNotExist) {
				err = errors.Join(err, fault)
			}
			for _, e := range entries {
				if !e.Type().IsRegular() {
					next = append(next, filepath.Join(dir, e.Name()))
				}
			}
		}
		paths = next
	}
	return paths, err
}

func DropLines(path string, ids map[string]bool) (rest func() error, err error) {
	path, err = filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if rest == nil {
			file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	whole := data[:bytes.LastIndexByte(data, '\n')+1]
	begun := data[len(whole):]
	var kept []byte
	for line := range bytes.Lines(whole) {
		var prompt struct {
			Session string `json:"session_id"`
		}
		if json.Unmarshal(line, &prompt) != nil || !ids[prompt.Session] {
			kept = append(kept, line...)
		}
	}
	if len(kept) == len(whole) {
		return nil, nil
	}
	if len(kept) == 0 {
		err = os.Remove(path)
	} else if err = WriteSynced(path, kept); err == nil {
		err = os.Chmod(path, info.Mode().Perm())
	}
	if err != nil {
		os.Remove(path + ".part")
		return nil, err
	}
	return func() error {
		defer file.Close()
		more, err := io.ReadAll(file)
		if more = append(begun, more...); err != nil || len(more) == 0 {
			return err
		}
		to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, err = to.Write(more)
		return errors.Join(err, to.Close())
	}, nil
}

func removeEmpty(dirs ...string) (err error) {
	for _, dir := range dirs {
		if fault := os.Remove(dir); !errors.Is(fault, fs.ErrNotExist) && !errors.Is(fault, fs.ErrExist) {
			err = errors.Join(err, fault)
		}
	}
	return err
}
