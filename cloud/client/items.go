package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/orbelle/satelle/v2/cloud"
)

func (s SignIn) Item(ctx context.Context, id string) (found cloud.FoundItem, err error) {
	err = s.server(ctx, http.MethodGet, cloud.ItemsPath+url.PathEscape(id), nil, &found)
	return found, err
}
