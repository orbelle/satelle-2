package satelle

import (
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/internal/release"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestDotVersionHoldsTheReleaseLineAC1(t *testing.T) {
	t.Parallel()
	l, err := release.ReadLine(readBytes(t, filepath.Join(repoRoot(t), ".version")))
	if err != nil || l.String() != testutil.PublishedLine {
		t.Fatalf("AC1: satelle-hub.version is %q (%v), want the line %s", l, err, testutil.PublishedLine)
	}
}
