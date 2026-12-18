package policy

import (
	"fmt"
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMain(m *testing.M) {
	if err := testutil.DisableGitFsync(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(testutil.Main(m))
}
