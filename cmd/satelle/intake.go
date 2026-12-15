package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
)

// storyNew raises a story from FILE ("-" for stdin), prints its ID and
// writes the ID back into FILE's front matter. The actor is -actor when
// given, else the principal mapped to this OS user. project is the .satelle
// directory whose satelle.toml declares the members ("" for a bare ledger).
func storyNew(dir, project, actor, path string) error {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	st, err := factory.ParseStory(data)
	if err != nil {
		return fmt.Errorf("%s: %w (satelle help stories shows the format)", path, err)
	}
	st.Source = storySource(project, path)
	if project != "" {
		cfg, err := readSettings(project)
		if err != nil {
			return err
		}
		if cfg != nil {
			if _, ok := cfg.Members[st.Member]; !ok {
				var known []string
				for name := range cfg.Members {
					known = append(known, name)
				}
				sort.Strings(known)
				return refused(fmt.Errorf("%s: member %q is not declared in satelle.toml (members: %s)", path, st.Member, strings.Join(known, ", ")))
			}
		}
	}
	f, actor, err := openLedger(dir, actor)
	if err != nil {
		return err
	}
	r, err := f.NewStory(actor, st)
	if err != nil {
		return refused(err)
	}
	fmt.Println(r.ID)
	if path == "-" || st.ID != "" {
		return nil
	}
	if err := writeBackID(path, data, r.ID); err != nil {
		return fmt.Errorf("raised %s but could not write its id into %s: %w; add id = %q to the front matter by hand", r.ID, path, err, r.ID)
	}
	return nil
}

// storySource is the story file as the ledger records it: its path relative
// to the repository when inside it, else its absolute path, "-" for stdin.
func storySource(project, path string) string {
	if path == "-" {
		return "-"
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	if project != "" {
		repo := filepath.Dir(project)
		if real, err := filepath.EvalSymlinks(repo); err == nil {
			repo = real
		}
		if rel, err := filepath.Rel(repo, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(abs)
}

// writeBackID replaces FILE with its content plus id = "ID" in the front
// matter, atomically and keeping its mode.
func writeBackID(path string, data []byte, id string) error {
	updated, err := factory.WithID(data, id)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".story-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(updated)
	if err == nil {
		err = tmp.Chmod(info.Mode().Perm())
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// principalForOSUser maps the OS user to the one principal declaring it.
// Locally this is attribution, not authentication (SPEC 15.4).
func principalForOSUser(f *factory.Factory) (string, error) {
	owner, err := localOwner()
	if err != nil {
		return "", err
	}
	s, err := f.Snapshot()
	if err != nil {
		return "", err
	}
	var found []string
	for name, p := range s.Authority {
		if p.OSUser == owner.OSUser {
			found = append(found, name)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("no principal is mapped to OS user %q; use -actor or have a person add one", owner.OSUser)
	default:
		sort.Strings(found)
		return "", errors.New("OS user " + owner.OSUser + " maps to several principals (" + strings.Join(found, ", ") + "); use -actor")
	}
}
