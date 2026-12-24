package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/engine"
)

const (
	membersPath    = pages.Root + "{factory}/members"
	invitationPath = "/invitation/"
)

var errInvitation = cloud.Refuse(http.StatusNotFound, "This invitation is not good for you. It was used or taken back, it is older than %d days, or it is for another address than the one you are signed in with. Whoever invited you can make a new one.", int(store.InvitationLife.Hours()/24))

func (v view) Manages() bool { return v.Crew.May(engine.RightManage) }

func (v view) MembersPage() string { return membersOf(v.Factory) }

func (view) InvitationPage(secret string) string { return invitationPath + url.PathEscape(secret) }

func membersOf(factory string) string { return pages.Address(factory) + "members" }

func noFactory(err error) error {
	if errors.Is(err, cloud.ErrNotFound) {
		return errNoPage
	}
	return err
}

func (w *web) members(out http.ResponseWriter, r *http.Request, s session) error {
	return w.showMembers(out, r, s, view{})
}

func (w *web) showMembers(out http.ResponseWriter, r *http.Request, s session, v view) error {
	factory := r.PathValue("factory")
	crew, err := w.store.Members(r.Context(), s.ID, factory)
	if err != nil {
		return noFactory(err)
	}
	v.Page, v.Session, v.Factory, v.Crew = "members", &s, factory, crew
	return w.show(out, http.StatusOK, v)
}

func (w *web) changeMembers(out http.ResponseWriter, r *http.Request, s session) error {
	factory, name, role := r.PathValue("factory"), r.PostFormValue("name"), r.PostFormValue("role")
	if !s.In(factory).May(engine.RightManage) {
		return errNoPage
	}
	var err error
	switch r.PostFormValue("do") {
	case "invite":
		secret, err := w.store.Invite(r.Context(), s.ID, factory, r.PostFormValue("address"), name, role)
		if err != nil {
			return noFactory(err)
		}
		return w.showMembers(out, r, s, view{Link: w.Base + invitationPath + secret})
	case "service", "rekey":
		makes := w.store.Rekey
		if r.PostFormValue("do") == "service" {
			makes = func(ctx context.Context, account int64, factory, name string) (string, error) {
				return w.store.AddService(ctx, account, factory, name, role)
			}
		}
		key, err := makes(r.Context(), s.ID, factory, name)
		if err != nil {
			return noFactory(err)
		}
		return w.showMembers(out, r, s, view{Secret: key, Service: strings.TrimSpace(name)})
	case "withdraw":
		id, _ := strconv.ParseInt(r.PostFormValue("invitation"), 10, 64)
		err = w.store.Withdraw(r.Context(), s.ID, factory, id)
	case "role":
		err = w.store.SetRole(r.Context(), s.ID, factory, name, role)
	case "out":
		err = w.store.TakeOut(r.Context(), s.ID, factory, name)
	default:
		return cloud.Refuse(http.StatusBadRequest, "This form does not say what is asked. Open the page again.")
	}
	if err != nil {
		return noFactory(err)
	}
	to := membersOf(factory)
	if name == s.In(factory).Name {
		to = pages.Root
	}
	http.Redirect(out, r, to, http.StatusSeeOther)
	return nil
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
