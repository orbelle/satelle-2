package slack

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	Pause = 2 * time.Second

	longestPause = 5 * time.Minute
	leaving      = 5 * time.Second
	keyLost      = "the key of the workspace cannot be read with the client secret that the server has"
	notListening = "the factory does not listen in this channel any more"
)

type Carrier struct {
	App   *App
	Store *store.Slack

	base   string
	pause  time.Duration
	report *service.Report
	log    *log.Logger
	wake   chan struct{}
	stop   context.CancelFunc
	runs   sync.WaitGroup
}

func Start(app *App, held *store.Server, s *service.Service, base string, pause time.Duration) *Carrier {
	ctx, stop := context.WithCancel(context.Background())
	c := &Carrier{App: app, Store: held.Slack(app.ClientSecret), base: base, pause: pause, report: s.Report, log: s.Log, wake: make(chan struct{}, 1), stop: stop}
	c.runs.Go(func() { c.run(ctx) })
	return c
}

func (c *Carrier) Close() {
	c.stop()
	c.runs.Wait()
}

func (c *Carrier) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Carrier) run(ctx context.Context) {
	again := time.NewTicker(c.pause)
	defer again.Stop()
	for {
		c.task(ctx, func(ctx context.Context) error {
			due, err := c.Store.Due(ctx)
			for _, factory := range due {
				c.runs.Go(func() { c.task(ctx, func(ctx context.Context) error { return c.carry(ctx, factory) }) })
			}
			return err
		})
		select {
		case <-ctx.Done():
			return
		case <-again.C:
		case <-c.wake:
		}
	}
}

func (c *Carrier) task(ctx context.Context, do func(context.Context) error) {
	err := c.report.Task(ctx, service.KindSlack, "carry", do)
	if err != nil && ctx.Err() == nil && !errors.Is(err, store.ErrSlackLost) {
		c.log.Printf("carrying between Slack and a factory failed: %v", err)
	}
}

type run struct {
	*Carrier
	*store.SlackHold
}

func (c *Carrier) carry(ctx context.Context, factory int64) error {
	h, held, err := c.Store.Hold(ctx, factory)
	if err != nil || !held {
		return err
	}
	defer func() {
		left, cancel := context.WithTimeout(context.WithoutCancel(ctx), leaving)
		defer cancel()
		if err := h.Release(left); err != nil {
			c.log.Printf("the lease of a factory for Slack was not given back: %v", err)
		}
	}()
	r := run{c, h}
	if h.KeyLost && !h.Rests {
		h.Rests = true
		if err := h.Stop(ctx, keyLost); err != nil {
			return err
		}
	}
	if !h.Rests {
		if err := r.words(ctx); err != nil {
			return err
		}
	}
	more, err := h.Read(ctx, r)
	if err != nil {
		return err
	}
	if !h.Rests {
		err = r.posts(ctx)
	}
	if more {
		c.Wake()
	}
	return err
}

func (r run) fails(ctx context.Context, err error) (ended string, fault error) {
	var refused Refusal
	if !errors.As(err, &refused) {
		return "", err
	}
	switch refused.Class {
	case GivesUp:
		return refused.Error(), nil
	case Stops:
		r.Rests = true
		return "", r.Stop(ctx, refused.Error())
	}
	r.Rests = true
	pause := min(longestPause, r.pause<<min(r.Waited, 16))
	return "", r.SlackHold.Wait(ctx, refused.Error(), max(pause, refused.After))
}

func (r run) words(ctx context.Context) error {
	for {
		w, found, err := r.Next(ctx)
		if err != nil || !found {
			return err
		}
		if err := r.Renew(ctx); err != nil {
			return err
		}
		text, named := Typed(w.Text, r.Bot)
		person, err := r.App.Person(ctx, r.Key, w.Person)
		link := ""
		if err == nil && w.Request == "" && named && text != "" {
			if link, err = r.App.Permalink(ctx, r.Key, w.Channel, w.TS); errors.As(err, new(Refusal)) && err.(Refusal).Class == GivesUp {
				err = nil
			}
		}
		if err != nil {
			ended, fault := r.fails(ctx, err)
			if fault != nil || ended == "" {
				return fault
			}
			if err := r.Settle(ctx, w, "", func(store.Access, bool) store.SlackDeed {
				return store.SlackDeed{Says: r.page("", "This was not taken, because it is not known who wrote it. "+ended+".")}
			}); err != nil {
				return err
			}
			continue
		}
		if err := r.Settle(ctx, w, person.Address(r.Team), func(by store.Access, member bool) store.SlackDeed {
			return r.deed(w, by, member, text, link, named)
		}); err != nil {
			return err
		}
		if r.Waited != 0 {
			if err := r.Well(ctx); err != nil {
				return err
			}
			r.Waited = 0
		}
	}
}

func (r run) page(at, text string) string {
	return Shown(text, r.base+cloud.PageOf(r.Factory)+at)
}

func (r run) act(what string, w store.SlackWord) cloud.Act {
	sum := sha256.Sum256([]byte(strings.Join([]string{cloud.Slack, what, r.Team, w.Channel, w.TS}, "\x00")))
	return cloud.Act{ID: "act_" + hex.EncodeToString(sum[:16]), What: what, About: w.Request}
}

