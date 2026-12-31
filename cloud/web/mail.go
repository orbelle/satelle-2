package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/post"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/engine"
)

const mailPath = pages.Root + "{factory}/mail"

func (v view) MailPage() string { return mailOf(v.Factory) }

func (v view) MembersPage() string { return pages.Address(v.Factory) + "members" }

func (v view) InviteFrom(mail int64) string {
	return v.MembersPage() + "?mail=" + strconv.FormatInt(mail, 10)
}

func (v view) StoryPage(item string) string { return pages.Address(v.Factory) + cloud.StoryAt(item) }

func mailOf(factory string) string { return pages.Address(factory) + "mail" }

func noFactory(err error) error {
	if errors.Is(err, cloud.ErrNotFound) {
		return errNoPage
	}
	return err
}

func (w *web) mail(out http.ResponseWriter, r *http.Request, s session) error {
	factory := r.PathValue("factory")
	held, err := w.store.Mailbox(r.Context(), s.ID, factory)
	if err != nil {
		return noFactory(err)
	}
	v := view{Page: "mail", Session: &s, Factory: factory, Mailbox: held, Writes: w.Mail.Address(held.Name), Open: r.URL.Query().Get("open")}
	if err := w.pages.Name(r.WithContext(context.WithValue(r.Context(), sessionKey{}, &s)), &v.Layout); err != nil {
		return err
	}
	return w.show(out, http.StatusOK, v)
}

func (w *web) changeMail(out http.ResponseWriter, r *http.Request, s session) error {
	factory := r.PathValue("factory")
	if !s.In(factory).May(engine.RightManage) {
		return errNoPage
	}
	id, _ := strconv.ParseInt(r.PostFormValue("mail"), 10, 64)
	var err error
	switch do := r.PostFormValue("do"); do {
	case "on", "off":
		err = w.store.SwitchMail(r.Context(), s.ID, factory, do == "on")
	case "in":
		err = w.store.LetIn(r.Context(), s.ID, factory, id)
	case "resume":
		err = w.Mail.Resume(r.Context(), s.ID, factory, id)
	case "drop":
		err = w.store.Drop(r.Context(), s.ID, factory, id)
	default:
		return cloud.Refuse(http.StatusBadRequest, "This form does not say what is asked. Open the page again.")
	}
	if err != nil {
		return noFactory(err)
	}
	http.Redirect(out, r, mailOf(factory), http.StatusSeeOther)
	return nil
}

func (w *web) hook(out http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(http.MaxBytesReader(out, r.Body, written))
	if err != nil {
		return cloud.Refuse(http.StatusRequestEntityTooLarge, "the webhook cannot be read, or is larger than %d bytes", written)
	}
	err = w.Mail.Hook(r.Context(), r.Header, body)
	if errors.Is(err, post.ErrRefused) {
		return cloud.Refuse(http.StatusUnauthorized, "the webhook has no valid signature, or is older than five minutes")
	}
	if err != nil {
		w.Log.Printf("a mail was not taken over, and Resend is asked to try again: %v", err)
		service.Fail(r.Context(), err)
		return cloud.Refuse(http.StatusServiceUnavailable, "the mail cannot be taken over now")
	}
	out.WriteHeader(http.StatusNoContent)
	return nil
}
