package post

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
)

const (
	atOnce  = 2
	overlap = time.Hour
	between = time.Hour
	sooner  = 5 * time.Minute
	often   = 5 * time.Second
)

var (
	ErrRefused = errors.New("the webhook is refused")

	domains = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	ids     = regexp.MustCompile(`<([^<>\s]+)>`)
)

type Settings struct {
	Key    string
	Secret string
	Domain string
	Origin string
	Base   string
}

type Office struct {
	domain string
	base   string
	secret []byte
	links  *regexp.Regexp
	resend resend
	store  *store.Server
	log    cloud.Log
	turns  chan struct{}
}

func New(s Settings, held *store.Server, log cloud.Log) (*Office, error) {
	key, err := keyOf(s.Secret)
	if err != nil {
		return nil, err
	}
	domain := strings.ToLower(s.Domain)
	if !domains.MatchString(domain) {
		return nil, errors.New("the mail domain is none, such as mail.example.com")
	}
	return &Office{domain: domain, base: s.Base, secret: key, links: linksOf(s.Base), resend: resend{origin: s.Origin, key: s.Key}, store: held, log: log, turns: make(chan struct{}, atOnce)}, nil
}

func (o *Office) Hook(ctx context.Context, h http.Header, body []byte) error {
	if err := verify(o.secret, h, body, time.Now()); err != nil {
		return errors.Join(ErrRefused, err)
	}
	var said struct {
		Type      string          `json:"type"`
		CreatedAt moment          `json:"created_at"`
		Data      json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &said) != nil {
		return errors.New("a signed webhook cannot be read")
	}
	if said.Type != "email.received" {
		return o.reported(ctx, said.Type, said.CreatedAt.Time, said.Data)
	}
	var of struct {
		received
		EmailID string `json:"email_id"`
	}
	if json.Unmarshal(said.Data, &of) != nil {
		return errors.New("a signed webhook of a mail cannot be read")
	}
	of.ID = of.EmailID
	return o.take(ctx, of.received)
}

func (o *Office) ours(m received) (names []string) {
	for _, to := range slices.Concat(m.To, m.Cc, m.Bcc, m.ReceivedFor) {
		at := strings.LastIndex(bare(to), "@")
		if at > 0 && strings.EqualFold(bare(to)[at+1:], o.domain) {
			names = append(names, strings.ToLower(bare(to)[:at]))
		}
	}
	return names
}

func bare(address string) string {
	if a, err := mail.ParseAddress(address); err == nil {
		return a.Address
	}
	return strings.TrimSpace(address)
}

func (o *Office) take(ctx context.Context, m received) error {
	names := o.ours(m)
	if len(names) == 0 {
		return nil
	}
	if m.ID == "" || m.CreatedAt.IsZero() {
		return errors.New("a mail came without its ID or time")
	}
	select {
	case o.turns <- struct{}{}:
		defer func() { <-o.turns }()
	case <-ctx.Done():
		return ctx.Err()
	}
	factories, err := o.store.Wanted(ctx, names, m.ID, m.CreatedAt.Time)
	if err != nil || len(factories) == 0 {
		return err
	}
	whole, err := o.resend.get(ctx, m.ID)
	var lost gone
	if err != nil && !errors.As(err, &lost) {
		return err
	}
	letter := whole.letter()
	if lost != "" {
		letter = m.letter()
		letter.Fault, letter.Text = lost.Error(), with("", lost.Error())
	}
	letter.ID, letter.At = m.ID, m.CreatedAt.Time
	var faults error
	for _, factory := range factories {
		faults = errors.Join(faults, o.store.TakeIn(ctx, factory, letter))
	}
	return faults
}

func (m received) letter() store.Mail {
	subject, text := words(m)
	l := store.Mail{MessageID: store.MessageID(line(m.MessageID)), Sender: line(bare(m.From)), Subject: subject, Text: text, DMARC: line(m.Authentication.DMARC), Fault: m.automatic()}
	replied, before := ids.FindAllStringSubmatch(clean(m.Headers["in-reply-to"]), -1), ids.FindAllStringSubmatch(clean(m.Headers["references"]), -1)
	slices.Reverse(before)
	for _, id := range slices.Concat(replied, before) {
		if id := store.MessageID(id[1]); id != "" {
			l.Answers = append(l.Answers, id)
		}
	}
	return l
}

func (m received) automatic() string {
	is := func(name string, any ...string) bool {
		value, _, _ := strings.Cut(m.Headers[name], ";")
		return slices.Contains(any, strings.ToLower(strings.TrimSpace(value)))
	}
	has := func(name string) bool { return strings.TrimSpace(m.Headers[name]) != "" }
	path, returns := m.Headers["return-path"]
	switch {
	case is("auto-submitted", "auto-replied"), has("x-autoreply"), has("x-autorespond"), is("precedence", "auto_reply"),
		returns && strings.Trim(path, "<> \t\r\n") == "":
		return "it is an automatic answer"
	case has("list-id"), is("precedence", "bulk", "list", "junk"):
		return "it comes from a mailing list"
	}
	return ""
}

func (o *Office) pass(ctx context.Context) error {
	began := time.Now()
	since, err := o.store.Mark(ctx)
	if err != nil {
		return err
	}
	all, err := o.resend.list(ctx, since.Add(-overlap))
	if err != nil {
		return err
	}
	var faults error
	for _, m := range slices.Backward(all) {
		faults = errors.Join(faults, o.take(ctx, m))
	}
	if faults != nil {
		return faults
	}
	return o.store.Marks(ctx, began)
}

func (o *Office) Run(ctx context.Context) {
	var sending sync.WaitGroup
	sending.Go(func() { o.sends(ctx) })
	defer sending.Wait()
	for {
		next := between
		err := o.pass(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			next = sooner
			o.log.Printf("the mail that Resend received was not all taken over, and is tried again in %s: %v", next, err)
		}
		if err := o.store.DropOld(ctx); err != nil && ctx.Err() == nil {
			o.log.Printf("the mail that was held for 14 days was not dropped: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

func (o *Office) Address(name string) string { return name + "@" + o.domain }
