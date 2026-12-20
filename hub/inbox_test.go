package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/intake"
	"github.com/orbelle/satelle/v2/kernel"
)

func reviseHub(t *testing.T) (*factory.Factory, *httptest.Server, string) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "driver", kernel.Principal{Roles: []string{factory.DriverRole, factory.IntakeRole, "operator"}}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "inbox story", Park: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Server{Factory: f, Auth: bearers{"bob-token": "bob", "driver-token": "driver"}})
	t.Cleanup(srv.Close)
	return f, srv, r.ID
}

func sendCommand(t *testing.T, srv *httptest.Server, bearer string, c Command) (int, Reply) {
	t.Helper()
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", srv.URL+"/v1/command", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rep Reply
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	return resp.StatusCode, rep
}

func TestStoryReviseAC5RefusedToTheDriverPrincipalWith403(t *testing.T) {
	f, srv, id := reviseHub(t)
	before, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	revise := Command{Op: factory.OpStoryRevise, Item: id, Evidence: "retitle",
		Story: &factory.StoryFile{ID: id, Title: "inbox story, revised"}}
	if code, rep := sendCommand(t, srv, "driver-token", revise); code != 403 {
		t.Fatalf("the driver principal revised a story: %d %s", code, rep.Error)
	}
	after, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if after.Sequence != before.Sequence {
		t.Fatal("a refused revision recorded an event")
	}
	if code, rep := sendCommand(t, srv, "bob-token", revise); code != 200 || rep.Result == nil || rep.Result.Item.InboxRevision() != 2 {
		t.Fatalf("a person with role intake could not revise: %d %s", code, rep.Error)
	}
}

func TestStoryReviseAC5RefusedToALeaseCredential(t *testing.T) {
	err := Scope{Item: "sto_00000001", Epoch: 1}.Permit(Command{Op: factory.OpStoryRevise, Item: "sto_00000001", Epoch: 1,
		Story: &factory.StoryFile{ID: "sto_00000001", Title: "x"}, Evidence: "why"})
	if !errors.Is(err, ErrScoped) {
		t.Fatalf("a lease credential may send story.revise: %v", err)
	}
}

func TestStoryReviseAC4RefusedAtTheHubOncePlaced(t *testing.T) {
	f, srv, _ := reviseHub(t)
	p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": {Name: "delivery", Kind: "story",
		Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{"backlog": {Next: "done"}, "done": {Terminal: true}}}}}
	p.Members = map[string]kernel.Member{"self": {}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, strings.Repeat("a", 40), nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := f.NewStory("bob", factory.StoryFile{Title: "placed story"})
	if err != nil {
		t.Fatal(err)
	}
	if r, err = f.ConfirmStory("bob", r.ID); err != nil || r.Item.Station != "backlog" {
		t.Fatalf("not placed: %+v %v", r.Item, err)
	}
	code, rep := sendCommand(t, srv, "bob-token", Command{Op: factory.OpStoryRevise, Item: r.ID, Evidence: "late",
		Story: &factory.StoryFile{ID: r.ID, Title: "placed story, changed"}})
	if code != 409 || !strings.Contains(rep.Error, factory.FrozenOnPlacement) {
		t.Fatalf("placed story revised: %d %s", code, rep.Error)
	}
}

// intakeRan is an Intake that says when each run, which comes after the
// command's answer, has finished.
type intakeRan chan struct{}

func (ran intakeRan) run(ctx context.Context, f *factory.Factory, id string) error {
	defer func() { ran <- struct{}{} }()
	return intake.Run(ctx, f, id)
}

// wait waits for the intake of a command that placed a story.
func (ran intakeRan) wait(t *testing.T) {
	t.Helper()
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("intake did not run after the answer")
	}
}

