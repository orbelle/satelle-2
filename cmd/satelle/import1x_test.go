package main

import (
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/internal/v1x"
	"github.com/orbelle/satelle/v2/kernel"
)

func v1Item(t *testing.T, id, status string) v1x.Item {
	t.Helper()
	at := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	body := "As an owner, I want " + id + " carried over, so that its history stays."
	note := "review note for " + id
	it := v1x.Item{
		Summary: v1x.Summary{ID: id, Kind: "story", Title: "1.x story " + id, Status: status, Body: "## Description\n" + body,
			Criteria: []string{"Given " + id + ", when imported, then it is kept.", "Given its history, then it is shown."}},
		Events: []v1x.Event{
			{Seq: 1, ID: id + "-e1", Kind: "item.created", Actor: "ada", At: at, Payload: json.RawMessage(`{"title":"1.x story ` + id + `"}`)},
			{Seq: 2, ID: id + "-e2", Kind: "item.updated", Actor: "ada", At: at.Add(time.Minute), Payload: json.RawMessage(`{"status":"` + status + `"}`)},
			{Seq: 3, ID: id + "-e3", Kind: "attachment.added", Actor: "grace", At: at.Add(2 * time.Minute), Payload: json.RawMessage(`{"name":"review.md"}`)},
		},
		Attachments: []v1x.Attachment{{Name: "review.md", SHA256: factory.BlobDigest([]byte(note))[len("sha256:"):], MediaType: "text/markdown", Body: &note}},
	}
	if err := it.Seal(); err != nil {
		t.Fatal(err)
	}
	return it
}

func writeExport(t *testing.T, items ...v1x.Item) string {
	t.Helper()
	var b strings.Builder
	for _, it := range items {
		line, err := it.JSONLine()
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	path := filepath.Join(t.TempDir(), "export.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func importRepo(t *testing.T) *archiveRepo {
	t.Helper()
	t.Setenv("SATELLE_ITEM", "")
	return newArchiveRepo(t)
}

func sealedSize(t *testing.T, f *factory.Factory) int {
	t.Helper()
	_, state, err := f.LedgerStore().LoadHead()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return len(b)
}

func TestImport1xDryRunRecordsNothingAC1(t *testing.T) {
	r := importRepo(t)
	file := writeExport(t, v1Item(t, "PRJ-1", "done"), v1Item(t, "PRJ-2", "cancelled"), v1Item(t, "PRJ-3", "in_progress"))
	before := r.ledgerBytes()
	out, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "self", "--dry-run"}, globals{dir: r.f.Dir, actor: "bob"})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`would import PRJ-1 ("1.x story PRJ-1"): 1.x status done, recorded done`,
		`would import PRJ-2 ("1.x story PRJ-2"): 1.x status cancelled, recorded cancelled`,
		`would import PRJ-3 ("1.x story PRJ-3"): 1.x status in_progress, recorded parked at delivery/backlog`,
		"dry run: 3 would be imported, 0 already imported, 0 refused, 0 skipped; nothing was recorded",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("AC1: the dry run lacks %q:\n%s", want, out)
		}
	}
	if r.ledgerBytes() != before {
		t.Fatal("AC1: the dry run recorded")
	}
}

func TestImport1xRecordsOncePerItemAndAgainNothingAC2AC7(t *testing.T) {
	r := importRepo(t)
	file := writeExport(t, v1Item(t, "PRJ-1", "done"), v1Item(t, "PRJ-2", "in_progress"))
	g := globals{dir: r.f.Dir, actor: "bob"}
	out, err := stdout(t, func() error { return storyImport1x([]string{file, "--member", "self"}, g) })
	if err != nil || !strings.Contains(out, "imported 2, 0 already imported, 0 refused, 0 skipped") {
		t.Fatalf("AC2: %v\n%s", err, out)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	imports := s.IndexByOperation(factory.OpStoryImport)
	if len(imports) != 2 {
		t.Fatalf("AC2: one story.import per item, got %d", len(imports))
	}
	for _, row := range imports {
		it := s.Items[row.Item]
		if it.Kind != factory.StoryKind || it.Member != "self" || it.Fields["origin"] != factory.OriginV1 || len(it.Criteria) != 2 || it.Fields["body"] == "" {
			t.Errorf("AC2: %s: %+v", row.Item, it)
		}
	}
	before := r.ledgerBytes()
	again, err := stdout(t, func() error { return storyImport1x([]string{file, "--member", "self"}, g) })
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PRJ-1 already imported as " + s.ImportedAs("PRJ-1") + "; nothing recorded",
		"PRJ-2 already imported as " + s.ImportedAs("PRJ-2") + "; nothing recorded",
		"nothing to import: 2 already imported, 0 skipped; nothing was recorded"} {
		if !strings.Contains(again, want) {
			t.Errorf("AC7: the second run lacks %q:\n%s", want, again)
		}
	}
	if r.ledgerBytes() != before {
		t.Fatal("AC7: the second run recorded")
	}
	if err := r.f.AddPrincipal("bob", "alice", kernel.Principal{Person: true, Roles: []string{"operator", factory.IntakeRole}}); err != nil {
		t.Fatal(err)
	}
	other := writeExport(t, v1Item(t, "PRJ-9", "done"))
	if _, err := stdout(t, func() error {
		return storyImport1x([]string{other, "--member", "self"}, globals{dir: r.f.Dir, actor: "alice"})
	}); !errors.Is(err, errRefused) {
		t.Fatalf("AC2: a principal other than the owner imported: %v", err)
	}
}

