package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
)

func TestAC1AStoryConfirmedWithAnOpenDependencyIsQueuedUnclaimedAndShowNamesWhatItWaitsFor(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "dev", kernel.Principal{Roles: []string{"developer"}}); err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "code", Stations: map[string]kernel.Station{
		"code": {Role: "developer", Task: "code", Next: "done"}, "done": {Terminal: true}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": flow}}
		p.Name, p.Mode = "app", kernel.Observe
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("c0", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	raise := func(source, body string) string {
		t.Helper()
		st, err := factory.ParseStory([]byte("+++\ntitle = \"" + source + "\"\n+++\n" + body + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		st.Source = source
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		if r.Item.AwaitsConfirmation() {
			if _, err := f.ConfirmStory("bob", r.ID); err != nil {
				t.Fatal(err)
			}
		}
		return r.ID
	}
	one := raise("one.md", "")
	two := raise("two.md", "")
	main := raise("main.md", "## Depends on\none.md\ntwo.md")
	deps := slices.Sorted(slices.Values([]string{one, two}))
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if it := s.Items[main]; it.Station != "code" || it.Hold != nil || it.Unconfirmed != nil || it.CheckWait != nil {
		t.Fatalf("AC1: main is not queued at code with no recorded wait: station %q hold %+v wait %+v", it.Station, it.Hold, it.CheckWait)
	}
	if _, err := f.Claim("dev", factory.Claim{Item: main}); err == nil || !strings.Contains(err.Error(), factory.DependencyWaitCause(deps)) {
		t.Fatalf("AC1: main was claimable with its dependencies open: %v", err)
	}
	v, err := buildShow(s, main, time.Now(), noBlobs)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	writeShow(&b, v)
	if out := b.String(); !strings.Contains(out, "waiting:   "+factory.DependencyWaitCause(deps)+"\n") {
		t.Fatalf("AC1: satelle show does not name the stories main waits for:\n%s", out)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var shown struct {
		State string `json:"state"`
		Waits []struct {
			Current  bool     `json:"current"`
			WaitsFor []string `json:"waits_for"`
		} `json:"waits"`
	}
	if err := json.Unmarshal(data, &shown); err != nil {
		t.Fatal(err)
	}
	if shown.State != frame.Waiting || len(shown.Waits) == 0 || !shown.Waits[0].Current || !slices.Equal(shown.Waits[0].WaitsFor, deps) {
		t.Fatalf("AC1: satelle show --json: %s", data)
	}
	fr := frame.Build(s, frame.Settings{})
	i := slices.IndexFunc(fr.Stories, func(st frame.Story) bool { return st.ID == main })
	if i < 0 || fr.Stories[i].State != frame.Waiting || !slices.Equal(fr.Stories[i].WaitsFor, deps) {
		t.Fatalf("AC1: satelle status does not show main waiting: %+v", fr.Stories)
	}
}