func gatedHub(t *testing.T) (*factory.Factory, *httptest.Server, func(factory.StoryFile) string, intakeRan) {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.AddPrincipal("bob", "intake", kernel.Principal{Roles: []string{factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	raise := func(st factory.StoryFile) string {
		t.Helper()
		r, err := f.NewStory("bob", st)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.ConfirmStory("bob", r.ID); err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	ran := make(intakeRan, 8)
	srv := httptest.NewServer(Server{Factory: f, Auth: bearers{"bob-token": "bob"}, Intake: ran.run})
	t.Cleanup(srv.Close)
	return f, srv, raise, ran
}

func applyGated(t *testing.T, f *factory.Factory) {
	t.Helper()
	gated := kernel.Flow{Name: "delivery", Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Mode: kernel.Enforce,
		Stations: map[string]kernel.Station{"backlog": {Gates: []string{"ready"}, Next: "code"}, "code": {Next: "done"}, "done": {Terminal: true}}}
	spare := kernel.Flow{Name: "spare", Kind: "story", Prefix: "sto", Version: 1, Start: "done",
		Stations: map[string]kernel.Station{"done": {Terminal: true}}}
	p := kernel.Process{Workflows: map[string]kernel.Flow{"delivery": gated, "spare": spare}}
	p.Members = map[string]kernel.Member{"self": {}}
	p.Gates = map[string]kernel.Gate{"ready": {Kind: "check", Builtin: "fields", Fields: []kernel.Check{{Field: "title", Op: "matches", Value: "ready"}}}}
	if _, err := f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		return p, strings.Repeat("e5", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
}

func itemAt(t *testing.T, f *factory.Factory, id string) *factory.Item {
	t.Helper()
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return s.Items[id]
}

func gatedStory(id, title, workflow string, park bool) factory.StoryFile {
	return factory.StoryFile{ID: id, Title: title, Workflow: workflow, Park: park}
}

func TestUnparkAC2AtTheHubRunsTheStartGatesOnTheCurrentRevision(t *testing.T) {
	f, srv, raise, ran := gatedHub(t)
	applyGated(t, f)
	id := raise(gatedStory("", "parked draft", "delivery", true))
	revised := gatedStory(id, "parked story, ready to start", "delivery", false)
	if code, rep := sendCommand(t, srv, "bob-token", Command{Op: factory.OpStoryRevise, Item: id, Evidence: "ready now", Story: &revised}); code != 200 {
		t.Fatalf("revise: %d %s", code, rep.Error)
	}
	if it := itemAt(t, f, id); !it.ParkedInInbox() {
		t.Fatalf("a revision of a parked story placed it: %+v", it)
	}
	if code, rep := sendCommand(t, srv, "bob-token", Command{Op: factory.OpUnpark, Item: id, Evidence: "go"}); code != 200 {
		t.Fatalf("unpark: %d %s", code, rep.Error)
	}
	ran.wait(t)
	if it := itemAt(t, f, id); it.Station != "code" {
		t.Fatalf("unpark at the hub did not run the start gates on the current revision: %+v", it)
	}
}

func TestStoryReviseAC3AtTheHubPlacesAndRunsTheStartGates(t *testing.T) {
	f, srv, raise, ran := gatedHub(t)
	draft := raise(gatedStory("", "first draft", "", false))
	ready := raise(gatedStory("", "second draft", "", false))
	applyGated(t, f)
	for _, id := range []string{draft, ready} {
		if it := itemAt(t, f, id); !it.InInbox() || it.ParkedInInbox() {
			t.Fatalf("not waiting unparked in the inbox: %+v", it)
		}
	}
	routed := gatedStory(draft, "first draft, routed", "delivery", false)
	if code, rep := sendCommand(t, srv, "bob-token", Command{Op: factory.OpStoryRevise, Item: draft, Evidence: "routed", Story: &routed}); code != 200 {
		t.Fatalf("revise: %d %s", code, rep.Error)
	}
	if it := itemAt(t, f, draft); !it.InInbox() || it.Returned == nil || it.Returned.Revision != 2 {
		t.Fatalf("a revision failing its start gates in enforce left the inbox: %+v", it)
	}
	passing := gatedStory(ready, "second story, ready to start", "delivery", false)
	if code, rep := sendCommand(t, srv, "bob-token", Command{Op: factory.OpStoryRevise, Item: ready, Evidence: "routed and ready", Story: &passing}); code != 200 {
		t.Fatalf("revise: %d %s", code, rep.Error)
	}
	ran.wait(t)
	if it := itemAt(t, f, ready); it.Station != "code" {
		t.Fatalf("a revision placed at the hub did not run the start gates: %+v", it)
	}
}
