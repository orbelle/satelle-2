package pages

import (
	"net/http"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const atProcess = cloud.AboutProcess

type wanted struct {
	at   string
	Open []*engine.Item
}

func (w wanted) here() string { return w.at }

func (w wanted) about() []string {
	about := []string{cloud.AboutProcess}
	for _, it := range w.Open {
		about = append(about, it.ID)
	}
	return about
}

func process(k *kept, _ *http.Request) (string, any, bool) {
	open := engine.AboutProcess(k.state)
	return "Requests about the process", wanted{k.to(atProcess), open}, len(open) != 0 || k.applied.TakesProcess()
}

func (p page) Takes() []form {
	if !p.may(engine.RightManage) || p.kept.rules().Applies == nil {
		return nil
	}
	return []form{p.form(cloud.Act{What: cloud.ActTake, About: cloud.AboutProcess})}
}

func (p page) Declines(id string) []form {
	if !p.may(engine.RightManage) {
		return nil
	}
	return []form{p.form(cloud.Act{What: cloud.ActDecline, About: id})}
}

func (p page) Became(it *engine.Item) string { return engine.Became(p.state, it) }
