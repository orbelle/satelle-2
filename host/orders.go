package host

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	outlast = 2 * time.Minute
	orderOf = "run_"
)

type NotNow struct{ Why error }

type Kept struct{ Away }

func (n NotNow) Error() string { return n.Why.Error() }

func (f *Factory) FromScript(ctx context.Context, item, act, about, file string) (id string, err error) {
	return f.fromScript(ctx, item, act, about, file, outlast)
}

func (f *Factory) fromScript(ctx context.Context, item, act, about, file string, limit time.Duration) (id string, err error) {
	var s Story
	if err := f.afterSupply(ctx, func() (err error) { _, s, err = f.wording(ctx, file); return err }); err != nil {
		return "", err
	}
	o := cloud.Order{What: cloud.ActNew, About: about, Story: s.ordered()}
	if act == "story revise" {
		o.What = cloud.ActChange
	}
	return f.passOn(ctx, item, act, o, limit)
}

func (f *Factory) afterSupply(ctx context.Context, read func() error) error {
	err := read()
	if err == nil {
		return nil
	}
	if f.lacks(ctx) != nil {
		source, _ := f.source()
		if err := f.hold(ctx, source); err != nil {
			return NotNow{err}
		}
	}
	return read()
}

func (f *Factory) RequestFromScript(ctx context.Context, item string, s Story, code *cloud.Code, process bool) (id string, err error) {
	return f.requestFromScript(ctx, item, s, code, process, outlast)
}

func (f *Factory) requestFromScript(ctx context.Context, item string, s Story, code *cloud.Code, process bool, limit time.Duration) (id string, err error) {
	if err := f.afterSupply(ctx, func() error { _, err := f.Config(ctx); return err }); err != nil {
		return "", err
	}
	if _, err := s.request(code, process); err != nil {
		return "", err
	}
	return f.passOn(ctx, item, "request", cloud.Order{What: cloud.ActRequest, Story: s.ordered(), Code: code, Process: process}, limit)
}

func (s Story) ordered() *cloud.Story {
	story := cloud.Story(s.veiled())
	return &story
}

func (f *Factory) RaiseFromAgent(ctx context.Context, item string, r cloud.Raise) (action string, err error) {
	return f.raiseFromAgent(ctx, item, r, outlast)
}

func (f *Factory) raiseFromAgent(ctx context.Context, item string, r cloud.Raise, limit time.Duration) (action string, err error) {
	r.Kind, r.Wrong, r.Mends = veil(r.Kind), veil(r.Wrong), veil(r.Mends)
	return f.passOnce(ctx, item, "raise", cloud.Order{What: cloud.OrderTrouble, About: item, Raise: &r}, limit)
}

func (f *Factory) FindingFromAgent(ctx context.Context, item string, n cloud.Finding) (number string, err error) {
	return f.findingFromAgent(ctx, item, n, outlast)
}

func (f *Factory) findingFromAgent(ctx context.Context, item string, n cloud.Finding, limit time.Duration) (number string, err error) {
	n.Kind, n.Text = veil(n.Kind), strings.TrimSpace(veil(n.Text))
	return f.passOnce(ctx, item, "finding new", cloud.Order{What: cloud.OrderFinding, About: item, Finding: &n}, limit)
}

func (f *Factory) passOnce(ctx context.Context, item, act string, o cloud.Order, limit time.Duration) (id string, err error) {
	id, err = f.passOn(ctx, item, act, o, limit)
	var later NotNow
	if errors.As(err, &later) {
		again := "raise it again"
		if o.What == cloud.OrderFinding {
			again = "write it again"
		}
		err = NotNow{fmt.Errorf("%w; it is not kept for later, so %s", later.Why, again)}
	}
	return id, err
}

