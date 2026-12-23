package blog

import (
	"cmp"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed posts/*.md
var posts embed.FS

var slug = regexp.MustCompile(`^[a-z0-9-]+$`)

type Post struct{ Slug, Title, Date, Summary, Text string }

func Posts() ([]Post, error) { return Read(posts) }

func Read(from fs.FS) ([]Post, error) {
	names, err := fs.Glob(from, "posts/*.md")
	if err != nil {
		return nil, err
	}
	var found []Post
	for _, name := range names {
		data, err := fs.ReadFile(from, name)
		if err != nil {
			return nil, err
		}
		p, err := parse(strings.TrimSuffix(path.Base(name), ".md"), string(data))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		found = append(found, p)
	}
	slices.SortFunc(found, func(a, b Post) int {
		return cmp.Or(cmp.Compare(b.Date, a.Date), cmp.Compare(a.Slug, b.Slug))
	})
	return found, nil
}

func parse(name, data string) (Post, error) {
	p := Post{Slug: name}
	if !slug.MatchString(name) {
		return p, errors.New("the name of a post is made of a-z, 0-9 and -")
	}
	rest, begun := strings.CutPrefix(data, "---\n")
	head, text, ended := strings.Cut(rest, "\n---\n")
	if !begun || !ended {
		return p, errors.New("a post begins with its title, date and summary between two lines ---")
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, _ := strings.Cut(line, ": ")
		value = strings.TrimSpace(value)
		switch key {
		case "title":
			p.Title = value
		case "date":
			p.Date = value
		case "summary":
			p.Summary = value
		}
	}
	p.Text = strings.TrimSpace(text)
	if p.Title == "" {
		return p, errors.New("the post has no title")
	}
	if p.Date == "" {
		return p, errors.New("the post has no date")
	}
	if _, err := time.Parse(time.DateOnly, p.Date); err != nil {
		return p, fmt.Errorf("the date %q is not of the form YYYY-MM-DD", p.Date)
	}
	if p.Summary == "" {
		return p, errors.New("the post has no summary")
	}
	if p.Text == "" {
		return p, errors.New("the post has no text")
	}
	return p, nil
}
