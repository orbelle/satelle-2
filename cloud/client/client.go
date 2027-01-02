package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/ledger"
)

const (
	asking = 5 * time.Second
	mute   = 45 * time.Second

	noFactory = " says: no such factory"
)

var web = &http.Client{Transport: transport(), Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func transport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 15 * time.Second}
	t.IdleConnTimeout = 30 * time.Second
	return t
}

func Status(err error) int {
	var f cloud.Fault
	errors.As(err, &f)
	return f.Status
}

func Away(err error) bool {
	if status := Status(err); status != 0 {
		return status >= http.StatusInternalServerError
	}
	return errors.As(err, new(*url.Error))
}

func Removed(err error) bool {
	var f cloud.Fault
	return errors.As(err, &f) && f.Removed
}

var ErrContent = errors.New("its content is not the one that the ledger recorded")

type content struct {
	most int64
	data []byte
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
		if seconds, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32); err == nil && seconds > 0 {
			f.Wait = time.Duration(seconds) * time.Second
		}
		f.Text = name + " at " + req.URL.Host + " says: " + f.Text
		return f
	}
	if raw, ok := into.(*content); ok {
		if raw.data, err = io.ReadAll(io.LimitReader(resp.Body, raw.most)); err != nil {
			return fmt.Errorf("the answer of %s broke off: %w", name, err)
		}
		return nil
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
		got = SignIn{Server: server, Hub: hub, Principal: c.Principal, Token: c.Token, Key: c.Key, Work: c.Work, Factory: c.Factory}
		return got.keep(path)
	})
	return got, err
}

func Login(ctx context.Context, address string, asDevice bool, say func(format string, args ...any)) (SignIn, error) {
	var none SignIn
	server, machine, err := start(address)
	if err != nil {
		return none, err
	}
	var device cloud.Device
	if err := ask(ctx, cloud.ServerName, http.MethodPost, server+cloud.DevicePath, "", cloud.Asked{Machine: machine, Device: asDevice}, &device); err != nil {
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

func (s SignIn) hub(ctx context.Context, method, path string, q url.Values, body, into any) error {
	err := s.atHub(ctx, method, path, q, body, into)
	if err == nil || Status(err) != 0 || s.Hub == s.Server {
		return err
	}
	now, unmoved := Moved(ctx, s.Server)
	if unmoved != nil || now.Hub == s.Hub {
		return err
	}
	s.Hub = now.Hub
	return s.atHub(ctx, method, path, q, body, into)
}

func (s SignIn) atHub(ctx context.Context, method, path string, q url.Values, body, into any) error {
	name := cloud.HubName
	if s.Hub == s.Server {
		name = cloud.ServerName
	}
	return s.ask(ctx, name, method, s.Hub+path+"?"+q.Encode(), body, into)
}

func HubOf(ctx context.Context, server string) (hub string, err error) {
	answers, cancel := context.WithTimeout(ctx, asking)
	defer cancel()
	var now cloud.Address
	if ask(answers, cloud.ServerName, http.MethodGet, server+cloud.AddressPath, "", nil, &now) != nil {
		return "", nil
	}
	if hub, err = cloud.Origin(now.Hub); err != nil {
		return "", fmt.Errorf("the address of the hub, %q: %w", now.Hub, err)
	}
	return hub, nil
}

func Moved(ctx context.Context, server string) (SignIn, error) {
	s, err := SignedIn(server)
	if err != nil {
		return s, err
	}
	hub, err := HubOf(ctx, server)
	if err != nil {
		return s, err
	}
	if hub == "" || hub == s.Hub {
		return s, nil
	}
	err = hold(server, func(path string) error {
		last, err := SignedIn(server)
		if err != nil {
			return err
		}
		last.Hub = hub
		s = last
		return s.keep(path)
	})
	return s, err
}

func of(factory string) url.Values { return url.Values{"factory": {factory}} }

func (s SignIn) Join(ctx context.Context, factory string, first ledger.Event, does string) (head cloud.Head, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.FactoriesPath, nil, cloud.Join{Name: factory, First: first, Does: does}, &head)
	return head, err
}

func (s SignIn) Head(ctx context.Context, factory string) (head cloud.Head, err error) {
	err = s.hub(ctx, http.MethodGet, cloud.HeadPath, of(factory), nil, &head)
	return head, err
}

func (s SignIn) HeadAsSignedIn(ctx context.Context, factory string) (head cloud.Head, err error) {
	err = s.atHub(ctx, http.MethodGet, cloud.HeadPath, of(factory), nil, &head)
	return head, err
}

func (s SignIn) Send(ctx context.Context, factory string, term uint64, events []ledger.Event) (head cloud.Head, err error) {
	q := of(factory)
	if term != 0 {
		q.Set("term", strconv.FormatUint(term, 10))
	}
	err = s.hub(ctx, http.MethodPost, cloud.EventsPath, q, events, &head)
	return head, err
}

func (s SignIn) Events(ctx context.Context, factory string, after uint64) (events []ledger.Event, err error) {
	q := of(factory)
	q.Set("after", strconv.FormatUint(after, 10))
	err = s.hub(ctx, http.MethodGet, cloud.EventsPath, q, nil, &events)
	return events, err
}

func (s SignIn) Query(ctx context.Context, factory string, question json.RawMessage) (answer json.RawMessage, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.QueryPath, of(factory), question, &answer)
	return answer, err
}

