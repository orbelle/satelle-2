package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/store"
)

var errInvitation = cloud.Refuse(http.StatusNotFound, "This invitation is not good for you. It was used or taken back, it is older than %d days, or it is for another address than the one you are signed in with. Whoever invited you can make a new one.", int(store.InvitationLife.Hours()/24))

func (view) InvitationPage(secret string) string {
	return cloud.InvitationPath + url.PathEscape(secret)
}

func (o source) Crew(ctx context.Context, factory string) (cloud.Crew, error) {
	c, err := o.store.Members(ctx, sessionOf(ctx).ID, factory)
	c.Mail = o.mail != nil
	c.Slack = o.slack != nil
	c.GitHub = o.github != nil
	return c, err
}

func (o source) HeldSender(ctx context.Context, factory string, mail int64) (string, error) {
	return o.store.HeldSender(ctx, sessionOf(ctx).ID, factory, mail)
}

func (o source) ChangeCrew(ctx context.Context, factory string, c cloud.CrewChange) (secret string, err error) {
	account := sessionOf(ctx).ID
	switch c.Do {
	case pages.DoInvite:
		secret, err := o.store.Invite(ctx, account, factory, c.Address, c.Name, c.Role, o.mail != nil)
		if err != nil {
			return "", err
		}
		return o.base + cloud.InvitationPath + secret, nil
	case pages.DoAgain:
		if o.mail == nil {
			return "", cloud.Refuse(http.StatusConflict, "This server sends no mail. Give the link to the person yourself, or take the invitation back and make a new one.")
		}
		secret, err := o.mail.Again(ctx, account, factory, c.Invitation)
		if err != nil {
			return "", err
		}
		return o.base + cloud.InvitationPath + secret, nil
	case pages.DoService:
		return o.store.AddService(ctx, account, factory, c.Name, c.Role)
	case pages.DoReader:
		return o.store.AddReader(ctx, account, factory, c.Name)
	case pages.DoRegister:
		return "", o.store.Register(ctx, account, factory, c.Address, c.Name, c.Role)
	case pages.DoRekey:
		return o.store.Rekey(ctx, account, factory, c.Name)
	case pages.DoWithdraw:
		return "", o.store.Withdraw(ctx, account, factory, c.Invitation)
	case pages.DoRole:
		return "", o.store.SetRole(ctx, account, factory, c.Name, c.Role)
	case pages.DoOut:
		return "", o.store.TakeOut(ctx, account, factory, c.Name)
	case pages.DoKeysOn, pages.DoKeysOff:
		return "", o.store.AllowKeys(ctx, account, factory, c.Do == pages.DoKeysOn)
	}
	return "", cloud.Refuse(http.StatusBadRequest, "This form does not say what is asked. Open the page again.")
}

func (w *web) visit(ctx context.Context, kind string, s *session, factory string) {
	a := s.In(factory)
	if s.check || len(a.Rights) == 0 {
		return
	}
	if err := w.Report.Task(ctx, kind, "visit", func(ctx context.Context) error { return w.store.Visit(ctx, s.ID, a) }); err != nil {
		w.Log.Printf("a visit to %s was not recorded: %v", factory, err)
	}
}

func (w *web) invitation(out http.ResponseWriter, r *http.Request, s session) error {
	secret := r.PathValue("secret")
	i, err := w.store.Invitation(r.Context(), s.ID, secret)
	if errors.Is(err, cloud.ErrNotFound) {
		return errInvitation
	}
	if err != nil {
		return err
	}
	return w.show(out, http.StatusOK, view{Page: "invitation", Session: &s, Factory: i.Factory, Invited: i, Word: secret})
}

func (w *web) accept(out http.ResponseWriter, r *http.Request, s session) error {
	factory, err := w.store.Accept(r.Context(), s.ID, r.PathValue("secret"))
	if errors.Is(err, cloud.ErrNotFound) {
		return errInvitation
	}
	if err != nil {
		return err
	}
	http.Redirect(out, r, pages.Address(factory), http.StatusSeeOther)
	return nil
}
