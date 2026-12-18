package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/ledger"
)

const blobsPath = "/f/satelle-2-factory/blobs/"

const storyBody = "# The item page\n\nSee [the spec](https://example.com/spec) and [bad](javascript:alert(1)) and [data](data:text/html,x) and [vb](vbscript:x).\n\n" +
	"<script>alert('body')</script>\n\n<b onclick=\"alert(2)\">bold</b>\n\n![pixel](https://tracker.example/p.gif)\n\nWrite to [us](mailto:team@example.com).\n"

type evidenceFixture struct {
	itemFixture
	text, binary, html, uncited, lint string
	freeText                          map[string]string
}

func blobSum(sum string) string { return strings.TrimPrefix(sum, "sha256:") }

func evidenceVolume(t *testing.T) evidenceFixture {
	t.Helper()
	x := evidenceFixture{itemFixture: itemVolume(t, 0), freeText: map[string]string{}}
	f, err := factory.Open(x.data)
	if err != nil {
		t.Fatal(err)
	}
	put := func(data []byte) string {
		sum, err := f.PutBlob(data)
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	x.text = put([]byte("unit output"))
	x.binary = put([]byte{0xff, 0xfe, 0x00, 0x01, 0x80})
	x.html = put([]byte("<html><body><script>alert(1)</script></body></html>"))
	x.uncited = put([]byte("on the volume, cited by no event"))
	for _, what := range []string{"park reason", "story.cancel why", "request question", "request answer"} {
		x.freeText[what] = put([]byte("free text: " + what))
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	head := factory.HeadOf(s.Events)
	prev := head
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	add := func(op, subject, station string, evidence any) uint64 {
		at = at.Add(time.Second)
		raw, _ := json.Marshal(evidence)
		e := ledger.Event{Sequence: prev.Seq + 1, Prev: prev.Hash, At: at.Format(time.RFC3339Nano), Actor: "satelle", ActorKind: ledger.KindSatelle,
			Host: "nuc", Session: "sess-2", Operation: op, Subject: subject, Station: station, Evidence: string(raw)}
		e.Hash = ledger.HashOf(e)
		s.Events = append(s.Events, e)
		prev = factory.Head{Seq: e.Sequence, Hash: e.Hash}
		return e.Sequence
	}
	add(factory.OpGateResult, x.story, "code", factory.CheckResult{Gate: "lint", Kind: "check", Mode: kernel.Enforce, Result: "reject",
		Revision: itemRevision, Output: x.binary})
	add(factory.OpGateResult, x.self, "code", factory.CheckResult{Gate: "render", Kind: "check", Mode: kernel.Enforce, Result: "pass",
		Revision: itemRevision, Output: x.html})
	add(factory.OpPark, x.story, "backlog", map[string]string{"why": x.freeText["park reason"]})
	add(factory.OpStoryCancel, x.plain, "backlog", map[string]string{"why": x.freeText["story.cancel why"]})
	add("request.new", requestID, "", map[string]string{"item": x.story, "question": x.freeText["request question"]})
	add("request.answer", requestID, "", map[string]string{"answer": x.freeText["request answer"]})
	s.Items[x.story].Fields["body"] = storyBody
	s.Items[x.self].Fields["body"] = strings.Repeat("a large body line\n", 300<<10/18+1)
	s.Sequence = prev.Seq
	if err := factory.NewFileStore(x.data).Commit(head, s.Events[head.Seq:], factory.Sealed(s)); err != nil {
		t.Fatal(err)
	}
	return x
}

func blobHeaders(t *testing.T, what string, resp *http.Response) {
	t.Helper()
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
		strings.Contains(resp.Header.Get("Content-Type"), "html") {
		t.Errorf("AC3: %s is served with %v", what, resp.Header)
	}
}

func TestBlobRouteServesOnlyCitedBlobsAC1(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	resp, body := e.get(blobsPath+blobSum(x.text), nil, bobS)
	if resp.StatusCode != 200 || body != "unit output" {
		t.Fatalf("AC1: a cited blob: %s %q", resp.Status, body)
	}
	if resp, body := e.get(blobsPath+x.text, nil, bobS); resp.StatusCode != 200 || body != "unit output" {
		t.Errorf("AC1: a cited blob named sha256:<hex>: %s %q", resp.Status, body)
	}
	if resp, _ := e.get(blobsPath+blobSum(x.uncited), nil, bobS); resp.StatusCode != 404 {
		t.Errorf("AC1: a blob on the volume that no event cites: %s", resp.Status)
	}
	missing := factory.BlobDigest([]byte("cited nowhere, held nowhere"))
	for _, name := range []string{blobSum(missing), "not-a-digest", "", strings.ToUpper(blobSum(x.text))} {
		if resp, _ := e.get(blobsPath+name, nil, bobS); resp.StatusCode != 404 {
			t.Errorf("AC1: %q: %s", name, resp.Status)
		}
	}
	if resp, _ := e.get(blobsPath+blobSum(x.prompt), nil, bobS); resp.StatusCode != 404 {
		t.Errorf("AC1: a blob cited and absent from the volume: %s", resp.Status)
	}
}

func TestFreeTextNeverCitesABlobAC2(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	_, story := e.get(itemPath(x.story), nil, bobS)
	_, cancelled := e.get(itemPath(x.plain), nil, bobS)
	for what, sum := range x.freeText {
		if resp, _ := e.get(blobsPath+blobSum(sum), nil, bobS); resp.StatusCode != 404 {
			t.Errorf("AC2: a digest in a %s is served: %s", what, resp.Status)
		}
		if strings.Contains(story, "<code>"+sum+"</code></a>") || strings.Contains(cancelled, "<code>"+sum+"</code></a>") {
			t.Errorf("AC2: a digest in a %s is listed as evidence", what)
		}
	}
}

func TestBlobServedAsPlainTextOrDownloadNeverHTMLAC3(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	resp, _ := e.get(blobsPath+blobSum(x.text), nil, bobS)
	if resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" || resp.Header.Get("Content-Disposition") != "" {
		t.Errorf("AC3: a UTF-8 blob: %v", resp.Header)
	}
	blobHeaders(t, "a UTF-8 blob", resp)
	resp, body := e.get(blobsPath+blobSum(x.html), nil, bobS)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" || !strings.Contains(body, "<script>") {
		t.Errorf("AC3: an HTML blob: %s %v", resp.Status, resp.Header)
	}
	blobHeaders(t, "an HTML blob", resp)
	resp, body = e.get(blobsPath+blobSum(x.binary), nil, bobS)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/octet-stream" || body != string([]byte{0xff, 0xfe, 0x00, 0x01, 0x80}) ||
		!strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("AC3: a binary blob: %s %v", resp.Status, resp.Header)
	}
	blobHeaders(t, "a binary blob", resp)
}

