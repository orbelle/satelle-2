package client

import (
	"context"
	"net/http"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

func (s SignIn) Pass(ctx context.Context, factory, remote string, life time.Duration) (string, error) {
	var given cloud.Pass
	err := s.server(ctx, http.MethodPost, cloud.PassesPath, cloud.AskPass{Factory: factory, Remote: remote, Milliseconds: life.Milliseconds()}, &given)
	return given.Pass, err
}

func (s SignIn) EndRemote(ctx context.Context, factory, remote string) error {
	return s.server(ctx, http.MethodPost, cloud.PassEndPath, cloud.EndPass{Factory: factory, Remote: remote}, nil)
}

func (s SignIn) PassRefused(ctx context.Context, factory, remote string) (bool, error) {
	var said cloud.PassRefused
	err := s.server(ctx, http.MethodPost, cloud.PassRefusedPath, cloud.EndPass{Factory: factory, Remote: remote}, &said)
	return said.Refused, err
}

func LoginWithPass(ctx context.Context, address, pass, remote string) (SignIn, error) {
	server, machine, err := start(address)
	if err != nil {
		return SignIn{}, err
	}
	return take(server, func(replaces string) (c cloud.Credential, err error) {
		err = ask(ctx, cloud.ServerName, http.MethodPost, server+cloud.PassTokenPath, "", cloud.RedeemPass{Pass: pass, Remote: remote, Machine: machine, Replaces: replaces}, &c)
		return c, err
	})
}
