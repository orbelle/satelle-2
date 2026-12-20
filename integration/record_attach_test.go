package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/blobstore"
	"github.com/orbelle/satelle/v2/factory"
)

func readsPlan(t *testing.T, project, station, inline string) {
	t.Helper()
	path := filepath.Join(project, "workflows", "delivery.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	flow := string(data)
	if inline != "" {
		flow = strings.Replace(flow, inline+" = { ", inline+` = { reads = ["plan"], `, 1)
	} else {
		flow = strings.Replace(flow, "[stations."+station+"]\n", "[stations."+station+"]\nreads = [\"plan\"]\n", 1)
	}
	if flow == string(data) {
		t.Fatalf("station %s%s not found in %s", station, inline, flow)
	}
	writeFile(t, path, flow)
}

func recordsOf(t *testing.T, s *factory.State, id string) []factory.Record {
	t.Helper()
	var out []factory.Record
	for _, evidence := range eventsOf(s, factory.OpRecordAttached, id) {
		var r factory.Record
		if err := json.Unmarshal([]byte(evidence), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestAC1AC2AC3SessionAttachesASealedRecordThatShowAndContextRead(t *testing.T) {
	t.Parallel()
	c := newCLI(t)
	repo, project, root, ids := worktreeRepoWith(t, c, func(project string) { readsPlan(t, project, "code", "") })
	id := ids[0]
	c.expect(0, repo, "open", id, "--no-launch")
	wt := filepath.Join(root, id)
	body := "PLAN-BODY: add the record event, then its reads\n"
	sum := factory.BlobDigest([]byte(body))
	if out := c.expect(0, wt, "attach", "plan", "--file", writeTemp(t, body)); !strings.Contains(out, sum) {
		t.Fatalf("attach must name the hash: %s", out)
	}

	records := recordsOf(t, snapshotOf(t, project), id)
	if len(records) != 1 || records[0].Name != "plan" || records[0].Station != "code" || records[0].Round != 1 || records[0].SHA256 != sum || records[0].Size != int64(len(body)) {
		t.Fatalf("one record event with station, round and hash: %+v", records)
	}
	if out := c.expect(0, repo, "show", id); !strings.Contains(out, "record:    plan "+sum+" at code round 1") {
		t.Fatalf("show must list the record: %s", out)
	}
	var shown struct{ Records []factory.Record }
	if err := json.Unmarshal([]byte(c.expect(0, repo, "show", id, "--json")), &shown); err != nil || len(shown.Records) != 1 || shown.Records[0].SHA256 != sum {
		t.Fatalf("show --json must list the record: %+v %v", shown, err)
	}

	out := c.expect(0, wt, "context")
	if !strings.Contains(out, "## Record plan (sha256 "+sum+", station code, round 1)") || !strings.Contains(out, "PLAN-BODY: add the record event") {
		t.Fatalf("the context of a station that reads plan must hold it and name its hash: %s", out)
	}

	f, err := factory.Open(filepath.Join(project, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.BlobStore().Put(t.Context(), strings.NewReader("a different body\n"), sum); !errors.Is(err, blobstore.ErrMismatch) {
		t.Fatalf("a different body under the same hash must be refused: %v", err)
	}
	if got, err := factory.ReadRecord(f.Blob, records[0]); err != nil || string(got) != body {
		t.Fatalf("the stored body is unchanged: %q %v", got, err)
	}
	stored := filepath.Join(project, "runtime", "blobs", blobstore.Hex(sum))
	if err := os.Chmod(stored, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, stored, "an edited body\n")
	if _, err := factory.ReadRecord(f.Blob, records[0]); !errors.Is(err, factory.ErrRecordMismatch) {
		t.Fatalf("an edited blob must be refused as not matching its hash: %v", err)
	}
	if out := c.expect(0, wt, "context"); strings.Contains(out, "an edited body") || !strings.Contains(out, "does not match its hash") {
		t.Fatalf("the context must refuse the edited record: %s", out)
	}
}

func TestAC3JudgeGateReceivesTheLatestRecordAndNamesItsHash(t *testing.T) {
	x := reviewRepoProject(t, false, nil, func(project string) { readsPlan(t, project, "review", "review") })
	older, latest := "PLAN-ONE: the first plan\n", "PLAN-TWO: the revised plan\n"
	x.present(t, "complete", false, func(wt string) {
		x.c.expect(0, wt, "attach", "plan", "--file", writeTemp(t, older))
		x.c.expect(0, wt, "attach", "plan", "--file", writeTemp(t, latest))
	})
	out := x.run(t, "APPROVED", "pass")
	a := out.Gates[0].Reviews[0]
	context, err := x.f.Blob(a.Context)
	if err != nil {
		t.Fatal(err)
	}
	want := "Record plan (sha256 " + factory.BlobDigest([]byte(latest)) + ", station code, round 1):\nPLAN-TWO: the revised plan\n"
	if !strings.Contains(string(context), want) || strings.Contains(string(context), "PLAN-ONE") {
		t.Fatalf("the judge's context must hold the latest plan and its hash only: %s", context)
	}
}

func TestAC4StationReadingAMissingRecordWaitsNamingIt(t *testing.T) {
	t.Parallel()
	x := driverRepoTuned(t, false, func(project string) { readsPlan(t, project, "code", "") })
	id := x.story(t, "Planned work", "")
	s, _ := x.until(t, 4, func(s *factory.State) bool {
		it := s.Items[id]
		return it.Station == "code" && it.CheckWait != nil
	})
	it := s.Items[id]
	if it.Lease != nil || it.Hold != nil || !strings.Contains(it.CheckWait.Cause, "reads the record plan, which the item does not hold") {
		t.Fatalf("the item must wait with the missing record named: %+v %+v", it.CheckWait, it.Lease)
	}
	if claims := eventsOf(s, factory.OpClaim, id); len(claims) != 0 {
		t.Fatalf("no session starts without the record: %v", claims)
	}
}
