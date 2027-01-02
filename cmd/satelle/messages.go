package main

import (
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/host"
)

var forWish = []string{"move", "hold", "unhold", "order", "start", "ask", "raise", "story new", "story revise", "story tag", "story contributor", "action pass", "action withdraw", "action take-back", "action resolve", "machine changed"}

func wishIn(args []string) (message uint64, rest []string, err error) {
	number, rest, err := option(args, "--for")
	if err != nil || number == "" {
		return 0, rest, err
	}
	if message, err = strconv.ParseUint(number, 10, 64); err != nil || message == 0 {
		return 0, nil, errUsage
	}
	return message, rest, nil
}

func (c call) messageTell(f *host.Factory) error {
	return c.writes(f, "message tell", f.Tell, c.args[0])
}

func (c call) messageAnswer(f *host.Factory) error {
	text, err := c.wordsGiven(c.args[1:])
	if err != nil {
		return err
	}
	return c.ofMessage(f, "message answer", c.args[0], func(message uint64, by engine.Actor) error {
		return f.AnswerWish(message, text, by)
	})
}

func (c call) messageDecline(f *host.Factory) error {
	affects, args, err := option(c.args, "--affects")
	if err != nil || affects == "" || len(args) < 2 {
		return errUsage
	}
	return c.ofMessage(f, "message decline", args[0], func(message uint64, by engine.Actor) error {
		return f.DeclineWish(message, affects, strings.Join(args[1:], " "), by)
	})
}

func (c call) messageWrite(f *host.Factory) error {
	return c.writes(f, "message write", f.WriteMessage, c.args[0])
}

func (c call) messageAsk(f *host.Factory) error {
	return c.writes(f, "message ask", func(factory, text string, by engine.Actor) (uint64, error) {
		return f.AskFactory(c.ctx, factory, text, by)
	})
}

func (c call) messageRead(f *host.Factory) error {
	return c.ofMessage(f, "message read", c.args[0], f.ReadAnswer)
}

func (c call) writes(f *host.Factory, act string, do func(id, text string, by engine.Actor) (uint64, error), items ...string) error {
	text, err := c.wordsGiven(c.args[1:])
	if err != nil {
		return err
	}
	by, err := c.change(f, act, items...)
	if err != nil {
		return err
	}
	message, err := do(c.args[0], text, by.Actor)
	if err != nil {
		return err
	}
	c.say("%d", message)
	return nil
}

func (c call) messageReceive(f *host.Factory) (err error) {
	var m engine.Message
	args := c.args[1:]
	for _, o := range []struct {
		name string
		into *string
	}{{"--way", &m.Way}, {"--id", &m.WayID}, {"--from", &m.From}, {"--to", &m.To}} {
		if *o.into, args, err = option(args, o.name); err != nil {
			return err
		}
	}
	if m.Way == "" || m.WayID == "" || m.From == "" {
		return errUsage
	}
	if m.Text, err = c.wordsGiven(args); err != nil {
		return err
	}
	by, err := c.change(f, "message receive", c.args[0])
	if err != nil {
		return err
	}
	if err := f.MayTouch(by, c.args[0]); err != nil {
		return err
	}
	message, err := f.ReceiveMessage(c.ctx, c.args[0], m, by.Actor)
	if err != nil {
		return err
	}
	c.say("%d", message)
	return nil
}

func (c call) messageTake(f *host.Factory) error {
	by, err := c.change(f, "message take")
	if err != nil {
		return err
	}
	taken, err := f.TakeMessage(c.ctx, c.args[0], by.Actor)
	if err != nil || taken.Item == "" {
		return err
	}
	return c.encode(taken)
}

func (c call) messageSent(f *host.Factory) error {
	id, args, err := option(c.args, "--id")
	if err != nil || len(args) != 1 {
		return errUsage
	}
	return c.ofMessage(f, "message sent", args[0], func(message uint64, by engine.Actor) error {
		return f.MessageSent(message, id, by)
	})
}

func (c call) messageDelivered(f *host.Factory) error {
	return c.ofMessage(f, "message delivered", c.args[0], f.MessageDelivered)
}

func (c call) messageFailed(f *host.Factory) error {
	return c.ofMessage(f, "message failed", c.args[0], func(message uint64, by engine.Actor) error {
		return f.MessageFailed(message, strings.Join(c.args[1:], " "), by)
	})
}

func (c call) ofMessage(f *host.Factory, act, number string, do func(uint64, engine.Actor) error) error {
	message, err := strconv.ParseUint(number, 10, 64)
	if err != nil {
		return errUsage
	}
	by, err := c.change(f, act)
	if err != nil {
		return err
	}
	return do(message, by.Actor)
}
