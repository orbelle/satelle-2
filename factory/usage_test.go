package factory

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const claudeStream = `{"type":"system","subtype":"init","session_id":"s1"}
{"type":"assistant","message":{"content":[{"type":"text","text":"the word result appears here"}]}}
not json at all
{"type":"result","subtype":"success","is_error":false,"duration_ms":4200,"num_turns":3,"result":"done","session_id":"s1","total_cost_usd":0.1234,"usage":{"input_tokens":1200,"cache_creation_input_tokens":70,"cache_read_input_tokens":5000,"output_tokens":340}}
`

func TestAC3StreamUsageReadsTokensAndCostFromTheClaudeResult(t *testing.T) {
	u := StreamUsage(strings.NewReader(claudeStream))
	if u == nil || u.InputTokens != 1200 || u.OutputTokens != 340 || u.CachedTokens != 5000 || u.CacheWriteTokens != 70 || u.CostUSD == nil || *u.CostUSD != 0.1234 {
		t.Fatalf("usage %+v", u)
	}
	if got := UsageText(u); got != "tokens in 1200 out 340 cached 5000 cache-write 70, cost $0.1234" {
		t.Fatalf("text %q", got)
	}
}

func TestAC3AStreamWithoutAResultReportsNoUsage(t *testing.T) {
	for _, log := range []string{"", "fake agent: working\nsatelle: done\n", `{"type":"assistant","message":{}}` + "\n", `{"type":"result","result":"no usage here"}` + "\n"} {
		if u := StreamUsage(strings.NewReader(log)); u != nil {
			t.Fatalf("%q reported usage %+v", log, u)
		}
	}
	if got := UsageText(nil); got != "no usage reported" {
		t.Fatalf("text %q", got)
	}
}

func stoppedEvidence(t *testing.T, x *leaseFixture, id string, epoch uint64) map[string]any {
	t.Helper()
	for _, e := range x.state().ItemEvents(id) {
		if e.Operation != OpRunState || e.Epoch != epoch {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(e.Evidence), &ev); err != nil {
			t.Fatal(err)
		}
		if ev["state"] == RunStopped {
			return ev
		}
	}
	t.Fatalf("no stopped event for epoch %d", epoch)
	return nil
}

func TestAC3AC4TheEndEventRecordsUsageAndShowTotalsItPerStationAndStory(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	x.f.EventClock = func() time.Time { return x.clock }
	id := x.ids[0]
	cost := 0.5
	sessions := []*Usage{{InputTokens: 100, OutputTokens: 20, CachedTokens: 3000, CacheWriteTokens: 40, CostUSD: &cost}, nil}
	for i, usage := range sessions {
		epoch := uint64(i + 1)
		if _, err := x.f.Claim("claude", Claim{Item: id}); err != nil {
			t.Fatal(err)
		}
		if round := x.state().SessionRound(id, "fix", epoch); round != i+1 {
			t.Fatalf("AC1: round before launch %d, want %d", round, i+1)
		}
		if err := x.f.RecordLaunch(id, epoch, Run{Session: id, Launcher: "headless"}, map[string]string{"agent": "claude", "harness": "claude", "session": id}); err != nil {
			t.Fatal(err)
		}
		if _, err := x.f.SetRunState(id, epoch, RunLive, 4242, ""); err != nil {
			t.Fatal(err)
		}
		x.clock = x.clock.Add(time.Duration(90*(i+1)) * time.Second)
		if usage != nil {
			if _, err := x.f.EndRun(id, epoch, "exited", RunEnd{Usage: usage}); err != nil {
				t.Fatal(err)
			}
		} else if _, err := x.f.SetRunState(id, epoch, RunStopped, 0, "exited"); err != nil {
			t.Fatal(err)
		}
		if _, err := x.f.Lapse(id, epoch, LapseEnded, 5, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := stoppedEvidence(t, x, id, 1)["usage"].(map[string]any)
	if got["input_tokens"] != 100.0 || got["output_tokens"] != 20.0 || got["cached_tokens"] != 3000.0 || got["cost_usd"] != 0.5 {
		t.Fatalf("AC3: usage recorded %v", got)
	}
	if _, set := stoppedEvidence(t, x, id, 2)["usage"]; set {
		t.Fatal("AC3: a session that reported no usage recorded a usage field")
	}
	u := x.state().SessionUsage(id, x.clock)
	if u == nil || len(u.Sessions) != 2 || len(u.Stations) != 1 {
		t.Fatalf("AC4: sessions %+v", u)
	}
	first, second := u.Sessions[0], u.Sessions[1]
	if first.Epoch != 1 || first.Station != "fix" || first.Agent != "claude" || first.Harness != "claude" || first.Seconds != 90 || first.Usage == nil || first.Ended == "" {
		t.Fatalf("AC4: first session %+v", first)
	}
	if second.Epoch != 2 || second.Seconds != 180 || second.Usage != nil {
		t.Fatalf("AC4: second session %+v", second)
	}
	total := u.Total
	if total.Sessions != 2 || total.Seconds != 270 || total.Usage == nil || total.Usage.InputTokens != 100 || *total.Usage.CostUSD != 0.5 {
		t.Fatalf("AC4: total %+v %+v", total, total.Usage)
	}
	if st := u.Stations[0]; st.Station != "fix" || st.Sessions != 2 || st.Seconds != 270 {
		t.Fatalf("AC4: station total %+v", st)
	}
	if all := x.state().SessionUsages(x.clock); all[id] == nil || all[id].Total.Seconds != 270 {
		t.Fatalf("AC4: the frame's usages %+v", all[id])
	}
	if round := x.state().SessionRound(id, "fix", 0); round != 2 {
		t.Fatalf("AC2: round %d after two sessions", round)
	}
}

func TestAC4ARunningSessionCountsItsTimeSoFar(t *testing.T) {
	x := driverFixture(t, "fix", 1)
	x.f.EventClock = func() time.Time { return x.clock }
	id := x.ids[0]
	if _, err := x.f.Claim("claude", Claim{Item: id}); err != nil {
		t.Fatal(err)
	}
	if err := x.f.RecordLaunch(id, 1, Run{Session: id, Launcher: "headless"}, map[string]string{"agent": "claude", "session": id}); err != nil {
		t.Fatal(err)
	}
	u := x.state().SessionUsage(id, x.clock.Add(42*time.Second))
	if u == nil || u.Sessions[0].Ended != "" || u.Sessions[0].Seconds != 42 || u.Total.Usage != nil {
		t.Fatalf("running session %+v", u)
	}
}
