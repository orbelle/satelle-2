package gate

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/orbelle/satelle/v2/factory"
)

const RecordsEnv = "SATELLE_RECORDS"

type recordsKey struct{}

func WithRecords(ctx context.Context, records []factory.RecordBody) context.Context {
	return context.WithValue(ctx, recordsKey{}, records)
}

func RecordsOf(ctx context.Context) ([]factory.RecordBody, bool) {
	r, ok := ctx.Value(recordsKey{}).([]factory.RecordBody)
	return r, ok
}

func Tree(r factory.CheckResult) string { return cmp.Or(r.Revision, r.Base) }

func presentedRecords(ctx context.Context, s *factory.State, blob func(string) ([]byte, error), id string) (context.Context, error) {
	found, ok := s.PresentedRecords(id)
	if !ok {
		return ctx, fmt.Errorf("%s has no records presented at its station; satelle done presents them", id)
	}
	bodies, err := factory.ReadRecords(blob, found)
	if err != nil {
		return ctx, err
	}
	return WithRecords(ctx, bodies), nil
}

func recordsEnv(ctx context.Context, scratch string, env []string) ([]string, error) {
	records, ok := RecordsOf(ctx)
	if !ok {
		return env, nil
	}
	dir := filepath.Join(scratch, "records")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return env, err
	}
	for _, r := range records {
		if !factory.ValidRecordName(r.Name) {
			return env, fmt.Errorf("record name %q is not a record name", r.Name)
		}
		if err := os.WriteFile(filepath.Join(dir, r.Name), r.Body, 0o444); err != nil {
			return env, err
		}
	}
	return append(env, RecordsEnv+"="+dir), nil
}
