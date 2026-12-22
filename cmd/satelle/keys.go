package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud/client"
)

const signInKey = "SATELLE_AGENT_SIGNIN_KEY"

func with(key string) string {
	if key == "" {
		return ""
	}
	return " with the key " + key
}

func through(ctx context.Context, option, command, given string) (string, error) {
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	var out, said bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(given), &out, &said
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if err == nil {
		return strings.TrimSpace(out.String()), nil
	}
	text := strings.TrimSpace(said.String())
	for _, secret := range strings.Fields(given + " " + out.String()) {
		text = strings.ReplaceAll(text, secret, "[hidden]")
	}
	return "", fmt.Errorf("the command given with %s failed: %w: %s", option, err, text)
}

func (c call) loginWithKey(address, from string) (client.SignIn, error) {
	key := c.key
	if from != "" {
		var err error
		if key, err = through(c.ctx, "--key-from", from, ""); err != nil {
			return client.SignIn{}, err
		}
	}
	if key == "" {
		return client.SignIn{}, fmt.Errorf("there is no private key: set %s, or name with --key-from the command that prints it", signInKey)
	}
	return client.LoginWithKey(c.ctx, address, key)
}

func (c call) keysOf(here, act string, named int) (client.SignIn, error) {
	if len(c.args) < named || len(c.args) > named+1 {
		return client.SignIn{}, errUsage
	}
	if err := ofMachine(here, act); err != nil {
		return client.SignIn{}, err
	}
	return client.Which(strings.Join(c.args[named:], ""))
}

func (c call) keyNew(here string) error {
	to, args, err := option(c.args, "--to")
	if err != nil {
		return err
	}
	factory, args, err := option(args, "--factory")
	if err != nil {
		return err
	}
	if to == "" {
		return errors.New("name with --to the command that takes the private half on its standard input: it is shown and written nowhere else")
	}
	work := slices.Contains(args, "--work")
	args = slices.DeleteFunc(args, func(a string) bool { return a == "--work" })
	if work && factory == "" {
		return errors.New("name with --factory the factory that a key for work only is for")
	}
	c.args = args
	s, err := c.keysOf(here, "key new", 1)
	if err != nil {
		return err
	}
	k, err := s.NewKey(c.ctx, args[0], factory, work, c.say, func(private string) error {
		_, err := through(c.ctx, "--to", to, private+"\n")
		return err
	})
	if err != nil {
		return err
	}
	c.say("the key %s is made, and the command given with --to has its private half", k.Name)
	return nil
}

func (c call) keyList(here string) error {
	s, err := c.keysOf(here, "key ls", 0)
	if err != nil {
		return err
	}
	keys, err := s.Keys(c.ctx)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, k := range keys {
		reach, used := "every factory", "never used"
		if k.Factory != "" {
			reach = "factory " + k.Factory
		}
		if k.Work {
			reach += ", for work only"
		}
		if !k.Used.IsZero() {
			used = "last used " + k.Used.UTC().Format(time.RFC3339)
		}
		rows = append(rows, []string{k.Name, k.Fingerprint, reach, "made " + k.Made.UTC().Format(time.RFC3339), used})
	}
	c.table(rows)
	return nil
}

func (c call) keyRevoke(here string) error {
	s, err := c.keysOf(here, "key revoke", 1)
	if err != nil {
		return err
	}
	if err := s.RevokeKey(c.ctx, c.args[0]); err != nil {
		return err
	}
	c.say("the key %s is revoked, and so are the sign-ins that were made with it", c.args[0])
	return nil
}
