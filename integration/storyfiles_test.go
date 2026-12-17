package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func storyDoctor(t *testing.T, x *driverFixture) doctorJSON {
	t.Helper()
	_, out, errOut := x.c.exec(x.repo, "", nil, "factory", "doctor", "--json")
	var r doctorJSON
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("factory doctor --json: %v\n%s%s", err, out, errOut)
	}
	return r
}

func TestAC1AC2AC3AC4AC5KeepFilesFalseLeavesTheLedgerAsTheOnlyCopy(t *testing.T) {
	x := driverRepo(t, false)
	body := "## Description\nAs an operator, I want %s, so that it is done.\n\n## Acceptance criteria\n1. Given a, when b, then c.\n"
	stories := filepath.Join(x.project, "stories")
	raise := func(name string) (string, string, string) {
		t.Helper()
		path := filepath.Join(stories, name+".md")
		writeFile(t, path, "+++\ntitle = \""+name+"\"\n+++\n"+strings.ReplaceAll(body, "%s", name))
		code, out, errOut := x.c.exec(x.repo, "", nil, "story", "new", path)
		if code != 0 {
			t.Fatalf("story new %s: exit %d\n%s%s", name, code, out, errOut)
		}
		return strings.TrimSpace(out), out, errOut
	}

	finished, _, _ := raise("finished")
	open, _, _ := raise("open")
	for name, id := range map[string]string{"finished": finished, "open": open} {
		data, err := os.ReadFile(filepath.Join(stories, name+".md"))
		if err != nil || !strings.Contains(string(data), "id = \""+id+"\"") {
			t.Fatalf("AC3: %s kept no id: %v\n%s", name, err, data)
		}
	}
	if r := storyDoctor(t, x); len(r.find("stories", "")) != 0 {
		t.Fatalf("AC3: doctor reports story files while they are kept: %+v", r.find("stories", ""))
	}

	settings := filepath.Join(x.project, "satelle.toml")
	text, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, string(text)+"\n[stories]\nkeep_files = false\n")
	landed := commit(t, x.repo, "keep no story files")
	x.c.expect(0, x.repo, "policy", "apply", "main")

	fresh, out, errOut := raise("fresh")
	if out != fresh+"\n" || !strings.Contains(errOut, "satelle story export "+fresh) {
		t.Fatalf("AC1: stdout %q stderr %q", out, errOut)
	}
	if _, err := os.Stat(filepath.Join(stories, "fresh.md")); !os.IsNotExist(err) {
		t.Fatalf("AC1: the raised file is still in the working tree: %v", err)
	}

	checks := storyDoctor(t, x).find("stories", "story files")
	if len(checks) != 1 || checks[0].Status != "warn" || checks[0].Fix != "satelle story archive --raised" ||
		!strings.Contains(checks[0].Detail, ".satelle/stories/finished.md") || !strings.Contains(checks[0].Detail, ".satelle/stories/open.md") {
		t.Fatalf("AC5: %+v", checks)
	}

	x.c.expect(0, x.repo, "park", finished, "--why", "landed outside the factory")
	x.c.expect(0, x.repo, "story", "close", finished, "--landed", landed, "--why", "merged")
	for _, id := range []string{open, fresh} {
		x.c.expect(0, x.repo, "story", "cancel", id, "--why", "the test needs no session")
	}
	x.serve(t)
	s := snapshotOf(t, x.project)
	if !s.Items[finished].Done || !s.Items[open].Cancelled {
		t.Fatalf("AC2: finished done %v, open cancelled %v", s.Items[finished].Done, s.Items[open].Cancelled)
	}
	for name, id := range map[string]string{"finished": finished, "open": open} {
		if _, err := os.Stat(filepath.Join(stories, name+".md")); !os.IsNotExist(err) {
			t.Fatalf("AC2: %s.md is still in the control checkout: %v", name, err)
		}
		removed := evidenceOf[map[string]string](t, s, "story.file.removed", id)
		if len(removed) != 1 || removed[0]["path"] != ".satelle/stories/"+name+".md" {
			t.Fatalf("AC2: %s: %+v", name, removed)
		}
	}
	x.serve(t)
	if n := len(evidenceOf[map[string]string](t, snapshotOf(t, x.project), "story.file.removed", finished)); n != 1 {
		t.Fatalf("AC2: a second sweep recorded %d events", n)
	}

	exported := x.c.expect(0, x.repo, "story", "export", fresh, "--out", filepath.Join(stories, "back.md"))
	if !strings.Contains(exported, "wrote "+fresh) {
		t.Fatalf("AC4: %s", exported)
	}
	if out := x.c.expect(2, x.repo, "story", "new", filepath.Join(stories, "back.md")); !strings.Contains(out, "already raised") {
		t.Fatalf("AC4: %s", out)
	}
	os.Remove(filepath.Join(stories, "back.md"))
	if checks := storyDoctor(t, x).find("stories", "story files"); len(checks) != 1 || checks[0].Status != "pass" {
		t.Fatalf("AC5: once removed: %+v", checks)
	}
}
