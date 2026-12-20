package serverload

import (
	"context"
	"path/filepath"
)

func Measure(ctx context.Context, dir, commit string, l Limits) (*Result, string, error) {
	bin := filepath.Join(dir, "satelle-server")
	if err := Build(ctx, bin, commit); err != nil {
		return nil, "", err
	}
	lg, err := Generate(filepath.Join(dir, "ledger"), l)
	if err != nil {
		return nil, "", err
	}
	s, err := Start(ctx, bin, l)
	if err != nil {
		return nil, "", err
	}
	defer s.Close()
	r := &Result{Commit: commit, Events: lg.Events, StateBytes: lg.StateBytes, SeedBytes: lg.SeedBytes, CPUs: float64(s.NanoCPUs) / 1e9, MemoryLimit: s.MemoryLimit}
	took, err := Seed(ctx, s.URL, s.Tokens.Owner, lg)
	r.SeedTook = took
	r.Seeded(err, s.Memory(), s.Running(ctx))
	if len(r.Breaches) > 0 {
		return r, s.Logs(), nil
	}
	samples, err := Drive(ctx, s.URL, s.Tokens, lg.Stories, l)
	if err != nil {
		r.Breaches = append(r.Breaches, "traffic: "+err.Error())
		return r, s.Logs(), nil
	}
	r.Served(samples, l, s.Memory(), s.Running(ctx))
	return r, s.Logs(), nil
}
