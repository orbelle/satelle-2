package post

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOnlyPlainTextOfAMailIsKeptAndWhatWasCutIsSaid(t *testing.T) {
	t.Parallel()
	size := func(n int64) *int64 { return &n }
	for name, c := range map[string]struct {
		mail received
		want string
	}{
		"text":              {received{Text: "Dear all,\r\n\r\n  <b>it</b> flickers.\n", HTML: "<p>other</p>"}, "Dear all,\r\n\r\n  <b>it</b> flickers.\n"},
		"text that is torn": {received{Text: "a\x00b\xffc"}, "ab\uFFFDc"},
		"HTML": {received{HTML: "<html><head><title>T</title><style>p{}</style></head><body><script>steal()</script><p>It <b>flick</b>ers &amp;\n   hums.</p><img src=\"https://spy.example/x.png\" alt=\"x\"><ul><li>one</li><li>two</li></ul>" +
			"<table><tr><td>a</td><td>b</td></tr></table><pre>x\n  y</pre></body></html>"}, "It flickers & hums.\n\none\n\ntwo\n\na b\n\nx\n  y"},
		"HTML of a script that does not end": {received{HTML: "<p>before</p><script>steal()"}, "before"},
		"nothing":                            {received{HTML: "<script>x</script>"}, "[Satelle: this mail has no text.]"},
		"attachments": {received{Text: "See it.", Attachments: []attachment{{"a\nb.png", "image/png", size(4096)}, {Filename: "c.pdf", ContentType: "application/pdf"}}},
			"See it.\n\n[Satelle: the attachment \"a b.png\", image/png, 4096 bytes, was not kept.]\n[Satelle: the attachment \"c.pdf\", application/pdf, of a size that is not known, was not kept.]"},
	} {
		if _, got := words(c.mail); got != c.want {
			t.Errorf("%s becomes\n%q\nand not\n%q", name, got, c.want)
		}
	}

	whole := strings.Repeat("a", most-4) + "éé"
	if _, got := words(received{Text: whole}); got != whole {
		t.Error("a text of 100 KB is changed")
	}
	subject, got := words(received{Subject: "x\ny", Text: whole})
	kept, note, _ := strings.Cut(got, "\n\n")
	if subject != "x y" || kept != whole[:most-4] || !utf8.ValidString(got) || note != "[Satelle: 4 bytes of this mail were cut, because at most 100 KB are kept.]" {
		t.Errorf("of a text above 100 KB %d bytes are kept with the subject %q and the note %q", len(kept), subject, note)
	}
	subject, got = words(received{Subject: strings.Repeat("s", most+7), Text: "a"})
	if len(subject) != most || !strings.Contains(got, "8 bytes of this mail were cut") {
		t.Errorf("of a subject above 100 KB %d bytes are kept with the text %q", len(subject), got)
	}
	var many []attachment
	for i := range 53 {
		many = append(many, attachment{Filename: fmt.Sprint(i)})
	}
	if _, got := words(received{Text: "a", Attachments: many}); strings.Count(got, "the attachment") != 50 || !strings.Contains(got, "3 more attachments were not kept") {
		t.Errorf("of 53 attachments it says\n%s", got)
	}
}
