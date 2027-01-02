package post

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	tag         = "satelle"
	subjectMost = 200
	reasonMost  = 500
	settling    = 5 * time.Second
	refusedKey  = time.Hour
	account     = " (needs an account)"
	invites     = "no-reply"
)

var (
	addresses  = regexp.MustCompile(`[^\s<>"'(),:;]+@[^\s<>"'(),:;]+`)
	simple     = regexp.MustCompile(`^[A-Za-z0-9 _-]+$`)
	wholeID    = regexp.MustCompile(`^[^<>\s]+$`)
	needsLogin = []string{"f", "settings", "keys", "clients", "device"}
)

type labelled struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type email struct {
	From    string            `json:"from"`
	To      []string          `json:"to"`
	Subject string            `json:"subject"`
	Text    string            `json:"text"`
	Headers map[string]string `json:"headers,omitempty"`
	Tags    []labelled        `json:"tags"`
}

func linksOf(base string) *regexp.Regexp {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil
	}
	return regexp.MustCompile(`(?i)(?:https?://)?` + regexp.QuoteMeta(u.Host) + `/([a-z]+)[^\s<>"]*`)
}

func (o *Office) invitation(d store.Draft) ([]byte, error) {
	said := line(d.By) + " invites you to the factory " + line(d.Factory)
	return json.Marshal(email{From: "Satelle <" + o.Address(invites) + ">", To: []string{d.To}, Subject: within(said, subjectMost), Tags: []labelled{{tag, d.Key}},
		Text: said + ".\n\nJoin with this link. It holds until " + d.Expires.UTC().Format("2006-01-02 15:04") + " UTC:\n" + o.base + cloud.InvitationPath + d.Secret + "\n"})
}

func (o *Office) compose(d store.Draft) ([]byte, error) {
	if d.Secret != "" {
		return o.invitation(d)
	}
	from := (&mail.Address{Name: d.Factory, Address: o.Address(d.Name)}).String()
	if simple.MatchString(d.Factory) {
		from = d.Factory + " <" + o.Address(d.Name) + ">"
	}
	subject := cmp.Or(line(d.Subject), d.Item)
	if len(subject) < 3 || !strings.EqualFold(subject[:3], "re:") {
		subject = "Re: " + subject
	}
	m := email{From: from, To: []string{d.To}, Subject: within(subject, subjectMost), Text: o.words(d), Tags: []labelled{{tag, d.Key}}}
	var before []string
	for _, id := range d.Before {
		if wholeID.MatchString(id) {
			before = append(before, "<"+id+">")
		}
	}
	if len(before) != 0 {
		m.Headers = map[string]string{"In-Reply-To": before[len(before)-1], "References": strings.Join(before, " ")}
	}
	return json.Marshal(m)
}

func (o *Office) words(d store.Draft) string {
	text := d.Text
	if o.links != nil {
		text = o.links.ReplaceAllStringFunc(text, func(link string) string {
			if !slices.Contains(needsLogin, strings.ToLower(o.links.FindStringSubmatch(link)[1])) {
				return link
			}
			bare := strings.TrimRight(link, ".,;:!?)]}'*_")
			return bare + account + link[len(bare):]
		})
	}
	end := "This mail was written by a program for the factory " + d.Factory + ". It is about the request " + d.Item + ". An answer to it reaches the factory."
	if d.ByPerson {
		end += " The words above are by a person of the factory."
	}
	return strings.TrimRight(text, " \t\r\n") + "\n\n" + end + "\n"
}

func reason(text string) string {
	return within(addresses.ReplaceAllString(line(text), "(address)"), reasonMost)
}

func midnight(now time.Time) time.Time { return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour) }

func quota(month bool, until time.Time) string {
	of := "daily"
	if month {
		of = "monthly"
	}
	return "the " + of + " quota of Resend is reached, and it is tried again after " + until.UTC().Format("2006-01-02 15:04") + " UTC"
}

func outcome(err error, now time.Time) store.Outcome {
	if err == nil {
		return store.Outcome{State: staff.Sent}
	}
	var no refused
	if !errors.As(err, &no) || no.status >= 500 || no.status == http.StatusRequestTimeout || no.name == "concurrent_idempotent_requests" {
		return store.Outcome{State: staff.Waits, Why: "Resend gave no clear answer, and the same mail is tried again", Next: now.Add(sooner), Unsure: true}
	}
	said := reason(cmp.Or(no.message, no.name, no.Error()))
	switch {
	case no.name == "daily_quota_exceeded" || no.name == "monthly_quota_exceeded":
		until := midnight(now)
		if no.after >= time.Minute {
			until = now.Add(no.after)
		}
		return store.Outcome{State: staff.Waits, Why: quota(no.name == "monthly_quota_exceeded", until), Next: until, Quota: true}
	case no.status == http.StatusTooManyRequests:
		return store.Outcome{State: staff.Waits, Next: now.Add(max(no.after, time.Second))}
	case no.status == http.StatusUnauthorized || no.status == http.StatusForbidden:
		return store.Outcome{State: staff.Waits, Why: staff.WaitsNotLet + ": " + said, Next: now.Add(refusedKey)}
	}
	return store.Outcome{State: staff.Failed, Why: "Resend refused it: " + said}
}

