package kernel

import (
	"io/fs"
	"strings"
	"testing"
)

func TestAC4KernelPrinciplesAreFourAndAtMost400Words(t *testing.T) {
	ps := KernelPrinciples()
	if len(ps) != 4 {
		t.Fatalf("kernel principles: %d, want 4", len(ps))
	}
	words := 0
	for _, p := range ps {
		if p.Text == "" {
			t.Fatalf("kernel principle %s is empty", p.Name)
		}
		words += len(strings.Fields(p.Text))
	}
	if words > 400 {
		t.Fatalf("kernel principles total %d words, more than 400", words)
	}
}

func TestAC3FactoryPrincipleNamedLikeAKernelPrincipleIsReportedKeptAndAdded(t *testing.T) {
	files := map[string]string{"principles/jidoka.md": "Stop the line.", "principles/no-comments.md": "None."}
	read := func(name string) ([]byte, error) {
		if text, ok := files[name]; ok {
			return []byte(text), nil
		}
		return nil, fs.ErrNotExist
	}
	ds := Process{}.DiagnoseKernelPrinciples(read)
	if len(ds) != 1 || ds.HasErrors() {
		t.Fatalf("want one advisory, got %v", ds)
	}
	d := ds[0]
	if d.File != "principles/jidoka.md" || d.Code() != "kernel-principle-kept" ||
		!strings.Contains(d.Message, "kernel principle jidoka is kept") || !strings.Contains(d.Message, "added after it") {
		t.Fatalf("advisory: %s", d)
	}
}
