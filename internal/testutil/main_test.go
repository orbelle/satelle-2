package testutil

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv(stubServer) != "" {
		serveAsStub()
	}
	if os.Getenv(placesEnv) != "" {
		done := Places(allPlaces)
		code := m.Run()
		done()
		os.Exit(code)
	}
	os.Exit(Main(m))
}
