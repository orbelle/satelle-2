package host

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const commandOf = "cmd_"

type Carried struct {
	cloud.Command
	Hosts []cloud.Host
	Head  cloud.Head
	Item  string
}

type Carries func(context.Context, *Factory, Carried) (cloud.Answer, error)

type NotYet struct{ Why error }

func (n NotYet) Error() string { return n.Why.Error() }

type carried struct {
	Answer  cloud.Answer
	Subject string `json:",omitempty"`
	Event   uint64 `json:",omitempty"`
}

func (f *Factory) Command(ctx context.Context, c cloud.Command) (cloud.Answer, error) {
	return f.commandWithin(ctx, c, outlast)
}

func (f *Factory) commandWithin(ctx context.Context, c cloud.Command, limit time.Duration) (a cloud.Answer, err error) {
	if err := f.afterSupply(ctx, func() error { _, err := f.Config(ctx); return err }); err != nil {
		return a, err
	}
	j, err := f.joined()
	if err != nil {
		return a, err
	}
	s, err := f.signedIn(ctx, j.Server)
	if err != nil {
		return a, err
	}
	c.ID, c.Args, c.Text = commandOf+newUUID(), veiled(c.Args), []byte(veil(string(c.Text)))
	waits, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	within := func(do func(context.Context) (cloud.Answer, error)) (cloud.Answer, error) {
		once, cancel := context.WithTimeout(waits, answering)
		defer cancel()
		a, err := do(once)
		return a, answered(waits, err)
	}
	sent, kept := false, false
	var fault error
	for ; waits.Err() == nil; wait(waits, time.Second) {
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
		case unanswered(err):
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
		if hosts, err := f.askHosts(ctx, j.Server, j.Name); err == nil && !led(hosts) {
			why = "no machine is prime now"
		}
	}
	return f.withdraw(ctx, s, j.Name, c, why, ctx.Err() == nil)
}

func (f *Factory) ActElsewhere(ctx context.Context, item string, c cloud.Command) (cloud.Answer, error) {
	return f.actWithin(ctx, item, c, outlast)
}

func (f *Factory) actWithin(ctx context.Context, item string, c cloud.Command, limit time.Duration) (a cloud.Answer, err error) {
	c.ID, c.Args, c.Text = commandOf+newUUID(), veiled(c.Args), []byte(veil(string(c.Text)))
	o := cloud.Order{ID: c.ID, What: cloud.OrderAct, About: item, Command: &c}
	waits, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	sent := false
	why := fmt.Sprintf("the prime did not answer within %s", limit)
	for ; waits.Err() == nil; wait(waits, time.Second) {
		j, err := f.joined()
		if err != nil {
			return a, err
		}
		a, err = f.order(waits, j, o)
		switch {
		case err == nil && settled(a):
			return a, refusedBy(c.Act, a)
		case !sent && client.Status(err) >= http.StatusBadRequest && client.Status(err) < http.StatusInternalServerError:
			return a, fmt.Errorf("%s was not carried out, and nothing was changed: %w", c.Act, err)
		}
		sent = true
	}
	if ctx.Err() != nil {
		why = "it was stopped before the prime had answered"
	}
	return a, unknownWhether(c.Act, why)
}

func unknownWhether(act, why string) error {
	return fmt.Errorf("%s: %s; whether it is carried out is not known, and satelle log shows it", act, why)
}

func actsIn(orders []cloud.Order) (others []cloud.Order, acts []Carried) {
	for _, o := range orders {
		if o.What != cloud.OrderAct || o.Command == nil {
			others = append(others, o)
			continue
		}
		c := *o.Command
		c.ID, c.Host, c.Kind, c.Account = o.ID, o.Host, ledger.KindAgent, ""
		acts = append(acts, Carried{Command: c, Item: o.About})
	}
	return others, acts
}

func led(hosts []cloud.Host) bool {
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
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), answering)
	defer cancel()
	a, err := s.Withdraw(ctx, name, c.ID)
	switch {
	case err == nil && settled(a):
		return a, refusedBy(c.Act, a)
	case err != nil || a.Handed:
		return a, unknownWhether(c.Act, why)
	}
	said := fmt.Errorf("%s: %s; it was withdrawn before the prime had it, and is never carried out", c.Act, why)
	if again {
		return a, NotNow{said}
	}
	return a, said
}

func (f *Factory) MayCarry(c Carried, act string, items []string) error {
	if err := mayOrder(c.Hosts, c.Host, act, items, f.contributes); err != nil {
		return err
	}
	if (act == "apply" || act == "trial") && !fullID.MatchString(c.Commit) {
		return engine.Refusal("the command names no commit by its whole ID")
	}
	return nil
}

func (f *Factory) actsFor(c Carried) (Caller, error) {
	by, stands := f.standsIn(c.Item, c.Session)
	if it, err := f.item(c.Item); !stands || err != nil || it.Open[""].Worker != (cloud.Host{ID: c.Host}).Worker() {
		return Caller{}, engine.Refusal(fmt.Sprintf("the work of %s on %s that let it act as the orchestrator is over", veil(c.By), veil(c.Item)))
	}
	by.Act = c.ID
	return Caller{Actor: by, Inside: ofAgent, Item: c.Item, Proven: true}, nil
}