func TestImport1xForeignIDValidatesAndReopensAC3(t *testing.T) {
	r := importRepo(t)
	file := writeExport(t, v1Item(t, "ENG-1234", "in_progress"), v1Item(t, "sto_0badf00d", "done"))
	if _, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "self"}, globals{dir: r.f.Dir, actor: "bob"})
	}); err != nil {
		t.Fatal(err)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	foreign := s.ImportedAs("ENG-1234")
	if !strings.HasPrefix(foreign, "sto_") || s.Items[foreign].Fields[factory.FieldV1ID] != "ENG-1234" {
		t.Fatalf("AC3: %q", foreign)
	}
	if s.ImportedAs("sto_0badf00d") != "sto_0badf00d" {
		t.Fatal("AC3: a free id of the ledger's shape was not kept")
	}
	if _, err := factory.Open(r.f.Dir); err != nil {
		t.Fatalf("AC3: the store does not reopen: %v", err)
	}
	t.Chdir(r.repo)
	out, err := stdout(t, func() error { return validateCommand(nil) })
	if err != nil || !strings.Contains(out, "valid:") {
		t.Fatalf("AC3: satelle validate: %v\n%s", err, out)
	}
}

func TestImport1xRefusesABrokenChainUnlessAllowedAC5(t *testing.T) {
	r := importRepo(t)
	broken := v1Item(t, "PRJ-BAD", "done")
	broken.Events[1].Payload = json.RawMessage(`{"status":"edited after the fact"}`)
	badNote := v1Item(t, "PRJ-NOTE", "done")
	forged := "not what was hashed"
	badNote.Attachments[0].Body = &forged
	file := writeExport(t, v1Item(t, "PRJ-OK", "done"), broken, badNote)
	g := globals{dir: r.f.Dir, actor: "bob"}
	out, err := stdout(t, func() error { return storyImport1x([]string{file, "--member", "self"}, g) })
	if !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "2 1.x items refused because their chain does not verify") ||
		!strings.Contains(err.Error(), "PRJ-BAD: ") || !strings.Contains(err.Error(), "PRJ-NOTE: ") {
		t.Fatalf("AC5: the broken items are not refused and listed: %v\n%s", err, out)
	}
	s, _ := r.f.Snapshot()
	if s.ImportedAs("PRJ-OK") == "" || s.ImportedAs("PRJ-BAD") != "" || s.ImportedAs("PRJ-NOTE") != "" {
		t.Fatalf("AC5: imported %q %q %q", s.ImportedAs("PRJ-OK"), s.ImportedAs("PRJ-BAD"), s.ImportedAs("PRJ-NOTE"))
	}
	out, err = stdout(t, func() error { return storyImport1x([]string{file, "--member", "self", "--allow-unverified"}, g) })
	if err != nil || !strings.Contains(out, "recorded done (unverified)") {
		t.Fatalf("AC5: --allow-unverified: %v\n%s", err, out)
	}
	s, _ = r.f.Snapshot()
	for _, v1 := range []string{"PRJ-BAD", "PRJ-NOTE"} {
		id := s.ImportedAs(v1)
		events := s.ItemEvents(id)
		if id == "" || len(events) == 0 || !strings.Contains(events[0].Evidence, `"unverified":true`) {
			t.Fatalf("AC5: %s is not recorded marked unverified", v1)
		}
	}
	if events := s.ItemEvents(s.ImportedAs("PRJ-OK")); strings.Contains(events[0].Evidence, "unverified") {
		t.Fatal("AC5: a verified item is marked unverified")
	}
}

func TestImport1xRefusesBeforeRecordingAC8(t *testing.T) {
	file := writeExport(t, v1Item(t, "PRJ-1", "done"))
	r := importRepo(t)
	before := r.ledgerBytes()
	if _, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "nowhere"}, globals{dir: r.f.Dir, actor: "bob"})
	}); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), `member "nowhere" is not declared`) {
		t.Fatalf("AC8: an undeclared member: %v", err)
	}
	if r.ledgerBytes() != before {
		t.Fatal("AC8: an undeclared member recorded")
	}
	runtime := filepath.Join(t.TempDir(), "runtime")
	f, err := factory.InitOwned(runtime, "app", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	seq := func() uint64 {
		s, err := f.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		return s.Sequence
	}
	at := seq()
	if _, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "self"}, globals{dir: runtime, actor: "bob"})
	}); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "no policy is applied") {
		t.Fatalf("AC8: no applied policy: %v", err)
	}
	if seq() != at {
		t.Fatal("AC8: an import without a policy recorded")
	}
}

