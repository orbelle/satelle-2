package host

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
)

var refusals = regexp.MustCompile(`(?m) \[remote rejected\] |The requested URL returned error: 40[13]\b|Authentication failed for |fatal: repository '.*' not found|Permission denied \(|remote error: |^(?:git push in .*: )?ERROR: `)

func refusedPush(err error) bool { return refusals.MatchString(err.Error()) }

func givesBack(r engine.Report) engine.Report {
	if r.Verdict == engine.Cannot && r.Lacks != "" {
		r.Lost = cmp.Or(r.Reason, r.Lacks)
	}
	return r
}

func isAt(l engine.Lacking, h cloud.Host) bool {
	if l.Worker == worker {
		return l.Machine == cmp.Or(h.Machine, hostname())
	}
	return l.Worker == h.Worker()
}

func (f *Factory) here() cloud.Host { return cloud.Host{ID: f.role.this(), This: true} }

func (f *Factory) keptAway(a engine.Action, h cloud.Host) (why string) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items[a.Item]
		if it == nil {
			return
		}
		for _, l := range it.Lacks {
			if l.Step == a.Step && l.Gate == a.Gate && isAt(l, h) {
				why = "it lacks what this needs, until somebody says that it has changed: " + l.Why
			}
		}
	})
	return why
}

func lackedAt(l engine.Lacking, hosts []cloud.Host) string {
	if i := slices.IndexFunc(hosts, func(h cloud.Host) bool { return isAt(l, h) }); i >= 0 && hosts[i].Machine != "" {
		return cloud.NameOf(hosts, hosts[i].ID)
	}
	if h, numbered := cloud.Recorded(l.Machine); numbered && h.Machine == "" {
		return cloud.NameOf(nil, h.ID)
	}
	return cloud.Called(l.Machine, hosts)
}

func keptFrom(it *engine.Item, hosts []cloud.Host) (lines []Line) {
	for _, l := range it.Lacks {
		since, name := l.At, lackedAt(l, hosts)
		said := name
		if strings.ContainsAny(name, " ()") {
			said = "'" + name + "'"
		}
		lines = append(lines, Line{Item: it.ID, Step: l.Step, Gate: l.Gate, What: l.Why, Host: name, Since: &since, Do: "machine changed " + said + " " + it.ID + " REASON"})
	}
	return lines
}

func (f *Factory) MachineChanged(ctx context.Context, name, id, reason string, by engine.Actor) (called string, err error) {
	j, err := f.joined()
	if err != nil {
		return "", err
	}
	var hosts []cloud.Host
	if j != nil {
		hosts = j.Hosts
	}
	it, err := f.item(id)
	if err != nil {
		return "", err
	}
	is := func(l engine.Lacking) bool { return lackedAt(l, hosts) == name }
	called = name
	if !slices.ContainsFunc(it.Lacks, is) {
		var h cloud.Host
		if h, called, err = f.hostNamed(ctx, name); err != nil {
			return "", err
		}
		is = func(l engine.Lacking) bool { return isAt(l, h) }
	}
	return called, f.Book.MachineChanged(id, called, strings.TrimSpace(veil(reason)), is, by)
}

func (f *Factory) givenBack(of refusal, r engine.Report) {
	if r.Lacks == "" {
		f.gaveBack.Store(of, back{time.Now().Add(unwelcome), r.Lost})
	}
}
