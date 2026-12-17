package policy

import (
	"errors"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1AC3StoriesKeepFilesIsReadFromSatelleToml(t *testing.T) {
	for table, keep := range map[string]bool{
		"":                                true,
		"[stories]\n":                     true,
		"[stories]\nkeep_files = true\n":  true,
		"[stories]\nkeep_files = false\n": false,
	} {
		p, _, err := flowPolicy(t, table)
		if err != nil || p.KeepStoryFiles() != keep {
			t.Fatalf("%q: keep %v, %v", table, p.KeepStoryFiles(), err)
		}
	}
}

func TestAC1StoriesUnknownKeyOrWrongTypeIsRefused(t *testing.T) {
	for _, table := range []string{"[stories]\nkeep_file = false\n", "[stories]\nkeep_files = 'no'\n"} {
		_, _, err := flowPolicy(t, table)
		var d kernel.Diagnostic
		if !errors.As(err, &d) || !strings.Contains(d.Location, "keep_file") {
			t.Fatalf("%q: %v", table, err)
		}
	}
}
