package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

// Through the binary: doctor's advisory names satelle story archive while a
// finished story's file is present (AC7), archive --dry-run and archive
// (AC1, AC2, AC3), export from the ledger (AC5), and intake refusing a new
// file at the archived path (AC6).
func TestStoryArchiveAndExportThroughTheCLI(t *testing.T) {
	c := newCLI(t)
	repo, _, _ := appliedRepo(t, c)
	landed := filepath.Join(repo, ".satelle", "stories", "landed.md")
	writeFile(t, landed, "+++\ntitle = \"Landed\"\norigin = \"bootstrap\"\nstate = \"done\"\nrevision = \"abc1234\"\n+++\n## Intent\nShipped.\n")
	done := strings.TrimSpace(c.expect(0, repo, "story", "new", landed))
	open := filepath.Join(repo, ".satelle", "stories", "open.md")
	writeFile(t, open, "+++\ntitle = \"Open\"\n+++\n## Intent\nStill to do.\n")
	active := strings.TrimSpace(c.expect(0, repo, "story", "new", open))

	if out := c.expect(0, repo, "doctor"); !strings.Contains(out, "advisory: 1 done or cancelled stories' files") || !strings.Contains(out, "satelle story archive") {
		t.Fatalf("AC7: doctor: %s", out)
	}
	dry := c.expect(0, repo, "story", "archive", "--dry-run")
	if !strings.Contains(dry, done+" done .satelle/stories/landed.md\n") || !strings.Contains(dry, "keep .satelle/stories/open.md: "+active+" is ") {
		t.Fatalf("AC2/AC3: dry run: %s", dry)
	}
	if _, err := os.Stat(landed); err != nil {
		t.Fatal("AC2: the dry run deleted the file")
	}
	if out := c.expect(2, repo, "story", "archive", active); !strings.Contains(out, active+" is ") {
		t.Fatalf("AC4: %s", out)
	}
	if out := c.expect(0, repo, "story", "archive"); !strings.Contains(out, done+" done .satelle/stories/landed.md\n") {
		t.Fatalf("AC1: %s", out)
	}
	if _, err := os.Stat(landed); !os.IsNotExist(err) {
		t.Fatal("AC1: the finished story's file is still there")
	}
	if _, err := os.Stat(open); err != nil {
		t.Fatal("AC3: the active story's file was deleted")
	}
	if out := c.expect(0, repo, "doctor"); strings.Contains(out, "satelle story archive") {
		t.Fatalf("AC7: the advisory outlived the files: %s", out)
	}

	exported := c.expect(0, repo, "story", "export", done)
	st, err := factory.ParseStory([]byte(exported))
	if err != nil || st.ID != done || st.Title != "Landed" || st.Origin != "bootstrap" || st.Sections["intent"] != "Shipped." {
		t.Fatalf("AC5: export: %v\n%s", err, exported)
	}

	writeFile(t, landed, "+++\ntitle = \"Something new\"\n+++\n## Intent\nNew work.\n")
	if out := c.expect(2, repo, "story", "new", landed); !strings.Contains(out, "already raised as "+done) || !strings.Contains(out, "use a new file name") {
		t.Fatalf("AC6: %s", out)
	}
}
