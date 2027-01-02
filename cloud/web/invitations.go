package web

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/staff"
)

func (w *web) invitations(out http.ResponseWriter, r *http.Request) error {
	var asked cloud.AskInvitations
	who, err := w.ofMachine(out, r, &asked)
	if err != nil {
		return err
	}
	told, err := w.changesInvitations(r.Context(), who, asked)
	if errors.Is(err, cloud.ErrNotFound) {
		return cloud.Refuse(http.StatusNotFound, "no such factory has joined")
	}
	if err != nil {
		return err
	}
	service.Write(out, http.StatusOK, told)
	return nil
}

func (w *web) changesInvitations(ctx context.Context, who store.Holder, asked cloud.AskInvitations) (told cloud.InvitationsTold, err error) {
	switch asked.Do {
	case "", cloud.InvitationInvite, cloud.InvitationAgain, cloud.InvitationWithdraw:
	default:
		return told, cloud.Refuse(http.StatusBadRequest, "do is none of %s, %s and %s", cloud.InvitationInvite, cloud.InvitationAgain, cloud.InvitationWithdraw)
	}
	crew, err := w.store.Crew(ctx, who, asked.Factory, asked.Do != "")
	if err != nil {
		return told, err
	}
	if asked.Do == "" {
		told.Invitations = []cloud.InvitationTold{}
		for _, i := range crew.Invitations {
			told.Invitations = append(told.Invitations, cloud.InvitationTold{ID: i.ID, Address: i.Address, Name: i.Name, Role: i.Role, By: i.By, Expires: i.Expires, Mail: i.Mailed(), Why: i.Why})
		}
		return told, nil
	}
	if asked.Do == cloud.InvitationInvite && !asked.Sure && slices.Contains(crew.Rights[asked.Role], staff.Manage) {
		return told, cloud.Refuse(http.StatusConflict, `the role %s has the right %s: whoever has it can invite people, change the role of everybody and take everybody out. Nobody was invited. %s if this is meant`, asked.Role, staff.Manage, cloud.SendSure)
	}
	told.Link, err = w.changesCrew(ctx, who.ID, asked.Factory, cloud.CrewChange{Do: asked.Do, Name: asked.Name, Role: asked.Role, Address: asked.Address, Invitation: asked.Invitation})
	return told, err
}
