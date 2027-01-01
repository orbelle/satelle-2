package host

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const ignored = "/runtime/"

var staysThere = []string{"runtime", configFile, machinesFile, remotesFile}

type Started struct {
	Top     string
	Source  string
	Commit  string
	Missing []string
}

func InitFrom(ctx context.Context, root, from, within, revision string) (Started, error) {
	s, err := starting(ctx, root)
	if err != nil {
		return Started{}, err
	}
	to := filepath.Join(s.top, folder)
	if _, err := os.Lstat(to); err == nil {
		return Started{}, fmt.Errorf("%s is already here", folder)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Started{}, err
	}
	if within, err = inSource(within); err != nil {
		return Started{}, err
	}
	at := path.Join(within, folder)
	if from, err = located(root, from); err != nil {
		return Started{}, err
	}
	part, err := os.MkdirTemp(s.top, folder+"-")
	if err != nil {
		return Started{}, err
	}
	defer os.RemoveAll(part)
	source, err := bareIn(ctx, part, root, from)
	if err != nil {
		return Started{}, err
	}
	commit, err := source.revision(ctx, from, revision)
	if err != nil {
		return Started{}, err
	}
	config, err := source.git(ctx, "cat-file", "blob", commit+":"+at+"/"+configFile)
	if err != nil {
		if within != "." {
			if kind, err := source.git(ctx, "cat-file", "-t", commit+":"+within); err != nil || strings.TrimSpace(kind) != "tree" {
				return Started{}, fmt.Errorf("%s has no folder %q at %s", from, within, commit)
			}
		}
		return Started{}, fmt.Errorf("%s holds no %s/%s at %s", from, at, configFile, commit)
	}
	machine, err := machineOf(config)
	if err != nil {
		return Started{}, fmt.Errorf("%s of %s: %w", configFile, from, err)
	}
	whole := filepath.Join(part, "whole")
	if err := source.export(ctx, commit+":"+at, whole); err != nil {
		return Started{}, err
	}
	origin := fmt.Sprintf("%q", from)
	if within != "." {
		origin += fmt.Sprintf(" in %q", within)
	}
	if err := own(whole, fmt.Sprintf("# started from %s at %s\n%s", origin, commit, s.config(machine))); err != nil {
		return Started{}, err
	}
	if err := os.Rename(whole, to); err != nil {
		return Started{}, err
	}
	missing, err := Check(s.top)
	if err != nil {
		missing = append(missing, strings.Split(err.Error(), "\n")...)
	}
	return Started{Top: s.top, Source: from, Commit: commit, Missing: missing}, nil
}

func inSource(within string) (string, error) {
	if within != "" && !filepath.IsLocal(within) {
		return "", fmt.Errorf("the folder %q leads out of the source", within)
	}
	return path.Clean(within), nil
}

func bareIn(ctx context.Context, dir, root, from string) (tree, error) {
	source := tree{dir: dir, gitDir: filepath.Join(dir, "source")}
	_, err := tree{dir: root}.git(ctx, "clone", "--quiet", "--bare", "--", from, source.gitDir)
	return source, err
}

func (t tree) revision(ctx context.Context, from, revision string) (string, error) {
	if revision == "" {
		revision = "HEAD"
	}
	if !strings.HasPrefix(revision, "-") {
		if commit := t.commit(ctx, revision); commit != "" {
			return commit, nil
		}
	}
	return "", fmt.Errorf("%s has no revision %q", from, revision)
}

func located(root, from string) (string, error) {
	path := from
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	if exists(path) {
		return filepath.Clean(path), nil
	}
	return from, plain("the source", from)
}

func plain(of, address string) error {
	if !strings.Contains(address, "://") {
		return nil
	}
	u, err := url.Parse(address)
	if err != nil || u.Opaque != "" {
		return errors.New("the address of " + of + " cannot be read")
	}
	_, password := u.User.Password()
	if password || u.User != nil && (u.Scheme == "http" || u.Scheme == "https") {
		return errors.New("the address of " + of + " holds a sign-in, and it would be written down: leave it out, and git asks its credential helper")
	}
	if strings.ContainsAny(address, "?#") {
		return errors.New("the address of " + of + " holds a query or a fragment, which can hide a sign-in, and it would be written down: leave it out")
	}
	return nil
}

func machineOf(config string) (string, error) {
	file := struct {
		Machine  map[string]any `toml:"machine,omitempty"`
		Parallel map[string]any `toml:"parallel,omitempty"`
	}{}
	if err := toml.Unmarshal([]byte(config), &file); err != nil {
		return "", err
	}
	text, err := toml.Marshal(file)
	return string(text), err
}

func own(dir, config string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	const ignore = ".gitignore"
	text := ""
	if info, err := root.Lstat(ignore); err == nil && info.Mode().IsRegular() {
		data, err := root.ReadFile(ignore)
		if err != nil {
			return err
		}
		text = string(data)
	}
	if !slices.Contains(strings.Split(text, "\n"), ignored) {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += ignored + "\n"
	}
	for _, name := range append(slices.Clone(staysThere), ignore) {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	if err := root.WriteFile(configFile, []byte(config), 0o644); err != nil {
		return err
	}
	return root.WriteFile(ignore, []byte(text), 0o644)
}
