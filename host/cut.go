package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	cutFolder = "cut"
	ofNote    = ".json"
)

type notLeading struct{ error }

func (n notLeading) Unwrap() error { return n.error }

type cut struct {
	Item   string `json:"item"`
	Event  uint64 `json:"event"`
	Reason string `json:"reason"`
}

func (c cut) of(a engine.Action) bool { return a.Prime && a.Item == c.Item && a.Event() == c.Event }

func (f *Factory) markOf(run string) string { return f.runtime(cutFolder, filepath.Base(run)) }

func (f *Factory) marks(by Caller, refused error) error {
	if by.run == "" || !errors.As(refused, new(notLeading)) && (by.Wish == 0 || !errors.As(refused, new(Away))) {
		return refused
	}
	err := os.MkdirAll(f.runtime(cutFolder), 0o700)
	if err == nil {
		err = writeSynced(f.markOf(by.run), []byte(short(refused.Error())))
	}
	return errors.Join(refused, err)
}

func (f *Factory) refusedIn(h *hand, a engine.Action, r engine.Report) string {
	if h.at() == nil || !a.Prime || a.Gate != "" || r.Verdict == engine.Passed {
		return ""
	}
	said, _ := os.ReadFile(f.markOf(h.at().file))
	return string(said)
}

func (f *Factory) cutOff(h *hand, a engine.Action, r engine.Report) (engine.Report, bool) {
	if h.at() != nil {
		defer os.Remove(f.markOf(h.at().file))
	}
	refused := f.refusedIn(h, a, r)
	if refused == "" {
		return r, false
	}
	why := fmt.Sprintf("the lead moved away from %s while the step ran: %s", cloud.Short(f.me(), f.role.known()), refused)
	data, err := json.Marshal(cut{a.Item, a.Event(), why})
	if err == nil {
		err = writeSynced(f.runtime(cutFolder, fmt.Sprint(a.Event())+ofNote), data)
	}
	if err != nil {
		f.tell(fmt.Sprintf("why the work of %s at %s ended cannot be written for the next prime: %v", a.Item, a.Step, err))
	}
	return engine.Report{Verdict: engine.Cannot, Reason: why, Lost: why}, true
}

func (f *Factory) cuts() (list []cut) {
	files, _ := filepath.Glob(f.runtime(cutFolder, "*"+ofNote))
	for _, file := range files {
		var c cut
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &c) == nil {
			list = append(list, c)
		}
	}
	return list
}

func (f *Factory) isCut(a engine.Action) bool {
	return slices.ContainsFunc(f.cuts(), func(c cut) bool { return c.of(a) })
}

func cutOn(h cloud.Host, a engine.Action) string {
	o, _ := offered(h)
	if i := slices.IndexFunc(o.Cut, func(c cut) bool { return a.Worker == h.Worker() && c.of(a) }); i >= 0 {
		return o.Cut[i].Reason
	}
	return ""
}

func (f *Factory) dropCuts(j *joined) error {
	list := f.cuts()
	if len(list) == 0 {
		return nil
	}
	open := f.Book.Begun(func(engine.Action) bool { return true })
	if last, err := f.store.last(); err != nil || last != j.Sent {
		return err
	}
	for _, c := range list {
		if !slices.ContainsFunc(open, c.of) {
			os.Remove(f.runtime(cutFolder, fmt.Sprint(c.Event)+ofNote))
		}
	}
	return nil
}

func (f *Factory) endsCut(goes func(engine.Action) bool) error {
	for _, c := range f.cuts() {
		for _, a := range f.Book.Begun(c.of) {
			if goes(a) {
				continue
			}
			var refused engine.Refusal
			if err := f.Book.LapseBut(a.Item, a.Worker, c.Reason, satelle, func(o engine.Action) bool { return !c.of(o) }); err != nil && !errors.As(err, &refused) {
				return err
			}
		}
	}
	return nil
}

func (f *Factory) dropMarks(running []string) {
	files, _ := filepath.Glob(f.runtime(cutFolder, "*"))
	for _, file := range files {
		if filepath.Ext(file) != ofNote && !slices.ContainsFunc(running, func(run string) bool { return f.markOf(run) == file }) {
			os.Remove(file)
		}
	}
}
