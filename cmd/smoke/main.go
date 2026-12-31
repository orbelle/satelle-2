package main

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	usage   = "usage: smoke -server ORIGIN -hub ORIGIN -factory NAME -limit DURATION"
	keyName = "SATELLE_TEST_CHECK_KEY"

	passed   = 0
	failed   = 1
	misused  = 2
	unarmed  = 69
	sentence = 300
)

type command struct {
	key      string
	cache    string
	archives []archive
	out, err io.Writer
}

type target struct {
	server, hub, factory string
	limit                time.Duration
	key                  ed25519.PrivateKey
}

func main() {
	key := os.Getenv(keyName)
	for _, set := range os.Environ() {
		if name, _, _ := strings.Cut(set, "="); name == keyName || name == "DEBUGP" || strings.HasPrefix(name, "PLAYWRIGHT_") {
			os.Unsetenv(name)
		}
	}
	cache, _ := os.UserCacheDir()
	c := command{key: key, cache: cache, archives: pinned(), out: os.Stdout, err: os.Stderr}
	os.Exit(c.run(context.Background(), os.Args[1:]))
}

func (c command) run(ctx context.Context, args []string) int {
	at, err := c.parse(args)
	if err != nil {
		fmt.Fprintln(c.err, "smoke:", err)
		return misused
	}
	b, err := c.browser(ctx)
	if err != nil {
		fmt.Fprintln(c.err, "smoke:", err)
		return unarmed
	}
	defer b.close()
	code := passed
	tell := func(what, good string, err error) bool {
		if err != nil {
			fmt.Fprintf(c.err, "smoke: %s: %v\n", what, err)
			code = failed
			return false
		}
		fmt.Fprintln(c.out, what, good)
		return true
	}
	tell(cloud.ServerName, "answers well", at.healthy(ctx, at.server, cloud.ServerName))
	session, err := at.signIn(ctx)
	var said cloud.Services
	var unsaid error
	if err == nil {
		said, unsaid = at.services(ctx, session.Value)
	}
	if !said.Hub.Own || at.hub != at.server {
		tell(cloud.HubName, "answers well", at.healthy(ctx, at.hub, cloud.HubName))
	}
	if !tell("the sign-in at "+cloud.ServerName, "is done", err) {
		fmt.Fprintln(c.err, "smoke: how the services do, the head and the pages were not tried, because nobody is signed in")
		return code
	}
	if tell("how the services do", "is told by "+cloud.ServerName, unsaid) {
		at.stand(ctx, session.Value, said, tell)
	}
	tell("the head of "+at.factory+" at "+cloud.HubName, "is there", at.head(ctx, session.Value))
	if err := at.pages(b, session, func(name string, took time.Duration, err error) bool {
		return tell(name, took.Round(time.Millisecond).String(), err)
	}); err != nil {
		tell("the pages", "", err)
	}
	return code
}

func (c command) parse(args []string) (at target, err error) {
	flags := flag.NewFlagSet("smoke", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	server, hub := flags.String("server", "", ""), flags.String("hub", "", "")
	flags.StringVar(&at.factory, "factory", "", "")
	flags.DurationVar(&at.limit, "limit", -1, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *server == "" || *hub == "" || at.factory == "" || at.limit < 0 {
		return at, errors.New(usage)
	}
	if at.server, err = cloud.Origin(*server); err != nil {
		return at, fmt.Errorf("-server: %w", err)
	}
	if at.hub, err = cloud.Origin(*hub); err != nil {
		return at, fmt.Errorf("-hub: %w", err)
	}
	block, _ := pem.Decode([]byte(c.key))
	if block == nil {
		return at, errors.New(keyName + " holds no private key in PEM, as openssl genpkey writes it")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	private, is := key.(ed25519.PrivateKey)
	if err != nil || !is {
		return at, errors.New(keyName + " holds no private key of the kind ed25519")
	}
	at.key = private
	return at, nil
}

func short(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if all := []rune(text); len(all) > sentence {
		return string(all[:sentence]) + "…"
	}
	return text
}
