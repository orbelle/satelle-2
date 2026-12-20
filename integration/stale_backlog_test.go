package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
)

func staleAfterRepo(t *testing.T, staleAfter string) (*driverFixture, *factory.Factory) {
	t.Helper()
	x := driverRepoTuned(t, false, func(project string) {
		if staleAfter == "" {
			return
		}
		toml := filepath.Join(project, "satelle.toml")
		b, err := os.ReadFile(toml)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, toml, string(b)+"\n[flow]\nstale_after = \""+staleAfter+"\"\n")
		writeFile(t, filepath.Join(project, "requests.toml"), "[policies]\nowner-decision = { mode = \"decision\", role = \"owner\", version = 1 }\n")
	})
	f, err := factory.Open(filepath.Join(x.project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ClaimDriver("satelle", factory.DriverClaim{Host: "machine-a"}); err != nil {
		t.Fatal(err)
	}
	return x, f
}

func raiseAged(t *testing.T, f *factory.Factory, age time.Duration, title string) string {
	t.Helper()
	at := time.Now().Add(-age)
	f.EventClock = func() time.Time { return at }
	defer func() { f.EventClock = nil }()
	r, err := f.NewStory("claude", factory.StoryFile{Title: title})
	if err != nil || !r.Item.AwaitsConfirmation() {
		t.Fatalf("raise %s: %v", title, err)
	}
	return r.ID
}

func attentionRows(t *testing.T, x *driverFixture) (int, []frame.Attention) {
	t.Helper()
	code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention", "--json")
	var rows []frame.Attention
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("status --attention --json: exit %d, %v\n%s%s", code, err, out, errOut)
	}
	return code, rows
}

func TestAC1AC2StaleUnstartedStoriesAreListedAndTheOwnerArchivesThemWithOneAnswer(t *testing.T) {
	t.Parallel()
	x, f := staleAfterRepo(t, "7d")
	old := raiseAged(t, f, 10*24*time.Hour, "old work")
	older := raiseAged(t, f, 12*24*time.Hour, "older work")
	fresh := raiseAged(t, f, 2*24*time.Hour, "fresh work")

	code, out, errOut := x.c.exec(x.repo, "", nil, "status", "--attention")
	if code != 1 {
		t.Fatalf("AC1: exit %d\n%s%s", code, out, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, want := range []struct{ id, age string }{{older, "12d0h"}, {old, "10d0h"}} {
		i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, want.id+" unstarted ") })
		if i < 0 || !strings.Contains(lines[i], " "+want.age+": ") || !strings.Contains(lines[i], "stale_after 7d") {
			t.Fatalf("AC1: %s is not listed unstarted with its age %s:\n%s", want.id, want.age, out)
		}
	}
	if slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, fresh+" unstarted ") }) {
		t.Fatalf("AC1: the fresh story is listed stale:\n%s", out)
	}

	req, wrote, err := f.RaiseStaleBacklog("satelle")
	if err != nil || !wrote {
		t.Fatalf("AC2: the driver's request: %v %v", wrote, err)
	}
	_, rows := attentionRows(t, x)
	for _, r := range rows {
		if r.Kind == frame.AttentionUnstarted && r.Command != "satelle answer "+req+" keep|archive" {
			t.Fatalf("AC2: the listed story names the request to answer: %+v", r)
		}
	}

	act := snapshotOf(t, x.project).Items[req].Andon.ActFor(factory.StaleArchive)
	if out := x.c.expect(0, x.repo, act...); !strings.Contains(out, "archived") {
		t.Fatalf("AC2: satelle %s: %s", strings.Join(act, " "), out)
	}
	x.c.expectTTY(0, x.repo, "answer", req, factory.StaleArchive, "--receipt", "ran the archive act")
	s := snapshotOf(t, x.project)
	for _, id := range []string{old, older} {
		if s.Items[id].Finished() != "cancelled" {
			t.Fatalf("AC2: %s is %q after the one answer", id, s.Items[id].Finished())
		}
	}
	if s.Items[fresh].Finished() != "" || !s.Items[req].Done {
		t.Fatalf("AC2: fresh %q, request done %v", s.Items[fresh].Finished(), s.Items[req].Done)
	}
	_, rows = attentionRows(t, x)
	if slices.ContainsFunc(rows, func(r frame.Attention) bool { return r.Kind == frame.AttentionUnstarted }) {
		t.Fatalf("AC2: archived stories are still listed: %+v", rows)
	}
}

func TestAC2TheOwnerKeepsAStaleStoryAtTheCommandLine(t *testing.T) {
	t.Parallel()
	x, f := staleAfterRepo(t, "7d")
	id := raiseAged(t, f, 9*24*time.Hour, "kept work")
	out := x.c.expect(0, x.repo, "story", "stale", "keep", "--why", "still wanted", id)
	if !strings.Contains(out, id+" kept") {
		t.Fatalf("AC2: %s", out)
	}
	if _, rows := attentionRows(t, x); slices.ContainsFunc(rows, func(r frame.Attention) bool { return r.Kind == frame.AttentionUnstarted }) {
		t.Fatalf("AC2: the kept story is still listed: %+v", rows)
	}
	if code, _, errOut := x.c.exec(x.repo, "", nil, "-actor", "claude", "story", "stale", "archive", "--why", "agent", id); code == 0 {
		t.Fatalf("AC2: an agent archived a story\n%s", errOut)
	}
}

func TestAC3WithoutStaleAfterAgedStoriesAreNotListed(t *testing.T) {
	t.Parallel()
	x, f := staleAfterRepo(t, "")
	id := raiseAged(t, f, 400*24*time.Hour, "ancient work")
	_, rows := attentionRows(t, x)
	if slices.ContainsFunc(rows, func(r frame.Attention) bool { return r.Kind == frame.AttentionUnstarted }) {
		t.Fatalf("AC3: %+v", rows)
	}
	if req, wrote, err := f.RaiseStaleBacklog("satelle"); req != "" || wrote || err != nil {
		t.Fatalf("AC3: %s %v %v", id, wrote, err)
	}
}
