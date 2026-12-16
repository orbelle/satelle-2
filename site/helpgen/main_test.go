package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestGenerated is AC4: site/help_gen.go is exactly what the generator
// writes from today's help topics, so a help topic that changes without
// go generate ./site fails here.
func TestGenerated(t *testing.T) {
	want, err := Render()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("..", Output))
	if err != nil {
		t.Fatalf("AC4: read site/%s: %v (run go generate ./site)", Output, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("AC4: site/%s is stale: a help topic changed; run go generate ./site", Output)
	}
}
