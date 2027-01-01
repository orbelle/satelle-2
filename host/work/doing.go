package work

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/host/factory"
)

const DoingFile = "doing.json"

type Did struct {
	What      string
	At, Heard time.Time
}

type doingNow struct {
	At   time.Time
	Does []factory.Doing
}

func (f *Factory) NoteDoing() error {
	now := time.Now()
	does := f.Doing(now)
	if len(does) == 0 {
		if err := os.Remove(f.Runtime(DoingFile)); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	text, err := json.Marshal(doingNow{now, does})
	if err != nil {
		return err
	}
	part := f.Runtime("doing.part")
	return errors.Join(factory.WriteFile(part, string(text)), os.Rename(part, f.Runtime(DoingFile)))
}

func (f *Factory) did(h cloud.Host, here bool) map[uint64]Did {
	now := doingNow{At: h.Seen}
	if here {
		data, _ := os.ReadFile(f.Runtime(DoingFile))
		json.Unmarshal(data, &now)
	} else {
		var said factory.Offer
		json.Unmarshal(h.Offer, &said)
		now.Does = said.Does
	}
	all := map[uint64]Did{}
	for _, d := range now.Does {
		before := func(ago int64) time.Time { return now.At.Add(-time.Duration(ago) * time.Millisecond) }
		all[d.Event] = Did{d.What, before(d.Ago), before(d.Heard)}
	}
	return all
}

func (f *Factory) Sees(l Live, h cloud.Host, here bool) {
	all := f.did(h, here)
	for _, v := range l.Views {
		for _, e := range v.Entries {
			for _, w := range e.Runs {
				if d, ok := all[w.Event]; ok && f.WorksAt(w.Worker) == h.ID {
					l.Does[w.Event] = d
				}
			}
		}
	}
}
