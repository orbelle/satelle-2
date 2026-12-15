package worker_test

import (
	"context"
	"errors"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/testutil"
	"github.com/orbelle/satelle/v2/worker"
)

func TestWorkerContainsAdapterFault(t *testing.T) {
	f, err := factory.Create(testutil.TempDir(t), factory.DefaultConfig("line", testutil.TempDir(t)), factory.DefaultAuthority())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if _, err := f.Do("worker", factory.Command{Op: "submit", ID: id, Fields: map[string]string{"intent": "make a plan"}}); err != nil {
			t.Fatal(err)
		}
	}
	w := worker.Worker{Authority: f, Actor: "worker2", Run: func(ctx context.Context, it factory.Item) (factory.Command, error) {
		if it.ID == "a" {
			return factory.Command{}, errors.New("adapter failed")
		}
		// A mistaken item address is ignored: only the lease can be used.
		return factory.Command{Op: "advance", ID: "a", Station: "code", Fields: map[string]string{"plan": "update text"}, Evidence: "planned"}, nil
	}}
	w.Once(t.Context())
	if _, err := w.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, err := f.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Items["a"].Hold == nil || s.Items["a"].Lease != nil || s.Items["b"].Station != "code" {
		t.Fatalf("wrong containment: a=%+v b=%+v", s.Items["a"], s.Items["b"])
	}
}
