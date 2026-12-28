package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/engine"
)

var errReplaced = errors.New("another machine is prime, and its ledger does not hold that this one took the message")

func (f *Factory) WriteMessage(id, text string, by engine.Actor) (uint64, error) {
	return f.Book.WriteMessage(id, veil(text), by)
}

func (f *Factory) ReceiveMessage(ctx context.Context, id string, m engine.Message, by engine.Actor) (uint64, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return 0, err
	}
	m.To = cmp.Or(m.To, c.Name)
	return f.Book.ReceiveMessage(id, veiledMessage(m), by)
}

func veiledMessage(m engine.Message) engine.Message {
	for _, text := range []*string{&m.From, &m.To, &m.Way, &m.WayID} {
		*text = strings.TrimSpace(veil(*text))
	}
	m.Text = veil(m.Text)
	return m
}

func (f *Factory) MessageSent(message uint64, wayID string, by engine.Actor) error {
	return f.Book.MessageSent(message, strings.TrimSpace(veil(wayID)), by)
}

func (f *Factory) MessageDelivered(message uint64, by engine.Actor) error {
	return f.Book.MessageDelivered(message, by)
}

func (f *Factory) MessageFailed(message uint64, reason string, by engine.Actor) error {
	return f.Book.MessageFailed(message, veil(reason), by)
}

func (f *Factory) TakeMessage(ctx context.Context, way string, by engine.Actor) (engine.Taken, error) {
	return f.takeMessage(ctx, way, by, outlast)
}

func (f *Factory) takeMessage(ctx context.Context, way string, by engine.Actor, limit time.Duration) (taken engine.Taken, err error) {
	j, err := f.joined()
	switch {
	case err != nil:
		return taken, err
	case j != nil && !j.Away.IsZero():
		return taken, NotNow{errors.New("no message is given out while the server does not answer")}
	case j != nil && !f.Serving():
		return taken, NotNow{errors.New("no message is given out while serve does not run, because the server would not know of it")}
	}
	once := by
	if by.SignedIn == "" {
		once.Act = newUUID()
	}
	taken, err = f.Book.TakeMessage(strings.TrimSpace(veil(way)), once)
	if err != nil || taken.Item == "" {
		return engine.Taken{}, err
	}
	taken.Message = veiledMessage(taken.Message)
	if j == nil || by.SignedIn != "" {
		return taken, nil
	}
	err = f.reaches(ctx, taken.Event, once.Act, limit)
	switch {
	case err == nil:
		return taken, nil
	case errors.Is(err, errReplaced):
		return engine.Taken{}, NotNow{err}
	}
	why := fmt.Errorf("message %d was given to nobody, because the server did not take the record of it: %w", taken.ID, err)
	return engine.Taken{}, NotNow{errors.Join(why, f.MessageFailed(taken.ID, why.Error(), by))}
}

func (f *Factory) reaches(ctx context.Context, taken uint64, act string, limit time.Duration) error {
	waits, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		j, err := f.joined()
		if err != nil {
			return err
		}
		if j == nil || j.Sent >= taken {
			events, err := f.store.Read(taken - 1)
			if err == nil && (len(events) == 0 || events[0].Session != act) {
				err = errReplaced
			}
			return err
		}
		if waits.Err() != nil {
			return cmp.Or(ctx.Err(), fmt.Errorf("it did not within %s", limit))
		}
		wait(waits, every)
	}
}
