package factory_test

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

func TestTheFormOfTheStateChangesWithATypeOrATableOfIt(t *testing.T) {
	testutil.Beside(t)
	type inner struct{ Name string }
	const table = "CREATE TABLE a (b TEXT)"
	form := factory.FormOf(table, []any{struct {
		One string
		Two int
		In  map[string]*inner
	}{}}, "made")
	if same := factory.FormOf(table, []any{struct {
		One string
		Two int
		In  map[string]*inner
	}{}}, "made"); same != form {
		t.Errorf("the same types and tables have the forms %s and %s", form, same)
	}
	seen := map[string]string{form: "the first one"}
	differs := func(what, other string) {
		t.Helper()
		if had, is := seen[other]; is {
			t.Errorf("%s has the form of %s", what, had)
		}
		seen[other] = what
	}
	differs("a field more", factory.FormOf(table, []any{struct {
		One string
		Two int
		In  map[string]*inner
		Six bool
	}{}}, "made"))
	differs("a field with another name", factory.FormOf(table, []any{struct {
		One string
		Too int
		In  map[string]*inner
	}{}}, "made"))
	differs("a field of another type", factory.FormOf(table, []any{struct {
		One string
		Two uint64
		In  map[string]*inner
	}{}}, "made"))
	differs("two fields in the other order", factory.FormOf(table, []any{struct {
		Two int
		One string
		In  map[string]*inner
	}{}}, "made"))
	differs("a type within that has a field more", factory.FormOf(table, []any{struct {
		One string
		Two int
		In  map[string]*struct{ Name, More string }
	}{}}, "made"))
	differs("a column more", factory.FormOf("CREATE TABLE a (b TEXT, c TEXT)", []any{struct {
		One string
		Two int
		In  map[string]*inner
	}{}}, "made"))
	differs("another state from the same ledger", factory.FormOf(table, []any{struct {
		One string
		Two int
		In  map[string]*inner
	}{}}, "made otherwise"))
}

func madeFrom(t *testing.T, events []ledger.Event) string {
	t.Helper()
	root := t.TempDir()
	hosttest.Must(t, os.MkdirAll(filepath.Join(root, factory.Folder, "runtime"), 0o700))
	store, err := factory.OpenStore(filepath.Join(root, factory.Folder, "runtime", "ledger.db"))
	hosttest.Must(t, err)
	hosttest.Must(t, store.Append(events))
	hosttest.Must(t, store.Close())
	f, err := host.Open(root)
	hosttest.Must(t, err)
	defer f.Close()
	kept, aside, err := f.ToKeep()
	hosttest.Must(t, err)
	made := sha256.New()
	fmt.Fprintf(made, "%x %x %x\n", kept.Rest, kept.Past, aside)
	for _, it := range kept.Items {
		fmt.Fprintf(made, "%s %d %t %t %d %x %x\n", it.ID, it.Place, it.Small, it.Held, it.End, it.Row, it.Whole)
	}
	for _, version := range slices.Sorted(maps.Keys(kept.Sets)) {
		fmt.Fprintf(made, "%s %x\n", version, kept.Sets[version])
	}
	slices.SortFunc(kept.Acts, func(a, b engine.KeptAct) int { return cmp.Compare(a.Act, b.Act) })
	for _, a := range kept.Acts {
		fmt.Fprintf(made, "%q %s %d\n", a.Act, a.Subject, a.Sequence)
	}
	return fmt.Sprintf("%x", made.Sum(nil))
}

func TestTheStateMadeFromTheFixedLedgerIsTheOneRecordedForItsForm(t *testing.T) {
	testutil.Beside(t)
	text, err := os.ReadFile(filepath.Join("testdata", "state", "ledger.jsonl"))
	hosttest.Must(t, err)
	var events []ledger.Event
	for line := range strings.Lines(string(text)) {
		var e ledger.Event
		hosttest.Must(t, json.Unmarshal([]byte(line), &e))
		events = ledger.Append(events, e)
	}
	if made := madeFrom(t, events); made != factory.StateMade {
		t.Errorf("this program makes the state %s from the fixed ledger, and %q is recorded: put it in as stateMade in host/factory/form.go, so that the form is another one", made, factory.StateMade)
	}
}
