package factory

import (
	"os"
	"path/filepath"
	"strings"
)

func bellOf(path string) string { return strings.TrimSuffix(path, filepath.Ext(path)) + ".bell" }

func ring(bell string) {
	if file, err := os.OpenFile(bell, os.O_WRONLY|os.O_CREATE, 0o600); err == nil {
		file.WriteAt([]byte{'\n'}, 0)
		file.Close()
	}
}

func rung(rings chan struct{}) {
	select {
	case rings <- struct{}{}:
	default:
	}
}
