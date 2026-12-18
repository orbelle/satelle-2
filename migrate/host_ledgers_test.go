package migrate

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type mixedHost struct {
	*fixture
	scratch, s2      string
	orphans          []string
	archive, stateTo string
	archivedV1       string
}

func newMixedHost(t *testing.T) *mixedHost {
	t.Helper()
	f := newFixture(t)
	m := &mixedHost{fixture: f}
	state := filepath.Join(f.home, ".satelle")
	writeFile(t, filepath.Join(f.root, "status-acme-factory.json"), `[{"item":"sto_1","local":4,"store":4,"state":"in sync"},{"item":"sto_2","local":5,"store":3,"state":"ahead"}]`)
	writeFile(t, filepath.Join(state, "app-5678", "ledger", "sto_3.jsonl"), "{}\n")
	writeFile(t, filepath.Join(f.root, "status-app.json"), `[{"item":"sto_3","local":2,"store":4,"state":"behind"}]`)
	m.scratch = filepath.Join(f.root, "work", "scratch")
	writeFile(t, filepath.Join(m.scratch, "README.md"), "scratch\n")
	writeFile(t, filepath.Join(state, "scratch-1", "repo.path"), m.scratch)
	writeFile(t, filepath.Join(state, "scratch-1", "ledger", "sto_4.jsonl"), "{}\n")
	writeFile(t, filepath.Join(f.root, "fail-scratch"), "error: no factory is bound here\nsee satelle init\n")
	m.s2 = filepath.Join(f.root, "work", "two-factory")
	writeFile(t, filepath.Join(m.s2, ".satelle", "satelle.toml"), "name = \"two-factory\"\nmode = \"observe\"\n\n[members.self]\norigin = \"https://github.com/acme/two-factory.git\"\nmain = \"main\"\n")
	writeFile(t, filepath.Join(state, "two-1", "repo.path"), m.s2)
	writeFile(t, filepath.Join(state, "two-1", "ledger", "sto_5.jsonl"), "{}\n")
	writeFile(t, filepath.Join(f.root, "fail-two-factory"), "error: this is not a Satelle 1.x project\n")
	for _, name := range []string{"gone-9", "tmp-sto_7-11", "tmp-sto_8-12"} {
		ledger := filepath.Join(state, name, "ledger")
		writeFile(t, filepath.Join(ledger, "sto_9.jsonl"), "{}\n")
		writeFile(t, filepath.Join(state, name, "repo.path"), filepath.Join(f.root, "tmp", name))
		m.orphans = append(m.orphans, ledger)
	}
	writeFile(t, filepath.Join(state, "config.toml"), "[projects]\npaths = [\""+f.control+"\", \""+m.scratch+"\"]\n")
	m.archive = filepath.Join(f.home, ".local", "share", "satelle", "1x-archive", "20261217T100000Z")
	m.stateTo = filepath.Join(m.archive, "state")
	m.archivedV1 = filepath.Join(m.archive, "bin", "satelle")
	return m
}

func (m *mixedHost) group(p *HostPlan, path string) Project {
	m.t.Helper()
	for _, pr := range p.Projects {
		if pr.Path == path {
			return pr
		}
	}
	m.t.Fatalf("no ledger for %s in %+v", path, p.Projects)
	return Project{}
}

