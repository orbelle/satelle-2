package lead

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/work"
	"github.com/orbelle/satelle/v2/ledger"
)

const commandOf = "cmd_"

type carried struct {
	Answer  cloud.Answer
	Subject string `json:",omitempty"`
	Event   uint64 `json:",omitempty"`
}

func (f *Factory) Command(ctx context.Context, c cloud.Command) (cloud.Answer, error) {
	return f.CommandWithin(ctx, c, outlast)
}

func (f *Factory) CommandWithin(ctx context.Context, c cloud.Command, limit time.Duration) (a cloud.Answer, err error) {
	if err := f.AfterSupply(ctx, func() error { _, err := f.Config(ctx); return err }); err != nil {
		return a, err
	}
	j, err := f.Membership()
	if err != nil {
		return a, err
	}
	s, err := f.SignedIn(ctx, j.Server)
	if err != nil {
		return a, err
	}
	c.ID, c.Args, c.Text = commandOf+factory.NewUUID(), factory.VeiledTexts(c.Args), []byte(factory.Veil(string(c.Text)))
	waits, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	within := func(do func(context.Context) (cloud.Answer, error)) (cloud.Answer, error) {
		once, cancel := context.WithTimeout(waits, factory.Answering)
		defer cancel()
		a, err := do(once)
		return a, factory.Answered(waits, err)
	}
	sent, kept := false, false
	var fault error
	for ; waits.Err() == nil; factory.Wait(waits, time.Second) {
		if kept {
			a, err = within(func(ctx context.Context) (cloud.Answer, error) { return s.Commanded(ctx, j.Name, c.ID) })
		} else {
			a, err = within(func(ctx context.Context) (cloud.Answer, error) { return s.Command(ctx, j.Name, c) })
		}
		switch {
		case err == nil && settled(a):
			return a, refusedBy(c.Act, a)
		case err == nil:
			kept, fault = true, nil
		case waits.Err() != nil:
			if !kept {
				fault = cmp.Or(fault, err)
			}
		case factory.Unanswered(err):
			fault = err
		case kept || sent:
			return f.withdraw(ctx, s, j.Name, c, err.Error(), false)
		case client.Status(err) == http.StatusNotFound && !client.Removed(err):
			return a, fmt.Errorf("%s was not carried out, and nothing was changed: the server at %s does not pass on commands of other machines yet, and has to be updated", c.Act, s.Server)
		default:
			return a, fmt.Errorf("%s was not carried out, and nothing was changed: %w", c.Act, err)
		}
		sent = true
	}
	why := fmt.Sprintf("the prime did not answer within %s", limit)
	switch {
	case !sent:
		return a, fmt.Errorf("%s was stopped, and nothing was sent", c.Act)
	case ctx.Err() != nil:
		why = "it was stopped before the prime had answered"
	case fault != nil:
		why = fmt.Sprintf("the server did not answer within %s: %v", limit, fault)
	default:
		if hosts, err := f.AskHosts(ctx, j.Server, j.Name); err == nil && !Led(hosts) {
			why = "no machine is prime now"
		}
	}
	return f.withdraw(ctx, s, j.Name, c, why, ctx.Err() == nil)
}

func Led(hosts []cloud.Host) bool {
	_, named := cloud.PrimeOf(hosts)
	return named
}

func settled(a cloud.Answer) bool { return a.Exit != nil || a.Refused != "" }

func refusedBy(act string, a cloud.Answer) error {
	if a.Refused == "" {
		return nil
	}
	return fmt.Errorf("%s was not carried out, and nothing was changed: %s", act, a.Refused)
}

