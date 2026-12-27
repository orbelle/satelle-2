package engine

import (
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	OpFinding = "finding.new"

	FindingFound     = "found"
	FindingUnchecked = "unchecked"
)

type Finding struct{ Kind, Text, Agent, Gate, Session, Revision string }

func (f Finding) fault() error {
	switch {
	case !slices.Contains([]string{FindingFound, FindingUnchecked}, f.Kind):
		return refuse("an entry is %s or %s, and %q is neither", FindingFound, FindingUnchecked, f.Kind)
	case blank(f.Text):
		return refuse("an entry needs a text, and this says nothing")
	case !utf8.ValidString(f.Text) || strings.Contains(f.Text, "\x00"):
		return refuse("an entry is text in UTF-8 without a zero byte")
	}
	return nil
}

func (b *Book) Found(item string, f Finding, by Actor) error {
	return b.record(by, "", b.opened(item, func(v view) (entry, error) {
		if err := f.fault(); err != nil {
			return entry{}, err
		}
		for _, open := range v.it.Open {
			if open.Kind == KindCold && open.Gate == f.Gate && open.Session == f.Session && open.Agent == by.Name && v.set.Gates[f.Gate].Satelle {
				f.Agent, f.Revision, f.Text = by.Name, open.Revision.ID, strings.TrimSpace(f.Text)
				return entry{OpFinding, item, v.it.Step, f}, nil
			}
		}
		return entry{}, refuse("session %s of agent %s does not judge %s at gate %s now, or that gate lets nobody write what was found", f.Session, by.Name, item, f.Gate)
	}))
}
