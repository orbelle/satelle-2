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
	t.lists()
	for _, it := range p.Content.(wanted).Open {
		e, known := p.kept.placed[it.ID]
		if !known {
			e = placed{it: it}
		}
		r := p.row(it.ID, cloud.StoryAt(it.ID), p.name(e))
		cue, _ := p.wantedNow(it.ID)
		r.Key = "s-" + it.ID
		r.Cells = inPlaces(cell{ID: it.ID}, plain(p.stopped(it, p.label(it, ofStep, it.Step))), cell{Names: p.awaited(e), Cue: cue}, r.Cells[0], p.age(it.Raised.At))
		t.Rows = append(t.Rows, r)
	}
	return t
}

func (p page) aboutProcess(it *engine.Item) (fields []field) {
	if _, says := p.wantedNow(it.ID); says != "" {
		fields = []field{{Label: "What was sent", Class: "words", Text: says}}
	}
	return append(fields, field{Label: "Who asked", Text: it.Asker()})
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

func (p page) Declines(it *engine.Item) []form {
	if !it.Process || it.Ended || !p.may(engine.RightManage) {
		return nil
	}
	return []form{p.form(cloud.Act{What: cloud.ActDecline, About: it.ID})}
}

func (p page) Became(it *engine.Item) string { return engine.Became(p.state, it) }