func (f *Factory) withdraw(ctx context.Context, s client.SignIn, name string, c cloud.Command, why string, again bool) (cloud.Answer, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), factory.Answering)
	defer cancel()
	a, err := s.Withdraw(ctx, name, c.ID)
	switch {
	case err == nil && settled(a):
		return a, refusedBy(c.Act, a)
	case err != nil || a.Handed:
		return a, fmt.Errorf("%s: %s; whether it is carried out is not known, and satelle log shows it", c.Act, why)
	}
	said := fmt.Errorf("%s: %s; it was withdrawn before the prime had it, and is never carried out", c.Act, why)
	if again {
		return a, factory.NotNow{Why: said}
	}
	return a, said
}

func (f *Factory) MayCarry(c work.Carried, act string, items []string) error {
	if err := work.MayOrder(c.Hosts, c.Host, act, items, f.Contributes); err != nil {
		return err
	}
	if (act == "apply" || act == "trial") && !factory.FullID.MatchString(c.Commit) {
		return engine.Refusal("the command names no commit by its whole ID")
	}
	return nil
}

func (f *Factory) CarriedFile(id string) string {
	return f.Runtime("carried", filepath.Base(id)+".json")
}

func (f *Factory) carryCommands(ctx context.Context, hosts []cloud.Host, head cloud.Head, commands []cloud.Command) (answers []cloud.Answer, faults error) {
	made, open := map[string]uint64{}, map[string]bool{}
	for _, c := range commands {
		open[f.CarriedFile(c.ID)] = true
		done, err := f.CarryOnce(ctx, work.Carried{Command: c, Hosts: hosts, Head: head})
		faults = errors.Join(faults, err)
		if settled(done.Answer) {
			answers, made[c.ID] = append(answers, done.Answer), done.Event
		}
	}
	files, err := filepath.Glob(f.Runtime("carried", "*.json"))
	faults = errors.Join(faults, err)
	for _, file := range files {
		if !open[file] {
			faults = errors.Join(faults, os.Remove(file))
		}
	}
	told, err := f.reached(ctx, answers, made)
	return told, errors.Join(faults, err)
}

func (f *Factory) CarryOnce(ctx context.Context, c work.Carried) (done carried, err error) {
	subject, event, made, err := f.Book.Made(c.ID)
	if err != nil {
		return done, err
	}
	data, err := os.ReadFile(f.CarriedFile(c.ID))
	if err == nil {
		err = json.Unmarshal(data, &done)
	}
	switch {
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return carried{}, err
	case err == nil && done.Event == event && done.Subject == subject:
		return done, nil
	case made:
		e, err := f.Store.One(event - 1)
		if err != nil {
			return carried{}, err
		}
		became, code := "carried out", 0
		if e.Operation == work.OpRefused {
			became, code = "refused", 1
		}
		said := fmt.Sprintf("%s was %s: it is entry %d of the ledger, about %s; what it printed was lost\n", c.Act, became, event, cmp.Or(subject, "the factory"))
		return carried{cloud.Answer{ID: c.ID, Err: []byte(said), Exit: &code}, subject, event}, nil
	}
	if err := f.hearsFrom(ctx, c); err != nil {
		return carried{}, err
	}
	a, err := f.Carry(ctx, c)
	if err != nil {
		return carried{}, err
	}
	a.ID, a.Out, a.Err, a.Refused = c.ID, []byte(factory.Veil(string(a.Out))), []byte(factory.Veil(string(a.Err))), factory.Veil(a.Refused)
	if subject, event, _, err = f.Book.Made(c.ID); err != nil {
		return carried{}, err
	}
	done = carried{a, subject, event}
	if data, err = json.Marshal(done); err == nil {
		err = os.MkdirAll(f.Runtime("carried"), 0o700)
	}
	if err == nil {
		err = factory.WriteSynced(f.CarriedFile(c.ID), data)
	}
	return done, err
}

func (f *Factory) hearsFrom(ctx context.Context, c work.Carried) error {
	if c.Kind != ledger.KindAgent {
		return nil
	}
	if now, err := f.Config(ctx); err != nil || now.Session.GoneAfter == nil {
		return err
	}
	return f.HearSession(time.Now())
}
