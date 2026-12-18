package hostfs

import (
	"os"
	"testing"
)

func Throwaway() bool { return testing.Testing() || fixtureBuild }

func Sync(f *os.File) error {
	if Throwaway() {
		return nil
	}
	return f.Sync()
}
