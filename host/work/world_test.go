package work_test

import (
	"context"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/work"
)

func verdictOf(v engine.Verdict) work.Runner {
	return func(context.Context, engine.Action) (engine.Report, error) { return engine.Report{Verdict: v}, nil }
}
