package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBlankSettingsRoundTrip(t *testing.T) {
	project := t.TempDir()
	for _, origin := range []string{"git@github.com:me/my \"repo\".git", ""} {
		text := blankSettings("my\\repo\t", origin)
		if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		s, err := readSettings(project)
		if err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		if s.Name != "my\\repo\t" || s.Mode != "observe" || s.Hub != "" || s.Members["self"].Origin != origin {
			t.Fatalf("settings %+v from\n%s", s, text)
		}
		if _, ok := s.Members["self"]; !ok {
			t.Fatal("member self missing")
		}
	}
	if s, err := readSettings(t.TempDir()); s != nil || err != nil {
		t.Fatalf("missing satelle.toml: %v %v", s, err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = "), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSettings(project); err == nil || !strings.Contains(err.Error(), "satelle.toml") {
		t.Fatalf("bad TOML: %v", err)
	}
}

func TestLocalOwnerIsAPerson(t *testing.T) {
	owner, err := localOwner()
	if err != nil {
		t.Skip("no OS user:", err)
	}
	if owner.Name == "" || strings.ContainsAny(owner.Name, "\\/") || owner.OSUser == "" || owner.Origin.Host == "" {
		t.Fatalf("owner %+v", owner)
	}
}
