package web

import (
	"bytes"
	"html/template"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const InlineLimit = 256 << 10

var markdown = goldmark.New(
	goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.Linkify),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(safeLinks{}, 1000))),
)

func linkAllowed(dest string, schemes ...string) bool {
	u, err := url.Parse(dest)
	if err != nil || dest != strings.TrimSpace(dest) {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	for _, s := range schemes {
		if scheme == s {
			return true
		}
	}
	return false
}

type safeLinks struct{}

func (safeLinks) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	source := reader.Source()
	var drop, unwrap []ast.Node
	var autolinks []*ast.AutoLink
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.RawHTML, *ast.HTMLBlock:
			drop = append(drop, n)
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			if !linkAllowed(string(v.Destination), "http", "https", "mailto") {
				unwrap = append(unwrap, n)
			}
		case *ast.Image:
			if !linkAllowed(string(v.Destination), "http", "https") {
				unwrap = append(unwrap, n)
			}
		case *ast.AutoLink:
			dest := string(v.URL(source))
			if v.AutoLinkType == ast.AutoLinkEmail {
				dest = "mailto:" + dest
			} else if !strings.Contains(dest, ":") {
				dest = "http://" + dest
			}
			if !linkAllowed(dest, "http", "https", "mailto") {
				autolinks = append(autolinks, v)
			}
		}
		return ast.WalkContinue, nil
	})
	for _, n := range drop {
		if p := n.Parent(); p != nil {
			p.RemoveChild(p, n)
		}
	}
	for _, n := range unwrap {
		p := n.Parent()
		if p == nil {
			continue
		}
		for c := n.FirstChild(); c != nil; {
			next := c.NextSibling()
			p.InsertBefore(p, n, c)
			c = next
		}
		p.RemoveChild(p, n)
	}
	for _, a := range autolinks {
		if p := a.Parent(); p != nil {
			p.ReplaceChild(p, a, ast.NewString(a.Label(source)))
		}
	}
}

func Markdown(src string) template.HTML {
	var b bytes.Buffer
	if err := markdown.Convert([]byte(src), &b); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(src) + "</pre>")
	}
	return template.HTML(b.String())
}
