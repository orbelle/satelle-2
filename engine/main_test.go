package engine

import (
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.WithoutWorker()
	os.Exit(m.Run())
}
