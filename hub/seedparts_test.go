package hub

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

type part struct {
	name string
	data []byte
}

func observedLedger(t *testing.T) *factory.Factory {
	t.Helper()
	f, err := factory.InitOwned(t.TempDir(), "observed", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddToken(f, "owner", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PutBlob([]byte("evidence")); err != nil {
		t.Fatal(err)
	}
	observe := func(subject string) {
		if _, err := f.Observe(factory.OpSessionSeen, subject, map[string]string{"harness": "claude"}, false); err != nil {
			t.Fatal(err)
		}
	}
	observe("sto_00000001")
	observe("sto_00000002")
	if err := f.RecordDivergence("owner", `{"why":"anchors the log"}`); err != nil {
		t.Fatal(err)
	}
	observe("sto_00000003")
	return f
}

func renderParts(t *testing.T, f *factory.Factory) []part {
	t.Helper()
	b, _ := archive(t, f, "owner", true)
	return untar(t, b)
}

func untar(t *testing.T, b []byte) []part {
	t.Helper()
	var out []part
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, part{h.Name, data})
	}
}

func retar(t *testing.T, parts []part) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, p := range parts {
		if err := writePart(w, p.name, p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), fmt.Sprintf("sha256:%x", sha256.Sum256(buf.Bytes()))
}

func find(parts []part, name string) []byte {
	for _, p := range parts {
		if p.name == name {
			return p.data
		}
	}
	return nil
}

func importParts(t *testing.T, parts []part) (string, Position, error) {
	t.Helper()
	b, sum := retar(t, parts)
	volume := t.TempDir()
	pos, err := importSeed(volume, sum, bytes.NewReader(b), seedRules{})
	return volume, pos, err
}

func jsonLines(b []byte) [][]byte {
	var out [][]byte
	for l := range bytes.Lines(b) {
		out = append(out, l)
	}
	return out
}

