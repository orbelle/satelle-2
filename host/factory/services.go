package factory

import (
	"context"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/client"
)

func Services(ctx context.Context, root string) (cloud.Services, error) {
	j, err := (&Factory{Root: root}).Membership()
	if err != nil {
		return cloud.Services{}, err
	}
	if j == nil {
		return cloud.Services{}, errNotJoined
	}
	s, err := client.SignedIn(j.Server)
	if err != nil {
		return cloud.Services{}, err
	}
	return s.Services(ctx, j.Name)
}
