package integration

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/pool"
)

type pairCheck struct {
	started, proceed chan struct{}
}

func (p *pairCheck) Run(in factory.RunInput) (factory.RunResult, error) {
	if in.Kind == "integration" {
		close(p.started)
		select {
		case <-p.proceed:
		case <-time.After(5 * time.Second):
			return factory.RunResult{}, errors.New("unrelated work could not proceed during integration")
		}
	}
	for _, repo := range []string{"self", "api"} {
		data, err := os.ReadFile(filepath.Join(in.Directory, repo, "version"))
		if err != nil || string(data) != "2" {
			return factory.RunResult{Evidence: fmt.Sprintf("missing version in %s: %s", repo, data)}, nil
		}
	}
	return factory.RunResult{Passed: true, Evidence: "both repositories contain version 2", Behaviors: []string{"aligned"}}, nil
}

func TestAutomaticSharedDelivery(t *testing.T) {
	t.Parallel()
	cfg := factory.DefaultConfig("pair", testutil.TempDir(t))
	cfg.Repositories["api"] = testutil.TempDir(t)
	cfg.Delivery = map[string]factory.Gate{}
	for _, op := range []string{"build", "integrate", "validate", "release", "close"} {
		cfg.Delivery[op] = factory.Gate{Automatic: true}
	}
	f, err := factory.Create(testutil.TempDir(t), cfg, factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	check := &pairCheck{make(chan struct{}), make(chan struct{})}
	f.Runner = check
	srv := httptest.NewTLSServer(pool.NewHandler(f, pool.WithCredentials(map[string]string{"worker": "test-only"})))
	defer srv.Close()
	client, err := pool.NewClient(srv.URL, pool.WithHTTPClient(srv.Client()), pool.WithClientCredentials("worker", "test-only"))
	if err != nil {
		t.Fatal(err)
	}
	do := func(actor string, c factory.Command) factory.Result {
		t.Helper()
		r, err := f.Do(actor, c)
		if err != nil {
			t.Fatalf("%s %#v: %v", actor, c, err)
		}
		return r
	}
	dispatch := factory.Command{Op: "dispatch", ID: "versions"}
	do("operator", factory.Command{Op: "goal", ID: "versions", Items: []string{"self", "api"},
		Options: []string{"aligned"}, Files: map[string]string{"aligned": "self,api"},
		Fields: map[string]string{"objective": "both repositories use version 2"}})
	for _, repo := range []string{"self", "api"} {
		do("worker", factory.Command{Op: "submit", ID: repo, Repo: repo, Fields: map[string]string{"intent": "version 2"}})
		do("worker", factory.Command{Op: "advance", ID: repo, Station: "plan"})
		item := do("worker", factory.Command{Op: "advance", ID: repo, Station: "code", Files: map[string]string{"version": "2"}}).Item
		if item.Files["version"] != "2" {
			t.Fatal("incorrect revision")
		}
		do("worker", factory.Command{Op: "advance", ID: repo, Station: "unit", Fields: map[string]string{"result": "pass"}, Evidence: "checked version=2 " + item.Revision})
		do("worker", factory.Command{Op: "advance", ID: repo, Station: "propose"})
		if _, err := f.Do("scheduler", dispatch); !errors.Is(err, factory.ErrIdle) {
			t.Fatalf("built before approval: %v", err)
		}
		do("reviewer", factory.Command{Op: "advance", ID: repo, Station: "approve", Revision: item.Revision})
	}
	do("scheduler", dispatch)
	done := make(chan error, 1)
	go func() {
		_, err := f.Do("tester", dispatch)
		done <- err
	}()
	select {
	case <-check.started:
	case err := <-done:
		t.Fatalf("integration didn't run: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("integration stalled")
	}
	_, err = client.Do("worker", factory.Command{Op: "submit", ID: "unrelated", Fields: map[string]string{"intent": "parallel work"}})
	close(check.proceed)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := f.Do("publisher", dispatch); !errors.Is(err, factory.ErrIdle) {
		t.Fatalf("published before independent validation: %v", err)
	}
	do("evaluator", dispatch)
	do("publisher", dispatch)
	do("evaluator", dispatch)
	s, err := client.Snapshot()
	if err != nil || !s.Goals["versions"].Closed || s.Items["unrelated"] == nil {
		t.Fatalf("authority lost an update: %v, %v", s, err)
	}
	if _, err := f.Do("scheduler", dispatch); !errors.Is(err, factory.ErrIdle) {
		t.Fatalf("scheduled a closed goal: %v", err)
	}
}
