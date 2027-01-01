package factory

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

const FindsFiles = "find"

func Files(out io.Writer, args []string) error {
	end := slices.Index(args, "--")
	if end < 0 {
		return errors.New("it is not said which folders may be read")
	}
	folders, asked := args[:end], args[end+1:]
	print := bufio.NewWriter(out)
	var err error
	switch {
	case len(asked) == 2 && asked[0] == "list":
		err = inFolder(folders, asked[1], func(root *os.Root, at string) error { return list(print, root, at) })
	case len(asked) == 3 && asked[0] == "search":
		var expression *regexp.Regexp
		if expression, err = regexp.Compile(asked[1]); err == nil {
			err = inFolder(folders, asked[2], func(root *os.Root, at string) error { return search(print, root, at, asked[2], expression) })
		}
	default:
		err = errors.New("it takes: list FOLDER, or: search EXPRESSION FOLDER")
	}
	return errors.Join(err, print.Flush())
}

func inFolder(folders []string, asked string, do func(root *os.Root, at string) error) error {
	path, err := filepath.Abs(asked)
	if err != nil {
		return err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return err
	}
	for _, folder := range folders {
		if folder, err = url.PathUnescape(folder); err != nil {
			return err
		}
		if folder, err = filepath.EvalSymlinks(folder); err != nil {
			continue
		}
		at, err := filepath.Rel(folder, path)
		if err != nil || !filepath.IsLocal(at) {
			continue
		}
		root, err := os.OpenRoot(folder)
		if err != nil {
			return err
		}
		defer root.Close()
		return do(root, at)
	}
	return fmt.Errorf("%s is in no folder that this session may read", asked)
}

func list(out io.Writer, root *os.Root, at string) error {
	entries, err := fs.ReadDir(root.FS(), at)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		fmt.Fprintln(out, name)
	}
	return err
}

func search(out io.Writer, root *os.Root, at, asked string, expression *regexp.Regexp) error {
	shown, err := filepath.Abs(asked)
	if err != nil {
		return err
	}
	var unread []error
	err = fs.WalkDir(root.FS(), at, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			unread = append(unread, err)
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := root.ReadFile(path)
		if err != nil {
			unread = append(unread, err)
			return nil
		}
		if bytes.IndexByte(data, 0) >= 0 {
			return nil
		}
		below, err := filepath.Rel(at, path)
		if err != nil {
			return err
		}
		name := filepath.Join(shown, below)
		number := 0
		for line := range bytes.Lines(data) {
			number++
			line = bytes.TrimSuffix(line, []byte("\n"))
			if expression.Match(line) {
				fmt.Fprintf(out, "%s:%d:%s\n", name, number, line)
			}
		}
		return nil
	})
	return errors.Join(append(unread, err)...)
}