func TestHostArchivesAHostWhateverItsLedgersSyncStateAC1(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rec, err := m.host.Apply(p, &out)
	if err != nil {
		t.Fatalf("apply refused or failed for sync state: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(m.home, ".satelle")); !os.IsNotExist(err) {
		t.Error("the state directory is still in place")
	}
	for _, ledger := range []string{"acme-factory-1234", "app-5678", "scratch-1", "two-1", "gone-9", "tmp-sto_7-11"} {
		if !isDir(filepath.Join(m.stateTo, ledger, "ledger")) {
			t.Errorf("%s not in the archive", ledger)
		}
	}
	log, _ := os.ReadFile(m.sysLog)
	if !strings.Contains(string(log), "--user disable --now satelle.service") {
		t.Errorf("services not stopped: %s", log)
	}
	if got, err := exec.Command(filepath.Join(m.bin, "satelle"), "version").Output(); err != nil || !strings.HasPrefix(string(got), "satelle 2.") {
		t.Fatalf("satelle is not Satelle 2: %q %v", got, err)
	}
	if v, ok := v1Version(m.archivedV1); !ok {
		t.Errorf("the 1.x binary is not archived: %q", v)
	}
	if rec == nil || !isFile(RecordPath(p.Archive)) {
		t.Fatalf("no record: %+v", rec)
	}
}

func TestHostPlanAndApplyGroupTheLedgersAC2(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var plan bytes.Buffer
	p.Print(&plan)
	var apply bytes.Buffer
	if _, err := m.host.Apply(p, &apply); err != nil {
		t.Fatalf("apply: %v\n%s", err, apply.String())
	}
	push := "cd " + m.control + " && SATELLE_HOME=" + m.stateTo + " " + m.archivedV1 + " ledger push"
	pull := "cd " + m.app + " && SATELLE_HOME=" + m.stateTo + " " + m.archivedV1 + " ledger pull"
	for what, text := range map[string]string{"plan": plan.String(), "apply": apply.String()} {
		contains(t, what, text,
			"ahead of their store (1)", "factory acme-factory ("+m.control+"): sto_2 (ahead)", "sync it from the archive with: "+push,
			"behind their store (1)", "factory app ("+m.app+"): sto_3 (behind); sync it from the archive with: "+pull,
			"unreadable by 1.x (1)", "factory scratch ("+m.scratch+"): "+p.V1+" ledger status --json failed: exit status 1 error: no factory is bound here\n",
			"orphaned (3): ledgers naming a checkout no longer on this host")
		if strings.Contains(text, "see satelle init") {
			t.Errorf("%s prints more than the reason's first line:\n%s", what, text)
		}
		for _, o := range m.orphans {
			if strings.Contains(text, o) {
				t.Errorf("%s names the orphaned ledger %s instead of counting it:\n%s", what, o, text)
			}
		}
		if strings.Contains(text, "sto_1 (") {
			t.Errorf("%s names a synced item:\n%s", what, text)
		}
	}
	data, err := os.ReadFile(RecordPath(p.Archive))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range m.orphans {
		if !strings.Contains(string(data), o) {
			t.Errorf("the record lacks the orphaned ledger %s", o)
		}
	}
}

func TestHostRecordsUnsyncedChangesKeptOnlyInTheArchiveAC3(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := m.host.Apply(p, &out); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	archived := filepath.Join(m.stateTo, "acme-factory-1234", "ledger")
	if !isFile(filepath.Join(archived, "sto_1.jsonl")) {
		t.Fatalf("the ledger is not at %s", archived)
	}
	contains(t, "apply output", out.String(), "factory acme-factory ("+m.control+"): sto_2 (ahead); kept only in the archive at "+archived)
	var rec HostRecord
	data, _ := os.ReadFile(RecordPath(p.Archive))
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.KeptOnlyInArchive) != 1 {
		t.Fatalf("kept only in the archive: %v", rec.KeptOnlyInArchive)
	}
	contains(t, "record", rec.KeptOnlyInArchive[0], "factory acme-factory", "unsynced 1.x changes kept only in the archive at "+archived, "sto_2 (ahead)")
	if pr := m.group(rec.HostPlan, m.control); pr.Group != LedgerAhead || pr.Archived != archived {
		t.Errorf("record entry: %+v", pr)
	}
}

func TestHostJSONListsEveryLedgerWithItsGroupAndPathAC4(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rec, err := m.host.Apply(p, &out)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Projects []struct{ Name, Path, Group, Ledger, Archived string }
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{m.control: LedgerAhead, m.app: LedgerBehind, m.scratch: LedgerUnreadable, m.s2: LedgerSatelle2}
	for _, o := range m.orphans {
		want[o] = LedgerOrphaned
	}
	got := map[string]string{}
	for _, pr := range doc.Projects {
		got[pr.Path] = pr.Group
		if pr.Ledger == "" || pr.Archived == "" {
			t.Errorf("%s has no ledger or archived path: %+v", pr.Path, pr)
		}
	}
	for path, group := range want {
		if got[path] != group {
			t.Errorf("%s: group %q, want %q (all: %v)", path, got[path], group, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("ledgers: %v, want %v", got, want)
	}
}

func TestHostListsASatelle2FactoryAsLeftAsItIsAC5(t *testing.T) {
	m := newMixedHost(t)
	p, err := m.host.Plan()
	if err != nil {
		t.Fatal(err)
	}
	if pr := m.group(p, m.s2); pr.Group != LedgerSatelle2 || pr.Err != "" {
		t.Fatalf("the Satelle 2 factory: %+v", pr)
	}
	var out bytes.Buffer
	p.Print(&out)
	contains(t, "plan", out.String(), "Satelle 2 factories registered with 1.x (1), left as they are:", "factory two-factory ("+m.s2+"): a Satelle 2 factory")
	if strings.Contains(out.String(), "not a Satelle 1.x project") || strings.Contains(out.String(), "factory two-factory ("+m.s2+"): not convertible") {
		t.Errorf("the Satelle 2 factory is listed as unreadable or unconvertible:\n%s", out.String())
	}
}
