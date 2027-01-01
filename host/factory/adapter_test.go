package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestAnAgentNamesItsModelItsFamilyAndItsLimit(t *testing.T) {
	whole := "[agents.a]\nprogram = \"grok\"\nmodel = \"m\"\nfamily = \"f\"\nlimit = \"1m\"\n"
	for _, without := range []string{"", "model", "family", "limit"} {
		f := &factory.Factory{Root: t.TempDir()}
		dir := f.Runtime("commits", "c")
		hosttest.Must(t, os.MkdirAll(dir, 0o755))
		var kept []string
		for line := range strings.Lines(whole) {
			if without == "" || !strings.HasPrefix(line, without) {
				kept = append(kept, line)
			}
		}
		hosttest.Must(t, os.WriteFile(filepath.Join(dir, factory.AgentsFile), []byte(strings.Join(kept, "")), 0o644))
		_, err := f.AgentsAt(t.Context(), "c")
		if without == "" && err != nil || without != "" && (err == nil || !strings.Contains(err.Error(), "agents.a needs a model")) {
			t.Errorf("without %q: %v", without, err)
		}
	}
}
