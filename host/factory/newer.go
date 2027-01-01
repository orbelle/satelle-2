package factory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	plainMode   = "100644"
	programMode = "100755"
	linkMode    = "120000"
)

var wholeCommit = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

type Origin struct{ Source, Folder, Commit string }

type NewFile struct {
	Name        string
	Change      string
	ChangedHere bool
}

type News struct {
	Source string
	Since  string
	Commit string
	Files  []NewFile
}

type fileState struct{ mode, id string }

type sourceChange struct {
	name        string
	kind        string
	before, now fileState
}

type compared struct {
	source        Tree
	top           string
	from          string
	since, commit string
	before, now   string
	changes       []sourceChange
}

func (o Origin) fault() error {
	if o.Source == "" || o.Commit == "" {
		return errors.New("it needs both source and commit")
	}
	if err := Plain("the source", o.Source); err != nil {
		return err
	}
	if _, err := inSource(o.Folder); err != nil {
		return err
	}
	if !wholeCommit.MatchString(o.Commit) {
		return fmt.Errorf("commit is %q, and it is the whole ID of a commit", o.Commit)
	}
	return nil
}

func originOf(top string) (Origin, error) {
	dir := filepath.Join(top, Folder)
	c, err := filesIn(dir)
	if err != nil {
		return Origin{}, err
	}
	if c.From != nil {
		return *c.From, nil
	}
	data, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		return Origin{}, err
	}
	first, _, _ := strings.Cut(string(data), "\n")
	o, ok := startedFrom(strings.TrimSpace(first))
	if !ok {
		return Origin{}, fmt.Errorf("this factory names no source: %s has no table from, and its first line names none", ConfigFile)
	}
	if err := o.fault(); err != nil {
		return Origin{}, fmt.Errorf("the first line of %s: %w", ConfigFile, err)
	}
	return o, nil
}

func startedFrom(line string) (o Origin, ok bool) {
	rest, ok := strings.CutPrefix(line, "# started from ")
	if !ok {
		return o, false
	}
	if o.Source, rest, ok = unquoted(rest); !ok {
		return o, false
	}
	if within, is := strings.CutPrefix(rest, " in "); is {
		if o.Folder, rest, ok = unquoted(within); !ok {
			return o, false
		}
	}
	o.Commit, ok = strings.CutPrefix(rest, " at ")
	return o, ok
}

func unquoted(text string) (value, rest string, ok bool) {
	quoted, err := strconv.QuotedPrefix(text)
	if err != nil {
		return "", "", false
	}
	value, err = strconv.Unquote(quoted)
	return value, text[len(quoted):], err == nil
}

func Newer(ctx context.Context, dir, revision string) (News, error) {
	var news News
	err := comparing(ctx, dir, revision, func(c compared) error {
		news = News{Source: c.from, Since: c.since, Commit: c.commit}
		for _, change := range c.changes {
			here, err := c.here(ctx, change.name)
			if err != nil {
				return err
			}
			if here != change.now {
				news.Files = append(news.Files, NewFile{Name: path.Join(Folder, change.name), Change: change.kind, ChangedHere: here != change.before})
			}
		}
		return nil
	})
	return news, err
}

func NewerIn(ctx context.Context, dir, revision, file string) (string, error) {
	var patch string
	err := comparing(ctx, dir, revision, func(c compared) (err error) {
		name, within := strings.CutPrefix(file, Folder+"/")
		if !within || !slices.ContainsFunc(c.changes, func(s sourceChange) bool { return s.name == name }) {
			return fmt.Errorf("%s changed nothing in %q since %s that init --from takes", c.from, file, c.since)
		}
		patch, err = c.source.Git(ctx, "diff-tree", "-p", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color",
			"--src-prefix=a/"+Folder+"/", "--dst-prefix=b/"+Folder+"/", c.before, c.now, "--", ":(literal)"+name)
		return err
	})
	return patch, err
}

func comparing(ctx context.Context, dir, revision string, do func(compared) error) error {
	err := func() error {
		temp, err := os.MkdirTemp("", "satelle-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
		c, err := comparedIn(ctx, temp, dir, revision)
		if err != nil {
			return err
		}
		return do(c)
	}()
	if err != nil {
		return errors.New(strings.Join(strings.Fields(err.Error()), " "))
	}
	return nil
}

func comparedIn(ctx context.Context, temp, dir, revision string) (c compared, err error) {
	if c.top, err = checkoutOf(dir); err != nil {
		return c, err
	}
	o, err := originOf(c.top)
	if err != nil {
		return c, err
	}
	within, err := inSource(o.Folder)
	if err != nil {
		return c, err
	}
	root := mainCheckout(c.top)
	if c.from, err = located(root, o.Source); err != nil {
		return c, err
	}
	if c.source, err = bareIn(ctx, temp, root, c.from); err != nil {
		return c, err
	}
	if c.since = c.source.Commit(ctx, o.Commit); c.since == "" {
		return c, fmt.Errorf("%s has no commit %s", c.from, o.Commit)
	}
	if c.commit, err = c.source.revision(ctx, c.from, revision); err != nil {
		return c, err
	}
	at := path.Join(within, Folder)
	for _, commit := range []string{c.since, c.commit} {
		if kind, err := c.source.Line(ctx, "cat-file", "-t", commit+":"+at); err != nil || kind != "tree" {
			return c, fmt.Errorf("%s holds no %s at %s", c.from, at, commit)
		}
	}
	c.before, c.now = c.since+":"+at, c.commit+":"+at
	c.changes, err = c.source.changes(ctx, c.before, c.now)
	return c, err
}

func (t Tree) changes(ctx context.Context, before, now string) (changes []sourceChange, err error) {
	out, err := t.Git(ctx, "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-renames", before, now)
	if err != nil {
		return nil, err
	}
	for pair := range slices.Chunk(Names(out), 2) {
		fields := strings.Fields(strings.TrimPrefix(pair[0], ":"))
		if len(pair) != 2 || len(fields) != 5 {
			return nil, fmt.Errorf("git diff-tree says %q", pair)
		}
		first, _, _ := strings.Cut(pair[1], "/")
		if slices.Contains(staysThere, first) {
			continue
		}
		change := sourceChange{name: pair[1], kind: "changed", before: fileState{fields[0], fields[2]}, now: fileState{fields[1], fields[3]}}
		switch fields[4] {
		case "A":
			change.kind, change.before = "added", fileState{}
		case "D":
			change.kind, change.now = "removed", fileState{}
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func (c compared) here(ctx context.Context, name string) (fileState, error) {
	file := filepath.Join(c.top, Folder, name)
	info, err := os.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return fileState{}, nil
	}
	if err != nil {
		return fileState{}, err
	}
	var held fileState
	var content string
	switch {
	case info.Mode().IsRegular():
		held.mode = plainMode
		if info.Mode()&0o100 != 0 {
			held.mode = programMode
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return fileState{}, err
		}
		content = string(data)
	case info.Mode()&fs.ModeSymlink != 0:
		held.mode = linkMode
		if content, err = os.Readlink(file); err != nil {
			return fileState{}, err
		}
	default:
		return fileState{mode: info.Mode().String()}, nil
	}
	held.id, err = c.source.Feed(ctx, content, "hash-object", "--stdin")
	held.id = strings.TrimSpace(held.id)
	return held, err
}