func (f *Factory) CallerOf(c Carried) (Caller, error) {
	if c.Item != "" {
		return f.actsFor(c)
	}
	by := Caller{Actor: engine.Actor{Name: veil(c.By), Kind: c.Kind, SignedIn: c.Account, Act: c.ID}}
	if by.Name == "" || by.Name != c.By || by.SignedIn == "" || by.Kind != ledger.KindPerson && by.Kind != ledger.KindAgent {
		return by, engine.Refusal("only a person or their agent session gives a command from another machine")
	}
	var err error
	if by.Maker, err = f.makerOf(c); err != nil {
		return by, err
	}
	if by.Kind == ledger.KindAgent {
		by.Roles, by.Session = []string{engine.Orchestrator}, sessionNamed(c.Session)
		return by, nil
	}
	f.Book.View(func(applied engine.Applied, _ engine.State) {
		person, _ := applied.PersonOf(by.SignedIn, by.Maker)
		by.Roles = person.Roles
	})
	return by, nil
}

func (f *Factory) makerOf(c Carried) (string, error) {
	i := slices.IndexFunc(c.Hosts, func(h cloud.Host) bool { return h.ID == c.Host })
	if i < 0 || !c.Hosts[i].Manages {
		return "", nil
	}
	applied, err := f.Book.Applied()
	if err != nil {
		return "", err
	}
	set := applied.Sets[applied.Current]
	if set == nil || len(set.Roles) == 0 || applied.Out[c.Account] || slices.Contains(applied.StaffOf(set).Names(), c.Account) {
		return "", nil
	}
	events, err := f.store.about(applied.Current)
	if err != nil {
		return "", err
	}
	for _, e := range slices.Backward(events) {
		if e.Operation == engine.OpApplied && e.Sequence > c.Head.Sequence {
			return "", NotYet{errors.New("the server does not know yet what was applied")}
		}
	}
	return c.Account, nil
}

func (f *Factory) carriedFile(id string) string {
	return f.runtime("carried", filepath.Base(id)+".json")
}

func (f *Factory) carryCommands(ctx context.Context, hosts []cloud.Host, head cloud.Head, commands []cloud.Command, acts []Carried) (answers []cloud.Answer, faults error) {
	made, open := map[string]uint64{}, map[string]bool{}
	all := slices.Clone(acts)
	for _, c := range commands {
		all = append(all, Carried{Command: c})
	}
	for _, c := range all {
		c.Hosts, c.Head = hosts, head
		open[f.carriedFile(c.ID)] = true
		done, err := f.carryOnce(ctx, c)
		faults = errors.Join(faults, err)
		if settled(done.Answer) {
			answers, made[c.ID] = append(answers, done.Answer), done.Event
		}
	}
	files, err := filepath.Glob(f.runtime("carried", "*.json"))
	faults = errors.Join(faults, err)
	for _, file := range files {
		if !open[file] {
			faults = errors.Join(faults, os.Remove(file))
		}
	}
	told, err := f.reached(ctx, answers, made)
	return told, errors.Join(faults, err)
}

func (f *Factory) carryOnce(ctx context.Context, c Carried) (done carried, err error) {
	subject, event, made, err := f.Book.Made(c.ID)
	if err != nil {
		return done, err
	}
	data, err := os.ReadFile(f.carriedFile(c.ID))
	if err == nil {
		err = json.Unmarshal(data, &done)
	}
	switch {
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return carried{}, err
	case err == nil && done.Event == event && done.Subject == subject:
		return done, nil
	case made:
		e, err := f.store.one(event - 1)
		if err != nil {
			return carried{}, err
		}
		became, code := "carried out", 0
		if e.Operation == OpRefused {
			became, code = "refused", 1
		}
		said := fmt.Sprintf("%s was %s: it is entry %d of the ledger, about %s; what it printed was lost\n", c.Act, became, event, cmp.Or(subject, "the factory"))
		return carried{cloud.Answer{ID: c.ID, Err: []byte(said), Exit: &code}, subject, event}, nil
	}
	if err := f.hearsFrom(ctx, c); err != nil {
		return carried{}, err
	}
	a, err := f.Carry(ctx, f, c)
	if err != nil {
		return carried{}, err
	}
	a.ID, a.Out, a.Err, a.Refused = c.ID, []byte(veil(string(a.Out))), []byte(veil(string(a.Err))), veil(a.Refused)
	if subject, event, _, err = f.Book.Made(c.ID); err != nil {
		return carried{}, err
	}
	done = carried{a, subject, event}
	if data, err = json.Marshal(done); err == nil {
		err = os.MkdirAll(f.runtime("carried"), 0o700)
	}
	if err == nil {
		err = writeSynced(f.carriedFile(c.ID), data)
	}
	return done, err
}

func (f *Factory) hearsFrom(ctx context.Context, c Carried) error {
	if c.Kind != ledger.KindAgent || c.Item != "" {
		return nil
	}
	if now, err := f.Config(ctx); err != nil || now.Session.GoneAfter == nil {
		return err
	}
	return f.hearSession(time.Now())
}
