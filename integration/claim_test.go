package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// AC7: docs/HOSTING.md describes the shipped claim, seed and init by
// sign-in, not a future one.
func TestHostingDocumentsClaim(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "HOSTING.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, want := range []string{
		"never reads\n`SATELLE_SEED_TOKEN`", "`503` `awaiting owner`", "**pending owner**",
		"`GET /v1/seed`, `POST /v1/seed/sha256:<digest>`", "`POST /v1/init`",
		"`401` without a valid bearer and `403` to any\n  account but the pending owner",
		"no\n  `tokens/` directory", "unless\n  satelle-server was started with `--token-files`",
		"roles `owner`, `operator` and `intake`", "seeding never reopens",
		"satelle hub seed \"$URL\" [--ca FILE]", "`satelle hub init \"$URL\"`",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("AC7: docs/HOSTING.md does not describe %q", want)
		}
	}
	if strings.Contains(doc, "it refuses an empty volume until claiming by sign-in") {
		t.Error("AC7: docs/HOSTING.md still says satelle-server refuses an empty volume")
	}
}
