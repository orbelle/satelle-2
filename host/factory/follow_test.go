package factory_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/offers/offertest"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

func TestTheOfferStillReadsAsTheReleaseBeforeReadsIt(t *testing.T) {
	testutil.Beside(t)
	shelf := hosttest.NewShelf()
	var before struct {
		Items  int               `json:"items"`
		Full   string            `json:"full,omitempty"`
		Ends   bool              `json:"ends,omitempty"`
		Has    []string          `json:"has,omitempty"`
		Lacks  map[string]string `json:"lacks,omitempty"`
		Waits  map[string]string `json:"waits,omitempty"`
		Load   *cloud.Load       `json:"load,omitempty"`
		Places []string          `json:"places,omitempty"`
		Behind bool              `json:"behind,omitempty"`
	}
	w := hosttest.NewTrial(t)
	w.ApplyNow()
	w.Program.Starts(shelf.Older)
	if err := json.Unmarshal([]byte(offertest.Text(w.Offer(t.Context()))), &before); err != nil || before.Items != 0 {
		t.Errorf("a host that knows only its program is read as %+v %v", before, err)
	}
	w.CheckPasses()
	w.Able.Items, w.Able.Found["one"], w.Able.Found["two"] = 3, factory.Found{}, factory.Found{Fault: "no"}
	text := offertest.Text(w.Offer(t.Context()))
	if err := json.Unmarshal([]byte(text), &before); err != nil || before.Items != 3 || !slices.Equal(before.Has, []string{"one"}) || before.Lacks["two"] != "no" {
		t.Errorf("%s is read as %+v %v", text, before, err)
	}
	if !strings.Contains(text, fmt.Sprintf(`"runs":{"version":"%d.9.1","commit":"0123abcd","build":"release"}`, shelf.Major)) {
		t.Errorf("the offer is %s", text)
	}
}