func TestAC1SeedArchiveIsFormat2(t *testing.T) {
	f := observedLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	parts := renderParts(t, f)
	var names []string
	for _, p := range parts {
		name, _, _ := strings.Cut(p.name, "/")
		if len(names) == 0 || names[len(names)-1] != name {
			names = append(names, name)
		}
	}
	if got := strings.Join(names, " "); got != "seed.json state.json events.jsonl observations.jsonl tokens blobs" {
		t.Fatalf("parts %q", got)
	}
	if got := string(find(parts, "seed.json")); got != `{"format":2}` {
		t.Fatalf("seed.json %s", got)
	}
	var state factory.State
	if err := json.Unmarshal(find(parts, "state.json"), &state); err != nil {
		t.Fatal(err)
	}
	if state.Events != nil || factory.CheckSealed(factory.HeadOf(s.Events), &state) != nil {
		t.Fatal("state.json is not the sealed state without events at the head")
	}
	events := jsonLines(find(parts, "events.jsonl"))
	if len(events) != len(s.Events) {
		t.Fatalf("%d lines for %d events", len(events), len(s.Events))
	}
	for i, e := range s.Events {
		want := strings.TrimSuffix(string(e.Canonical()), "}") + `,"hash":"` + e.Hash + "\"}\n"
		if string(events[i]) != want {
			t.Fatalf("line %d %s, want %s", i+1, events[i], want)
		}
	}
	log, err := os.ReadFile(factory.ObservationLogPath(f.Dir))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(find(parts, "observations.jsonl"), log) || len(jsonLines(log)) != 3 {
		t.Fatal("observations.jsonl is not the observation log")
	}
	bare, err := factory.InitOwned(t.TempDir(), "bare", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddToken(bare, "owner", "owner"); err != nil {
		t.Fatal(err)
	}
	if find(renderParts(t, bare), "observations.jsonl") != nil {
		t.Fatal("observations.jsonl without an observation log")
	}
}

func TestAC2ImportVerifiesEachPartAndCommitsNothingOnFailure(t *testing.T) {
	f := observedLedger(t)
	good := renderParts(t, f)
	replace := func(name string, data []byte) []part {
		out := make([]part, 0, len(good))
		for _, p := range good {
			if p.name == name {
				if data == nil {
					continue
				}
				p.data = data
			}
			out = append(out, p)
		}
		return out
	}
	events := jsonLines(find(good, "events.jsonl"))
	obs := jsonLines(find(good, "observations.jsonl"))
	edit := func(ls [][]byte, i int, from, to string) []byte {
		out := bytes.Clone(bytes.Join(ls[:i], nil))
		out = append(out, bytes.Replace(ls[i], []byte(from), []byte(to), 1)...)
		return append(out, bytes.Join(ls[i+1:], nil)...)
	}
	state := find(good, "state.json")
	cases := []struct {
		name  string
		parts []part
		want  string
	}{
		{"an event changed", replace("events.jsonl", edit(events, 2, `"op":"`, `"op":"x`)), "events.jsonl line 3: ledger: event 3 does not continue the chain"},
		{"an event not canonical", replace("events.jsonl", edit(events, 1, `{"seq"`, `{ "seq"`)), "events.jsonl line 2: not one canonical event"},
		{"an event missing", replace("events.jsonl", bytes.Join(append(cloneLines(events[:1]), events[2:]...), nil)), "events.jsonl line 2: ledger: event 3 does not continue the chain at 1"},
		{"the last event missing", replace("events.jsonl", bytes.Join(events[:len(events)-1], nil)), fmt.Sprintf("events.jsonl ends at event %d, and state.json does not verify onto it", len(events)-1)},
		{"a line incomplete", replace("events.jsonl", bytes.TrimSuffix(find(good, "events.jsonl"), []byte("\n"))), fmt.Sprintf("events.jsonl line %d: incomplete", len(events))},
		{"the state changed", replace("state.json", bytes.Replace(state, []byte(`"Roles":["owner"`), []byte(`"Roles":["admin"`), 1)), "state.json does not verify onto it"},
		{"no events", replace("events.jsonl", nil), "the format 2 seed has no events.jsonl"},
		{"no state", replace("state.json", nil), "the format 2 seed has no state.json"},
		{"an anchored observation changed", replace("observations.jsonl", edit(obs, 1, "sto_00000002", "sto_00000009")), "observations.jsonl: observation log tampered: line 2"},
		{"an unanchored observation changed", replace("observations.jsonl", edit(obs, 2, `"n":3`, `"n":4`)), "observations.jsonl: observation log damaged (not yet anchored): line 3"},
		{"the last observation incomplete", replace("observations.jsonl", bytes.TrimSuffix(find(good, "observations.jsonl"), []byte("\n"))), "observations.jsonl: observation log damaged (not yet anchored): line 3 is incomplete"},
		{"anchored observations missing", replace("observations.jsonl", nil), "observations.jsonl: observation log tampered: line 1 is missing"},
		{"an unknown format", replace("seed.json", []byte(`{"format":3}`)), "seed format 3 is not one this hub reads"},
	}
	for _, c := range cases {
		volume, _, err := importParts(t, c.parts)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if entries, _ := os.ReadDir(volume); len(entries) != 0 {
			t.Errorf("%s: the volume holds %v after a refused import", c.name, entries)
		}
	}
	volume, pos, err := importParts(t, good)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := f.Snapshot()
	if pos != At(s) {
		t.Fatalf("imported at %+v, want %+v", pos, At(s))
	}
	log, err := os.ReadFile(factory.ObservationLogPath(filepath.Join(volume, "authority")))
	if err != nil || !bytes.Equal(log, find(good, "observations.jsonl")) {
		t.Fatalf("the hub's observation log is not the seeded one: %v", err)
	}
}

func cloneLines(ls [][]byte) [][]byte { return append([][]byte(nil), ls...) }

func TestAC3FortyMiBChainSeedsToAHub(t *testing.T) {
	t.Parallel()
	f, err := factory.InitOwned(t.TempDir(), "large", factory.Owner{Name: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AddToken(f, "owner", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := f.RecordDivergence("owner", `{"pad":"`+strings.Repeat("x", 41<<20)+`"}`); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	volume, secret := t.TempDir(), strings.Repeat("d", 64)
	h, err := EmptyVolume(volume, secret, Server{})
	if err != nil {
		t.Fatal(err)
	}
	var events int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			events = int64(len(find(untar(t, body), "events.jsonl")))
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	client, err := NewClient(srv.URL, secret)
	if err != nil {
		t.Fatal(err)
	}
	pos, err := client.Seed(t.Context(), f, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if events < 40<<20 {
		t.Fatalf("events.jsonl was %d bytes, want at least 40 MiB", events)
	}
	got, err := os.ReadFile(filepath.Join(volume, "authority", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("the hub's state.json differs from the source's")
	}
	if !bytes.Contains(want, []byte(`"Hash":"`+pos.Head.Hash+`"}]`)) || !bytes.Contains(want, []byte(`"HubID":"`+pos.Hub+`"`)) {
		t.Fatalf("seeded at %+v", pos)
	}
}

func formatOne(t *testing.T, f *factory.Factory) []part {
	t.Helper()
	state, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	parts := []part{{"state.json", state}}
	for _, dir := range []string{"tokens", "blobs"} {
		entries, err := os.ReadDir(filepath.Join(f.Dir, dir))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		for _, e := range entries {
			b, err := os.ReadFile(filepath.Join(f.Dir, dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			parts = append(parts, part{dir + "/" + e.Name(), b})
		}
	}
	return parts
}

func TestAC4FormatOneArchiveStillImports(t *testing.T) {
	f := observedLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	one := formatOne(t, f)
	volume, pos, err := importParts(t, one)
	if err != nil {
		t.Fatal(err)
	}
	if pos != At(s) {
		t.Fatalf("imported at %+v, want %+v", pos, At(s))
	}
	if _, err := os.Stat(filepath.Join(volume, "authority", "state.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := importParts(t, append(one, part{"events.jsonl", nil})); err == nil || err.Error() != "invalid seed entry" {
		t.Fatalf("a format 1 archive carried events.jsonl: %v", err)
	}
	if _, _, err := importParts(t, append(one, part{"seed.json", []byte(`{"format":2}`)})); err == nil || err.Error() != "invalid seed entry" {
		t.Fatalf("seed.json after the first entry: %v", err)
	}
}

func TestAC6CheckReportsFormatPartSizesAndHead(t *testing.T) {
	f := observedLedger(t)
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := CheckSeed(f, "owner", true)
	if err != nil {
		t.Fatal(err)
	}
	parts := renderParts(t, f)
	sizes := map[string]int64{}
	for _, p := range parts {
		name, _, dir := strings.Cut(p.name, "/")
		if dir {
			name += "/"
		}
		sizes[name] += int64(len(p.data))
	}
	got := map[string]int64{}
	for _, p := range report.Parts {
		got[p.Name] = p.Bytes
	}
	if report.Format != 2 || report.Head != factory.HeadOf(s.Events) || fmt.Sprint(got) != fmt.Sprint(sizes) || report.Bytes == 0 {
		t.Fatalf("report %+v, want format 2 at %+v with sizes %v", report, factory.HeadOf(s.Events), sizes)
	}
	after, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("--check changed the ledger")
	}
	if target, err := f.RetiredTo(); err != nil || target != "" {
		t.Fatalf("--check retired the local writer: %q %v", target, err)
	}
	b, _ := retar(t, formatOne(t, f))
	old, err := InspectSeed(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if old.Format != 1 || old.Head != factory.HeadOf(s.Events) || old.Parts[0].Name != "state.json" || old.Bytes != int64(len(b)) {
		t.Fatalf("format 1 report %+v", old)
	}
}
