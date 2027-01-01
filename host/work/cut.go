package work

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (f *Factory) refusedIn(h *factory.Hand, a engine.Action, r engine.Report) string {
	if h.At() == nil || !a.Prime || a.Gate != "" || r.Verdict == engine.Passed {
		return ""
	}
	said, _ := os.ReadFile(f.MarkOf(h.At().File))
	return string(said)
}

func (f *Factory) cutOff(h *factory.Hand, a engine.Action, r engine.Report) (engine.Report, bool) {
	if h.At() != nil {
		defer os.Remove(f.MarkOf(h.At().File))
	}
	refused := f.refusedIn(h, a, r)
	if refused == "" {
		return r, false
	}
	why := fmt.Sprintf("the lead moved away from %s while the step ran: %s", cloud.Short(f.Me(), f.Role.Known()), refused)
	data, err := json.Marshal(factory.Cut{Item: a.Item, Event: a.Event(), Reason: why})
	if err == nil {
		err = factory.WriteSynced(f.Runtime(factory.CutFolder, fmt.Sprint(a.Event())+factory.OfNote), data)
	}
	if err != nil {
		f.Say(fmt.Sprintf("why the work of %s at %s ended cannot be written for the next prime: %v", a.Item, a.Step, err))
	}
	return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}, true
}
