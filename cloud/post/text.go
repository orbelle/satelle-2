package post

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	most   = 100 << 10
	named  = 50
	longer = 200
)

var (
	unseen = []atom.Atom{atom.Script, atom.Style, atom.Title, atom.Iframe, atom.Noembed, atom.Noframes}
	blocks = []atom.Atom{atom.Address, atom.Article, atom.Aside, atom.Blockquote, atom.Br, atom.Dd, atom.Div, atom.Dl, atom.Dt, atom.Fieldset, atom.Figure, atom.Footer, atom.Form, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.Header, atom.Hr, atom.Li, atom.Main, atom.Nav, atom.Ol, atom.P, atom.Pre, atom.Section, atom.Table, atom.Tr, atom.Ul}
)

func clean(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "")
}

func line(text string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, clean(text)))
}

func within(text string, size int) string {
	if len(text) <= size {
		return text
	}
	for size > 0 && !utf8.RuneStart(text[size]) {
		size--
	}
	return text[:size]
}

func plain(source string) string {
	var out strings.Builder
	hidden, kept, space := atom.Atom(0), 0, false
	z := html.NewTokenizer(strings.NewReader(source))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind == html.TextToken {
			switch text := string(z.Text()); {
			case hidden != 0:
			case kept > 0:
				out.WriteString(text)
			default:
				for _, r := range text {
					if unicode.IsSpace(r) {
						space = true
						continue
					}
					if so := out.String(); space && so != "" && so[len(so)-1] != '\n' {
						out.WriteByte(' ')
					}
					space = false
					out.WriteRune(r)
				}
			}
			continue
		}
		raw, _ := z.TagName()
		name := atom.Lookup(raw)
		switch {
		case kind == html.EndTagToken && name == hidden:
			hidden = 0
		case kind != html.EndTagToken && slices.Contains(unseen, name):
			hidden = name
		}
		if slices.Contains(blocks, name) {
			space = false
			out.WriteByte('\n')
		}
		if name == atom.Td || name == atom.Th {
			space = true
		}
		if name == atom.Pre {
			if kind == html.StartTagToken {
				kept++
			} else if kept > 0 {
				kept--
			}
		}
	}
	var lines []string
	for text := range strings.Lines(out.String()) {
		text = strings.TrimRightFunc(text, unicode.IsSpace)
		if text != "" || len(lines) != 0 && lines[len(lines)-1] != "" {
			lines = append(lines, text)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func words(m received) (subject, text string) {
	text = clean(m.Text)
	if strings.TrimSpace(text) == "" {
		text = clean(plain(m.HTML))
	}
	var notes []string
	if strings.TrimSpace(text) == "" {
		text, notes = "", append(notes, "this mail has no text")
	}
	whole := line(m.Subject)
	subject = within(whole, most)
	short := within(text, most-len(subject))
	if cut := len(whole) - len(subject) + len(text) - len(short); cut != 0 {
		notes = append(notes, fmt.Sprintf("%d bytes of this mail were cut, because at most %d KB are kept", cut, most>>10))
	}
	for _, a := range m.Attachments[:min(len(m.Attachments), named)] {
		size := "of a size that is not known"
		if a.Size != nil {
			size = fmt.Sprintf("%d bytes", *a.Size)
		}
		name, kind := within(line(a.Filename), longer), within(line(a.ContentType), longer)
		notes = append(notes, fmt.Sprintf("the attachment %q, %s, %s, was not kept", name, kind, size))
	}
	if more := len(m.Attachments) - named; more > 0 {
		notes = append(notes, fmt.Sprintf("%d more attachments were not kept", more))
	}
	return subject, with(short, notes...)
}

func with(text string, notes ...string) string {
	for i, note := range notes {
		if i == 0 && text != "" {
			text += "\n"
		}
		if text != "" {
			text += "\n"
		}
		text += "[Satelle: " + note + ".]"
	}
	return text
}
