package integration

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/replica"
)

var (
	_ driver.Ledger = (*factory.Factory)(nil)
	_ driver.Ledger = (*replica.Store)(nil)
)

func TestAC1EveryDriverLedgerWriteGoesThroughOneInterface(t *testing.T) {
	ledger := reflect.TypeOf((*driver.Ledger)(nil)).Elem()
	field, ok := reflect.TypeOf(driver.Driver{}).FieldByName("Factory")
	if !ok || field.Type != ledger {
		t.Fatalf("Driver.Factory is %v, not driver.Ledger", field.Type)
	}
	for _, impl := range []reflect.Type{reflect.TypeOf(&factory.Factory{}), reflect.TypeOf(&replica.Store{})} {
		if !impl.Implements(ledger) {
			t.Fatalf("%v does not implement driver.Ledger", impl)
		}
	}
	files, err := filepath.Glob(filepath.Join(repoRoot(t), "driver", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("driver sources: %v", err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, concrete := range []string{"*factory.Factory", "factory.Open(", "factory.Factory{"} {
			if strings.Contains(string(src), concrete) {
				t.Fatalf("%s reaches the ledger through %s, not driver.Ledger", filepath.Base(name), concrete)
			}
		}
	}
}
