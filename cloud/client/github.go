package client

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/staff"
)

func (s SignIn) GitToken(ctx context.Context, factory string) (given cloud.GitToken, err error) {
	err = s.server(ctx, http.MethodPost, cloud.GitTokenPath, cloud.AskGitToken{Factory: factory}, &given)
	return given, err
}

func (s SignIn) GitHub(ctx context.Context, ask cloud.AskGitHub) (told cloud.GitHubTold, err error) {
	err = s.server(ctx, http.MethodPost, cloud.GitHubPath, ask, &told)
	switch {
	case Status(err) != http.StatusNotFound || Removed(err):
	case strings.Contains(err.Error(), noFactory):
		err = fmt.Errorf("%w: satelle github needs the right %s in the factory %s", err, staff.Manage, ask.Factory)
	default:
		err = fmt.Errorf("%s is of an earlier release, which has no satelle github", s.Server)
	}
	return told, err
}
