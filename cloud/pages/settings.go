package pages

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	settingField = "set."
	notTakenYet  = "The prime has not taken over the values of the files yet, so nothing is changed here."
)

type settings struct {
	Heading string
	Says    string
	Row     string
	Lines   []setting
	Sent    []sent
	Form    *form
	about   string
	at      string
}

type setting struct {
	Key    string
	Label  string
	Value  string
	Note   string
	Set    *engine.RunningValue
	Own    bool
	Choice bool
	Hint   string
}

func yes(value string) string {
	if value == "true" {
		return "yes"
	}
	return "no"
}

func (p page) stories(m machine) string {
	r := p.applied.Runs()
	if m.Host.Machine == "" || !r.Taken {
		return none
	}
	return heldDown(r, m.Host.Machine)
}

func heldDown(r engine.Running, machine string) string {
	most, upTo := r.Stories(machine)
	if most != engine.Dynamic {
		most = r.Most(machine)
	}
	return engine.StoriesSaid(most, upTo)
}

func (p page) setting(k engine.RunningKey, key, label, machine, said string) setting {
	r := p.applied.Runs()
	s := setting{Key: key, Label: label, Value: r.Value(key, machine), Note: "the usual value", Choice: k.Kind.Says == engine.RunningEither.Says, Hint: k.Kind.Says}
	if v, set := r.Of(key, machine); set {
		s.Set, s.Own = &v, v.Machine == machine
		if s.Note = "of every machine"; machine != "" && s.Own {
			s.Note = "of this machine"
		} else if !k.OfMachine() {
			s.Note = "of the factory"
		}
	}
	if key == engine.RunningMax {
		s = p.storiesSet(r, s, machine)
	}
	if key == engine.RunningType {
		s = typeSet(r, s, machine, said)
	}
	switch {
	case s.Value == "":
		s.Value, s.Note = "not set", ""
	case s.Choice:
		s.Value = yes(s.Value)
	}
	return s
}

func (p page) storiesSet(r engine.Running, s setting, machine string) setting {
	most, upTo := r.Stories(machine)
	_, of := r.InFile(machine)
	_, written := r.Written[of]
	switch {
	case s.Set != nil && !r.Counts(*s.Set, machine):
		s.Note = "instead of " + s.Set.Value + ", held down by " + engine.MachinesFile + ", " + s.Note
	case s.Set == nil && written:
		s.Note = "from " + engine.MachinesFile
	}
	s.Value = heldDown(r, machine)
	if said := engine.StoriesSaid(most, upTo); said != s.Value {
		s.Note = "instead of " + said + ", held down by " + engine.RunningLimit + ", " + s.Note
	}
	return s
}

func typeSet(r engine.Running, s setting, machine, said string) setting {
	from := ""
	switch s.Value, from = r.Type(machine, said); from {
	case engine.MachinesFile:
		s.Note = "from " + engine.MachinesFile
	case engine.FromAMachine:
		s.Note = "said by the machine when it joined"
	}
	return s
}

func (p page) limitOf(s setting, name string) setting {
	def := p.applied.Remotes()[name]
	if !def.Limited {
		return s
	}
	s.Note, s.Value = "from "+engine.RemotesFile, fmt.Sprint(def.Most)
	if s.Set != nil {
		s.Note = "instead of " + s.Set.Value + ", held down by " + engine.RemotesFile + ", of the factory"
	}
	return s
}

func labelOf(key string) string {
	switch key {
	case engine.RunningMax:
		return "Max stories"
	case engine.RunningType:
		return "Machine type"
	}
	return key
}

func (p page) askedToSet(about string) []sent {
	return slices.DeleteFunc(p.Sent(about), func(s sent) bool { return s.What != cloud.ActSetting })
}

func waiting(blocks []settings) bool {
	return slices.ContainsFunc(blocks, func(b settings) bool {
		return slices.ContainsFunc(b.Sent, func(s sent) bool { return s.State == stateWaits })
	})
}

