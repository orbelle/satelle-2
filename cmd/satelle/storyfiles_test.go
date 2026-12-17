package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

func keepFiles(keep bool) *kernel.StorySettings { return &kernel.StorySettings{KeepFiles: &keep} }

func raiseFromFile(t *testing.T, r *archiveRepo, path, content string) (string, string, error) {
	t.Helper()
	return raiseThrough(t, r.f.Dir, r.project, path, content)
}

func raiseThrough(t *testing.T, dir, project, path, content string) (string, string, error) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var errOut string
	out, err := stdout(t, func() error {
		var err error
		errOut, err = stderr(t, func() error {
			return storyNew(context.Background(), dir, project, "bob", path, "")
		})
		return err
	})
	return out, errOut, err
}

func filesHolding(t *testing.T, root, text string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "runtime" || d.Name() == ".git") {
			return fs.SkipDir
		}
		if d.Type().IsRegular() {
			if data, _ := os.ReadFile(p); strings.Contains(string(data), text) {
				found = append(found, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

const removedStory = "+++\ntitle = \"Only in the ledger\"\ncategory = \"feature\"\ntags = [\"stories\"]\n+++\n" + fullBody + "\n"

func TestAC1RaiseRemovesTheFileWhenKeepFilesIsFalse(t *testing.T) {
	r := newStoryRepo(t, keepFiles(false))
	path := filepath.Join(r.repo, ".satelle", "stories", "only.md")
	out, errOut, err := raiseFromFile(t, r, path, removedStory)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	if out != id+"\n" || !strings.HasPrefix(id, "sto_") {
		t.Fatalf("stdout is not the id alone: %q", out)
	}
	if !strings.Contains(errOut, "removed .satelle/stories/only.md") || !strings.Contains(errOut, "satelle story export "+id) {
		t.Fatalf("the command does not name the export: %q", errOut)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the raised file is still in the working tree: %v", err)
	}
	if found := filesHolding(t, r.repo, id); len(found) != 0 {
		t.Fatalf("the id was written into %v", found)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	st, err := factory.ParseStory([]byte(removedStory))
	if err != nil {
		t.Fatal(err)
	}
	it := s.Items[id]
	if it == nil || !reflect.DeepEqual(it.Fields, st.Fields()) || it.SourceDigest != st.Digest() || it.Source != ".satelle/stories/only.md" ||
		it.Category != "feature" || !reflect.DeepEqual(it.Tags, []string{"stories"}) {
		t.Fatalf("the ledger does not hold the story whole: %+v", it)
	}
}

func TestAC1RaiseBeforeTheFirstApplyReadsTheWorkingTree(t *testing.T) {
	repo := testutil.TempDir(t)
	project := filepath.Join(repo, ".satelle")
	runtime := filepath.Join(project, "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "satelle.toml"), []byte("name = \"app\"\n[members.self]\n[stories]\nkeep_files = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	r := &archiveRepo{t: t, f: f, repo: repo, project: project}
	path := filepath.Join(project, "stories", "early.md")
	out, errOut, err := raiseFromFile(t, r, path, removedStory)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(errOut, "satelle story export "+id) {
		t.Fatalf("before the first apply the file stayed: %v %q", err, errOut)
	}
}

func TestAC1AFileOutsideTheCheckoutIsKeptWithoutItsID(t *testing.T) {
	r := newStoryRepo(t, keepFiles(false))
	path := filepath.Join(t.TempDir(), "outside.md")
	out, errOut, err := raiseFromFile(t, r, path, removedStory)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != removedStory {
		t.Fatalf("the file outside the checkout changed: %v\n%s", err, data)
	}
	if !strings.Contains(errOut, "satelle story export "+id) {
		t.Fatalf("stderr: %q", errOut)
	}
}

func TestAC1AC3AJoinedReplicaRaisesUnderThePolicyTheHubApplied(t *testing.T) {
	for name, keep := range map[string]bool{"now false": false, "now true": true} {
		t.Run(name, func(t *testing.T) {
			r := newStoryRepo(t, keepFiles(!keep))
			srv := httptest.NewServer(hub.NewHandler(r.f))
			t.Cleanup(srv.Close)
			token, err := hub.AddToken(r.f, "bob", "bob")
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "runtime")
			if err := replica.Join(t.Context(), dir, srv.URL, token); err != nil {
				t.Fatal(err)
			}
			applyStoryPolicy(t, r.f, keepFiles(keep), strings.Repeat("d4", 20))
			cached, err := replica.Snapshot(dir)
			if err != nil {
				t.Fatal(err)
			}
			if cached.KeepStoryFiles() == keep {
				t.Fatal("fixture: the replica already holds the hub's new policy")
			}
			path := filepath.Join(r.repo, ".satelle", "stories", "joined.md")
			out, _, err := raiseThrough(t, dir, r.project, path, removedStory)
			if err != nil {
				t.Fatal(err)
			}
			id := strings.TrimSpace(out)
			data, readErr := os.ReadFile(path)
			switch {
			case keep && (readErr != nil || !strings.HasPrefix(string(data), "+++\nid = \""+id+"\"\n")):
				t.Fatalf("AC3: keep_files = true on the hub, but the file lost its id: %v\n%s", readErr, data)
			case !keep && !errors.Is(readErr, fs.ErrNotExist):
				t.Fatalf("AC1: keep_files = false on the hub, but the file stayed: %v\n%s", readErr, data)
			}
		})
	}
}

func TestAC3KeepFilesAbsentOrTrueWritesTheIDBack(t *testing.T) {
	for name, stories := range map[string]*kernel.StorySettings{"absent": nil, "table without key": {}, "true": keepFiles(true)} {
		t.Run(name, func(t *testing.T) {
			r := newStoryRepo(t, stories)
			path := filepath.Join(r.repo, ".satelle", "stories", "kept.md")
			out, errOut, err := raiseFromFile(t, r, path, removedStory)
			if err != nil {
				t.Fatal(err)
			}
			id := strings.TrimSpace(out)
			data, err := os.ReadFile(path)
			if err != nil || !strings.HasPrefix(string(data), "+++\nid = \""+id+"\"\n") {
				t.Fatalf("the id was not written back: %v\n%s", err, data)
			}
			if strings.Contains(errOut, "removed") {
				t.Fatalf("stderr: %q", errOut)
			}
			r.cancel(id)
			s, err := r.f.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			if !s.KeepStoryFiles() {
				t.Fatal("the applied policy drops story files")
			}
		})
	}
}

func TestAC4ExportOfARemovedStoryKeepsItsDigestAndIsNotRaisedAgain(t *testing.T) {
	r := newStoryRepo(t, keepFiles(false))
	out, _, err := raiseFromFile(t, r, filepath.Join(r.repo, ".satelle", "stories", "gone.md"), removedStory)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(out)
	dest := filepath.Join(r.repo, ".satelle", "stories", "back.md")
	g := globals{dir: r.f.Dir}
	if _, err := stdout(t, func() error { return storyExport([]string{id, "--out", dest}, g) }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	back, err := factory.ParseStory(data)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if back.ID != id || back.Digest() != s.Items[id].SourceDigest {
		t.Fatalf("the export is not the story as raised: id %q digest %s, recorded %s", back.ID, back.Digest(), s.Items[id].SourceDigest)
	}
	_, err = stdout(t, func() error { return storyNew(context.Background(), r.f.Dir, r.project, "bob", dest, "") })
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "already raised") {
		t.Fatalf("the export was raised again: %v", err)
	}
	if after, _ := os.ReadFile(dest); string(after) != string(data) {
		t.Fatal("the refused export was changed")
	}
}

func TestAC5ArchiveRaisedRemovesTheFilesOfOpenStoriesToo(t *testing.T) {
	r := newStoryRepo(t, keepFiles(false))
	open := r.raise(".satelle/stories/open.md", "title = \"Open\"\n", "## Description\nAs a, I want o, so that p.", true)
	r.write(".satelle/stories/unraised.md", "+++\ntitle = \"Not raised\"\n+++\n")
	g := globals{dir: r.f.Dir}
	if _, err := stdout(t, func() error { return storyArchive(nil, g) }); err != nil || !r.exists(".satelle/stories/open.md") {
		t.Fatalf("archive without --raised removed an open story's file: %v", err)
	}
	out, err := stdout(t, func() error { return storyArchive([]string{"--raised"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	if r.exists(".satelle/stories/open.md") || !r.exists(".satelle/stories/unraised.md") || !strings.Contains(out, open+" ") {
		t.Fatalf("--raised:\n%s", out)
	}
}

func TestAC6HelpAndRunStateWhereAStoryLives(t *testing.T) {
	topic, _ := help.Lookup("stories")
	run, err := os.ReadFile(filepath.Join("..", "..", "docs", "RUN.md"))
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"help stories": topic.Body, "docs/RUN.md": string(run)} {
		for _, want := range []string{"[stories]", "keep_files = false", "keep_files", "satelle story export ID", "satelle story archive --raised",
			"before it is raised", "after it is raised"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	commands, _ := help.Lookup("commands")
	if !strings.Contains(commands.Body, "satelle story archive [--dry-run] [--raised] [ID...]") {
		t.Error("help commands lacks story archive --raised")
	}
}
