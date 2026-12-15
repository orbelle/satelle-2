package help

import (
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/orbelle/satelle/v2/policy"
)

func TestEveryTopicIsShippedAndListed(t *testing.T) {
	entries, err := fs.ReadDir(files, "topics")
	if err != nil {
		t.Fatal(err)
	}
	var shipped []string
	for _, e := range entries {
		shipped = append(shipped, strings.TrimSuffix(e.Name(), ".md"))
	}
	if !slices.Equal(slices.Sorted(slices.Values(shipped)), slices.Sorted(slices.Values(Order))) {
		t.Fatalf("shipped %v, listed %v", shipped, Order)
	}
	// SPEC 4.2 names these topics; each must exist.
	for _, name := range []string{"start", "workflows", "gates", "judges", "packs", "jidoka", "kaikaku", "andon", "hooks", "sync", "commands"} {
		if _, ok := Lookup(name); !ok {
			t.Errorf("missing topic %s", name)
		}
	}
	for _, topic := range Topics() {
		if topic.Summary == "" || len(topic.Summary) > 110 {
			t.Errorf("%s: summary %q", topic.Name, topic.Summary)
		}
		if topic.Name != "commands" && !strings.Contains(topic.Body, "DIAGNOSTICS") {
			t.Errorf("%s: no diagnostics section", topic.Name)
		}
	}
	if _, ok := Lookup("../help"); ok {
		t.Fatal("looked up a path")
	}
	if o := Overview(); !strings.Contains(o, "satelle story new") || !strings.Contains(o, "global flags go before the command") {
		t.Fatalf("overview: %s", o)
	}
}

// examples returns a topic's TOML examples keyed by their path under .satelle/.
func examples(body string) map[string]string {
	out := map[string]string{}
	parts := strings.Split(body, "~~~")
	for i := 1; i < len(parts); i += 2 {
		block, ok := strings.CutPrefix(parts[i], "toml\n")
		if !ok {
			continue
		}
		first, rest, _ := strings.Cut(block, "\n")
		if name, ok := strings.CutPrefix(first, "# .satelle/"); ok {
			out[name] = rest
		}
	}
	return out
}

// Every example a topic gives is a policy the kernel accepts: it decodes
// strictly and validates with no error.
func TestTopicExamplesValidate(t *testing.T) {
	advisories := map[string][]string{
		"start":     {"no-process-route", "no-andon"},
		"workflows": {"no-process-route", "no-andon"},
	}
	for _, topic := range Topics() {
		files := examples(topic.Body)
		if len(files) == 0 {
			continue
		}
		fsys := fstest.MapFS{}
		for name, content := range files {
			fsys[name] = &fstest.MapFile{Data: []byte(content)}
		}
		if fsys["satelle.toml"] == nil {
			fsys["satelle.toml"] = &fstest.MapFile{Data: []byte("name = \"example\"\n")}
		}
		p, err := policy.LoadFS(fsys)
		if err != nil {
			t.Errorf("%s: %v", topic.Name, err)
			continue
		}
		ds := p.Diagnose(nil)
		if errs := ds.Errors(); len(errs) != 0 {
			t.Errorf("%s: %v (files %v)", topic.Name, errs, slices.Sorted(maps.Keys(files)))
		}
		if want, ok := advisories[topic.Name]; ok {
			var got []string
			for _, d := range ds.Warnings() {
				code, _, _ := strings.Cut(d.Message, ":")
				got = append(got, code)
			}
			if slices.Sort(got); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
				t.Errorf("%s: advisories %v, the topic says %v", topic.Name, got, want)
			}
		}
	}
}
