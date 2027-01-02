package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/query"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	sessionWords = 4000

	briefWithin   = 4 * time.Second
	serverAnswers = 1500 * time.Millisecond
)

type Brief struct {
	Status Status
	Words  string
	Lacks  bool
}

func BriefOf(whole context.Context, root string, by *Opener, tell func(string)) (*Brief, error) {
	ctx, end := context.WithTimeout(whole, briefWithin)
	defer end()
	f, applied, err := rolesIn(root)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	f.patient = serverAnswers
	caller, err := f.whoReads()
	if err != nil || caller.Inside != "" {
		return nil, err
	}
	source := applied.Sets[applied.Current].Source
	c, err := f.filesOf(ctx, source)
	if err != nil {
		return nil, err
	}
	c.concealSecrets()
	f.agentsAt(ctx, source)
	words, err := f.sessionWords(ctx, source, c.Session.Skill)
	if err != nil {
		return nil, err
	}
	b := &Brief{Words: words}
	type answer struct {
		status Status
		err    error
	}
	answers := make(chan answer, 1)
	go func() {
		s, err := keptStatus(ctx, root, by, tell)
		answers <- answer{s, err}
	}()
	select {
	case a := <-answers:
		if ctx.Err() == nil && !errors.As(a.err, new(noneKept)) {
			b.Status = a.status
			return b, a.err
		}
	case <-ctx.Done():
	}
	if err := Ended(whole); err != nil {
		return nil, err
	}
	b.Lacks = true
	b.Status, err = f.statusWithoutState(ctx, applied, c.Name)
	return b, err
}

func keptStatus(ctx context.Context, root string, by *Opener, tell func(string)) (Status, error) {
	f, err := onlyKept(root, by)
	if err != nil {
		return Status{}, err
	}
	defer f.Close()
	f.patient = serverAnswers
	f.Tells(tell)
	return f.Status(ctx)
}

func (f *Factory) statusWithoutState(ctx context.Context, applied engine.Applied, name string) (s Status, err error) {
	s.Name = name
	if s.Joined, err = f.Joined(); err != nil {
		return s, err
	}
	hosts := []cloud.Host{{This: true}}
	if s.Joined != nil {
		if !f.Serving() {
			f.asksFor(ctx, s.Joined)
		}
		hosts = s.Joined.Hosts
		f.role.know(hosts)
		s.Joined.CanRun = map[int64]CanRun{}
	}
	crew := query.Crew{Applied: applied, Hosts: hosts, Own: query.Own{Machine: f.fullName(), CanRun: f.begun.CanRun}}
	if can, shown := crew.ShowsRoles(thisOf(hosts)); shown && s.Joined == nil {
		s.CanRun = &can
	} else if shown {
		s.Joined.CanRun[thisOf(hosts).ID] = can
	}
	exceptions, err := f.exceptions()
	s.Exceptions = query.NotEnded(exceptions)
	return s, err
}

func (f *Factory) sessionWords(ctx context.Context, source, skill string) (string, error) {
	dir, err := f.substrate(ctx, source)
	if err != nil {
		return "", err
	}
	words, err := skillText(dir, skill)
	return veil(words), err
}

func BriefLacks(dir string) (notes []string) {
	substrate := filepath.Join(dir, folder)
	if !exists(filepath.Join(substrate, configFile)) {
		return nil
	}
	agents, _ := agentsIn(substrate)
	machine := &Factory{Root: mainCheckout(dir)}
	for _, program := range Briefed() {
		if _, err := machine.finds(program); err != nil && len(usersOf(program, agents)) == 0 {
			continue
		}
		if path, lacks := hooked[program].lacksBrief(dir); lacks {
			notes = append(notes, fmt.Sprintf("%s: no hook gives a session of %s the brief: satelle %s install brief, run in that checkout, adds it", path, program, program))
		}
	}
	if c, err := configIn(substrate); err == nil && c.Session.Skill == "" {
		notes = append(notes, configFile+": session.skill is not set, so the brief has no words of the factory")
	}
	return notes
}
