package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC3ValidateReportsKernelPrincipleKeptAndFactoryFileAddedAfterIt(t *testing.T) {
	repo, _ := testutil.ConstitutionRepo(t, true, true)
	if err := os.WriteFile(filepath.Join(repo, ".satelle", "principles", "jidoka.md"), []byte("Stop the line.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ds, _ := Validate(repo, "", nil)
	for _, d := range ds {
		if d.Code() == "kernel-principle-kept" && d.File == "principles/jidoka.md" &&
			strings.Contains(d.String(), "kernel principle jidoka is kept") && strings.Contains(d.String(), "added after it") {
			return
		}
	}
	t.Fatalf("validate did not report the kernel principle kept: %v", ds)
}

func TestAC3NoPackShipsAFactoryFileNamedForAKernelPrinciple(t *testing.T) {
	entries, err := Packs.ReadDir("packs")
	if err != nil {
		t.Fatal(err)
	}
	for _, pack := range entries {
		for _, name := range kernel.KernelPrincipleNames {
			file := "packs/" + pack.Name() + "/principles/" + name + ".md"
			if _, err := Packs.Open(file); err == nil {
				t.Errorf("pack %s ships %s, which validate reports as a kernel principle kept", pack.Name(), file)
			}
		}
	}
}
