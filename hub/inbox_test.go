package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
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
	if err != nil || r.Item.Station != "backlog" {
		t.Fatalf("not placed: %+v %v", r.Item, err)
	}
	code, rep := sendCommand(t, srv, "bob-token", Command{Op: factory.OpStoryRevise, Item: r.ID, Evidence: "late",
		Story: &factory.StoryFile{ID: r.ID, Title: "placed story, changed"}})
	if code != 409 || !strings.Contains(rep.Error, factory.FrozenOnPlacement) {
		t.Fatalf("placed story revised: %d %s", code, rep.Error)
	}
}
