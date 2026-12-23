package testutil

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv(stubServer) != "" {
		serveAsStub()
	}
	os.Exit(Main(m))
}
