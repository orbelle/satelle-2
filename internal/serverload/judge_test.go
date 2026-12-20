package serverload

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func steady(l Limits, took time.Duration) []Sample {
	var out []Sample
	for at := time.Duration(0); at < l.Run; at += l.Command {
		out = append(out, Sample{Who: "driver", Kind: KindCommand, At: at, Took: took})
	}
	for at := time.Duration(0); at < l.Run; at += l.Renew {
		out = append(out, Sample{Who: "driver", Kind: KindRenew, At: at, Took: took})
	}
	for at := time.Duration(0); at < l.Run; at += l.Wait {
		out = append(out, Sample{Who: "tui1", Kind: KindPoll, At: at, Took: l.Wait + took, Allowance: l.Wait})
	}
	return append(out, Sample{Who: "tui1", Kind: KindPage, Took: 3 * took})
}

func judged(samples []Sample, mem Memory, running bool) *Result {
	r := &Result{MemoryLimit: Production.Memory}
	r.Served(samples, Production, mem, running)
	return r
}

func TestAC2TrafficWithinItsLimitsBreaksNone(t *testing.T) {
	r := judged(steady(Production, 80*time.Millisecond), Memory{Peak: 200 << 20, Samples: 600}, true)
	if len(r.Breaches) != 0 {
		t.Fatalf("AC2: %v", r.Breaches)
	}
	if r.Commands != 300 || r.P50 != 80*time.Millisecond || r.P95 != 80*time.Millisecond || r.Max != 240*time.Millisecond || r.First != r.Last {
		t.Fatalf("AC2: %+v", r)
	}
}

func TestAC2JudgeNamesTheLimitEachBreachBroke(t *testing.T) {
	l := Production
	for name, tc := range map[string]struct {
		edit func([]Sample) []Sample
		want []string
	}{
		"p95": {func(s []Sample) []Sample {
			for i := range s {
				if s[i].Kind == KindCommand && i%10 == 0 {
					s[i].Took = 1200 * time.Millisecond
				}
			}
			return s
		}, []string{"p95:", "1.2s", "not under its limit of 1s"}},
		"max": {func(s []Sample) []Sample {
			return append(s, Sample{Who: "driver", Kind: KindRenew, At: 3 * time.Minute, Took: 6 * time.Second})
		}, []string{"max:", "driver renew at 3m0s took 6s", "over the limit of 5s"}},
		"poll": {func(s []Sample) []Sample {
			return append(s, Sample{Who: "tui2", Kind: KindPoll, At: time.Minute, Took: l.Wait + 7*time.Second, Allowance: l.Wait})
		}, []string{"max:", "tui2 poll at 1m0s took 7s beyond its wait", "over the limit of 5s"}},
		"drift": {func(s []Sample) []Sample {
			for i := range s {
				if s[i].Who == "driver" && s[i].At >= 9*time.Minute {
					s[i].Took = 130 * time.Millisecond
				}
			}
			return s
		}, []string{"drift:", "130ms", "62% over the first 1m0s's 80ms", "over the limit of 50%"}},
		"errors": {func(s []Sample) []Sample {
			return append(s, Sample{Who: "driver", Kind: KindCommand, At: 2 * time.Minute, Err: "503 unavailable"})
		}, []string{"errors: 1 of", "over the limit of none", "driver command at 2m0s: 503 unavailable"}},
	} {
		r := judged(tc.edit(steady(l, 80*time.Millisecond)), Memory{Peak: 200 << 20, Samples: 600}, true)
		got := strings.Join(r.Breaches, "\n")
		if len(r.Breaches) != 1 {
			t.Errorf("AC2 %s: breaches %q, want one", name, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("AC2 %s: %q does not name %q", name, got, want)
			}
		}
	}
}

func TestAC1SeedFailureAndMemoryAreBreachesNamingTheLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		mem     Memory
		running bool
		want    string
	}{
		"seed":    {errors.New("413 too large"), Memory{Peak: 100 << 20, Samples: 5}, true, "seed: the seed of 30000 events and 500.0 MiB failed: 413 too large"},
		"oom":     {nil, Memory{Peak: 900 << 20, OOMKills: 1, Samples: 5, Misses: 1, Miss: "gone"}, false, "memory: satelle-server was killed out of memory during the seed, over its limit of 1024.0 MiB"},
		"peak":    {nil, Memory{Peak: 1 << 30, Samples: 5}, true, "memory: satelle-server's memory peaked at 1024.0 MiB, not under its limit of 1024.0 MiB"},
		"stopped": {nil, Memory{Peak: 100 << 20, Samples: 5}, false, "memory: satelle-server stopped during the seed"},
	} {
		r := &Result{Events: 30000, SeedBytes: 500 << 20, MemoryLimit: 1 << 30}
		r.Seeded(tc.err, tc.mem, tc.running)
		if len(r.Breaches) != 1 || r.Breaches[0] != tc.want {
			t.Errorf("AC1 %s: %q, want %q", name, r.Breaches, tc.want)
		}
	}
	r := &Result{Events: 30000, SeedBytes: 500 << 20, MemoryLimit: 1 << 30}
	r.Seeded(nil, Memory{Peak: 300 << 20, Samples: 5}, true)
	if len(r.Breaches) != 0 || r.MemoryPeak != 300<<20 {
		t.Errorf("AC1: a seed under the limit: %+v", r)
	}
}