func (f *Factory) passOn(ctx context.Context, item, act string, o cloud.Order, limit time.Duration) (id string, err error) {
	key, err := json.Marshal([]any{item, o})
	if err != nil {
		return "", err
	}
	o.ID = fmt.Sprintf("%s%x", orderOf, sha256.Sum256(key))
	waits, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var why error
	for waits.Err() == nil {
		j, err := f.joined()
		if err != nil {
			return "", err
		}
		if err = f.MayChange(waits, act); j == nil || err == nil {
			id, _, err = f.do(ctx, o)
			return id, err
		}
		if errors.As(err, new(NotWhole)) {
			return "", err
		}
		var away Away
		if errors.As(err, &away) {
			id, kept, err := f.keepOrder(ctx, o)
			if kept {
				err = Kept{away}
			}
			return id, err
		}
		a, fault := f.order(waits, j, o)
		switch {
		case a.Refused != "":
			return "", engine.Refusal(a.Refused)
		case a.Story != "":
			return a.Story, nil
		case waits.Err() == nil || why == nil:
			why = cmp.Or(fault, err)
		}
		wait(waits, time.Second)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", NotNow{fmt.Errorf("%s got no answer within %s: %w", act, limit, why)}
}

func (f *Factory) order(ctx context.Context, j *joined, o cloud.Order) (cloud.Answer, error) {
	s, err := f.signedIn(ctx, j.Server)
	if err != nil {
		return cloud.Answer{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, answering)
	defer cancel()
	return s.Order(ctx, j.Name, o)
}

func (f *Factory) do(ctx context.Context, o cloud.Order) (id string, sequence uint64, err error) {
	fromAgent := o.What == cloud.OrderTrouble && o.Raise != nil || o.What == cloud.OrderFinding && o.Finding != nil
	if !fromAgent && (!slices.Contains([]string{cloud.ActNew, cloud.ActRequest, cloud.ActChange}, o.What) || o.Story == nil) {
		return "", 0, engine.Refusal(fmt.Sprintf("a script may not order the act %q, or it holds no story", o.What))
	}
	err = f.keeping(func() error {
		if err := f.carryKept(); err != nil {
			return err
		}
		id, sequence, err = f.doOnce(ctx, o)
		return err
	})
	return id, sequence, err
}

func (f *Factory) ordered(o cloud.Order) (id string, sequence uint64, done bool, err error) {
	if _, _, late, err := f.Book.Made(tooLate + o.ID); late || err != nil {
		return "", 0, false, cmp.Or(err, error(engine.Refusal(o.About+" was changed since this was asked")))
	}
	return f.Book.Made(o.ID)
}

func (f *Factory) doOnce(ctx context.Context, o cloud.Order) (id string, sequence uint64, err error) {
	id, sequence, done, err := f.ordered(o)
	if n := o.Finding; o.What == cloud.OrderFinding && err == nil {
		if !done {
			err = f.Book.Found(o.About, engine.Finding{Kind: veil(n.Kind), Text: veil(n.Text), Session: n.Session}, engine.Actor{Name: n.Agent, Kind: ledger.KindAgent, Act: o.ID})
			if err != nil && !errors.Is(err, engine.ErrDone) {
				return "", 0, err
			}
			_, sequence, _, err = f.Book.Made(o.ID)
		}
		return strconv.FormatUint(sequence, 10), sequence, err
	}
	if done || err != nil {
		return id, sequence, err
	}
	if r := o.Raise; o.What == cloud.OrderTrouble {
		_, err := f.Raise(engine.Raising{Kind: r.Kind, Item: o.About, Wrong: r.Wrong, Mends: r.Mends}, r.Same, engine.Actor{Name: r.Agent, Kind: ledger.KindAgent, Act: o.ID})
		if err != nil && !errors.Is(err, engine.ErrDone) {
			return "", 0, err
		}
		id, sequence, _, err = f.Book.Made(o.ID)
		return id, sequence, err
	}
	by := satelle
	by.Act = o.ID
	if o.What == cloud.ActRequest {
		id, before, err := f.request(Story(*o.Story), o.Code, o.Process, by, f.Book.Request)
		if err != nil && !errors.Is(err, engine.ErrDone) || before != 0 {
			return id, before, err
		}
		id, sequence, _, err = f.Book.Made(o.ID)
		return id, sequence, err
	}
	c, err := f.Config(ctx)
	if err != nil {
		return "", 0, err
	}
	story, err := Story(*o.Story).judged(c)
	if err != nil {
		return "", 0, err
	}
	if o.What == cloud.ActChange {
		err = f.Book.Reword(o.About, story, by)
	} else if id, err = f.NewID("sto"); err == nil {
		err = f.Book.Create(id, story, by)
	}
	if err != nil && !errors.Is(err, engine.ErrDone) {
		return "", 0, err
	}
	id, sequence, _, err = f.Book.Made(o.ID)
	return id, sequence, err
}

func (f *Factory) orders(ctx context.Context, hosts []cloud.Host, orders []cloud.Order) (answers []cloud.Answer, faults error) {
	made := map[string]uint64{}
	for _, o := range orders {
		act, items := storyNew, []string(nil)
		if o.What == cloud.ActChange {
			act, items = storyRevise, []string{o.About}
		}
		id, sequence, err := "", uint64(0), cmp.Or(mayOrder(hosts, o.Host, act, items, f.contributes), f.mayLead(hosts, o))
		if err == nil {
			id, sequence, err = f.do(ctx, o)
		}
		var refused engine.Refusal
		switch {
		case errors.As(err, &refused):
			answers = append(answers, cloud.Answer{ID: o.ID, Refused: veil(refused.Error())})
		case err != nil:
			faults = errors.Join(faults, err)
		default:
			answers = append(answers, cloud.Answer{ID: o.ID, Story: id})
			made[o.ID] = sequence
		}
	}
	told, err := f.reached(ctx, answers, made)
	return told, errors.Join(faults, err)
}

func (f *Factory) reached(ctx context.Context, answers []cloud.Answer, made map[string]uint64) (told []cloud.Answer, err error) {
	last := uint64(0)
	for _, sequence := range made {
		last = max(last, sequence)
	}
	if last == 0 {
		return answers, nil
	}
	j, err := f.joined()
	if err == nil && j != nil && j.Sent < last {
		if err = f.send(ctx); err == nil {
			j, err = f.joined()
		}
	}
	sent := uint64(0)
	if err == nil && j != nil {
		sent = j.Sent
	}
	for _, a := range answers {
		if made[a.ID] <= sent {
			told = append(told, a)
		}
	}
	return told, err
}
