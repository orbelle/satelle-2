package testutil

import (
	"os"
	"strconv"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv(stubServer) != "" {
		serveAsStub()
	}
	if os.Getenv(placesEnv) != "" {
		most, _ := strconv.Atoi(os.Getenv(mostEnv))
		done := Places(most)
		code := m.Run()
		done()
		os.Exit(code)
	}
	os.Exit(Main(m))
}
