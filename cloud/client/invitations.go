package client

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

func (s SignIn) Invitations(ctx context.Context, ask cloud.AskInvitations) (told cloud.InvitationsTold, err error) {
	err = s.server(ctx, http.MethodPost, cloud.InvitationsPath, ask, &told)
	switch {
	case Status(err) != http.StatusNotFound || Removed(err):
	case strings.Contains(err.Error(), noFactory):
		err = fmt.Errorf("%w: satelle invitation needs the right %s in the factory %s", err, staff.Manage, ask.Factory)
	default:
		err = fmt.Errorf("the server at %s does not know satelle invitation yet, and has to be updated", s.Server)
	}
	return told, err
}
