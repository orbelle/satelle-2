package share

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
	"github.com/orbelle/satelle/v2/host/factory"
)

var refusals = regexp.MustCompile(`(?m) \[remote rejected\] |The requested URL returned error: 40[13]\b|Authentication failed for |fatal: repository '.*' not found|Permission denied \(|remote error: |^(?:git push in .*: )?ERROR: `)

func RefusedPush(err error) bool { return refusals.MatchString(err.Error()) }

func withoutToken(err error) bool { return strings.Contains(err.Error(), factory.NoToken) }

func GivesBack(r engine.Report) engine.Report {
	if r.Verdict == engine.Cannot && r.Lacks != "" {
		r.Lost = cmp.Or(r.Reason, r.Lacks)
	}
	return r
}

func (f *Factory) Here() cloud.Host { return cloud.Host{ID: f.Role.This(), This: true} }

func (f *Factory) KeptAway(a engine.Action, h cloud.Host) (why string) {
	f.Book.View(func(_ engine.Applied, state engine.State) {
		it := state.Items[a.Item]
		if it == nil {
			return
		}
		for _, l := range it.Lacks {
			if l.Step == a.Step && l.Gate == a.Gate && query.IsAt(l, h, factory.Hostname()) {
				why = "it lacks what this needs, until somebody says that it has changed: " + l.Why
			}
		}
	})
	return why
}

func (f *Factory) MachineChanged(ctx context.Context, name, id, reason string, by engine.Actor) (called string, err error) {
	j, err := f.Membership()
	if err != nil {
		return "", err
	}
	var hosts []cloud.Host
	if j != nil {
		hosts = j.Hosts
	}
	it, err := f.Item(id)
	if err != nil {
		return "", err
	}
	is := func(l engine.Lacking) bool { return query.LackedAt(l, hosts, factory.Hostname()) == name }
	called = name
	if !slices.ContainsFunc(it.Lacks, is) {
		var h cloud.Host
		if h, called, err = f.HostNamed(ctx, name); err != nil {
			return "", err
		}
		is = func(l engine.Lacking) bool { return query.IsAt(l, h, factory.Hostname()) }
	}
	return called, f.Book.MachineChanged(id, called, strings.TrimSpace(factory.Veil(reason)), is, by)
}

func (f *Factory) givenBack(of Refusal, r engine.Report) {
	if r.Lacks == "" {
		f.GaveBack.Store(of, Back{time.Now().Add(unwelcome), r.Lost})
	}
}
