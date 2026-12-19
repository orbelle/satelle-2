package tui

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/frame"
)

const (
	needDecide = "decide"
	needToDo   = "to do"
	needFYI    = "FYI"
)

var needKinds = []string{needDecide, needToDo, needFYI}

func needKind(a frame.Approval) string {
	switch {
	case len(a.Act) > 0 || a.Kind == "action":
		return needToDo
	case len(Choices(a)) > 0 || a.Kind == "decision" || a.Kind == "approval":
		return needDecide
	}
	return needFYI
}

func Needs(f frame.Frame) []frame.Approval {
	out := slices.Clone(f.Approvals)
	slices.Reverse(out)
	return out
}

func needsHeading(reqs []frame.Approval) string {
	n := map[string]int{}
	for _, a := range reqs {
		n[needKind(a)]++
	}
	line := fmt.Sprintf("Needs you (%d):", len(reqs))
	for _, k := range needKinds {
		line += fmt.Sprintf("  %d %s", n[k], k)
	}
	return line
}

func age(raised, now string) string {
	from, err := time.Parse(time.RFC3339Nano, raised)
	if err != nil {
		return "-"
	}
	to, err := time.Parse(time.RFC3339Nano, now)
	if err != nil {
		return "-"
	}
	d := max(0, to.Sub(from))
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

type needColumns struct {
	kind, item, asker, age int
}

func needLayout(reqs []frame.Approval, now string) needColumns {
	c := needColumns{kind: len(needDecide)}
	for _, a := range reqs {
		c.item = max(c.item, cells(cmp.Or(a.Item, "-")))
		c.asker = max(c.asker, cells(cmp.Or(a.Asker, "-")))
		c.age = max(c.age, cells(age(a.Raised, now)))
	}
	c.item, c.asker = min(c.item, 12), min(c.asker, 16)
	return c
}

func (c needColumns) line(a frame.Approval, now string, selected bool) row {
	var r row
	r.add("", cursor(selected))
	kind := needKind(a)
	style := ""
	if kind == needDecide || kind == needToDo {
		style = bold
	}
	r.cell(style, kind, c.kind)
	r.cell("", cmp.Or(a.Item, "-"), c.item)
	r.cell("", cmp.Or(a.Asker, "-"), c.asker)
	r.cell("", age(a.Raised, now), c.age)
	r.add("", a.Question)
	return r
}
