package client

import (
	"context"
	"net/http"

	"github.com/orbelle/satelle/v2/cloud"
)

func (s SignIn) GitToken(ctx context.Context, factory string) (given cloud.GitToken, err error) {
	err = s.server(ctx, http.MethodPost, cloud.GitTokenPath, cloud.AskGitToken{Factory: factory}, &given)
	return given, err
}
