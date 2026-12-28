package pages

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

const (
	sizeCode  = 600
	sizeTakes = 1200
)

type handed struct {
	engine.Handed
	stories []*engine.Item
}

type draftGate struct{ name, verdict, reason string }

type CodeAnswer struct {
	Commit   string        `json:"commit"`
	Author   string        `json:"author,omitempty"`
	By       string        `json:"handed_in_by"`
	At       time.Time     `json:"at"`
	State    string        `json:"state"`
	Files    []string      `json:"files,omitempty"`
	NotTaken []string      `json:"not_taken,omitempty"`
	Stories  []DraftAnswer `json:"stories,omitempty"`
	LeftOut  int           `json:"names_left_out,omitempty"`
}

type DraftAnswer struct {
	Commit   string            `json:"commit"`
	State    string            `json:"state"`
	Kept     []string          `json:"kept,omitempty"`
	Changed  []string          `json:"changed,omitempty"`
	NotTaken []string          `json:"not_taken,omitempty"`
	Reasons  []string          `json:"reasons,omitempty"`
	Gates    []DraftGateAnswer `json:"gates,omitempty"`
}

type DraftGateAnswer struct {
	Gate    string `json:"gate"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason,omitempty"`
}

func (k *kept) handed(it *engine.Item) *handed {
	switch {
	case it.Code != nil:
		k.items(it.Stories...)
		return &handed{*it.Code, k.state.Drafting(it)}
	case it.Draft != nil:
		return &handed{it.Draft.Handed, []*engine.Item{it}}
	}
	return nil
}

func (c handed) stands() string {
	switch {
	case !c.Read:
		return "it is not read yet"
	case c.Unread != "":
		return "it could not be read, and the request goes on by its words: " + c.Unread
	case c.Late != "":
		return "it came too late and is not taken: " + c.Late
	}
	return "it was read, and a story starts from it"
}

func takesOf(it *engine.Item) (last engine.Take, reasons []string, state string) {
	last, taken := it.Draft.Taken()
	switch {
	case !taken && it.Ended:
		return last, nil, "the story ended at " + it.Step + " before this was worked on"
	case !taken:
		return last, nil, "it is not worked on yet, and the story is at " + it.Step
	}
	for _, t := range it.Draft.Takes {
		if t.Seq == it.Draft.Seq && t.Reason != "" {
			reasons = append(reasons, fmt.Sprintf("%s %s: %s", t.Step, t.Verdict, t.Reason))
		}
	}
	return last, reasons, "it was worked on, and the story is at " + it.Step
}

func gatesOf(it *engine.Item) (gates []draftGate) {
	for _, key := range slices.Sorted(maps.Keys(it.Results)) {
		o := it.Results[key]
		gates = append(gates, draftGate{strings.TrimSuffix(key, "#0"), string(o.Verdict), o.Reason + o.Rule})
	}
	return gates
}

func namesIn(label string, all []string) []field {
	if len(all) == 0 {
		return nil
	}
	f := field{Label: label}
	for _, name := range all[:min(len(all), rows)] {
		f.List = append(f.List, point{Text: name})
	}
	if more := len(all) - rows; more > 0 {
		f.List = append(f.List, point{Text: fmt.Sprintf("and %d more", more)})
	}
	return []field{f}
}

func (c *handed) fields() []field {
	if c == nil {
		return nil
	}
	fields := []field{
		{Label: "Commit", Text: c.Code.String()},
		{Label: "State", Text: c.stands()},
		{Label: "Author", Text: c.Author},
		{Label: "Handed in by", Text: c.By + ", ", At: c.At},
	}
	fields = append(fields, namesIn("Files", c.Files)...)
	fields = append(fields, namesIn("Not taken, as they belong to the factory itself", c.Substrate)...)
	for _, it := range c.stories {
		take, reasons, state := takesOf(it)
		if it.Draft.Seq != c.Seq {
			state += "; it holds " + it.Draft.Code.String()
		}
		fields = append(fields, field{Label: "In its story", Text: state})
		fields = append(fields, namesIn("Kept", take.Kept)...)
		fields = append(fields, namesIn("Changed", take.Changed)...)
		fields = append(fields, namesIn("Left out", take.Left)...)
		if len(reasons) != 0 {
			fields = append(fields, field{Label: "Why", Class: "text", Text: strings.Join(reasons, "\n")})
		}
		checks := field{Label: "Checks and reviews"}
		for _, g := range gatesOf(it) {
			checks.List = append(checks.List, point{Text: g.name + " " + g.verdict, Note: g.reason})
		}
		if len(checks.List) != 0 {
			fields = append(fields, checks)
		}
	}
	return slices.DeleteFunc(fields, func(f field) bool { return f.Text == "" && len(f.List) == 0 })
}

func (c *handed) answer() *CodeAnswer {
	if c == nil {
		return nil
	}
	a := &CodeAnswer{Commit: fit(c.Code.String(), sizeCode), Author: fit(c.Author, sizeName), By: fit(c.By, sizeName), At: c.At.UTC(), State: fit(c.stands(), sizeCode)}
	names := func(all []string) []string {
		shown, left := fitting(all, sizeCode)
		a.LeftOut += left
		return shown
	}
	a.Files, a.NotTaken = names(c.Files), names(c.Substrate)
	for _, it := range c.stories[max(0, len(c.stories)-1):] {
		take, reasons, state := takesOf(it)
		d := DraftAnswer{Commit: it.Draft.Commit, State: fit(state, sizeReason), Kept: names(take.Kept), Changed: names(take.Changed), NotTaken: names(take.Left)}
		for _, reason := range reasons[max(0, len(reasons)-3):] {
			d.Reasons = append(d.Reasons, fit(reason, sizeTakes))
		}
		for _, g := range gatesOf(it) {
			d.Gates = append(d.Gates, DraftGateAnswer{fit(g.name, sizeName), g.verdict, fit(g.reason, sizeReason)})
		}
		a.Stories = append(a.Stories, d)
	}
	return a
}

func (p page) Handed(it *engine.Item) []field { return p.kept.handed(it).fields() }
