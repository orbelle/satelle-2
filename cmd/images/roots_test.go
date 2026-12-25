package main

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenSSLFindsEachRootByTheHashOfItsName(t *testing.T) {
	t.Parallel()
	roots, err := filepath.Glob(filepath.Join("testdata", "roots", "*.crt"))
	if err != nil || len(roots) != 5 {
		t.Fatalf("there are %d roots (%v)", len(roots), err)
	}
	filled := newTree()
	for _, root := range roots {
		data, err := os.ReadFile(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"One of ", "Two of "} {
			filled.write("/usr/share/ca-certificates/"+name+filepath.Base(root), data, 0o644, owner{}, time.Now())
		}
	}
	if err := trustRoots(filled, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, root := range roots {
		hash := strings.TrimSuffix(filepath.Base(root), ".crt")
		for number, name := range map[string]string{".0": "One_of_", ".1": "Two_of_"} {
			link := filled.files["etc/ssl/certs/"+hash+number]
			if link.Typeflag != tar.TypeSymlink || link.Linkname != name+hash+".pem" {
				t.Errorf("%s%s leads to %q", hash, number, link.Linkname)
			}
			if to := filled.files["etc/ssl/certs/"+link.Linkname].Linkname; to != "/usr/share/ca-certificates/"+strings.ReplaceAll(name, "_", " ")+hash+".crt" {
				t.Errorf("%s leads to %q", link.Linkname, to)
			}
		}
	}
}
