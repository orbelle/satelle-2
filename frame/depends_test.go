package frame_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/tui"
)

func TestAC6StatusShowsAWaitingStoryAndTheStoriesItWaitsFor(t *testing.T) {
	f, err := factory.InitOwned(testutil.TempDir(t), "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	flow := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
		"backlog": {Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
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
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	dep := raise("dep.md", "")
	main := raise("main.md", "## Depends on\ndep.md")
	if _, err := f.RecordDependencies(main); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr := frame.Build(s, frame.Settings{})
	i := slices.IndexFunc(fr.Stories, func(st frame.Story) bool { return st.ID == main })
	if i < 0 {
		t.Fatalf("main is not listed: %+v", fr.Stories)
	}
	got := fr.Stories[i]
	if got.State != "waiting" || got.Waiting == nil || !strings.Contains(*got.Waiting, dep) || !slices.Equal(got.WaitsFor, []string{dep}) {
		t.Fatalf("AC6: %+v", got)
	}
	text := strings.Join(tui.Status(fr, 400), "\n")
	if !strings.Contains(text, main) || !strings.Contains(text, "waits for the stories it depends on to be done: "+dep) {
		t.Fatalf("AC6: status text does not show the wait:\n%s", text)
	}
}
