//go:build serverload

package integration

import (
	"os"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/internal/serverload"
)

func TestAC1AC2AC4ServerLoadAtProductionScale(t *testing.T) {
	commit := strings.TrimSpace(git(t, repoRoot(t), "rev-parse", "HEAD"))
	r, logs, err := serverload.Measure(t.Context(), t.TempDir(), commit, serverload.Production)
	if err != nil {
		t.Fatalf("AC1: the load test could not run: %v", err)
	}
	record, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if path := os.Getenv(serverload.RecordEnv); path != "" {
		if err := os.WriteFile(path, append(record, '\n'), 0o644); err != nil {
			t.Fatalf("AC4: %v", err)
		}
	}
	t.Logf("AC4: %s\n%s", r.Notes(), record)
	for _, breach := range r.Breaches {
		t.Errorf("%s", breach)
	}
	if t.Failed() {
		t.Logf("satelle-server's log:\n%s", logs)
	}
}

func TestAC4StateReportsBatchedCostTheHubAFifthAtProductionScale(t *testing.T) {
	commit := strings.TrimSpace(git(t, repoRoot(t), "rev-parse", "HEAD"))
	r, logs, err := serverload.MeasureReports(t.Context(), t.TempDir(), commit, serverload.Production, serverload.ProductionMix)
	if err != nil {
		t.Fatalf("AC4: the reports could not be measured: %v\n%s", err, logs)
	}
	t.Logf("AC4: %s", r.Notes())
	if breach := r.Breach(); breach != "" {
		t.Errorf("AC4: %s", breach)
	}
}
