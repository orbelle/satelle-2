package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestCommandFileIsExactlyOneKnownCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "command.json")
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{`{"Op":"claim"}`, true},
		{`{"Op":"claim","Actor":"operator"}`, false},
		{`{"Op":"claim"}{"Op":"cancel"}`, false},
		{`{"Op":"claim"} trailing garbage`, false},
	} {
		if err := os.WriteFile(path, []byte(tc.text), 0600); err != nil {
			t.Fatal(err)
		}
		var c factory.Command
		err := readJSON(path, &c)
		if (err == nil) != tc.ok || tc.ok && c.Op != "claim" {
			t.Fatalf("%s: %v, %v", tc.text, c, err)
		}
	}
}
