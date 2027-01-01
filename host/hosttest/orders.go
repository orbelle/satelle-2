package hosttest

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/ledger"
)

const Enough = testutil.Patience

func NewNotes(t *testing.T) *Trial {
	t.Helper()
	w := NewLetters(t)
	at := filepath.Join(w.Root, factory.Folder, "workflows")
	Write(t, filepath.Join(at, "note.toml"), "name = \"note\"\nstart = \"held\"\n[steps.held]\nqueue = \"shelf\"\npass = \"kept\"\n[steps.kept]\nend = true\n[queues.shelf]\nworkflow = \"small\"\nstart = \"person\"\nmin = 1\n")
	Write(t, filepath.Join(at, "rules.toml"), "[workflows]\ndefault = \"letters\"\n[[workflows.rule]]\nworkflow = \"note\"\ncategory = \"note\"\n[requests]\nworkflow = \"note\"\n")
	Git(t, w.Root, "add", "--all")
	Git(t, w.Root, "commit", "--quiet", "-m", "Notes")
	w.ApplyNow()
	return w
}

func (m *Member) WhenOrdering(prime *Member, then func()) {
	asked := func(r *http.Request) {
		if r.URL.Path == cloud.OrdersPath {
			prime.Share.Hurry.Store(true)
			then()
		}
	}
	m.Asked.Store(&asked)
}

func (m *Member) RunNew(item, file string) (string, error) {
	return m.FromScriptWithin(m.T.Context(), item, "story new", "", file, Enough)
}

func (m *Member) RunRevise(item, id, file string) error {
	_, err := m.FromScriptWithin(m.T.Context(), item, "story revise", id, file, Enough)
	return err
}

func ByOthers(events []ledger.Event) []ledger.Event {
	return slices.DeleteFunc(events, func(e ledger.Event) bool { return strings.HasPrefix(e.Operation, "trouble.") })
}