func (o *Office) Send(ctx context.Context) error {
	for ctx.Err() == nil {
		p, err := o.store.NextPosting(ctx, o.compose)
		if p == nil {
			return err
		}
		of := outcome(o.resend.send(ctx, p.Key, p.Mail), time.Now())
		settled, cancel := context.WithTimeout(context.WithoutCancel(ctx), settling)
		err = errors.Join(err, o.store.Posted(settled, *p, of))
		cancel()
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (o *Office) sends(ctx context.Context) {
	said := ""
	for {
		err := o.Send(ctx)
		if ctx.Err() != nil {
			return
		}
		now := ""
		if err != nil {
			now = err.Error()
		}
		if now != said && now != "" {
			o.log.Printf("the mail that goes out was not all dealt with, and is tried again in %s: %v", often, err)
		}
		said = now
		select {
		case <-ctx.Done():
			return
		case <-time.After(often):
		}
	}
}

func (o *Office) reported(ctx context.Context, kind string, at time.Time, data json.RawMessage) error {
	type told struct {
		Message string `json:"message"`
		Reason  string `json:"reason"`
	}
	var of struct {
		MessageID  string            `json:"message_id"`
		Tags       map[string]string `json:"tags"`
		Bounce     told              `json:"bounce"`
		Failed     told              `json:"failed"`
		Suppressed told              `json:"suppressed"`
	}
	r := store.Report{At: at}
	switch kind {
	case "email.sent":
		r.State = staff.Sent
	case "email.delivered":
		r.State = staff.Delivered
	case "email.delivery_delayed":
		r.State = staff.Delayed
	case "email.bounced":
		r.State, r.Stops = staff.Bounced, true
	case "email.complained":
		r.State, r.Stops = staff.Spam, true
	case "email.failed":
		r.State = staff.Failed
	case "email.suppressed":
		r.State, r.Stops = staff.Failed, true
	default:
		return nil
	}
	if json.Unmarshal(data, &of) != nil || of.Tags[tag] == "" {
		return nil
	}
	if at.IsZero() {
		return errors.New("a signed webhook of a mail that went out names no time")
	}
	r.Key, r.MessageID = of.Tags[tag], line(of.MessageID)
	switch kind {
	case "email.delivery_delayed":
		r.Why = "the mail server of its reader does not take it yet"
	case "email.bounced":
		r.Why = cmp.Or(reason(of.Bounce.Message), "the mail server of its reader refused it")
	case "email.complained":
		r.Why = "its reader marked it as spam"
	case "email.failed":
		r.Why = cmp.Or(reason(of.Failed.Reason), "Resend could not send it")
		if strings.Contains(of.Failed.Reason, "quota") {
			r.State, r.Until = staff.Waits, midnight(time.Now())
			r.Why = quota(strings.Contains(of.Failed.Reason, "month"), r.Until)
		}
	case "email.suppressed":
		r.Why = cmp.Or(reason(of.Suppressed.Message), "Resend sends nothing to its reader")
	}
	return o.store.Reported(ctx, r)
}

func (o *Office) Resume(ctx context.Context, account int64, factory string, id int64) error {
	address, err := o.store.Stopped(ctx, account, factory, id)
	if err != nil {
		return err
	}
	if err := o.unlists(ctx, address); err != nil {
		return err
	}
	return o.store.Resume(ctx, account, factory, id)
}

func (o *Office) unlists(ctx context.Context, address string) error {
	if err := o.resend.unsuppress(ctx, address); err != nil {
		o.log.Printf("an address was not taken off the list of Resend: %v", err)
		return cloud.Refuse(http.StatusServiceUnavailable, "Resend did not take the address off its list, so nothing goes there yet. Try again later.")
	}
	return nil
}

func (o *Office) Again(ctx context.Context, account int64, factory string, invitation int64) (secret string, err error) {
	address, err := o.store.StoppedInvitation(ctx, account, factory, invitation)
	if err != nil {
		return "", err
	}
	if address != "" {
		if err := o.unlists(ctx, address); err != nil {
			return "", err
		}
	}
	return o.store.Again(ctx, account, factory, invitation)
}
