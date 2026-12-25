package pages

import (
	"net/http"
	"slices"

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

func (p page) Wanted() table {
	t := p.table("process", "No request about the process is open.")
	t.Name = "Requests about the process"
	t.lists([]string{"ID", "Step", "Who", "Source", "Title", "Category", "Age"})
	t.Class += " wished"
	for _, it := range p.Content.(wanted).Open {
		e, known := p.kept.placed[it.ID]
		if !known {
			e = placed{it: it}
		}
		r, step := p.row(it.ID, ""), p.stopped(it, p.label(it, ofStep, it.Step))
		cue, says := p.wantedNow(it.ID)
		r.Key = "s-" + it.ID
		r.Cells = []cell{{Class: "id", ID: it.ID}, {Class: "stage", Badge: &step, Label: ofStep.name()}, {Class: "who", Names: p.awaited(e), Label: "who", Cue: cue}, {Class: "source", Text: it.Asker()},
			{Class: "says", Turn: p.name(e)}, {Class: "category", Chips: p.category(it)}, {Class: "updated", Ago: it.Raised.At}}
		if r.Open {
			r.Fields, r.Sent, r.Do = p.wished(it, p.kept.done(it)), p.Sent(it.ID), p.Declines(it.ID)
			if says != "" {
				r.Fields = append([]field{{Label: "What was sent", Class: "words", Text: says}}, r.Fields...)
			}
			r.Leads = point{Href: p.Story(it.ID), Text: "Open the request"}
		}
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) wantedNow(id string) (cue, says string) {
	for _, a := range slices.Concat(p.of(cloud.AboutProcess), p.of(id)) {
		if a.What != cloud.ActDecline && (a.What != cloud.ActTake || !slices.Contains(a.Items, id)) {
			continue
		}
		switch s := p.sent(a); s.State {
		case stateWaits:
			cue, says = "sent", "waits for a machine: "+s.Says()
		case stateRefused:
			cue, says = "refused", s.Says()+" was refused: "+s.Why
		default:
			cue, says = "", ""
		}
	}
	return cue, says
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
