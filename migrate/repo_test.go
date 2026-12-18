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

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/v1x"
	"github.com/orbelle/satelle/v2/kernel"
)

type v1Event struct {
	kind    string
	payload map[string]any
}

func sealedLedger(t *testing.T, id string, events ...v1Event) string {
	t.Helper()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	it := v1x.Item{Summary: v1x.Summary{ID: id}}
	for i, e := range events {
		data, err := json.Marshal(e.payload)
		if err != nil {
			t.Fatal(err)
		}
		it.Events = append(it.Events, v1x.Event{ID: id + "-" + string(rune('a'+i)), Kind: e.kind, Actor: "session-1", At: at.Add(time.Duration(i) * time.Hour), Payload: data})
	}
	if err := it.Seal(); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range it.Events {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func (f *fixture) ledgerDir() string {
	return filepath.Join(f.home, ".satelle", "acme-factory-1234", "ledger")
}

func (f *fixture) v1Ledger() {
	f.t.Helper()
	t := f.t
	dir := f.ledgerDir()
	if err := os.Remove(filepath.Join(dir, "sto_1.jsonl")); err != nil {
		t.Fatal(err)
	}
	created := func(title, status, repo string) v1Event {
		return v1Event{"item.created", map[string]any{"kind": "story", "title": title, "status": status, "repo": repo,
			"body": "As an operator, I want " + strings.ToLower(title) + ", so that it is done.", "criteria": []string{"Given the service, when asked, then it answers"},
			"category": "feature", "tags": []string{"surface:api"}}}
	}
	moved := func(from, to string, terminal bool) v1Event {
		return v1Event{"item.transitioned", map[string]any{"from": from, "to": to, "terminal": terminal}}
	}
	files := map[string]string{
		"sto_open1": sealedLedger(t, "sto_open1", created("Add a health endpoint", "backlog", "app"), v1Event{"gate.run", map[string]any{"gate": "test"}}),
		"sto_open2": sealedLedger(t, "sto_open2", created("Tidy the process", "backlog", ""), moved("backlog", "in_progress", false),
			v1Event{"item.updated", map[string]any{"title": "Tidy the factory process"}}),
		"sto_done":      sealedLedger(t, "sto_done", created("Ship it", "backlog", "self"), moved("backlog", "done", true)),
		"sto_cancelled": sealedLedger(t, "sto_cancelled", created("Drop it", "backlog", "self"), moved("backlog", "cancelled", false)),
		"sto_other":     sealedLedger(t, "sto_other", created("Elsewhere", "backlog", "acme/billing")),
		"exe_1":         sealedLedger(t, "exe_1", v1Event{"item.created", map[string]any{"kind": "execution", "title": "A run", "status": "backlog"}}),
	}
	for id, body := range files {
		writeFile(t, filepath.Join(dir, id+".jsonl"), body)
	}
}

func (f *fixture) repoMigrator() Repo {
	return Repo{Root: f.control, StateDir: f.host.StateDir, DataDir: f.host.DataDir}
}

func storyRows(p *RepoPlan) []string {
	var out []string
	for _, s := range p.Stories {
		out = append(out, s.V1ID+" "+s.Status+" "+s.Member+" "+s.Title)
	}
	return out
}

func TestRepoPlanListsOpenStoriesAndNoProcessFileAC1(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	before := tree(t, f.root)
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sto_open1 backlog app Add a health endpoint", "sto_open2 in_progress self Tidy the factory process"}
	if got := storyRows(p); !slices.Equal(got, want) {
		t.Fatalf("AC1: open stories %q, want %q", got, want)
	}
	if p.Closed != 2 || p.Other != 1 || len(p.Skipped) != 1 || p.Skipped[0].V1ID != "sto_other" || !strings.Contains(p.Skipped[0].Why, `"acme/billing" names no member`) {
		t.Fatalf("AC1: closed %d, skipped %+v", p.Closed, p.Skipped)
	}
	if p.Ledger != f.ledgerDir() || p.Archive != "" || p.Applied {
		t.Fatalf("AC1: ledger %s archive %q applied %v", p.Ledger, p.Archive, p.Applied)
	}
	if s := p.Stories[1].Summary; !strings.Contains(s, "status in_progress") || !strings.Contains(s, "backlog to in_progress") || !strings.Contains(s, "hash chain verifies") {
		t.Fatalf("AC1: history summary %q", s)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC1: plan", out.String(), "sto_open1   backlog   member app   Add a health endpoint",
		"sto_open2   in_progress   member self   Tidy the factory process", "closed 1.x stories stay in the 1.x history: 2; 1.x items of other kinds are not carried: 1", "sto_other   Elsewhere: its 1.x repo", PortedByAgent)
	rest := strings.ReplaceAll(out.String(), PortedByAgent, "")
	for _, gone := range []string{"workflows/", "skills/", "satelle.toml", "remove", "pull request", "branch"} {
		if strings.Contains(rest, gone) {
			t.Errorf("AC1: the plan names a process file or change (%q):\n%s", gone, out.String())
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"write", "remove", "edit", "member_repositories", "accepted_loss", "branch"} {
		if _, ok := keys[k]; ok {
			t.Errorf("AC1: the JSON plan carries %q", k)
		}
	}
	if d := diff(before, tree(t, f.root)); len(d) != 0 {
		t.Fatalf("AC1: planning changed files: %v", d)
	}
}

func TestRepoRefusesWithoutALedgerNamingTheCheckoutAC1(t *testing.T) {
	f := newFixture(t)
	r := f.repoMigrator()
	r.Root = f.app
	_, err := r.Plan()
	var refusal *Refusal
	if !errors.As(err, &refusal) || !strings.Contains(err.Error(), "no Satelle 1.x ledger names "+f.app) {
		t.Fatalf("AC1: %v", err)
	}
}

func TestRepoImportsRaiseUnconfirmedWithIDStatusAndHistoryAC2(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	r := f.repoMigrator()
	r.Applied, r.Members = true, []string{"app", "self"}
	p, err := r.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if p.Drafts != "" {
		t.Fatalf("AC2: drafts with a policy applied: %s", p.Drafts)
	}
	blobs := map[string][]byte{}
	ins, err := p.Imports(func(data []byte) (string, error) {
		sum := "sha256:" + strings.Repeat("0", 63) + string(rune('0'+len(blobs)))
		blobs[sum] = data
		return sum, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ins) != 2 {
		t.Fatalf("AC2: imports %+v", ins)
	}
	for i, in := range ins {
		s := p.Stories[i]
		switch {
		case !in.Inbox || in.V1ID != s.V1ID || in.Status != s.Status || in.Member != s.Member || in.Title != s.Title || in.Unverified:
			t.Fatalf("AC2: import %+v for %+v", in, s)
		case !strings.Contains(in.Summary, "Carried from Satelle 1.x story "+s.V1ID+", status "+s.Status):
			t.Fatalf("AC2: summary %q", in.Summary)
		case len(in.Criteria) != 1 || !strings.Contains(in.Body, "As an operator"):
			t.Fatalf("AC2: body %q criteria %q", in.Body, in.Criteria)
		}
		h, err := v1x.ReadHistory(blobs[in.History])
		if err != nil || h.V1ID != s.V1ID || !h.Verified || len(h.Events) != s.Events {
			t.Fatalf("AC2: history of %s: %+v %v", s.V1ID, h, err)
		}
	}
}

func TestRepoNamesTheStoryACarriedStoryBecameAC3(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	r := f.repoMigrator()
	r.Applied, r.Members = true, []string{"app", "self"}
	r.Carried = func(v1id string) string {
		if v1id == "sto_open1" {
			return "sto_4a5b6c7d"
		}
		return ""
	}
	p, err := r.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if p.Stories[0].Carried != "sto_4a5b6c7d" || len(p.Pending()) != 1 || p.Pending()[0].V1ID != "sto_open2" {
		t.Fatalf("AC3: carried %+v pending %+v", p.Stories, p.Pending())
	}
	ins, err := p.Imports(func([]byte) (string, error) { return "sha256:" + strings.Repeat("a", 64), nil })
	if err != nil || len(ins) != 1 || ins[0].V1ID != "sto_open2" {
		t.Fatalf("AC3: a carried story is imported again: %+v %v", ins, err)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC3: plan", out.String(), "sto_open1   backlog   member app   Add a health endpoint   (already carried as sto_4a5b6c7d)")
}

func TestRepoReadsTheLedgerTheHostRecordArchivedAC4(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	hp, err := f.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	if _, err := f.host.Apply(hp, &log); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if _, err := os.Stat(f.host.StateDir); !os.IsNotExist(err) {
		t.Fatalf("the state directory was not archived: %v", err)
	}
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	if p.Archive != hp.Archive || p.Ledger != filepath.Join(hp.StateTo, "acme-factory-1234", "ledger") {
		t.Fatalf("AC4: ledger %s archive %s, want under %s", p.Ledger, p.Archive, hp.StateTo)
	}
	if got := storyRows(p); len(got) != 2 || got[0] != "sto_open1 backlog app Add a health endpoint" {
		t.Fatalf("AC4: stories %q", got)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC4: plan", out.String(), "archived by satelle migrate host in "+hp.Archive)
}

func TestRepoWithoutPolicyWritesDraftsUnderRuntimeAC5(t *testing.T) {
	f := newFixture(t)
	f.v1Ledger()
	status := func() []string {
		var out []string
		for _, line := range strings.Split(runGit(t, f.control, "status", "--porcelain", "--untracked-files=all"), "\n") {
			if line != "" && !strings.HasPrefix(strings.TrimSpace(line[2:]), ".satelle/runtime/") {
				out = append(out, line)
			}
		}
		return out
	}
	before := status()
	p, err := f.repoMigrator().Plan()
	if err != nil {
		t.Fatal(err)
	}
	if p.Drafts != DraftDir(f.control) {
		t.Fatalf("AC5: drafts %q", p.Drafts)
	}
	paths, err := p.WriteDrafts()
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[0] != filepath.Join(DraftDir(f.control), "sto_open1.md") {
		t.Fatalf("AC5: drafts %q", paths)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	st, err := factory.ParseStory(data)
	if err != nil {
		t.Fatalf("AC5: the draft is no story file: %v\n%s", err, data)
	}
	if st.Title != "Add a health endpoint" || st.Member != "app" || !slices.Contains(st.Tags, "v1:sto_open1") || !slices.Contains(st.Tags, "v1-status:backlog") ||
		!strings.Contains(st.Sections[kernel.SectionField(factory.ImportSummaryHeading)], "Carried from Satelle 1.x story sto_open1") {
		t.Fatalf("AC5: draft %+v", st)
	}
	if after := status(); !slices.Equal(before, after) {
		t.Errorf("AC5: paths outside .satelle/runtime changed: %q, before %q", after, before)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "AC5: plan", out.String(), "the process must be ported and applied (satelle policy apply) before the stories are raised", DraftDir(f.control))
}
