package migrate

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/v1x"
)

type v1Step struct {
	kind    string
	actor   string
	payload string
}

func writeV1Item(t *testing.T, ledger, id string, steps ...v1Step) {
	t.Helper()
	at := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	it := v1x.Item{Summary: v1x.Summary{ID: id}}
	for i, s := range steps {
		it.Events = append(it.Events, v1x.Event{ID: id + "-e" + string(rune('a'+i)), Kind: s.kind, Actor: s.actor, At: at.Add(time.Duration(i) * time.Hour), Payload: json.RawMessage(s.payload)})
	}
	if err := it.Seal(); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for _, e := range it.Events {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	writeFile(t, filepath.Join(ledger, id+".jsonl"), b.String())
}

func (f *fixture) v1Ledger() string {
	f.t.Helper()
	ledger := filepath.Join(f.home, ".satelle", "acme-factory-1234", "ledger")
	if err := os.Remove(filepath.Join(ledger, "sto_1.jsonl")); err != nil {
		f.t.Fatal(err)
	}
	writeV1Item(f.t, ledger, "sto_open1",
		v1Step{"item.created", "ada", `{"kind":"story","title":"Serve a health page","body":"As an operator, I want a health page.","criteria":["Given the app, when GET /health, then 200"],"status":"backlog","category":"bug","tags":["area:web"],"workflow":"delivery","repo":"app"}`},
		v1Step{"item.transitioned", "claude", `{"from":"backlog","to":"code"}`},
		v1Step{"attachment.added", "grace", `{"name":"review.md"}`})
	writeV1Item(f.t, ledger, "sto_self2",
		v1Step{"item.created", "ada", `{"kind":"story","title":"Tidy the factory","status":"backlog","workflow":"default"}`})
	writeV1Item(f.t, ledger, "sto_done3",
		v1Step{"item.created", "ada", `{"kind":"story","title":"Landed long ago","status":"backlog","workflow":"delivery"}`},
		v1Step{"item.transitioned", "claude", `{"from":"backlog","to":"done"}`})
	writeV1Item(f.t, ledger, "sto_shipped4",
		v1Step{"item.created", "ada", `{"kind":"story","title":"Shipped by its workflow","status":"backlog","workflow":"default"}`},
		v1Step{"item.transitioned", "claude", `{"from":"backlog","to":"shipped"}`})
	writeV1Item(f.t, ledger, "epc_5",
		v1Step{"item.created", "ada", `{"kind":"epic","title":"An epic","status":"backlog"}`})
	writeFile(f.t, filepath.Join(f.control, ".satelle", "workflows", "default.toml"), "name = \"default\"\n\n[states.backlog]\nstart = true\n\n[states.shipped]\nterminal = true\n")
	return ledger
}

func (f *fixture) repoTool() Repo {
	return Repo{Root: f.control, Live: f.host.StateDir, DataDir: f.host.DataDir}
}

func TestRepoPlanListsOpenStoriesAndNoProcessFileAC1(t *testing.T) {
	f := newFixture(t)
	ledger := f.v1Ledger()
	before := tree(t, f.control, f.app, f.home)
	p, err := f.repoTool().Plan()
	if err != nil {
		t.Fatal(err)
	}
	if d := diff(before, tree(t, f.control, f.app, f.home)); len(d) != 0 {
		t.Fatalf("AC1: the plan changed files: %v", d)
	}
	if p.Ledger != ledger || p.Closed != 2 || len(p.Stories) != 2 {
		t.Fatalf("AC1: plan: %+v", p)
	}
	open1, self2 := p.Stories[0], p.Stories[1]
	if open1.ID != "sto_open1" || open1.Status != "code" || open1.Member != "app" || open1.Title != "Serve a health page" || open1.Category != "fix" ||
		!slices.Equal(open1.Tags, []string{"v1:sto_open1", "area:web"}) || len(open1.Criteria) != 1 {
		t.Errorf("AC1: %+v", open1)
	}
	if h := open1.History; h.Events != 3 || h.RaisedBy != "ada" || h.Attachments != 1 || !slices.Equal(h.Statuses, []string{"backlog", "code"}) {
		t.Errorf("AC1: history %+v", h)
	}
	if self2.ID != "sto_self2" || self2.Member != "self" || self2.Status != "backlog" {
		t.Errorf("AC1: %+v", self2)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC1: the plan", out.String(),
		"sto_open1   code   member app   Serve a health page",
		"sto_self2   backlog   member self   Tidy the factory",
		"2 finished 1.x stories",
		"It writes and removes no process file")
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"write", "remove", "edit", "member_repositories", "accepted_loss", "refused_loss", "removed_without_counterpart"} {
		if _, ok := keys[gone]; ok {
			t.Errorf("AC1: the plan carries %q: %s", gone, data)
		}
	}
	for _, process := range []string{".satelle/workflows", ".satelle/skills", ".satelle/gates.toml", ".satelle/satelle.toml", ".claude/settings.json"} {
		if strings.Contains(string(data), process) || strings.Contains(out.String(), process) {
			t.Errorf("AC1: the plan names the process file %s:\n%s\n%s", process, out.String(), data)
		}
	}
}

