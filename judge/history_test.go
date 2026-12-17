package judge

import (
	"reflect"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/factory/historytest"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/kernel"
	"github.com/orbelle/satelle/v2/policy"
)

func TestAC4TheJudgeReadsTheSameOnTheActiveSetAndPinnedEvents(t *testing.T) {
	x := historytest.Build(t, testutil.TempDir(t))
	full, reduced := historytest.Snapshot(t, x)
	for _, host := range []string{"nuc", "elsewhere"} {
		a, b := waitsOn(full, host), waitsOn(reduced, host)
		if !reflect.DeepEqual(a, b) || a["codex"] == "" {
			t.Fatalf("AC4: waits on %s: full %v reduced %v", host, a, b)
		}
	}
	p := &policy.Policy{}
	p.Agents = map[string]kernel.Agent{"dev": {Family: "fixture"}}
	flow := historytest.Process().Workflows["delivery"]
	suiteOf := func(s *factory.State) *suite {
		return &suite{p: p, state: s, item: s.Items[x.Leased], reset: map[string]time.Time{}}
	}
	fa, errA := suiteOf(full).performers(flow)
	fb, errB := suiteOf(reduced).performers(flow)
	if errA != nil || errB != nil || !reflect.DeepEqual(fa, fb) || !fa["fixture"] {
		t.Fatalf("AC4: performers: full %v %v reduced %v %v", fa, errA, fb, errB)
	}
	r := &factory.CheckResult{Gate: "review", Round: 1}
	pa, va := suiteOf(full).history(r)
	pb, vb := suiteOf(reduced).history(r)
	if !reflect.DeepEqual(pa, pb) || !reflect.DeepEqual(va, vb) {
		t.Fatalf("AC4: verdict history differs: %+v %+v / %+v %+v", pa, va, pb, vb)
	}
}