func TestItemPageRendersSafeMarkdownAC4(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	resp, page := e.get(itemPath(x.story), nil, e.session(bob))
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "img-src 'self'") {
		t.Fatalf("AC4: %s, CSP %q", resp.Status, resp.Header.Get("Content-Security-Policy"))
	}
	for _, want := range []string{"<h1>The item page</h1>", `<a href="https://example.com/spec">the spec</a>`, `<a href="mailto:team@example.com">us</a>`,
		"bad and data and vb.", "bold", `<img src="https://tracker.example/p.gif" alt="pixel">`, "<p>As a reviewer I want the item page so that I trust the web.</p>"} {
		if !strings.Contains(page, want) {
			t.Errorf("AC4: the item page lacks %q", want)
		}
	}
	for _, not := range []string{"alert(", "javascript:", "vbscript:", "data:text", "onclick", "<b "} {
		if strings.Contains(page, not) {
			t.Errorf("AC4: the item page holds %q", not)
		}
	}
	if strings.Count(page, "<script") != strings.Count(page, `<script src="/static/`) {
		t.Errorf("AC4: the item page carries an inline script")
	}
}

func TestLargeBodyIsLinkedNotInlinedAC5(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	_, page := e.get(itemPath(x.self), nil, bobS)
	link := fmt.Sprintf(`<a href="%s/body">download it</a>`, itemPath(x.self))
	if !strings.Contains(page, link) || strings.Contains(page, "a large body line") {
		t.Fatalf("AC5: the large body is inline or not linked:\n%.2000s", page)
	}
	resp, body := e.get(itemPath(x.self)+"/body", nil, bobS)
	if resp.StatusCode != 200 || len(body) <= 256<<10 || !strings.HasPrefix(body, "a large body line") {
		t.Fatalf("AC5: the download: %s %d bytes", resp.Status, len(body))
	}
	blobHeaders(t, "the body download", resp)
	if _, page := e.get(itemPath(x.story), nil, bobS); strings.Contains(page, "download it") {
		t.Errorf("AC5: a small body is linked as a download")
	}
}

func TestItemPageListsEvidenceByGateAndStationAC6(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	bobS := e.session(bob)
	_, page := e.get(itemPath(x.story), nil, bobS)
	for _, c := range []struct{ gate, station, field, sum string }{
		{"unit", "backlog", "output", x.output}, {"review", "review", "reviews.prompt", x.prompt},
		{"review", "review", "reviews.context", x.context}, {"review", "review", "reviews.output", x.out}, {"lint", "code", "output", x.binary},
	} {
		want := fmt.Sprintf(` gate.result gate %s at %s %s <a href="%s"><code>%s</code></a></li>`, c.gate, c.station, c.field, blobsPath+blobSum(c.sum), c.sum)
		if !strings.Contains(page, want) {
			t.Errorf("AC6: the evidence list lacks %q", want)
		}
	}
	if strings.Contains(page, x.html) {
		t.Errorf("AC6: another item's evidence is listed")
	}
	if _, other := e.get(itemPath(x.self), nil, bobS); !strings.Contains(other, "gate.result gate render at code output") {
		t.Errorf("AC6: the other item's evidence is not listed")
	}
}

func TestUnboundAccountRefusedEveryBlobRouteAC7(t *testing.T) {
	x := evidenceVolume(t)
	e := newEnv(t, x.data, nil)
	e.session(bob)
	unbound := e.session(alice)
	for _, path := range []string{blobsPath + blobSum(x.text), blobsPath + blobSum(x.uncited), blobsPath + "nothing",
		itemPath(x.self) + "/body", itemPath(x.story) + "/intent"} {
		if resp, body := e.get(path, nil, unbound); resp.StatusCode != http.StatusForbidden || strings.Contains(body, "unit output") {
			t.Errorf("AC7: an unbound account at %s: %s", path, resp.Status)
		}
	}
	if resp, _ := e.get(blobsPath+blobSum(x.text), nil); resp.StatusCode != http.StatusFound {
		t.Errorf("AC7: a signed-out browser at a blob: %s", resp.Status)
	}
}
