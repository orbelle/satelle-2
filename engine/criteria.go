package engine

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Criteria struct {
	Match string
	Check *Independent `json:",omitempty"`
}

type Independent struct {
	By  string
	Of  string `json:",omitempty"`
	Bug string `json:",omitempty"`
}

func (c *Independent) Judges(step, gate string) bool {
	if gate != "" {
		return c.By == "gates."+gate
	}
	return c.By == "steps."+step
}

func (c *Independent) Names(text string) (story string, ok bool) {
	of, err := regexp.Compile(c.Of)
	if c.Of == "" || err != nil {
		return "", false
	}
	found := of.FindStringSubmatch(text)
	if len(found) != 2 {
		return "", false
	}
	return found[1], true
}

type Ruling string

const (
	Met        Ruling = "met"
	NotMet     Ruling = "not met"
	CannotTell Ruling = "cannot tell"
)

var Rulings = []Ruling{Met, NotMet, CannotTell}

type Criterion struct {
	Name    string
	Verdict Ruling `json:",omitempty"`
	Shown   string `json:",omitempty"`
}

type Judged struct {
	Criterion
	Step    string    `json:",omitempty"`
	Gate    string    `json:",omitempty"`
	At      time.Time `json:",omitzero"`
	Worded  uint64    `json:",omitempty"`
	Earlier bool      `json:",omitempty"`
}

func (j Judged) By() string { return cmp.Or(j.Gate, j.Step) }

func (j Judged) Says() string {
	switch {
	case j.Verdict == "":
		return "not judged"
	case j.Earlier:
		return string(j.Verdict) + ", for an earlier text"
	}
	return string(j.Verdict)
}

func (c *Criteria) names(text string) (names []string) {
	if c == nil {
		return nil
	}
	match, err := regexp.Compile(c.Match)
	if err != nil || match.NumSubexp() != 1 {
		return nil
	}
	for _, found := range match.FindAllStringSubmatch(text, -1) {
		names = include(names, found[1])
	}
	return names
}

func (a Applied) Criteria(it Item) (list []Judged) {
	for _, name := range a.set(it.Version).Criteria.names(it.Text) {
		j := it.Criteria[name]
		j.Name = name
		j.Earlier = j.Verdict != "" && j.Worded != it.Worded
		list = append(list, j)
	}
	return list
}

func (it *Item) rules(v Result, at time.Time) {
	if len(v.Criteria) == 0 {
		return
	}
	judged := maps.Clone(it.Criteria)
	if judged == nil {
		judged = map[string]Judged{}
	}
	for _, c := range v.Criteria {
		judged[c.Name] = Judged{Criterion: c, Step: it.Step, Gate: v.Gate, At: at, Worded: v.Worded}
	}
	it.Criteria = judged
}

func (r *Result) ruled(asked []string, worded uint64, what string) error {
	given := r.Criteria
	none := len(asked) == 0 || r.Asked || r.Call != nil
	r.Criteria, r.Worded, r.Asked = nil, 0, false
	if none || r.Verdict == Cannot && len(given) == 0 {
		return nil
	}
	wrong := func(did, name string) error {
		return refuse("%s %s criterion %s, and that does not count; its reason was: %s", what, did, name, r.Reason)
	}
	at := map[string]Criterion{}
	for _, c := range given {
		_, twice := at[c.Name]
		switch {
		case !slices.Contains(asked, c.Name):
			return wrong("names a verdict on", c.Name+", which the text does not have")
		case twice:
			return wrong("gives two verdicts on", c.Name)
		case !slices.Contains(Rulings, c.Verdict):
			return refuse("%s says %q of criterion %s, and that does not count; its reason was: %s", what, c.Verdict, c.Name, r.Reason)
		case strings.TrimSpace(c.Shown) == "":
			return wrong("does not say what shows", c.Name)
		}
		at[c.Name] = c
	}
	var unmet []string
	for _, name := range asked {
		c, ok := at[name]
		if !ok {
			return wrong("leaves out", name)
		}
		r.Criteria = append(r.Criteria, c)
		if c.Verdict != Met {
			unmet = append(unmet, name+" "+string(c.Verdict)+": "+c.Shown)
		}
	}
	r.Worded = worded
	if len(unmet) != 0 {
		if r.Reason != "" {
			unmet = append(unmet, r.Reason)
		}
		r.Verdict, r.Reason = Failed, strings.Join(unmet, "; ")
	}
	return nil
}
