package main

import (
	"os"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestMain(m *testing.M) {
	if isStandIn() {
		os.Exit(standInMain())
	}
	os.Exit(testutil.RunWithoutGitFsync(m))
}
