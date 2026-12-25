package client

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

var ErrKey = errors.New("the private key cannot be read: it is not one that satelle key new made")

func private(text string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, ErrKey
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func fingerprint(key ed25519.PrivateKey) string {
	return cloud.Fingerprint(key.Public().(ed25519.PublicKey))
}

func LoginWithKey(ctx context.Context, address, text string) (SignIn, error) {
	key, err := private(text)
	if err != nil {
		return SignIn{}, err
	}
	server, machine, err := start(address)
	if err != nil {
		return SignIn{}, err
	}
	return take(server, func(replaces string) (cloud.Credential, error) { return redeem(ctx, server, machine, key, replaces) })
}

func redeem(ctx context.Context, server, machine string, key ed25519.PrivateKey, replaces string) (c cloud.Credential, err error) {
	var given cloud.Challenge
	if err := ask(ctx, cloud.ServerName, http.MethodPost, server+cloud.ChallengePath, "", nil, &given); err != nil {
		return c, err
	}
	said, err := json.Marshal(cloud.Statement{Server: server, Key: fingerprint(key), Host: machine, At: time.Now().UTC(), Value: given.Value})
	if err != nil {
		return c, err
	}
	signed := cloud.Signed{Statement: string(said), Replaces: replaces}
	signed.Signature = ed25519.Sign(key, signed.Message())
	err = ask(ctx, cloud.ServerName, http.MethodPost, server+cloud.KeyTokenPath, "", signed, &c)
	return c, err
}

func TryKey(ctx context.Context, address, text, factory string) (err error) {
	key, err := private(text)
	if err != nil {
		return err
	}
	server, machine, err := start(address)
	if err != nil {
		return err
	}
	c, err := redeem(ctx, server, machine, key, "")
	if err != nil {
		return err
	}
	s := SignIn{Server: server, Token: c.Token}
	defer func() {
		late, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if left := s.server(late, http.MethodPost, cloud.RevokePath, nil, nil); left != nil {
			err = errors.Join(err, fmt.Errorf("the sign-in that tried the key could not be ended: %w", left))
		}
	}()
	if s.Hub, err = cloud.Origin(c.Hub); err != nil {
		return fmt.Errorf("the address of the hub, %q: %w", c.Hub, err)
	}
	_, err = s.Head(ctx, factory)
	return err
}

func (s SignIn) server(ctx context.Context, method, path string, body, into any) error {
	return s.ask(ctx, cloud.ServerName, method, s.Server+path, body, into)
}

func (s SignIn) Keys(ctx context.Context) (keys []cloud.Key, err error) {
	err = s.server(ctx, http.MethodGet, cloud.KeysPath, nil, &keys)
	return keys, err
}

func (s SignIn) RevokeKey(ctx context.Context, name string) error {
	return s.server(ctx, http.MethodPost, cloud.KeyRevokePath, cloud.RevokeKey{Key: name}, nil)
}

func (s SignIn) NewKey(ctx context.Context, name, factory string, work bool, say func(format string, args ...any), give func(private string) error) (made cloud.Key, err error) {
	machine, err := os.Hostname()
	if err != nil {
		return made, err
	}
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return made, err
	}
	var device cloud.Device
	if err := s.server(ctx, http.MethodPost, cloud.KeysPath, cloud.NewKey{Name: name, Public: public, Factory: factory, Machine: machine, Work: work}, &device); err != nil {
		return made, err
	}
	mark := fingerprint(key)
	defer func() {
		if err == nil {
			return
		}
		late, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if left := s.RevokeKey(late, mark); left != nil && Status(left) != http.StatusNotFound {
			err = fmt.Errorf("%w; and the key could not be revoked, so if it is listed run satelle key revoke %s: %w", err, name, left)
		}
	}()
	say("open %s in a browser, and confirm there that %s has the code %s, for the key %s with the fingerprint %s", device.Address, machine, device.Word, name, mark)
	for made.Name == "" {
		select {
		case <-ctx.Done():
			return made, errors.New("the key was given up before it was confirmed")
		case <-time.After(time.Duration(max(device.Every, 1)) * time.Second):
		}
		err := s.server(ctx, http.MethodGet, cloud.KeyPath+"?"+url.Values{"fingerprint": {mark}}.Encode(), nil, &made)
		if err != nil && Status(err) != http.StatusTooEarly {
			return made, err
		}
	}
	if made.Work != work {
		return made, errors.New("this server does not make a key for work only, so the key is not used: it needs a newer satelle-server")
	}
	return made, give(base64.StdEncoding.EncodeToString(key.Seed()))
}
