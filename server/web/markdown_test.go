package web

import (
	"strings"
	"testing"
)

func TestMarkdownDropsRawHTMLScriptsHandlersAndUnsafeLinksAC4(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
		not       []string
	}{
		{"markdown", "# Title\n\nSome *emphasis* and `code`.\n\n- one\n- two\n", []string{"<h1>Title</h1>", "<em>emphasis</em>", "<code>code</code>", "<li>one</li>"}, nil},
		{"script block", "<script>alert(1)</script>\n\nafter", []string{"<p>after</p>"}, []string{"<script", "alert(1)", "raw HTML"}},
		{"inline script", "before <script>alert(1)</script> after", []string{"before", "after"}, []string{"<script", "</script>"}},
		{"event handler", `<img src="x" onerror="alert(1)">` + "\n\n" + `text <b onmouseover="alert(1)">bold</b>`, []string{"text", "bold"}, []string{"onerror", "onmouseover", "<b", "<img"}},
		{"iframe", "<iframe src=\"https://evil.example\"></iframe>", nil, []string{"<iframe", "evil.example"}},
		{"http link", "[site](http://example.com/a)", []string{`<a href="http://example.com/a">site</a>`}, nil},
		{"https link", "[site](https://example.com/a)", []string{`<a href="https://example.com/a">site</a>`}, nil},
		{"mailto link", "[mail](mailto:bob@example.com)", []string{`<a href="mailto:bob@example.com">mail</a>`}, nil},
		{"javascript link", "[click](javascript:alert(1))", []string{"click"}, []string{"<a", "javascript"}},
		{"upper-case javascript link", "[click](JaVaScRiPt:alert(1))", []string{"click"}, []string{"<a", "alert"}},
		{"entity javascript link", "[click](&#106;avascript:alert(1))", []string{"click"}, []string{"<a", "alert"}},
		{"data link", "[click](data:text/html;base64,PHNjcmlwdD4=)", []string{"click"}, []string{"<a", "data:"}},
		{"vbscript link", "[click](vbscript:msgbox(1))", []string{"click"}, []string{"<a", "vbscript"}},
		{"autolink javascript", "<javascript:alert(1)>", nil, []string{"<a", `href="javascript`}},
		{"autolink https", "<https://example.com>", []string{`<a href="https://example.com">https://example.com</a>`}, nil},
		{"reference link", "[x][r]\n\n[r]: javascript:alert(1)", []string{"x"}, []string{"<a", "alert"}},
		{"data image", "![alt](data:image/png;base64,AAAA)", []string{"alt"}, []string{"<img", "data:"}},
		{"remote image", "![pixel](https://tracker.example/p.gif)", []string{`<img src="https://tracker.example/p.gif" alt="pixel">`}, nil},
		{"quote in a link", `[x](https://example.com/"onmouseover="alert(1))`, nil, []string{`"onmouseover`}},
	}
	for _, c := range cases {
		got := string(Markdown(c.src))
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("AC4: %s: %q lacks %q", c.name, got, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("AC4: %s: %q holds %q", c.name, got, n)
			}
		}
	}
}
