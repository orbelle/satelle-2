package driver

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestDriverStartsNoImported1xStoryAC4(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
	proc := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
	proc.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return proc, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	history, err := f.PutBlob([]byte(`{"format":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var imported []string
	for i := range 3 {
		r, err := f.ImportStory("bob", factory.Import{V1ID: fmt.Sprintf("PRJ-%d", i), Title: "open 1.x story", Member: "self",
			Status: "in_progress", History: history})
		if err != nil {
			t.Fatal(err)
		}
		imported = append(imported, r.ID)
	}
	native, err := f.NewStory("bob", factory.StoryFile{Title: "native", Body: "## Intent\nx"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ConfirmStory("bob", native.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.EnableDriver(true); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	lines, err := DrySweep(s, &policy.Policy{Process: proc}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(lines, "\n")
	for _, id := range imported {
		if !strings.Contains(plan, id+" at code: held (parked); left alone") {
			t.Errorf("AC4: the driver would work %s:\n%s", id, plan)
		}
	}
	if !strings.Contains(plan, native.ID+" at code: would") || strings.Contains(plan, native.ID+" at code: held") {
		t.Errorf("a native story is not worked:\n%s", plan)
	}
}
