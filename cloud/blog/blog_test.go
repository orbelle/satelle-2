package blog_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/cloud/blog"
)

func TestAFileIsAPostAndTheNewestIsFirst(t *testing.T) {
	t.Parallel()
	file := func(title, date string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("---\ntitle: " + title + "\ndate: " + date + "\nsummary: About " + title + "\n---\n\nThe *text*.\n\n---\n\nMore.\n")}
	}
	got, err := blog.Read(fstest.MapFS{
		"posts/a-old.md":    file("Old", "2025-12-31"),
		"posts/c-same.md":   file("Same", "2026-02-01"),
		"posts/b-same.md":   file("Rain: a \"story\"", "2026-02-01"),
		"posts/z-newest.md": file("Newest", "2026-10-01"),
	})
	const text = "The *text*.\n\n---\n\nMore."
	want := []blog.Post{
		{Slug: "z-newest", Title: "Newest", Date: "2026-10-01", Summary: "About Newest", Text: text},
		{Slug: "b-same", Title: "Rain: a \"story\"", Date: "2026-02-01", Summary: "About Rain: a \"story\"", Text: text},
		{Slug: "c-same", Title: "Same", Date: "2026-02-01", Summary: "About Same", Text: text},
		{Slug: "a-old", Title: "Old", Date: "2025-12-31", Summary: "About Old", Text: text},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the posts are\n%q\nand not\n%q: %v", got, want, err)
	}
}

func TestAPostThatLacksItsTitleDateOrSummaryIsRefused(t *testing.T) {
	t.Parallel()
	const whole = "---\ntitle: One\ndate: 2026-10-01\nsummary: About one\n---\n\nText.\n"
	for _, c := range []struct{ name, old, new, says string }{
		{"no-title", "title: One\n", "", "no title"},
		{"empty-title", "title: One", "title: ", "no title"},
		{"no-date", "date: 2026-10-01\n", "", "no date"},
		{"empty-date", "date: 2026-10-01", "date: ", "no date"},
		{"other-date", "2026-10-01", "1 October 2026", "YYYY-MM-DD"},
		{"no-such-date", "2026-10-01", "2026-02-30", "YYYY-MM-DD"},
		{"no-summary", "\nsummary: About one", "", "no summary"},
		{"empty-summary", "summary: About one", "summary: ", "no summary"},
		{"no-head", "---\n", "", "between two lines"},
		{"no-text", "Text.", "", "no text"},
		{"Bad name", "", "", "a-z, 0-9 and -"},
	} {
		file := "posts/" + c.name + ".md"
		_, err := blog.Read(fstest.MapFS{file: {Data: []byte(strings.ReplaceAll(whole, c.old, c.new))}})
		if err == nil || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s is answered with %v", file, err)
		}
	}
	if _, err := blog.Read(fstest.MapFS{"posts/whole.md": {Data: []byte(whole)}}); err != nil {
		t.Errorf("a whole post is refused: %v", err)
	}
	if _, err := blog.Posts(); err != nil {
		t.Errorf("a post of the repository is refused: %v", err)
	}
}
