package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

var web = &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func Status(err error) int {
	var f cloud.Fault
	errors.As(err, &f)
	return f.Status
}

func ask(ctx context.Context, name, method, address, token string, body, into any) error {
	var sent io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, sent)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := web.Do(req)
	if err != nil {
		return fmt.Errorf("%s does not answer: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		f := cloud.Fault{Status: resp.StatusCode}
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&f); f.Text == "" {
			f.Text = resp.Status
		}
		f.Text = name + " at " + req.URL.Host + " says: " + f.Text
		return f
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("the answer of %s cannot be read", name)
	}
	return nil
}

func start(address string) (server, machine string, err error) {
	if server, err = cloud.Origin(address); err != nil {
		return "", "", fmt.Errorf("%s: %w", address, err)
	}
	if _, err := kept(server); err != nil {
		return "", "", err
	}
	machine, err = os.Hostname()
	return server, machine, err
}

func take(server string, redeem func(replaces string) (cloud.Credential, error)) (got SignIn, err error) {
	err = hold(server, func(path string) error {
		last, err := kept(server)
		if err != nil {
			return err
		}
		c, err := redeem(last.Token)
		if err != nil {
			return err
		}
		hub, err := cloud.Origin(c.Hub)
		if err != nil {
			return fmt.Errorf("the address of the hub, %q: %w", c.Hub, err)
		}
		got = SignIn{Server: server, Hub: hub, Principal: c.Principal, Token: c.Token, Key: c.Key}
		return got.keep(path)
	})
	return got, err
}

func Login(ctx context.Context, address string, say func(format string, args ...any)) (SignIn, error) {
	var none SignIn
	server, machine, err := start(address)
	if err != nil {
		return none, err
	}
	var device cloud.Device
	if err := ask(ctx, cloud.ServerName, http.MethodPost, server+cloud.DevicePath, "", cloud.Asked{Machine: machine}, &device); err != nil {
		return none, err
	}
	say("open %s in a browser, and confirm there that %s has the code %s", device.Address, machine, device.Word)
	var got SignIn
	for got.Token == "" {
		select {
		case <-ctx.Done():
			return none, errors.New("the sign-in was stopped before it was confirmed")
		case <-time.After(time.Duration(max(device.Every, 1)) * time.Second):
		}
		got, err = take(server, func(replaces string) (c cloud.Credential, err error) {
			err = ask(ctx, cloud.ServerName, http.MethodPost, server+cloud.TokenPath, "", cloud.Redeem{Code: device.Code, Replaces: replaces}, &c)
			return c, err
		})
		if err != nil && Status(err) != http.StatusTooEarly {
			return none, err
		}
	}
	return got, nil
}

func Logout(ctx context.Context, server string) (SignIn, error) {
	s, err := Which(server)
	if err != nil {
		return s, err
	}
	return s, hold(s.Server, func(path string) error {
		last, err := SignedIn(s.Server)
		if err != nil {
			return err
		}
		if err := ask(ctx, cloud.ServerName, http.MethodPost, last.Server+cloud.RevokePath, last.Token, nil, nil); err != nil {
			return fmt.Errorf("this machine stays signed in, for the sign-in could not be revoked: %w", err)
		}
		return os.Remove(path)
	})
}

func (s SignIn) ask(ctx context.Context, name, method, address string, body, into any) error {
	err := ask(ctx, name, method, address, s.Token, body, into)
	if Status(err) == http.StatusUnauthorized {
		err = cloud.Fault{Status: http.StatusUnauthorized, Text: fmt.Sprintf("the sign-in to %s is no longer good: run satelle login %s", s.Server, s.Server)}
	}
	return err
}

func (s SignIn) hub(ctx context.Context, method, path string, body any) (head cloud.Head, err error) {
	err = s.ask(ctx, cloud.HubName, method, s.Hub+path, body, &head)
	return head, err
}

func (s SignIn) Join(ctx context.Context, factory string, first ledger.Event) (cloud.Head, error) {
	return s.hub(ctx, http.MethodPost, cloud.FactoriesPath, cloud.Join{Name: factory, First: first})
}

func query(factory string) string { return "?" + url.Values{"factory": {factory}}.Encode() }

func (s SignIn) Head(ctx context.Context, factory string) (cloud.Head, error) {
	return s.hub(ctx, http.MethodGet, cloud.HeadPath+query(factory), nil)
}

func (s SignIn) Send(ctx context.Context, factory string, events []ledger.Event) (cloud.Head, error) {
	return s.hub(ctx, http.MethodPost, cloud.EventsPath+query(factory), events)
}

func Answers(ctx context.Context, name, address string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+cloud.HealthPath, nil)
	if err != nil {
		return err
	}
	resp, err := web.Do(req)
	if err != nil {
		return fmt.Errorf("it does not answer: %w", err)
	}
	defer resp.Body.Close()
	var h cloud.Health
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&h); h.Name != name {
		return fmt.Errorf("%s answers, and it is not %s", address, name)
	}
	if !h.Database {
		return ErrDatabase
	}
	return nil
}

var ErrDatabase = errors.New("it answers, and its database does not")