func TestRepoReadsTheLedgerFromTheArchiveTheHostRecordNamesAC4(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	hp, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if _, err := f.host.Apply(hp, &log); err != nil {
		t.Fatalf("migrate host: %v\n%s", err, log.String())
	}
	if _, err := os.Stat(f.host.StateDir); !os.IsNotExist(err) {
		t.Fatalf("AC4: the 1.x state directory was not archived: %v", err)
	}
	p, err := f.repoTool().Plan()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(hp.StateTo, "acme-factory-1234", "ledger")
	if p.Ledger != want || !strings.Contains(p.Source, RecordPath(hp.Archive)) || !strings.Contains(p.Source, hp.StateTo) {
		t.Fatalf("AC4: ledger %s from %s, want %s named by %s", p.Ledger, p.Source, want, RecordPath(hp.Archive))
	}
	if len(p.Stories) != 2 || p.Stories[0].ID != "sto_open1" {
		t.Fatalf("AC4: stories %+v", p.Stories)
	}
}

func TestRepoRefusesACheckoutNoV1LedgerNamesAC4(t *testing.T) {
	f := newFixture(t)
	_, err := Repo{Root: f.app, Live: f.host.StateDir, DataDir: f.host.DataDir}.Plan()
	var refusal *Refusal
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), "no Satelle 1.x ledger names "+f.app) {
		t.Fatalf("AC4: %v", err)
	}
}

func TestRepoDraftsCarryTheStoryAndItsHistoryAC5(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	p, err := f.repoTool().Plan()
	if err != nil {
		t.Fatal(err)
	}
	dir := DraftDir(f.control)
	written, err := p.WriteDrafts(dir)
	if err != nil || len(written) != 2 {
		t.Fatalf("AC5: %v %v", written, err)
	}
	if !strings.HasPrefix(dir, filepath.Join(f.control, ".satelle", "runtime")+string(filepath.Separator)) {
		t.Fatalf("AC5: drafts outside .satelle/runtime: %s", dir)
	}
	data, err := os.ReadFile(filepath.Join(dir, "sto_open1.md"))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, "AC5: the draft", string(data), "title = \"Serve a health page\"", "member = \"app\"", "category = \"fix\"", "\"v1:sto_open1\"",
		"## Acceptance criteria\n1. Given the app, when GET /health, then 200", "1.x story sto_open1, status code: 3 1.x events, raised 2026-03-01 by ada")
}

func TestRepoRecordVerifiesTheV1ChainAC2(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	p, err := f.repoTool().Plan()
	if err != nil {
		t.Fatal(err)
	}
	data, verified, err := p.Stories[0].Record()
	if err != nil || !verified {
		t.Fatalf("AC2: %v verified=%v", err, verified)
	}
	h, err := v1x.ReadHistory(data)
	if err != nil || h.V1ID != "sto_open1" || len(h.Events) != 3 || !h.Verified || h.Summary.Category != "bug" {
		t.Fatalf("AC2: %+v %v", h, err)
	}
}
