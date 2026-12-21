package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	pageScripts  = regexp.MustCompile(`<script[^>]*\ssrc="([^"]+)"`)
	assetScripts = regexp.MustCompile(`asset "(js/[^"]+)"`)
	pollingCall  = regexp.MustCompile(`fetch\(|XMLHttpRequest|EventSource|WebSocket|setInterval|location\.reload|sendBeacon|http-equiv="refresh"|data-live`)
)

func TestAC1NoPageOfServerWebIncludesAScriptThatPollsOrRefetches(t *testing.T) {
	assetsDir := filepath.Join("..", "..", "web", "assets")
	var sources []string
	for _, glob := range []string{"*.go", filepath.Join(assetsDir, "partials", "*.html")} {
		m, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, m...)
	}
	scripts := map[string]bool{}
	for _, name := range sources {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if p := pollingCall.FindString(string(b)); p != "" {
			t.Errorf("AC1: %s carries %q", name, p)
		}
		for _, m := range assetScripts.FindAllStringSubmatch(string(b), -1) {
			scripts[m[1]] = true
		}
		if strings.Contains(string(b), "<script") && !strings.Contains(string(b), `<script src="{{asset "js/`) {
			t.Errorf("AC1: %s includes a script other than a served asset", name)
		}
	}
	js, err := filepath.Glob(filepath.Join(assetsDir, "static", "js", "*.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range js {
		scripts["js/"+filepath.Base(name)] = true
	}
	if !scripts["js/site.js"] {
		t.Fatalf("AC1: the scan found no scripts: %v", scripts)
	}
	for name := range scripts {
		b, err := os.ReadFile(filepath.Join(assetsDir, "static", name))
		if err != nil {
			t.Errorf("AC1: a page includes %s, which is not served: %v", name, err)
			continue
		}
		if p := pollingCall.FindString(string(b)); p != "" {
			t.Errorf("AC1: %s polls or refetches: %q", name, p)
		}
	}
	if _, err := os.Stat(filepath.Join(assetsDir, "static", "js", "live.js")); !os.IsNotExist(err) {
		t.Errorf("AC2: live.js is still served: %v", err)
	}
}