func (r run) deed(w store.SlackWord, by store.Access, member bool, text, link string, named bool) (d store.SlackDeed) {
	at := ""
	if w.Request != "" {
		at = cloud.StoryAt(w.Request)
	}
	says := func(format string, args ...any) store.SlackDeed {
		return store.SlackDeed{Says: r.page(at, fmt.Sprintf(format, args...))}
	}
	lacks := func(right string) store.SlackDeed {
		return says("This was not taken. It needs the right %s in the factory %s, and %s does not have it.", right, r.Factory, by.Name)
	}
	switch {
	case w.Request == "" && !named:
		return d
	case !member:
		d = says("No member of the factory %s has the confirmed address of your Slack account, so nothing was taken. Ask whoever manages the factory to invite you with that address. Once you have joined, write here again.", r.Factory)
		d.Once = true
		return d
	case text == "" && named:
		return says("To ask the factory %s for something, name me and say in the same message what you want. In the thread of a request, naming me with your words talks to its agent.", r.Factory)
	case text == "":
		return d
	case !by.May(engine.RightAsk):
		return lacks(engine.RightAsk)
	case w.Request == "":
		a := r.act(cloud.ActRequest, w)
		a.Story = &cloud.Story{Text: text, Source: cloud.Slack, SourceName: by.Name, Link: link}
		return store.SlackDeed{Acts: []cloud.Act{a}, Raises: true}
	case by.Name != w.Raiser && !by.May(engine.RightSee):
		return lacks(engine.RightSee)
	}
	heard := r.act(cloud.ActHeard, w)
	heard.To, heard.At, heard.Reason = cloud.Slack, w.Channel+":"+w.TS, text
	d.Acts = []cloud.Act{heard}
	switch {
	case named && by.Name == w.Raiser:
		talk := r.act(cloud.ActTalk, w)
		talk.Reason = text
		d.Acts = append(d.Acts, talk)
	case named:
		d.Says = says("Your words were passed on as a message of this request. In Slack only %s, who raised it, talks with its agent. Whoever has the right %s does that on the page.", w.Raiser, engine.RightChange).Says
	}
	return d
}

type told struct {
	What, Text, Way, Reason string
	Full                    bool
	Message                 uint64
	Drafts                  []struct{ Title string }
}

func (r run) TakenBack(act, by string) string {
	return r.page("acts/"+act, cmp.Or(by, "Somebody")+" took this request back, and it was not raised.")
}

func (r run) Event(e ledger.Event) store.SlackNews {
	var said told
	json.Unmarshal([]byte(e.Evidence), &said)
	at := cloud.StoryAt(e.Subject)
	says := func(kind store.SlackKind, at, text string) store.SlackNews {
		return store.SlackNews{Kind: kind, Text: r.page(at, text)}
	}
	switch e.Operation {
	case engine.OpCreated, cloud.OpAskedAgain:
		return says(store.SlackRaised, at, "This is the request "+e.Subject+". What is written in this thread belongs to it.")
	case engine.OpMessageWritten:
		if said.Way == cloud.Slack {
			n := says(store.SlackSaid, at, said.Text)
			n.Message = e.Sequence
			return n
		}
	case engine.OpMessageGiven, engine.OpMessageFailed:
		if said.Message != 0 {
			return store.SlackNews{Kind: store.SlackSettled, Message: said.Message}
		}
	case engine.OpTalkFailed:
		return says(store.SlackSaid, at, "The agent could not answer: "+said.Reason)
	case engine.OpTalkAnswered:
		text := said.Text
		if len(said.Drafts) != 0 {
			text += "\n\nDrafts of stories, which are changed and raised on the page:"
			for _, d := range said.Drafts {
				text += "\n• " + d.Title
			}
		}
		return says(store.SlackSaid, at, text)
	case cloud.OpTakenBack:
		return store.SlackNews{Kind: store.SlackDeclined, Text: r.TakenBack(e.Session, "")}
	case cloud.OpRefused:
		switch said.What {
		case cloud.ActRequest:
			if said.Full {
				said.Reason = cloud.NoRoom
			}
			return says(store.SlackDeclined, "acts/"+e.Session, "This request was not raised: "+said.Reason)
		case cloud.ActTalk:
			return says(store.SlackDeclined, at, "The agent did not get this: "+said.Reason)
		case cloud.ActHeard:
			return says(store.SlackDeclined, at, "This was not kept as a message of the request: "+said.Reason)
		}
	}
	return store.SlackNews{}
}

func (r run) posts(ctx context.Context) error {
	for {
		p, found, err := r.SlackHold.Post(ctx)
		if err != nil || !found {
			return err
		}
		if err := r.Renew(ctx); err != nil {
			return err
		}
		ts, ended := "", ""
		if !p.Listens {
			ended = notListening
		} else if ts, err = r.post(ctx, p); err != nil {
			var fault error
			if ended, fault = r.fails(ctx, err); fault != nil || ended == "" {
				return fault
			}
		}
		if ts != "" {
			ts = p.Channel + ":" + ts
		}
		if err := r.Posted(ctx, p, ts, ended); err != nil {
			return err
		}
		r.Waited = 0
	}
}

func (r run) post(ctx context.Context, p store.SlackPost) (string, error) {
	id := strconv.FormatInt(p.ID, 10)
	if !p.Tried.IsZero() {
		if ts, err := r.App.Find(ctx, r.Key, p.Channel, p.Thread, id, p.Tried); err != nil || ts != "" {
			return ts, err
		}
		if err := r.Renew(ctx); err != nil {
			return "", err
		}
	}
	if err := r.SlackHold.Tries(ctx, p, true); err != nil {
		return "", err
	}
	ts, err := r.App.Post(ctx, r.Key, p.Channel, p.Thread, id, p.Text)
	var refused Refusal
	if errors.As(err, &refused) && refused.NotTaken {
		if err := r.SlackHold.Tries(ctx, p, false); err != nil {
			return "", err
		}
	}
	return ts, err
}
