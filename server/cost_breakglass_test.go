package server_test

import (
	"encoding/json"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

func (r *costRun) breakGlassOps() {
	r.t.Helper()
	args, err := json.Marshal(hub.BreakGlassArgs{Why: "measured", For: time.Hour})
	if err != nil {
		r.t.Fatal(err)
	}
	r.command(r.person, hub.Command{Op: factory.OpBreakGlassOpen, Args: args})
	r.command(r.person, hub.Command{Op: factory.OpBreakGlassClose})
}
