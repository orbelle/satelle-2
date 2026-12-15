package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func TestDistinctLabelsAreNotNecessarilyCorrect(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "self"), 0700); err != nil {
		t.Fatal(err)
	}
	for lang, label := range map[string]string{"en": "Hello\n", "fr": "Wrong\n"} {
		if err := os.WriteFile(filepath.Join(root, "self", lang+".txt"), []byte(label), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !verify(factory.RunInput{Directory: root, Kind: "integration"}).Passed {
		t.Fatal("two distinct labels should integrate")
	}
	if verify(factory.RunInput{Directory: root, Kind: "objective"}).Passed {
		t.Fatal("incorrect French greeting passed outcome validation")
	}
}
