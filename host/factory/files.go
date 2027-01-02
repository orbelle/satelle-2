package factory

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
)

const FindsFiles = "find"

var OwnProgram = os.Executable

var unplain = regexp.MustCompile(`[^\w./-]`)

var errNoFile = errors.New("there is no such file or folder in what this session may read")

func readerProgram() (string, error) {
	program, err := OwnProgram()
	if err == nil && !plainPath.MatchString(program) {
		err = fmt.Errorf("a reader cannot be held to its folders: the path %q of satelle holds more than letters, digits and _ . / -", program)
	}
	return program, err
}

func FindsWith(program string, folders []string, end string) string {
	words := []string{program, FindsFiles}
	for _, folder := range folders {
		words = append(words, unplain.ReplaceAllStringFunc(folder, func(c string) string {
			escaped := ""
			for _, b := range []byte(c) {
				escaped += fmt.Sprintf("%%%02X", b)
			}
			return escaped
		}))
	}
	return strings.Join(append(words, end), " ")
}

func Files(out io.Writer, args []string) error {
	end := slices.IndexFunc(args, func(word string) bool { return word == "--" || word == "do" })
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
		var broken *syntax.Error
		if expression, err = regexp.Compile(asked[1]); err == nil {
			err = inFolder(folders, asked[2], func(root *os.Root, at string) error { return search(print, root, at, asked[2], expression) })
		} else if errors.As(err, &broken) {
			err = errors.New("the expression is none of Go: " + broken.Code.String())
		}
	case (len(asked) == 2 || len(asked) == 4) && asked[0] == "read":
		first, last := 1, math.MaxInt
		if len(asked) == 4 {
			var wrong, also error
			first, wrong = strconv.Atoi(asked[2])
			last, also = strconv.Atoi(asked[3])
			if wrong != nil || also != nil {
				err = errors.New("FIRST and LAST are numbers of lines")
				break
			}
		}
		err = inFolder(folders, asked[1], func(root *os.Root, at string) error { return show(print, root, at, first, last) })
	default:
		err = errors.New("it takes: list FOLDER, or: search EXPRESSION FOLDER, or: read FILE, or: read FILE FIRST LAST")
	}
	return errors.Join(err, print.Flush())
}

func inFolder(folders []string, asked string, do func(root *os.Root, at string) error) error {
	path, err := filepath.Abs(asked)
	if err != nil {
		return errNoFile
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return errNoFile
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
	return errNoFile
}

func show(out io.Writer, root *os.Root, at string, first, last int) error {
	if is, err := root.Stat(at); err != nil || !is.Mode().IsRegular() {
		return errors.Join(err, errors.New("it is no file"))
	}
	data, err := root.ReadFile(at)
	if err != nil {
		return err
	}
	number := 0
	for line := range bytes.Lines(data) {
		if number++; number >= first && number <= last {
			fmt.Fprintf(out, "%d:%s\n", number, bytes.TrimSuffix(line, []byte("\n")))
		}
	}
	return nil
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
