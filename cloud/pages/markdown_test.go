package pages_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
)

func (w *world) shown(id string) string {
	w.t.Helper()
	_, rest, ok := strings.Cut(w.page("/f/fac_1/stories/"+id), `<div class="md">`)
	text, _, whole := strings.Cut(rest, "</div>")
	if !ok || !whole {
		w.t.Fatalf("%s shows no text", id)
	}
	return text
}

func TestAC4MarkdownIsShownAndNothingInItRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	show := func(text string) string {
		t.Helper()
		id := "sto_" + strings.Repeat("x", len(w.source.events["fac_1"]))
		w.create(id, engine.Created{Title: "One", Text: text})
		return w.shown(id)
	}
	for text, want := range map[string]string{
		"# Rain\n\nIt **pours**.":           "<h1>Rain</h1>\n<p>It <strong>pours</strong>.</p>",
		"- one\n- two":                      "<li>one</li>\n<li>two</li>",
		"1. one":                            "<ol>\n<li>one</li>",
		"`a < b`":                           "<code>a &lt; b</code>",
		"```go\nx := 1 < 2\n```":            `<pre><code class="language-go">x := 1 &lt; 2`,
		"[a *b*](https://a.example/?x&y)":   `<a href="https://a.example/?x&amp;y">a <em>b</em></a>`,
		`[a](/x "a \"quoted\" <title>")`:    `<a href="/x" title="a &quot;quoted&quot; &lt;title&gt;">a</a>`,
		"<https://a.example/>":              `<a href="https://a.example/">https://a.example/</a>`,
		"<ann@a.example>":                   `<a href="mailto:ann@a.example">ann@a.example</a>`,
		"![a *cat*](https://a.example/cat)": `<p>a <em>cat</em> (https://a.example/cat)</p>`,
		"<div>\nhello\n\n*there*":           "&lt;div&gt;\nhello\n",
		"a <b>bold</b> word":                "a &lt;b&gt;bold&lt;/b&gt; word",
		"| a | b |\n|:-:|--:|\n| *c* | d |": "<table>\n<thead>\n<tr>\n<th>a</th>\n<th>b</th>\n</tr>\n</thead>\n<tbody>\n<tr>\n<td><em>c</em></td>\n<td>d</td>\n</tr>\n</tbody>\n</table>",
		"<!-- a\n\nb -->":                   "&lt;!-- a\n\nb --&gt;",
	} {
		if got := show(text); !strings.Contains(got, want) {
			t.Errorf("AC4: %q is shown as\n%s\nand not with\n%s", text, got, want)
		}
	}

	tag := regexp.MustCompile(`<[^>]*>?`)
	plain := []string{"p", "br", "em", "strong", "code", "pre", "h1", "ul", "ol", "li", "blockquote", "table", "thead", "tbody", "tr", "th", "td"}
	for _, text := range []string{
		"<script>alert(1)</script>", "a <script>alert(1)</script>", "<img src=x onerror=alert(1)>", "a <img src=x onerror=alert(1)>", "<iframe src=\"https://a.example\"></iframe>", "a <svg/onload=alert(1)>",
		"[a](javascript:alert(1))", "[a](JaVaScRiPt:alert(1))", "[a](<java\tscript:alert(1)>)", "[a](&#106;avascript:alert(1))", "[a](javascript&colon;alert(1))", "[a](\\javascript:alert(1))", "[a](<\x01javascript:alert(1)>)",
		"[a][b]\n\n[b]: javascript:alert(1)", "[a](vbscript:x)", "[a](file:///etc/passwd)", "[a](data:text/html,x)", "[a](data:image/png;base64,eA)", "<javascript:alert(1)>", "<data:image/png;base64,eA>",
		"![a](https://a.example/x.png)", "![a](javascript:alert(1))", "![a\" onerror=\"alert(1)](x)", "![<script>](x)", "> `<script>`\n\n***<b onclick=x>***",
		"[a](x\"onclick=\"alert(1))", "[a](x '\" onclick=\"alert(1)')", "```\" onclick=\"alert(1)\nx\n```", "# a {onclick=alert(1)}",
		"| a |\n|:-:|\n| <script>alert(1)</script> |\n| <img src=x onerror=alert(1)> |\n| [a](javascript:alert(1)) |",
	} {
		got := show(text)
		for _, m := range tag.FindAllString(got, -1) {
			name := strings.Trim(m, "</>")
			link := regexp.MustCompile(`^<a href="(x|x%22onclick=%22alert\(1\))?"( title="[^"]*")?>$`).MatchString(m) || m == "</a>"
			if !slices.Contains(plain, name) && !link && m != `<p class="text">` && !regexp.MustCompile(`^<code class="language-[^"]*">$`).MatchString(m) {
				t.Errorf("AC4: %q is shown with %s:\n%s", text, m, got)
			}
		}
	}
}
