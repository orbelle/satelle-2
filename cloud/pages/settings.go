package pages

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	notTakenYet = "The orchestrator has not taken over the values of the files yet."
	saidAtJoin  = "said by the machine when it joined"
)

type settings struct {
	Heading string
	Says    string
	Lines   []setting
}

type setting struct {
	Label string
	Value string
	Note  string
	Set   *engine.RunningValue
	Else  string
}

func (p page) stories(m machine) string {
	r := p.applied.Runs()
	if m.Host.Machine == "" || !r.Taken {
		return none
	}
	if most, _ := r.Stories(m.Host.Machine, m.Host.MaxStories()); most == engine.Dynamic {
		return engine.StoriesSaid(most, 0)
	}
	return fmt.Sprint(r.Most(m.Host.Machine, m.Host.MaxStories()))
}

func (p page) machineType(m machine) string {
	r := p.applied.Runs()
	if m.Host.Machine == "" || !r.Taken {
		return none
	}
	value, _ := r.Type(m.Host.Machine, m.Host.Type())
	return value
}

func heldDown(r engine.Running, machine string, said int) string {
	most, upTo := r.Stories(machine, said)
	if most != engine.Dynamic {
		most = r.Most(machine, said)
	}
	return engine.StoriesSaid(most, upTo)
}

func (p page) setting(k engine.RunningKey, h cloud.Host) setting {
	r, machine := p.applied.Runs(), h.Machine
	s := setting{Label: labelOf(k.Name), Value: r.Value(k.Name, machine), Note: "the usual value"}
	if v, set := r.Of(k.Name, machine); set {
		s.Set = &v
		if s.Note = "of every machine"; v.Machine == machine {
			s.Note = "of this machine"
		}
	}
	if k.Name == engine.RunningMax {
		s = storiesSet(r, s, machine, h.MaxStories())
	}
	if k.Name == engine.RunningType {
		s = typeSet(r, s, machine, h.Type())
	}
	return s
}

func storiesSet(r engine.Running, s setting, machine string, said int) setting {
	most, upTo := r.Stories(machine, said)
	usual, from := r.UsualStories(machine, said)
	switch {
	case s.Set != nil && !r.Counts(*s.Set, machine):
		s.Note = "instead of " + s.Set.Value + ", held down by " + engine.MachinesFile + ", " + s.Note
	case s.Set == nil && from == engine.MachinesFile:
		s.Note = "from " + engine.MachinesFile
	case s.Set == nil && from == engine.FromAMachine:
		s.Note = saidAtJoin
	case upTo != 0:
		s.Note = "not more than the number in " + engine.MachinesFile + ", " + s.Note
	}
	if s.Set != nil && s.Set.Value != strconv.Itoa(usual) {
		s.Else = otherwise(engine.StoriesSaid(usual, 0), from)
	}
	s.Value = heldDown(r, machine, said)
	if without := engine.StoriesSaid(most, upTo); without != s.Value {
		s.Note = "instead of " + without + ", held down by " + engine.RunningLimit + ", " + s.Note
	}
	return s
}

func typeSet(r engine.Running, s setting, machine, said string) setting {
	from := ""
	switch s.Value, from = r.Type(machine, said); from {
	case engine.MachinesFile:
		s.Note = "from " + engine.MachinesFile
	case engine.FromAMachine:
		s.Note = saidAtJoin
	}
	if s.Set != nil {
		if value, from := (engine.Running{Types: r.Types}).Type(machine, said); value != s.Value {
			s.Else = otherwise(value, from)
		}
	}
	return s
}

func otherwise(value, from string) string {
	switch from {
	case engine.MachinesFile:
		return engine.MachinesFile + " says " + value
	case engine.FromAMachine:
		return engine.MachinesFile + " says nothing, and the machine said " + value + " when it joined"
	}
	return engine.MachinesFile + " says nothing, and the usual value is " + value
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

func (p page) settingsOf(m machine) []settings {
	if m.Host.Machine == "" {
		return nil
	}
	own := settings{Heading: "Running settings"}
	if !p.applied.Running.Taken {
		own.Says = notTakenYet
		return []settings{own}
	}
	for _, k := range engine.RunningKeys {
		if k.InMachinesFile() && k.Name != engine.RunningHeavy {
			own.Lines = append(own.Lines, p.setting(k, m.Host))
		}
	}
	return []settings{own}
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
