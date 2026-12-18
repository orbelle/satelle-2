package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/frame"
	"github.com/orbelle/satelle/v2/gate"
	"github.com/orbelle/satelle/v2/policy"
	"github.com/orbelle/satelle/v2/tui"
)

func TestAC4SatelleFlowGivesTheOrchestratorTheSameDataLive(t *testing.T) {
	f, repo, project := flowRepo(t, 2)
	p, _ := writeStory(t, repo, "stories/a.md", "a")
	if err := storyNew(context.Background(), f.Dir, project, "coder", p, ""); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range s.Stories() {
		if _, err := f.ConfirmStory("bob", it.ID); err != nil {
			t.Fatal(err)
		}
	}
	g := globals{dir: filepath.Join(project, "runtime")}
	out, err := stdout(t, func() error { return flowCommand([]string{"--json"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Open struct {
			Open, Limit, Backlog int
		} `json:"open"`
		Stations []struct {
			Station string `json:"station"`
			Waiting int    `json:"waiting"`
		} `json:"stations"`
		Slots []any `json:"slots"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("AC4: flow --json: %v\n%s", err, out)
	}
	if r.Open.Open != 1 || r.Open.Limit != 2 || r.Open.Backlog != 1 || len(r.Stations) != 1 || r.Stations[0].Station != "backlog" ||
		r.Stations[0].Waiting != 1 || r.Slots == nil {
		t.Fatalf("AC4: flow --json %+v", r)
	}
	text, err := stdout(t, func() error { return flowCommand([]string{"--since", "2000-01-01"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"open 1 (limit 2): 0 active, 1 in backlog", "  delivery/backlog: 1 waiting, oldest ", "since 2000-01-01", "  after: "} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC4: flow lacks %q:\n%s", want, text)
		}
	}
	if _, err := stdout(t, func() error { return flowCommand([]string{"--since", "nowhere"}, g) }); err == nil {
		t.Fatal("AC4: flow --since accepted an unknown point")
	}
}

func TestAC7StatusShowsTheSubstrateEverySessionReceivesAndFilesAndLinesChanged(t *testing.T) {
	repo, runtime, rev := constitutionFactory(t, map[string]string{
		"satelle.toml":                      "name = 'press'\n[members.self]\norigin = 'control'\n[members.satelle-2]\norigin = 'member'\n[flow]\nwindow = '14d'\n",
		"constitution.md":                   "Factory rules.\n",
		"members/satelle-2/constitution.md": "Member rules.\n",
	})
	f, err := factory.Open(runtime)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	fr, err := monitorFrame(s, filepath.Join(repo, ".satelle"), "")
	if err != nil {
		t.Fatal(err)
	}
	pol, err := policy.Load(repo, rev)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"self": len(pol.ConstitutionPrompt("self")), "satelle-2": len(pol.ConstitutionPrompt("satelle-2"))}
	if fr.Flow == nil || fr.Flow.Substrate["self"] != want["self"] || fr.Flow.Substrate["satelle-2"] != want["satelle-2"] || want["satelle-2"] <= want["self"] {
		t.Fatalf("AC7: substrate bytes %+v, want %v", fr.Flow, want)
	}
	text := strings.Join(tui.Render(fr, tui.View{}, 120, 0), "\n")
	if line := fmt.Sprintf("substrate every session receives (bytes): satelle-2 %d, self %d", want["satelle-2"], want["self"]); !strings.Contains(text, line) {
		t.Fatalf("AC7: status lacks %q:\n%s", line, text)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".satelle", "constitution.md"), []byte("Factory rules, changed.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "a.txt", ".satelle/constitution.md"}, {"-c", "user.name=F", "-c", "user.email=f@example.com", "commit", "-q", "-m", "change"}} {
		if out, err := gitCmd(repo, args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	files, lines, ok := numstat(repo, rev, "HEAD")
	if !ok || files != 2 || lines != 4 {
		t.Fatalf("AC7: files %d lines %d (%v), want 2 files, 4 lines", files, lines, ok)
	}
}

func TestAC4SatelleFlowNamesEachHostSlotsHolderAndWaiters(t *testing.T) {
	dir := t.TempDir()
	ctx := gate.WithSlotDir(context.Background(), dir)
	train, err := gate.AcquireSlot(ctx, "go-test", 1, gate.Ticket{Priority: gate.PriorityTrain, Key: "sto_x abc"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer train.Close()
	unrecorded, err := gate.AcquireSlot(ctx, "", 1, gate.Ticket{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer unrecorded.Close()
	if err := os.Remove(filepath.Join(dir, "gate.lock.holder")); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(90 * time.Minute)
	r := frame.FlowReport{Slots: []factory.SlotFlow{{Resource: "go-test", Holders: []factory.SlotHolder{},
		Waiters: []factory.SlotWaiter{{Item: "sto_y", Station: "unit", Gate: "unit", Waited: "1h0m"}}}}}
	slotHolders(ctx, &r, &factory.State{}, "", now)
	by := map[string]factory.SlotFlow{}
	for _, sl := range r.Slots {
		by[sl.Resource] = sl
	}
	held := by["go-test"].Holders
	if len(held) != 1 || held[0].Key != "sto_x abc" || held[0].Class != "train" || held[0].PID != os.Getpid() || held[0].Held != "1h30m" ||
		len(by["go-test"].Waiters) != 1 {
		t.Fatalf("AC4: go-test slot %+v", by["go-test"])
	}
	if def := by[""].Holders; len(def) != 1 || def[0] != (factory.SlotHolder{}) {
		t.Fatalf("AC4: the unrecorded holder of the default slot %+v", by[""])
	}
	data, err := json.Marshal([][]factory.SlotHolder{by["go-test"].Holders, by[""].Holders})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"since":""`) || strings.Contains(string(data), `"key":""`) || strings.Contains(string(data), "0001-01-01") {
		t.Fatalf("AC4: an unrecorded holder is reported with an empty key or a zero time: %s", data)
	}
	text := strings.Join(r.Lines(), "\n")
	for _, want := range []string{
		"  go-test:\n    held by sto_x abc (train class) for 1h30m\n    waiting sto_y at unit gate unit for 1h0m",
		"  the default slot:\n    held by an unrecorded holder for an unknown time",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("AC4: flow lacks %q:\n%s", want, text)
		}
	}
}
