package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

const (
	dueInvite   = "state = '" + staff.Waits + "' AND used IS NULL AND ended IS NULL"
	tookNoQuota = "the quota of Resend was reached after it took the mail. Send it again"
)

type mailed struct {
	ID      int64
	Address string
	By      string
	Expires time.Time
	State   string
	Secret  string
	Key     string
	Mail    string
	Unsure  *time.Time
	Stood   *time.Time
}

func (c counter) invitations(ctx context.Context, where string, args ...any) ([]mailed, error) {
	rows, err := c.tx.Query(ctx, "SELECT id, address, by, expires, state, coalesce(secret, ''), coalesce(key, ''), coalesce(mail, ''), unsure, stood FROM cloud.invitations WHERE factory = $1 AND "+where+" ORDER BY id",
		append([]any{c.factory}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[mailed])
}

func (c counter) nextInvitation(ctx context.Context, compose func(Draft) ([]byte, error)) (*Posting, error) {
	if _, err := c.tx.Exec(ctx, "UPDATE cloud.invitations SET state = $3, "+emptiedInvite+" WHERE factory = $1 AND "+dueInvite+" AND expires <= $2", c.factory, c.now, staff.Failed); err != nil {
		return nil, err
	}
	due, err := c.invitations(ctx, dueInvite+" AND next <= $2", c.now)
	if err != nil {
		return nil, err
	}
	for _, i := range due {
		p, err := c.lookInvitation(ctx, i, compose)
		if p != nil || err != nil {
			return p, err
		}
	}
	return nil, nil
}

func (c counter) lookInvitation(ctx context.Context, i mailed, compose func(Draft) ([]byte, error)) (*Posting, error) {
	if i.Unsure != nil && c.now.Sub(*i.Unsure) > keyLife {
		return nil, c.invitationBecomes(ctx, i, staff.Failed, c.now, unknownSent)
	}
	why, next, err := c.holdsInvitation(ctx, i)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return nil, c.invitationWaits(ctx, i, why, next)
	}
	p := &Posting{Key: i.Key, Mail: []byte(i.Mail)}
	if i.Unsure == nil {
		d := Draft{To: i.Address, Key: Secret(), By: i.By, Secret: i.Secret, Expires: i.Expires}
		if err := c.tx.QueryRow(ctx, "SELECT name FROM cloud.factories WHERE id = $1", c.factory).Scan(&d.Factory); err != nil {
			return nil, err
		}
		if p.Mail, err = compose(d); err != nil {
			return nil, err
		}
		p.Key, p.first = d.Key, true
	}
	_, err = c.tx.Exec(ctx, "UPDATE cloud.invitations SET key = $2, mail = $3, next = $4, unsure = coalesce(unsure, $5) WHERE id = $1", i.ID, p.Key, string(p.Mail), c.now.Add(claimed), c.now)
	return p, err
}

func (c counter) holdsInvitation(ctx context.Context, i mailed) (why string, next time.Time, err error) {
	next = c.now.Add(looked)
	if why, err = c.stopped(ctx, i.Address); why != "" || err != nil {
		return why, next, err
	}
	if i.Unsure == nil {
		if why, err = c.full(ctx); why != "" || err != nil {
			return why, next, err
		}
	}
	return c.paused(ctx)
}

func (c counter) invitationWaits(ctx context.Context, i mailed, why string, next time.Time) error {
	_, err := c.tx.Exec(ctx, "UPDATE cloud.invitations SET next = $2, why = coalesce(nullif($3, ''), why) WHERE id = $1", i.ID, next, why)
	return err
}

func (c counter) invitationBecomes(ctx context.Context, i mailed, state string, at time.Time, why string) error {
	_, err := c.tx.Exec(ctx, `UPDATE cloud.invitations SET state = $2, stood = $3, why = $4, secret = NULL, mail = NULL, posted = CASE WHEN $2 = '`+staff.Sent+`' THEN coalesce(unsure, $5) ELSE posted END WHERE id = $1`,
		i.ID, state, at, why, c.now)
	return err
}

func (c counter) invitationUnsent(ctx context.Context, i mailed) error {
	_, err := c.tx.Exec(ctx, "UPDATE cloud.invitations SET unsure = NULL, posted = NULL, mail = NULL WHERE id = $1", i.ID)
	return err
}

func (c counter) posted(ctx context.Context, i mailed, p Posting, of Outcome) error {
	if i.State != staff.Waits || i.Unsure == nil {
		return nil
	}
	if p.first && !of.Unsure && of.State != staff.Sent {
		if err := c.invitationUnsent(ctx, i); err != nil {
			return err
		}
	}
	if of.Quota {
		if err := c.pause(ctx, of.Next, of.Why); err != nil {
			return err
		}
	}
	if of.State != staff.Waits {
		return c.invitationBecomes(ctx, i, of.State, c.now, of.Why)
	}
	return c.invitationWaits(ctx, i, of.Why, of.Next)
}

func (c counter) reported(ctx context.Context, i mailed, r Report) error {
	if i.State == staff.Waits && i.Unsure == nil {
		return nil
	}
	if i.State == staff.Waits {
		if err := c.invitationBecomes(ctx, i, staff.Sent, r.At, ""); err != nil {
			return err
		}
		i.State, i.Stood = staff.Sent, &r.At
	}
	if r.State == staff.Sent || !staff.Follows(r.State, i.State) || r.State == i.State && !r.At.After(*i.Stood) {
		return nil
	}
	if r.State == staff.Waits {
		if err := errors.Join(c.invitationUnsent(ctx, i), c.pause(ctx, r.Until, r.Why)); err != nil {
			return err
		}
		return c.invitationBecomes(ctx, i, staff.Failed, r.At, tookNoQuota)
	}
	if r.Stops && i.Address != "" {
		if err := c.stops(ctx, i.Address, r); err != nil {
			return err
		}
	}
	return c.invitationBecomes(ctx, i, r.State, r.At, r.Why)
}

func (s *Server) StoppedInvitation(ctx context.Context, account int64, factory string, invitation int64) (address string, err error) {
	a, err := s.access(ctx, s.pool, account, factory)
	if err != nil {
		return "", err
	}
	if !a.May(staff.Manage) {
		return "", cloud.ErrNotFound
	}
	err = s.pool.QueryRow(ctx, "SELECT s.address FROM cloud.invitations i JOIN cloud.stopped s ON s.factory = i.factory AND s.address = lower(i.address) WHERE i.factory = $1 AND i.id = $2 AND "+openInvite, a.id, invitation).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return address, err
}
