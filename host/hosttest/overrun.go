package hosttest

import (
	"encoding/json"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
)

func (w *Trial) LeftDynamic(number int, less *cloud.Fewer, at time.Time) {
	w.T.Helper()
	text, err := json.Marshal(cloud.Load{At: at, Number: number, Most: number, Why: "it had them", Dynamic: true, Fewer: less})
	Must(w.T, err)
	Write(w.T, w.Runtime(factory.LoadFile), string(text))
}

func (m *Member) RaiseIn(id, workflow string) {
	m.T.Helper()
	Must(m.T, m.Book.Create(id, engine.Created{Title: id, Repository: "child", Workflow: workflow}, Ann))
}
