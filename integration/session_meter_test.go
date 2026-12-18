package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
)

const meteredClaude = `#!/bin/sh
set -e
dir=%s
echo '{"type":"system","subtype":"init","session_id":"stub-'"$SATELLE_SESSION"'"}'
echo "$SATELLE_ITEM $SATELLE_EPOCH" >> "work-$SATELLE_ITEM.txt"
git add "work-$SATELLE_ITEM.txt"
"$SATELLE_BIN" commit -m "work on $SATELLE_ITEM"
"$SATELLE_BIN" push
"$SATELLE_BIN" lease check > "$dir/lease-$SATELLE_ITEM" 2>&1
"$SATELLE_BIN" lease check --json > "$dir/lease-$SATELLE_ITEM.json" 2>&1
if [ -e "$dir/usage-$SATELLE_ITEM" ]; then
	echo '{"type":"result","subtype":"success","is_error":false,"num_turns":2,"result":"presented","session_id":"stub","total_cost_usd":0.1234,"usage":{"input_tokens":1200,"cache_creation_input_tokens":70,"cache_read_input_tokens":5000,"output_tokens":340}}'
fi
"$SATELLE_BIN" done
`

type endedRun struct {
	State string         `json:"state"`
	Usage *factory.Usage `json:"usage"`
}

func endedRuns(t *testing.T, s *factory.State, id string) []endedRun {
	t.Helper()
	var out []endedRun
	for _, r := range evidenceOf[endedRun](t, s, factory.OpRunState, id) {
		if r.State == factory.RunStopped {
			out = append(out, r)
		}
	}
	return out
}

func TestAC2AC5AStubClaudeSeesItsMeterAndItsStreamUsageIsRecordedAndShown(t *testing.T) {
	t.Parallel()
	stubDir := testutil.TempDir(t)
	stub := filepath.Join(stubDir, "claude")
	writeFile(t, stub, fmt.Sprintf(meteredClaude, stubDir))
	if err := os.Chmod(stub, 0o755); err != nil {
		t.Fatal(err)
	}
	launch := regexp.MustCompile(`launch = \["[^"]*/agent\.sh", "\{prompt\}"\]`)
	x := driverRepoTuned(t, false, func(project string) {
		path := filepath.Join(project, "agents.toml")
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, launch.ReplaceAllString(string(b), fmt.Sprintf("launch = [%q, \"{prompt}\"]", stub)))
	})
	metered := x.story(t, "metered", "")
	silent := x.story(t, "silent", "")
	writeFile(t, filepath.Join(stubDir, "usage-"+metered), "")
	s, log := x.until(t, 12, func(s *factory.State) bool {
		return len(endedRuns(t, s, metered)) > 0 && len(endedRuns(t, s, silent)) > 0
	}, "--tick", "100ms")

	got := endedRuns(t, s, metered)[0].Usage
	if got == nil || got.InputTokens != 1200 || got.OutputTokens != 340 || got.CachedTokens != 5000 || got.CacheWriteTokens != 70 || got.CostUSD == nil || *got.CostUSD != 0.1234 {
		t.Fatalf("AC5: the metered session's end recorded %+v\n%s", got, log)
	}
	if u := endedRuns(t, s, silent)[0].Usage; u != nil {
		t.Fatalf("AC5: a harness without usage recorded %+v", u)
	}
	for _, e := range s.Events {
		if e.Subject == silent && e.Operation == factory.OpRunState && strings.Contains(e.Evidence, "usage") {
			t.Fatalf("AC5: the silent session's state event carries usage: %s", e.Evidence)
		}
	}

	meter, err := os.ReadFile(filepath.Join(stubDir, "lease-"+metered))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lease:   " + metered + " epoch 1 held by claude", "(live)", "station: code (workflow delivery), round 1", "elapsed: ", "since the session launched", "left:    ", "of the 5m0s lease"} {
		if !strings.Contains(string(meter), want) {
			t.Errorf("AC2: satelle lease check lacks %q:\n%s", want, meter)
		}
	}
	var m struct {
		Item         string `json:"item"`
		Round        int    `json:"round"`
		Live         bool   `json:"live"`
		Started      string `json:"started"`
		Left         int64  `json:"left_seconds"`
		LeaseSeconds int    `json:"lease_seconds"`
	}
	raw, err := os.ReadFile(filepath.Join(stubDir, "lease-"+metered+".json"))
	if err != nil || json.Unmarshal(raw, &m) != nil {
		t.Fatalf("AC2: lease check --json: %v\n%s", err, raw)
	}
	if m.Item != metered || m.Round != 1 || !m.Live || m.Started == "" || m.Left <= 0 || m.Left > 300 || m.LeaseSeconds != 300 {
		t.Fatalf("AC2: lease check --json %+v", m)
	}
	prompt, err := os.ReadFile(filepath.Join(x.project, "runtime", "context", metered+"-1.md"))
	if err != nil || !strings.Contains(string(prompt), "- Meter: station code, round 1 (the 1st session at this station), lease 5m0s") {
		t.Fatalf("AC1: the launched prompt lacks the meter (%v):\n%s", err, prompt)
	}

	shown := x.c.expect(0, x.repo, "show", metered)
	for _, want := range []string{"sessions:\n", "  code epoch 1 " + metered + "-1 claude (fake) ", "tokens in 1200 out 340 cached 5000 cache-write 70, cost $0.1234",
		"  total code: 1 sessions ", "  total story: 1 sessions "} {
		if !strings.Contains(shown, want) {
			t.Errorf("AC4: satelle show lacks %q:\n%s", want, shown)
		}
	}
	if quiet := x.c.expect(0, x.repo, "show", silent); !strings.Contains(quiet, "  total story: 1 sessions ") || !strings.Contains(quiet, ": no usage reported") || strings.Contains(quiet, "tokens in") {
		t.Errorf("AC4, AC5: satelle show of the silent story:\n%s", quiet)
	}
	var item struct {
		Sessions *factory.SessionUsage `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(x.c.expect(0, x.repo, "show", metered, "--json")), &item); err != nil || item.Sessions == nil ||
		item.Sessions.Total.Usage == nil || item.Sessions.Total.Usage.OutputTokens != 340 {
		t.Fatalf("AC4: show --json sessions %+v (%v)", item.Sessions, err)
	}
	var frame struct {
		Stories []struct {
			ID       string                `json:"id"`
			Sessions *factory.SessionUsage `json:"sessions"`
		} `json:"stories"`
	}
	out := x.c.expect(0, x.repo, "status", "--json")
	if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &frame); err != nil {
		t.Fatalf("status --json: %v\n%s", err, out)
	}
	found := 0
	for _, st := range frame.Stories {
		switch st.ID {
		case metered:
			found++
			if st.Sessions == nil || len(st.Sessions.Sessions) != 1 || st.Sessions.Total.Usage == nil || *st.Sessions.Total.Usage.CostUSD != 0.1234 ||
				len(st.Sessions.Stations) != 1 || st.Sessions.Stations[0].Station != "code" {
				t.Fatalf("AC4: status --json sessions of the metered story %+v", st.Sessions)
			}
		case silent:
			found++
			if st.Sessions == nil || len(st.Sessions.Sessions) != 1 || st.Sessions.Sessions[0].Usage != nil || st.Sessions.Total.Usage != nil {
				t.Fatalf("AC4, AC5: status --json sessions of the silent story %+v", st.Sessions)
			}
		}
	}
	if found != 2 {
		t.Fatalf("status --json lists %d of the two stories", found)
	}
}
