package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	checkPath = "/auth/check"
	mostRead  = 1 << 20
)

var direct = http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (at target) ask(ctx context.Context, method, address, bearer string, form url.Values) (*http.Response, []byte, error) {
	if at.limit > 0 {
		limited, cancel := context.WithTimeout(ctx, at.limit)
		defer cancel()
		ctx = limited
	}
	r, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, err
	}
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	answer, err := direct.Do(r)
	if err != nil {
		return nil, nil, err
	}
	defer answer.Body.Close()
	body, err := io.ReadAll(io.LimitReader(answer.Body, mostRead))
	return answer, body, err
}

func (at target) healthy(ctx context.Context, address, name string) error {
	answer, body, err := at.ask(ctx, http.MethodGet, address+cloud.HealthPath, "", nil)
	if err != nil {
		return err
	}
	var said cloud.Health
	if answer.StatusCode != http.StatusOK || json.Unmarshal(body, &said) != nil || said.Name != name || !said.Database {
		return fmt.Errorf("%s answers %d: %s", cloud.HealthPath, answer.StatusCode, short(string(body)))
	}
	return nil
}

func (at target) signIn(ctx context.Context) (*http.Cookie, error) {
	answer, body, err := at.ask(ctx, http.MethodPost, at.server+cloud.ChallengePath, "", nil)
	if err != nil {
		return nil, err
	}
	var given cloud.Challenge
	if json.Unmarshal(body, &given) != nil || given.Value == "" {
		return nil, fmt.Errorf("%s answers %d without a value to sign", cloud.ChallengePath, answer.StatusCode)
	}
	statement, err := json.Marshal(map[string]string{"server": at.server, "key": cloud.Fingerprint(at.key.Public().(ed25519.PublicKey)), "value": given.Value})
	if err != nil {
		return nil, err
	}
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(at.key, cloud.CheckMessage(string(statement))))
	answer, _, err = at.ask(ctx, http.MethodPost, at.server+checkPath, "", url.Values{"statement": {string(statement)}, "signature": {signature}})
	if err != nil {
		return nil, err
	}
	if answer.StatusCode != http.StatusSeeOther {
		return nil, fmt.Errorf("%s answers %d", checkPath, answer.StatusCode)
	}
	for _, cookie := range answer.Cookies() {
		if strings.HasPrefix(cookie.Value, cloud.CheckMark) {
			return cookie, nil
		}
	}
	return nil, fmt.Errorf("%s gives no session", checkPath)
}

func (at target) head(ctx context.Context, session string) error {
	answer, body, err := at.ask(ctx, http.MethodGet, at.hub+cloud.HeadPath+"?"+url.Values{"factory": {at.factory}}.Encode(), session, nil)
	if err != nil {
		return err
	}
	var head cloud.Head
	if answer.StatusCode != http.StatusOK || json.Unmarshal(body, &head) != nil {
		return fmt.Errorf("%s answers %d: %s", cloud.HeadPath, answer.StatusCode, short(string(body)))
	}
	if head.Sequence == 0 || head.Hash == "" {
		return errors.New(cloud.HeadPath + " names no event")
	}
	return nil
}

func (at target) services(ctx context.Context, session string) (said cloud.Services, err error) {
	answer, body, err := at.ask(ctx, http.MethodGet, at.server+cloud.ServicesPath+"?"+url.Values{"factory": {at.factory}}.Encode(), session, nil)
	if err != nil {
		return said, err
	}
	if answer.StatusCode != http.StatusOK || json.Unmarshal(body, &said) != nil {
		return cloud.Services{}, fmt.Errorf("%s answers %d: %s", cloud.ServicesPath, answer.StatusCode, short(string(body)))
	}
	return said, nil
}

func (at target) stand(ctx context.Context, session string, said cloud.Services, tell func(what, good string, err error) bool) {
	names := []string{cloud.ServerName}
	if !said.Hub.Own {
		names = append(names, cloud.HubName)
		var err error
		if said.Hub.Answers == nil || !*said.Hub.Answers {
			err = errors.New("it does not answer at the address that the server has for it")
		}
		tell(cloud.HubName+" for "+cloud.ServerName, "answers", err)
	}
	for _, name := range names {
		heard, blind := 0, 0
		for _, c := range said.Copies {
			if c.Name != name || c.Silent {
				continue
			}
			if heard++; c.Database {
				continue
			}
			blind++
			where := ""
			if c.Machine != "" {
				where = " on " + c.Machine
			}
			tell("a copy of "+name+where, "", errors.New("its database does not answer"))
		}
		if heard == 0 {
			tell(name, "", errors.New("no copy of it is heard"))
		} else if blind == 0 {
			tell("every copy of "+name, "that is heard has a database that answers", nil)
		}
	}
	tell("the live rows of "+at.factory, "hold every event", at.catchesUp(ctx, session, said.LiveRows))
}

func (at target) catchesUp(ctx context.Context, session string, rows cloud.LiveRows) error {
	for end := time.Now().Add(at.limit); rows.Behind != 0; {
		left := time.Until(end)
		if left <= 0 {
			since := ""
			if !rows.Since.IsZero() {
				since = " since " + rows.Since.UTC().Format(time.RFC3339)
			}
			return fmt.Errorf("they are %d events behind%s", rows.Behind, since)
		}
		time.Sleep(min(left, time.Second))
		said, err := at.services(ctx, session)
		if err != nil {
			return err
		}
		rows = said.LiveRows
	}
	return nil
}