func (s SignIn) Services(ctx context.Context, factory string) (said cloud.Services, err error) {
	err = s.server(ctx, http.MethodGet, cloud.ServicesPath+"?"+of(factory).Encode(), nil, &said)
	if Status(err) == http.StatusNotFound && !strings.HasSuffix(err.Error(), noFactory) {
		err = fmt.Errorf("%s is of an earlier release, which cannot say how its services do", s.Server)
	}
	return said, err
}

func (s SignIn) Beat(ctx context.Context, factory string, b cloud.Beat) (n cloud.Naming, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.PrimePath, of(factory), b, &n)
	return n, err
}

func (s SignIn) Listen(ctx context.Context, factory string, opened, told func()) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	silent := time.AfterFunc(mute, cancel)
	defer silent.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Hub+cloud.NoticesPath+"?"+of(factory).Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+s.Token)
	stays := http.Client{Transport: web.Transport, CheckRedirect: web.CheckRedirect}
	resp, err := stays.Do(req)
	if err != nil {
		return fmt.Errorf("%s gives no notices: %w", s.Hub, err)
	}
	defer resp.Body.Close()
	if kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); resp.StatusCode != http.StatusOK || kind != "text/event-stream" {
		return fmt.Errorf("%s gives no notices: %s", s.Hub, resp.Status)
	}
	opened()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() {
		silent.Reset(mute)
		if strings.HasPrefix(lines.Text(), "data:") {
			told()
		}
	}
	return lines.Err()
}

func (s SignIn) Hosts(ctx context.Context, factory string) (hosts []cloud.Host, err error) {
	err = s.hub(ctx, http.MethodGet, cloud.HostsPath, of(factory), nil, &hosts)
	return hosts, err
}

func (s SignIn) HandBack(ctx context.Context, factory string) (hosts []cloud.Host, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.HandBackPath, of(factory), nil, &hosts)
	return hosts, err
}

func (s SignIn) Lead(ctx context.Context, factory string, l cloud.Lead) (hosts []cloud.Host, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.LeadPath, of(factory), l, &hosts)
	return hosts, err
}

func (s SignIn) Order(ctx context.Context, factory string, o cloud.Order) (a cloud.Answer, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.OrdersPath, of(factory), o, &a)
	return a, err
}

func (s SignIn) Command(ctx context.Context, factory string, c cloud.Command) (a cloud.Answer, err error) {
	err = s.hub(ctx, http.MethodPost, cloud.CommandsPath, of(factory), c, &a)
	return a, err
}

func (s SignIn) Commanded(ctx context.Context, factory, id string) (cloud.Answer, error) {
	return s.commanded(ctx, http.MethodGet, factory, id)
}

func (s SignIn) Withdraw(ctx context.Context, factory, id string) (cloud.Answer, error) {
	return s.commanded(ctx, http.MethodDelete, factory, id)
}

func (s SignIn) commanded(ctx context.Context, method, factory, id string) (a cloud.Answer, err error) {
	q := of(factory)
	q.Set("id", id)
	err = s.hub(ctx, method, cloud.CommandsPath, q, nil, &a)
	return a, err
}

func (s SignIn) Attachment(ctx context.Context, factory string, a ledger.Attachment) ([]byte, error) {
	got := content{most: a.Size + 1}
	if err := s.hub(ctx, http.MethodGet, cloud.AttachmentsPath+url.PathEscape(a.SHA256), of(factory), nil, &got); err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(got.data); int64(len(got.data)) != a.Size || hex.EncodeToString(sum[:]) != a.SHA256 {
		return nil, ErrContent
	}
	return got.data, nil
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
