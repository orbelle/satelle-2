package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/help"
	"github.com/orbelle/satelle/v2/internal/v1x"
	"github.com/orbelle/satelle/v2/migrate"
)

func v1LedgerItem(t *testing.T, id, title, status string) v1x.Item {
	t.Helper()
	at := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	created := fmt.Sprintf(`{"kind":"story","title":%q,"body":"As an owner, I want %s carried.","criteria":["Given %s, when carried, then it waits unconfirmed."],"status":"backlog","category":"feature","workflow":"delivery"}`, title, id, id)
	it := v1x.Item{Summary: v1x.Summary{ID: id}, Events: []v1x.Event{
		{ID: id + "-1", Kind: "item.created", Actor: "ada", At: at, Payload: json.RawMessage(created)},
		{ID: id + "-2", Kind: "item.transitioned", Actor: "claude", At: at.Add(time.Hour), Payload: json.RawMessage(fmt.Sprintf(`{"from":"backlog","to":%q}`, status))},
	}}
	if err := it.Seal(); err != nil {
		t.Fatal(err)
	}
	return it
}

func v1StateFor(t *testing.T, checkout string, items ...v1x.Item) string {
	t.Helper()
	state := t.TempDir()
	t.Setenv("SATELLE_HOME", state)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("SATELLE_ITEM", "")
	project := filepath.Join(state, "factory-0a1b2c3d")
	if err := os.MkdirAll(filepath.Join(project, "ledger"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "repo.path"), []byte(checkout+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		var b strings.Builder
		for _, e := range it.Events {
			line, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(line)
			b.WriteByte('\n')
		}
		if err := os.WriteFile(filepath.Join(project, "ledger", it.Summary.ID+".jsonl"), []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func processTree(t *testing.T, project string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(project, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "runtime" && filepath.Dir(p) == project {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[p] = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigrateRepoRaisesOpenV1StoriesUnconfirmedAC2(t *testing.T) {
	r := newArchiveRepo(t)
	v1StateFor(t, r.repo, v1LedgerItem(t, "sto_a1", "Carry me", "code"), v1LedgerItem(t, "sto_b2", "Already landed", "done"))
	before := processTree(t, r.project)
	out, err := stdout(t, func() error { return migrateRepo(false, false, "", r.repo, globals{actor: "bob"}) })
	if err != nil {
		t.Fatalf("AC2: %v\n%s", err, out)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	id := s.ImportedAs("sto_a1")
	if id == "" || s.ImportedAs("sto_b2") != "" {
		t.Fatalf("AC2: carried %q, finished carried %q:\n%s", id, s.ImportedAs("sto_b2"), out)
	}
	it := s.Items[id]
	if !it.AwaitsConfirmation() || it.Station != "" || it.Unconfirmed.RaisedBy != "bob" {
		t.Errorf("AC2: %s is not unconfirmed in the inbox: station %q unconfirmed %+v", id, it.Station, it.Unconfirmed)
	}
	if it.Fields[factory.FieldV1ID] != "sto_a1" || it.Fields[factory.FieldV1Status] != "code" || it.Fields["origin"] != factory.OriginV1 ||
		!strings.Contains(it.Fields[factory.FieldV1History], "2 1.x events, raised 2026-04-01 by ada") ||
		!strings.Contains(it.Fields[factory.FieldV1History], "statuses backlog > code") || !slices.Contains(it.Tags, "v1:sto_a1") {
		t.Errorf("AC2: %s fields %v tags %v", id, it.Fields, it.Tags)
	}
	imports := s.IndexByOperation(factory.OpStoryImport)
	if len(imports) != 1 {
		t.Fatalf("AC2: story.import events: %d", len(imports))
	}
	for _, e := range s.ItemEvents(id) {
		if e.Operation != factory.OpStoryImport {
			continue
		}
		var ev struct {
			Unconfirmed bool   `json:"unconfirmed"`
			State       string `json:"state"`
			History     string `json:"history"`
		}
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil || !ev.Unconfirmed || ev.State != factory.InboxUnconfirmed {
			t.Errorf("AC2: evidence %s", e.Evidence)
		}
		data, err := r.f.Blob(ev.History)
		if err != nil {
			t.Fatalf("AC2: history blob: %v", err)
		}
		if h, err := v1x.ReadHistory(data); err != nil || !h.Verified || len(h.Events) != 2 {
			t.Errorf("AC2: history %+v %v", h, err)
		}
	}
	for _, want := range []string{"sto_a1   code   member self   Carry me", "raised 1.x story sto_a1 (status code) as " + id + ", unconfirmed in the inbox",
		"raised 1, 0 already carried, 0 not carried"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC2: output lacks %q:\n%s", want, out)
		}
	}
	after := processTree(t, r.project)
	if len(before) == 0 || !mapsEqual(before, after) {
		t.Errorf("AC2: .satelle outside machine state changed:\nbefore %v\nafter  %v", before, after)
	}
	confirmed, err := r.f.ConfirmStory("bob", id)
	if err != nil || confirmed.Item.Station != "backlog" || len(confirmed.Item.Criteria) != 1 {
		t.Fatalf("AC2: confirming %s: %v %+v", id, err, confirmed.Item)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestMigrateRepoRaisesACarriedStoryOnceAC3(t *testing.T) {
	r := newArchiveRepo(t)
	v1StateFor(t, r.repo, v1LedgerItem(t, "sto_a1", "Carry me", "code"))
	g := globals{actor: "bob"}
	if out, err := stdout(t, func() error { return migrateRepo(false, false, "", r.repo, g) }); err != nil {
		t.Fatalf("AC3: %v\n%s", err, out)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	id := s.ImportedAs("sto_a1")
	before := r.ledgerBytes()
	out, err := stdout(t, func() error { return migrateRepo(false, false, "", r.repo, g) })
	if err != nil {
		t.Fatalf("AC3: %v\n%s", err, out)
	}
	for _, want := range []string{"1.x story sto_a1 was already carried as " + id + "; not raised again", "raised 0, 1 already carried"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC3: output lacks %q:\n%s", want, out)
		}
	}
	if r.ledgerBytes() != before {
		t.Fatal("AC3: the second run recorded")
	}
	if s, _ := r.f.Snapshot(); len(s.IndexByOperation(factory.OpStoryImport)) != 1 {
		t.Fatal("AC3: the story was raised twice")
	}
}

func TestMigrateRepoWithoutAPolicyWritesDraftsUnderRuntimeAC5(t *testing.T) {
	checkout := t.TempDir()
	if err := os.MkdirAll(filepath.Join(checkout, ".satelle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".satelle", "satelle.toml"), []byte("[workflows]\ndefault = \"delivery\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v1StateFor(t, checkout, v1LedgerItem(t, "sto_a1", "Carry me", "code"))
	before := processTree(t, filepath.Join(checkout, ".satelle"))
	out, err := stdout(t, func() error { return migrateRepo(false, false, "", checkout, globals{}) })
	if err != nil {
		t.Fatalf("AC5: %v\n%s", err, out)
	}
	drafts := filepath.Join(checkout, ".satelle", "runtime", "migrate", "1x-stories")
	data, err := os.ReadFile(filepath.Join(drafts, "sto_a1.md"))
	if err != nil {
		t.Fatalf("AC5: no draft: %v\n%s", err, out)
	}
	if !strings.Contains(string(data), "title = \"Carry me\"") || !strings.Contains(string(data), "1.x story sto_a1, status code") {
		t.Errorf("AC5: draft:\n%s", data)
	}
	for _, want := range []string{"No Satelle 2 policy is applied here", "wrote 1 story drafts to " + drafts,
		"The factory's process must be ported to Satelle 2 and applied (satelle policy apply) before the drafts are raised"} {
		if !strings.Contains(out, want) {
			t.Errorf("AC5: output lacks %q:\n%s", want, out)
		}
	}
	if !mapsEqual(before, processTree(t, filepath.Join(checkout, ".satelle"))) {
		t.Error("AC5: a process file changed")
	}
}

func TestMigrateRepoHasNoAcceptLossPackRemovalsOrPullRequestAC6(t *testing.T) {
	t.Setenv("SATELLE_ITEM", "")
	if err := migrateCommand([]string{"repo", "--accept-loss", "skills"}, globals{}); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Errorf("AC6: --accept-loss is still accepted: %v", err)
	}
	if strings.Contains(migrateUsage, "accept-loss") {
		t.Errorf("AC6: usage names --accept-loss: %s", migrateUsage)
	}
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, filepath.Join("..", "..", "migrate"), func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for name, file := range pkg.Files {
			for _, imp := range file.Imports {
				if strings.Trim(imp.Path.Value, `"`) == "github.com/orbelle/satelle/v2/policy" {
					t.Errorf("AC6: %s imports the embedded packs", name)
				}
			}
		}
	}
	full, err := parser.ParseDir(fset, filepath.Join("..", "..", "migrate"), func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	gone := []string{"ParseLossKinds", "OwnProcess", "Apply", "branchAndPR", "openPR", "substrate", "removals", "hookChanges", "packFile", "settingsTOML", "deliveryWorkflow"}
	for _, pkg := range full {
		for name, file := range pkg.Files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !slices.Contains(gone, fn.Name.Name) {
					continue
				}
				if fn.Name.Name == "Apply" && fn.Recv != nil && receiver(fn) == "Host" {
					continue
				}
				t.Errorf("AC6: %s still declares %s", name, fn.Name.Name)
			}
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, call := range []string{`"pr", "create"`, `"repos", "pr"`, `"worktree", "add"`, `"rm", "-r"`} {
				if strings.Contains(string(data), call) {
					t.Errorf("AC6: %s still runs %s", name, call)
				}
			}
		}
	}
	for _, topic := range []string{"commands", "start"} {
		h, ok := help.Lookup(topic)
		if !ok {
			t.Fatalf("no help topic %s", topic)
		}
		if strings.Contains(h.Body, "accept-loss") || strings.Contains(h.Body, "Removed with no Satelle 2 counterpart") {
			t.Errorf("AC6: help %s still describes the loss refusal", topic)
		}
	}
	if h, _ := help.Lookup("start"); !strings.Contains(h.Body, "The process is ported by an agent") {
		t.Error("AC6: help start does not say the process is ported by an agent")
	}
	if h, _ := help.Lookup("commands"); !strings.Contains(h.Body, "an agent ports the") {
		t.Error("AC6: help commands does not say an agent ports the process")
	}
	if !strings.Contains(migrate.PortedByAgent, "an agent ports the factory's process") {
		t.Errorf("AC6: %s", migrate.PortedByAgent)
	}
}

func receiver(fn *ast.FuncDecl) string {
	switch t := fn.Recv.List[0].Type.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			return id.Name
		}
	}
	return ""
}

func TestMigrateRepoRefusesAnAgentSessionOnAnAppliedFactoryAndWritesNoDraftsAC2AC5(t *testing.T) {
	r := newArchiveRepo(t)
	v1StateFor(t, r.repo, v1LedgerItem(t, "sto_a1", "Carry me", "code"))
	t.Setenv("CLAUDECODE", "1")
	before := r.ledgerBytes()
	out, err := stdout(t, func() error { return migrateRepo(false, false, "", r.repo, globals{}) })
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "agent session") {
		t.Fatalf("AC2: an agent session without a lease was not refused: %v\n%s", err, out)
	}
	if strings.Contains(out, "No Satelle 2 policy") {
		t.Errorf("AC5: an applied factory was reported as having no policy:\n%s", out)
	}
	if _, err := os.Stat(migrate.DraftDir(r.repo)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("AC5: drafts were written for an applied factory: %v", err)
	}
	if r.ledgerBytes() != before {
		t.Error("AC2: the refused run recorded")
	}
}

func TestMigrateRepoReturnsALedgerThatDoesNotOpenAndWritesNoDraftsAC2AC5(t *testing.T) {
	checkout := t.TempDir()
	runtime := filepath.Join(checkout, ".satelle", "runtime")
	if err := os.MkdirAll(filepath.Join(runtime, "replica"), 0o700); err != nil {
		t.Fatal(err)
	}
	v1StateFor(t, checkout, v1LedgerItem(t, "sto_a1", "Carry me", "code"))
	for _, plan := range []bool{true, false} {
		out, err := stdout(t, func() error { return migrateRepo(plan, false, "", checkout, globals{}) })
		if err == nil || !strings.Contains(err.Error(), "replica without pinned hub.local.toml") {
			t.Fatalf("AC2: plan=%v: the ledger's open error was not returned: %v\n%s", plan, err, out)
		}
		if strings.Contains(out, "No Satelle 2 policy") {
			t.Errorf("AC5: plan=%v: a ledger that does not open was reported as no policy:\n%s", plan, out)
		}
	}
	if _, err := os.Stat(migrate.DraftDir(checkout)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("AC5: drafts were written for a ledger that does not open: %v", err)
	}
}

func TestMigrateRepoWithAnEmptyRuntimeWritesDraftsAndOpensNoLedgerAC5(t *testing.T) {
	checkout := t.TempDir()
	runtime := filepath.Join(checkout, ".satelle", "runtime")
	if err := os.MkdirAll(runtime, 0o700); err != nil {
		t.Fatal(err)
	}
	v1StateFor(t, checkout, v1LedgerItem(t, "sto_a1", "Carry me", "code"))
	out, err := stdout(t, func() error { return migrateRepo(false, false, "", checkout, globals{}) })
	if err != nil || !strings.Contains(out, "No Satelle 2 policy is applied here (no ledger at "+runtime+")") {
		t.Fatalf("AC5: %v\n%s", err, out)
	}
	if holdsLedger(runtime) {
		t.Error("AC5: migrate repo created a ledger where none was")
	}
}
