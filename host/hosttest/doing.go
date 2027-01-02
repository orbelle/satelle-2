package hosttest

import (
	"os"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) Puts(event uint64, c *factory.Child) *factory.Child {
	w.T.Helper()
	if c.Session != "" {
		Must(w.T, os.MkdirAll(w.SessionDir(c.Session), 0o755))
		Must(w.T, c.Hears(w.Base(), nil, nil))
		w.T.Cleanup(func() { c.Log.Close() })
	}
	w.Share.Mu.Lock()
	defer w.Share.Mu.Unlock()
	w.Share.Hands = append(w.Share.Hands, &factory.Hand{F: w.Base(), Action: engine.Action{Item: "sto_1"}, Lease: cloud.Lease{Event: event}, Phase: factory.AtProcess, Child: c})
	w.T.Cleanup(func() { w.Share.Hands = nil })
	return c
}

func (w *Trial) AgentIs(program string) *factory.Child {
	w.T.Helper()
	return &factory.Child{Session: factory.NewUUID(), Agent: factory.Agent{Program: program}, Answer: factory.Answer{Calls: map[string]string{}}}
}

func Prints(c *factory.Child, line string) { c.Outs[0].Lines.Write([]byte(line + "\n")) }
