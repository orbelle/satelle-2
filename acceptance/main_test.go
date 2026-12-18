package acceptance_test

import (
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMain(m *testing.M) { os.Exit(testutil.Main(m)) }