func TestImport1xOf700ItemsStaysSeedableAC9(t *testing.T) {
	r := importRepo(t)
	statuses := []string{"done", "done", "cancelled", "in_progress", "backlog"}
	items := make([]v1x.Item, 700)
	for i := range items {
		items[i] = v1Item(t, "PRJ-"+strconv.Itoa(i+1), statuses[i%len(statuses)])
	}
	file := writeExport(t, items...)
	before := sealedSize(t, r.f)
	began := time.Now()
	out, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "self"}, globals{dir: r.f.Dir, actor: "bob"})
	})
	if err != nil || !strings.Contains(out, "imported 700, 0 already imported, 0 refused, 0 skipped") {
		t.Fatalf("AC9: %v\n%.2000s", err, out)
	}
	after := sealedSize(t, r.f)
	t.Logf("AC9: state.json grew from %d to %d bytes (%d bytes, %d per item) for 700 items in %s; the seed limit is %d",
		before, after, after-before, (after-before)/700, time.Since(began).Round(time.Millisecond), hub.MaxState)
	if after >= hub.MaxState {
		t.Fatalf("AC9: state.json is %d bytes, not under maxState %d", after, hub.MaxState)
	}
	s, err := r.f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	parked := 0
	for _, it := range s.Items {
		if it.Hold != nil && it.Hold.Obligation == factory.Parked {
			parked++
		}
	}
	if parked != 280 {
		t.Fatalf("AC9: %d open imports parked, want 280", parked)
	}
	if _, err := hub.CheckSeed(r.f, "bob", false); err != nil {
		t.Fatalf("AC9: the factory can no longer be seeded: %v", err)
	}
}

func TestImport1xReadsOnlyItsFileAC10(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var dialled atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			dialled.Add(1)
			c.Close()
		}
	}()
	url := "http://" + ln.Addr().String()
	for _, name := range []string{"SATELLE_SERVER", "SATELLE_URL", "SATELLE_HUB", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, url)
	}
	r := importRepo(t)
	file := writeExport(t, v1Item(t, "PRJ-1", "done"), v1Item(t, "PRJ-2", "in_progress"))
	if _, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "self"}, globals{dir: r.f.Dir, actor: "bob"})
	}); err != nil {
		t.Fatal(err)
	}
	if n := dialled.Load(); n != 0 {
		t.Fatalf("AC10: the import opened %d connections", n)
	}
	fset := token.NewFileSet()
	for _, src := range []string{"import1x.go", filepath.Join("..", "..", "internal", "v1x", "export.go")} {
		parsed, err := parser.ParseFile(fset, src, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(path, "net") || strings.Contains(path, "/hub") || strings.Contains(path, "/server") {
				t.Errorf("AC10: %s imports %s", src, path)
			}
		}
	}
}

func TestImport1xSurfacesWhyAnOpenItemCannotBePlacedAC4(t *testing.T) {
	r := importRepo(t)
	flow := func(name string) kernel.Flow {
		return kernel.Flow{Name: name, Kind: "story", Prefix: "sto", Version: 1, Start: "backlog", Stations: map[string]kernel.Station{
			"backlog": {Next: "done"}, "done": {Terminal: true}}}
	}
	if _, err := r.f.ApplyPolicy("bob", "", func(kernel.Authority, string) (kernel.Process, string, error) {
		p := kernel.Process{Workflows: map[string]kernel.Flow{"triage": flow("triage"), "other": flow("other")},
			Shapes: map[string]kernel.Shape{"story": storyShape}}
		p.Members = map[string]kernel.Member{"self": {}}
		return p, strings.Repeat("b2", 20), nil
	}); err != nil {
		t.Fatal(err)
	}
	file := writeExport(t, v1Item(t, "PRJ-DONE", "done"), v1Item(t, "PRJ-OPEN", "in_progress"))
	out, err := stdout(t, func() error {
		return storyImport1x([]string{file, "--member", "self"}, globals{dir: r.f.Dir, actor: "bob"})
	})
	switch {
	case !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "1 1.x items refused:\n  PRJ-OPEN: several workflows carry kind \"story\""):
		t.Fatalf("AC4: the placement refusal is not surfaced: %v\n%s", err, out)
	case strings.Contains(err.Error(), "chain") || strings.Contains(err.Error(), "--allow-unverified"):
		t.Fatalf("AC4: a placement refusal is reported as a chain failure: %v", err)
	}
	s, _ := r.f.Snapshot()
	if s.ImportedAs("PRJ-DONE") == "" || s.ImportedAs("PRJ-OPEN") != "" {
		t.Fatalf("AC4: imported %q %q", s.ImportedAs("PRJ-DONE"), s.ImportedAs("PRJ-OPEN"))
	}
}