func TestAC1MemoryIsReadFromTheContainersCgroup(t *testing.T) {
	anon, kills := cgroupMemory("anon 52428800\nfile 900000000\nkernel 1000\nlow 0\nhigh 0\nmax 3\noom 1\noom_kill 1\n")
	if anon != 52428800 || kills != 1 {
		t.Fatalf("AC1: anon %d, oom kills %d", anon, kills)
	}
}

func TestAC4RecordCarriesP50P95MaxAndMemoryPeak(t *testing.T) {
	r := judged(steady(Production, 80*time.Millisecond), Memory{Peak: 210 << 20, Samples: 600}, true)
	r.Commit, r.Events, r.StateBytes, r.SeedBytes, r.SeedTook, r.CPUs = "abc123", 30000, 3<<20+1, 540<<20, 95*time.Second, 0.25
	b, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"commit": "abc123", "p50_ns": float64(80 * time.Millisecond), "p95_ns": float64(80 * time.Millisecond),
		"max_ns": float64(240 * time.Millisecond), "memory_peak_bytes": float64(210 << 20), "memory_reads": float64(600), "events": float64(30000),
	} {
		if got[key] != want {
			t.Errorf("AC4: the record's %s is %v, want %v", key, got[key], want)
		}
	}
	if breaches, ok := got["breaches"].([]any); !ok || len(breaches) != 0 {
		t.Errorf("AC4: the record's breaches are %v, want an empty list", got["breaches"])
	}
	want := "Server load (30000 events, 3.0 MiB folded state, 540.0 MiB seed in 1m35s; 1 CPU at 25%, 1024.0 MiB): commands p50 80ms, p95 80ms; slowest request 240ms; memory peak 210.0 MiB."
	if got["notes"] != want || r.Notes() != want {
		t.Errorf("AC4: the notes are %q, want %q", got["notes"], want)
	}
}

func TestAC1AC4MemoryNotReadIsABreachNotAZeroPeak(t *testing.T) {
	const unread = "open /sys/fs/cgroup/x/memory.stat: no such file or directory"
	for name, tc := range map[string]struct {
		seed, traffic Memory
		want          []string
	}{
		"seed unread": {Memory{Misses: 40, Miss: unread}, Memory{},
			[]string{"memory: no reading of satelle-server's memory was taken during the seed", "limit of 1024.0 MiB", unread}},
		"seed gaps": {Memory{Peak: 100 << 20, Samples: 30, Misses: 10, Miss: unread}, Memory{},
			[]string{"memory: 10 of 40 readings of satelle-server's memory failed during the seed", unread}},
		"traffic unread": {Memory{Peak: 100 << 20, Samples: 30}, Memory{Peak: 100 << 20, Samples: 30, Misses: 600, Miss: unread},
			[]string{"memory: no reading of satelle-server's memory was taken during the traffic", unread}},
		"traffic gaps": {Memory{Peak: 100 << 20, Samples: 30}, Memory{Peak: 100 << 20, Samples: 620, Misses: 3, Miss: unread},
			[]string{"memory: 3 of 593 readings of satelle-server's memory failed during the traffic", unread}},
	} {
		r := &Result{Events: 30000, SeedBytes: 500 << 20, MemoryLimit: 1 << 30}
		r.Seeded(nil, tc.seed, true)
		if tc.traffic != (Memory{}) {
			r.Served(steady(Production, 80*time.Millisecond), Production, tc.traffic, true)
		}
		got := strings.Join(r.Breaches, "\n")
		if len(r.Breaches) != 1 {
			t.Errorf("AC1 %s: breaches %q, want one", name, got)
		}
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("AC1 %s: %q does not name %q", name, got, want)
			}
		}
	}
}

func TestAC2AFailedRequestBeyondTheLimitCountsTowardTheSlowest(t *testing.T) {
	s := append(steady(Production, 80*time.Millisecond), Sample{Who: "driver", Kind: KindCommand, At: 9*time.Minute + 50*time.Second, Took: 35 * time.Second, Err: "context deadline exceeded"})
	r := judged(s, Memory{Peak: 200 << 20, Samples: 600}, true)
	got := strings.Join(r.Breaches, "\n")
	for _, want := range []string{"errors: 1 of", "context deadline exceeded", "max: driver command at 9m50s took 35s", "over the limit of 5s"} {
		if !strings.Contains(got, want) {
			t.Errorf("AC2: %q does not name %q", got, want)
		}
	}
}

func TestAC2NoDriverRequestInTheLastMinuteIsADriftBreach(t *testing.T) {
	var s []Sample
	for _, x := range steady(Production, 80*time.Millisecond) {
		if x.Who != "driver" || x.At < 9*time.Minute {
			s = append(s, x)
		}
	}
	r := judged(s, Memory{Peak: 200 << 20, Samples: 600}, true)
	got := strings.Join(r.Breaches, "\n")
	if len(r.Breaches) != 1 || !strings.Contains(got, "drift: the driver completed no request in the first or the last 1m0s") {
		t.Errorf("AC2: breaches %q, want one naming the drift", got)
	}
}
