package factory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/kernel"
)

const OpStoryFileRemoved = "story.file.removed"

func (s *State) KeepStoryFiles() bool { return s.Policy == nil || !s.Policy.DropStoryFiles }

func CheckoutPath(source string) (string, bool) {
	if source == "" || source == "-" || filepath.IsAbs(filepath.FromSlash(source)) || !filepath.IsLocal(filepath.FromSlash(source)) {
		return "", false
	}
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(source))), true
}

type HeldStoryFile struct {
	Path string
	Item *Item
	Data []byte
}

func (s *State) HeldStoryFiles(repo, stories string) ([]HeldStoryFile, error) {
	bySource := map[string]*Item{}
	for _, it := range s.Stories() {
		if p, ok := CheckoutPath(it.Source); ok {
			bySource[p] = it
		}
	}
	paths := map[string]bool{}
	err := filepath.WalkDir(stories, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == stories {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".md") || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		if rel, err := filepath.Rel(repo, p); err == nil && filepath.IsLocal(rel) {
			paths[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for p := range bySource {
		paths[p] = true
	}
	var out []HeldStoryFile
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		abs := filepath.Join(repo, filepath.FromSlash(p))
		info, err := os.Lstat(abs)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		st, err := ParseStory(data)
		if err != nil {
			continue
		}
		it := bySource[p]
		if it == nil && st.ID != "" {
			if it = s.Items[st.ID]; it != nil && it.Kind != StoryKind {
				it = nil
			}
		}
		if it == nil || st.Holds(it) != nil {
			continue
		}
		out = append(out, HeldStoryFile{Path: p, Item: it, Data: data})
	}
	return out, nil
}

func (h HeldStoryFile) Remove(repo string) error {
	abs := filepath.Join(repo, filepath.FromSlash(h.Path))
	now, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	if !bytes.Equal(now, h.Data) {
		return fmt.Errorf("%s changed since it was read; it is kept", h.Path)
	}
	return os.Remove(abs)
}

func (f *Factory) RecordStoryFileRemoved(id, path string) error {
	return f.update(func(s *State) error {
		it := s.Items[id]
		if it == nil || it.Kind != StoryKind {
			return fmt.Errorf("no story %s in the ledger", id)
		}
		s.record("satelle", OpStoryFileRemoved, id, it.Station, mustJSON(map[string]string{
			"path": path, "state": it.Finished(), "why": "[stories] keep_files = false: the ledger is the only copy"}))
		return nil
	})
}

func (s *State) RaisedStory(it *Item, shape kernel.Shape) StoryFile {
	st := StoryFromItem(it, shape)
	for _, e := range s.Events {
		if e.Operation != "story.new" && e.Operation != OpStoryRevise || e.Subject != it.ID {
			continue
		}
		var raised struct {
			Workflow *string `json:"workflow"`
		}
		if json.Unmarshal([]byte(e.Evidence), &raised) == nil && raised.Workflow != nil {
			st.Workflow = *raised.Workflow
		}
	}
	if it.Done && it.Revision != "" && it.SourceDigest != "" && !st.HasDigest(it.SourceDigest) {
		done := st
		done.State, done.Revision = StateDone, it.Revision
		if done.HasDigest(it.SourceDigest) {
			return done
		}
	}
	return st
}
