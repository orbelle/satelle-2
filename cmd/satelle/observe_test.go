package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/replica"
)

func joinedObserved(t *testing.T) (*factory.Factory, string, *httptest.Server) {
	t.Helper()
	f, err := factory.InitOwned(filepath.Join(t.TempDir(), "runtime"), "x", factory.Owner{Name: "bob", OSUser: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := f.Observe(factory.OpWouldRefuse, "sess-1", map[string]any{"harness": "claude", "rule": "no-lease"}, false); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(hub.NewHandler(f))
	t.Cleanup(srv.Close)
	token, err := hub.AddToken(f, "bob", "bob")
	if err != nil {
		t.Fatal(err)
	}
	runtime := filepath.Join(t.TempDir(), ".satelle", "runtime")
	if err := replica.Join(t.Context(), runtime, srv.URL, token); err != nil {
		t.Fatal(err)
	}
	return f, runtime, srv
}

func TestAC5StatusObserveOnAJoinedMachinePrintsTheHubsReport(t *testing.T) {
	f, runtime, _ := joinedObserved(t)
	reader, err := openReader(runtime)
	if err != nil {
		t.Fatal(err)
	}
	held, err := reader.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got, err := observeReport(t.Context(), reader, held, "")
	if err != nil {
		t.Fatal(err)
	}
	at, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	want, err := observeReport(t.Context(), nil, at, "")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if !bytes.Equal(a, b) || len(want.Groups) != 1 || len(want.Groups[0].Refusals) != 2 {
		t.Fatalf("AC5: joined machine\n%s\nhub host\n%s", a, b)
	}
}

func TestAC5ValidateChecksPromotionWithTheHubsEvidenceAndSaysWhenItIsUnavailable(t *testing.T) {
	f, runtime, srv := joinedObserved(t)
	held, err := replica.Snapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	var proc kernel.Process
	proc.Mode = kernel.Enforce
	at, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	want := factory.CheckHookPromotion(at, proc)
	ds, note := hookPromotion(runtime, held, proc)
	if note != "" || len(ds) != 1 || ds.Error() != want.Error() || !strings.Contains(ds.Error(), "2 of 2 would-refuse events unclassified") {
		t.Fatalf("AC5: online: %v %q, want %v", ds, note, want)
	}
	if local := factory.CheckHookPromotion(held, proc); local.Error() == want.Error() {
		t.Fatal("AC5: the replica's chain alone gives the hub's evidence; the test proves nothing")
	}
	srv.Close()
	ds, note = hookPromotion(runtime, held, proc)
	if len(ds) != 0 || !strings.Contains(note, "unavailable") || !strings.Contains(note, "policy apply checks it at the hub") {
		t.Fatalf("AC5: offline: %v %q", ds, note)
	}
	var observe kernel.Process
	if ds, note := hookPromotion(runtime, held, observe); len(ds) != 0 || note != "" {
		t.Fatalf("AC5: no harness promoted, yet %v %q", ds, note)
	}
}

func TestAC5ValidateJSONChecksPromotionWithTheHubsEvidenceAndSaysWhenItIsUnavailable(t *testing.T) {
	_, runtime, srv := joinedObserved(t)
	held, err := replica.Snapshot(runtime)
	if err != nil {
		t.Fatal(err)
	}
	control, _ := policyControl(t, "release-train")
	toml := filepath.Join(control, ".satelle", "satelle.toml")
	b, err := os.ReadFile(toml)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toml, bytes.Replace(b, []byte(`mode = "observe"`), []byte(`mode = "enforce"`), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, control, "commit", "-q", "-am", "enforce")
	report := func() validateReport {
		t.Helper()
		out, _ := stdout(t, func() error { return printValidateJSON(control, "HEAD", nil, held, runtime, held) })
		var r validateReport
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return r
	}
	promotion := func(r validateReport) []string {
		var out []string
		for _, d := range r.Diagnostics {
			if strings.HasPrefix(d.Location, "process.hooks") || strings.Contains(d.Message, "would-refuse") {
				out = append(out, d.Message)
			}
		}
		return out
	}
	online := report()
	if got := promotion(online); online.Unavailable != "" || len(got) != 1 || !strings.Contains(got[0], "2 of 2 would-refuse events unclassified") {
		t.Fatalf("AC5: online --json promotion %q, unavailable %q", got, online.Unavailable)
	}
	srv.Close()
	offline := report()
	if got := promotion(offline); len(got) != 0 || !strings.Contains(offline.Unavailable, "unavailable") {
		t.Fatalf("AC5: offline --json promotion %q, unavailable %q", got, offline.Unavailable)
	}
}
