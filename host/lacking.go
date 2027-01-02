package host

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

var refusals = regexp.MustCompile(`(?m) \[remote rejected\] |The requested URL returned error: 40[13]\b|Authentication failed for |fatal: repository '.*' not found|Permission denied \(|remote error: |^(?:git push in .*: )?ERROR: `)

func refusedPush(err error) bool { return refusals.MatchString(err.Error()) }

func withoutToken(err error) bool { return strings.Contains(err.Error(), noToken) }

func givesBack(r engine.Report) engine.Report {
	if r.Verdict == engine.Cannot && r.Lacks != "" {
		r.Lost = cmp.Or(r.Reason, r.Lacks)
	}
	return r
}

func (f *Factory) here() cloud.Host { return cloud.Host{ID: f.role.this(), This: true} }

func (f *Factory) keptAway(a engine.Action, h cloud.Host) (why string) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items[a.Item]
		if it == nil {
			return
		}
		for _, l := range it.Lacks {
			if l.Step == a.Step && l.Gate == a.Gate && query.IsAt(l, h, hostname()) {
				why = "it lacks what this needs, until somebody says that it has changed: " + l.Why
			}
		}
	})
	return why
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
	is := func(l engine.Lacking) bool { return query.LackedAt(l, hosts, hostname()) == name }
	called = name
	if !slices.ContainsFunc(it.Lacks, is) {
		var h cloud.Host
		if h, called, err = f.hostNamed(ctx, name); err != nil {
			return "", err
		}
		is = func(l engine.Lacking) bool { return query.IsAt(l, h, hostname()) }
	}
	return called, f.Book.MachineChanged(id, called, strings.TrimSpace(veil(reason)), is, by)
}

func (f *Factory) givenBack(of refusal, r engine.Report) {
	if r.Lacks == "" {
		f.gaveBack.Store(of, back{time.Now().Add(unwelcome), r.Lost})
	}
}

func (f *Factory) takesAgain(item string) {
	f.gaveBack.Range(func(of, _ any) bool {
		if of.(refusal).item == item {
			f.gaveBack.Delete(of)
		}
		return true
	})
}
