package host

import (
	"context"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

func Invitations(ctx context.Context, root string, ask cloud.AskInvitations) (cloud.InvitationsTold, error) {
	j, err := (&Factory{Root: root}).joined()
	if err != nil {
		return cloud.InvitationsTold{}, err
	}
	if j == nil {
		return cloud.InvitationsTold{}, errNotJoined
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return cloud.InvitationsTold{}, err
	}
	ask.Factory = j.Name
	return s.Invitations(ctx, ask)
}
