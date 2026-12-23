package pages

import (
	"bytes"
	"html/template"
	"net/url"
	"slices"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

type tame struct{}

var reader = goldmark.New(
	goldmark.WithExtensions(extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignNone))),
	goldmark.WithRendererOptions(renderer.WithNodeRenderers(util.Prioritized(tame{}, 1))),
)

func Markdown(text string) template.HTML {
	var b bytes.Buffer
	if err := reader.Convert([]byte(text), &b); err != nil {
		return template.HTML(`<p class="text">` + template.HTMLEscapeString(text) + "</p>")
	}
	return template.HTML(b.String())
}

func (tame) RegisterFuncs(to renderer.NodeRendererFuncRegisterer) {
	to.Register(ast.KindHTMLBlock, block)
	to.Register(ast.KindRawHTML, inline)
	to.Register(ast.KindAutoLink, bare)
	to.Register(ast.KindLink, link)
	to.Register(ast.KindImage, link)
}

func escaped(w util.BufWriter, text []byte) { template.HTMLEscape(w, text) }

func block(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		n := node.(*ast.HTMLBlock)
		w.WriteString(`<p class="text">`)
		escaped(w, n.Lines().Value(source))
		if n.HasClosure() {
			escaped(w, n.ClosureLine.Value(source))
		}
		w.WriteString("</p>\n")
	}
	return ast.WalkSkipChildren, nil
}

func inline(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		escaped(w, node.(*ast.RawHTML).Segments.Value(source))
	}
	return ast.WalkSkipChildren, nil
}

func leads(address []byte) bool {
	u, err := url.Parse(string(address))
	return err == nil && slices.Contains([]string{"", "http", "https", "mailto"}, u.Scheme)
}

func bare(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*ast.AutoLink)
	to := util.URLEscape(n.URL(source), false)
	if n.AutoLinkType == ast.AutoLinkEmail && !bytes.HasPrefix(bytes.ToLower(to), []byte("mailto:")) {
		to = append([]byte("mailto:"), to...)
	}
	if !leads(to) {
		escaped(w, n.Label(source))
		return ast.WalkContinue, nil
	}
	w.WriteString(`<a href="`)
	escaped(w, to)
	w.WriteString(`">`)
	escaped(w, n.Label(source))
	w.WriteString("</a>")
	return ast.WalkContinue, nil
}

func link(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	var to, title []byte
	open := false
	switch n := node.(type) {
	case *ast.Link:
		to, title = util.URLEscape(n.Destination, true), n.Title
		open = leads(to)
	case *ast.Image:
		to = util.URLEscape(n.Destination, true)
	}
	switch {
	case entering && open:
		w.WriteString(`<a href="`)
		escaped(w, to)
		if title != nil {
			w.WriteString(`" title="`)
			html.DefaultWriter.Write(w, title)
		}
		w.WriteString(`">`)
	case entering:
	case open:
		w.WriteString("</a>")
	default:
		w.WriteString(" (")
		escaped(w, to)
		w.WriteString(")")
	}
	return ast.WalkContinue, nil
}
