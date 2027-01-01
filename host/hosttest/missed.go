package hosttest

import (
	"context"
	"time"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Answers(program string, s factory.AgentSession) engine.Report {
	w.T.Helper()
	return w.Runner(func(ctx context.Context, _ engine.Action) (engine.Report, error) {
		return w.AskAgent(ctx, factory.Agent{Program: program, Limit: engine.Duration(time.Minute)}, s, nil), nil
	}).Run(w.T.Context(), engine.Action{Kind: engine.KindCold, Item: "sto_1", Gate: "g", Revision: engine.Revision{ID: "a"}})
}
