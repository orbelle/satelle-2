package worktree

import (
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.RunWithoutGitFsync(m)) }