func (p page) offered(row string, blocks ...settings) []settings {
	for i := range blocks {
		blocks[i].Row = row
		blocks[i].Sent = p.askedToSet(blocks[i].about)
	}
	blocks = slices.DeleteFunc(blocks, func(s settings) bool { return s.Says == "" && len(s.Lines)+len(s.Sent) == 0 })
	if waiting(blocks) || !p.may(engine.RightAnswer) {
		return blocks
	}
	for i, b := range blocks {
		if len(b.Lines) != 0 {
			f := p.form(cloud.Act{What: cloud.ActSetting, About: b.about, At: b.at})
			blocks[i].Form = &f
		}
	}
	return blocks
}

func (p page) settingsOf(m machine) []settings {
	if m.Host.Machine == "" {
		return nil
	}
	own := settings{Heading: "Running settings", about: cloud.AboutMachine(m.Host.Machine), at: m.Host.Machine}
	every := settings{Heading: "For every machine without a value of its own", about: cloud.AboutMachines}
	if !p.applied.Running.Taken {
		own.Says = notTakenYet
		return p.offered(m.key(), own)
	}
	for _, k := range engine.RunningKeys {
		if !k.OfMachine() {
			continue
		}
		own.Lines = append(own.Lines, p.setting(k, k.Name, labelOf(k.Name), m.Host.Machine, m.Host.Type()))
		if _, set := p.applied.Running.Own(k.Name, ""); set {
			every.Lines = append(every.Lines, p.setting(k, k.Name, labelOf(k.Name), "", ""))
		}
	}
	return p.offered(m.key(), own, every)
}

func (p page) settingsOfRemote(row string, r engine.RemoteStanding) []settings {
	own := settings{Heading: "Running settings", Says: r.String(), about: cloud.AboutRemote(r.Name)}
	if !p.applied.Running.Taken {
		own.Says += ". " + notTakenYet
		return p.offered(row, own)
	}
	for _, k := range engine.RunningKeys {
		label := map[string]string{engine.RemoteOn(engine.AnyRemote): "On", engine.RemoteLimit(engine.AnyRemote): "Limit"}[k.Name]
		if label == "" {
			continue
		}
		s := p.setting(k, k.Of([]string{r.Name})[0], label, "", "")
		if s.Key == engine.RemoteLimit(r.Name) {
			s = p.limitOf(s, r.Name)
		}
		own.Lines = append(own.Lines, s)
	}
	return p.offered(row, own)
}

func postedSettings(r *http.Request) (all []cloud.Setting) {
	for _, name := range slices.Sorted(maps.Keys(r.PostForm)) {
		if key, is := strings.CutPrefix(name, settingField); is {
			if to := strings.TrimSpace(r.PostForm.Get(name)); to != "" {
				all = append(all, cloud.Setting{Key: key, To: to})
			}
		}
	}
	for _, key := range r.PostForm["back"] {
		all = append(all, cloud.Setting{Key: key})
	}
	return all
}

func (k *kept) judgeSettings(a cloud.Act) error {
	var changes []engine.RunningChange
	for _, s := range a.Settings {
		changes = append(changes, engine.RunningChange{Key: s.Key, To: s.To})
	}
	changes, err := engine.PlainRunning(changes, a.At, slices.Sorted(maps.Keys(k.applied.Remotes())))
	if err == nil {
		err = k.applied.Within(changes)
	}
	var refused engine.Refusal
	if errors.As(err, &refused) {
		return cloud.Refuse(http.StatusBadRequest, "%s.", err)
	}
	return err
}

func settingAct(a cloud.Act) string {
	var said []string
	for _, s := range a.Settings {
		if s.To == "" {
			said = append(said, "take back "+s.Key)
		} else {
			said = append(said, "set "+s.Key+" to "+s.To)
		}
	}
	text := strings.Join(said, ", ")
	if a.At != "" {
		text += " on " + a.At
	}
	return text
}
