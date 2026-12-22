package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnAgentNamesItsModelItsFamilyAndItsLimit(t *testing.T) {
	whole := "[agents.a]\nprogram = \"grok\"\nmodel = \"m\"\nfamily = \"f\"\nlimit = \"1m\"\n"
	for _, without := range []string{"", "model", "family", "limit"} {
		f := &Factory{Root: t.TempDir()}
		dir := f.runtime("commits", "c")
		must(t, os.MkdirAll(dir, 0o755))
		var kept []string
		for line := range strings.Lines(whole) {
			if without == "" || !strings.HasPrefix(line, without) {
				kept = append(kept, line)
			}
		}
		must(t, os.WriteFile(filepath.Join(dir, agentsFile), []byte(strings.Join(kept, "")), 0o644))
		_, err := f.agentsAt(t.Context(), "c")
		if without == "" && err != nil || without != "" && (err == nil || !strings.Contains(err.Error(), "agents.a needs a model")) {
			t.Errorf("without %q: %v", without, err)
		}
	}
}
