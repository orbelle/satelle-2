package main

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/oidc"
	"github.com/orbelle/satelle/v2/cloud/post"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/slack"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/cloud/web"
)

var (
	Version = "dev"
	Commit  = ""
)

const (
	formerSetting = "SATELLE_SERVER_FORMER_URLS"
	parkedSetting = "SATELLE_SERVER_VERSION_ONE_URLS"
	hubSetting    = "SATELLE_SERVER_HUB_URL"
	hubLogin      = "SATELLE_SERVER_HUB_LOGIN"
	hubPassword   = "SATELLE_SERVER_HUB_PASSWORD"
	mailKey       = "SATELLE_SERVER_RESEND_KEY"
	mailSecret    = "SATELLE_SERVER_RESEND_WEBHOOK_SECRET"
	mailDomain    = "SATELLE_SERVER_MAIL_DOMAIN"
	mailOrigin    = "SATELLE_SERVER_RESEND_URL"
	slackSetting  = "SATELLE_SERVER_SLACK_"
	githubApp     = "SATELLE_SERVER_GITHUB_APP_"
	githubHook    = "SATELLE_SERVER_GITHUB_WEBHOOK_SECRET"
	githubSite    = "SATELLE_SERVER_GITHUB_URL"
	githubAPI     = "SATELLE_SERVER_GITHUB_API_URL"
	checkSetting  = "SATELLE_SERVER_CHECK_"
)

const usage = `usage: satelle-server serve [--addr HOST:PORT] [--behind-proxy] [--metrics-addr HOST:PORT] [--drain DURATION] | satelle-server version

The server is for people: it shows them their factories. It signs people and machines in, and also answers the machines that are not told of a hub.
It listens on a loopback address, or with --behind-proxy on a private one behind a TLS proxy.
HOST may be the word private: each private address of this machine.

  SATELLE_SERVER_BASE_URL            the address that people open
  SATELLE_SERVER_DATABASE_URL        the Postgres database, as a login that may make the schema cloud in it, which the server does when it starts
  SATELLE_SERVER_OIDC_ISSUER         the sign-in service
  SATELLE_SERVER_OIDC_CLIENT_ID      this server's name there
  SATELLE_SERVER_OIDC_CLIENT_SECRET  this server's secret there
  SATELLE_SERVER_OIDC_NAMESPACE      the name that accounts of that sign-in service are kept under
  SATELLE_SERVER_OWNER_EMAIL         the email of the owner, who is always super admin and alone makes factories; whoever a factory invites signs in too
  SATELLE_SERVER_OWNER_PRINCIPAL     the name of the owner

After the server got another address:

  SATELLE_SERVER_FORMER_URLS         the https addresses that it had before, with a space or a comma between them. Machines go on there, keys and checks sign in there,
                                     and a link to a page there leads to SATELLE_SERVER_BASE_URL. Without it the server has one address

Where version 1 of Satelle was before. A server that never was version 1 leaves it out:

  SATELLE_SERVER_VERSION_ONE_URLS    the other https addresses that version 1 had, each with =main or =ended behind it, and a space or a comma between them.
                                     One with =main leads to the same path at SATELLE_SERVER_BASE_URL. One with =ended says that Satelle 1.x is parked.
                                     With at least one of them, the paths that only version 1 had are answered too: they lead on or say what has ended

With satelle-hub, which does the work of the machines:

  SATELLE_SERVER_HUB_URL             the address of the hub, which machines are told; when it is not set they are told SATELLE_SERVER_BASE_URL.
                                     The server asks it for /healthz when somebody asks at /v1/services how the services do

Both or neither of these:

  SATELLE_SERVER_HUB_LOGIN           a database login of its own for the hub, which the server makes when it starts
  SATELLE_SERVER_HUB_PASSWORD        its password

The server takes and sends mail for the factories with all of these, and has no mail without one of them:

  SATELLE_SERVER_RESEND_KEY             a key of Resend with full access, because one that only sends cannot read mail
  SATELLE_SERVER_RESEND_WEBHOOK_SECRET  the signing secret of the webhook at Resend that posts to /hooks/resend
  SATELLE_SERVER_MAIL_DOMAIN            the domain of the addresses of the factories

People can add files to their answers with all of these, and cannot without one of them. The hub needs four settings of its own for the same bucket:

  SATELLE_SERVER_ATTACHMENTS_BUCKET             the private bucket that holds the files, at a store that speaks the protocol of S3
  SATELLE_SERVER_ATTACHMENTS_ENDPOINT           the address of that store
  SATELLE_SERVER_ATTACHMENTS_ACCESS_KEY_ID      the name of a key that may read, write and delete in the bucket
  SATELLE_SERVER_ATTACHMENTS_SECRET_ACCESS_KEY  its secret

All or none of these, for requests from Slack:

  SATELLE_SERVER_SLACK_CLIENT_ID       this server's app at Slack
  SATELLE_SERVER_SLACK_CLIENT_SECRET   its client secret
  SATELLE_SERVER_SLACK_SIGNING_SECRET  its signing secret

All or none of these, to connect factories to the GitHub App:

  SATELLE_SERVER_GITHUB_APP_ID             the number of the App
  SATELLE_SERVER_GITHUB_APP_SLUG           its name in the address github.com/apps/SLUG
  SATELLE_SERVER_GITHUB_APP_CLIENT_ID      its client id
  SATELLE_SERVER_GITHUB_APP_CLIENT_SECRET  a client secret of it
  SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY    a private key of it, in PEM with its line breaks

With this one as well, labelled issues become requests of the factories:

  SATELLE_SERVER_GITHUB_WEBHOOK_SECRET  the webhook secret of the App, whose webhook posts to ` + cloud.GitHubHookPath + `; without it the server hears nothing from GitHub

Both or neither of these, for a check that signs in with a key pair and nobody present:

  SATELLE_SERVER_CHECK_KEYS     the public halves of its pairs, with a space or a comma between them
  SATELLE_SERVER_CHECK_FACTORY  the name of the one factory that they open

  To make a pair:       openssl genpkey -algorithm ed25519 -out check.pem
                        openssl pkey -in check.pem -pubout -outform DER | base64 -w0
                        the second prints the public half, and check.pem stays with the check
  What it opens:        the pages of that factory as a reader sees them, for an hour, the head of its ledger at the hub, and how the services do at /v1/services; it changes nothing
  To replace a key:     set the old and the new one and start the server, let the check use the new one, then set the new one alone and start again
  To close the way in:  set neither and start the server, which ends every session of a check

These have a default:

  SATELLE_SERVER_RESEND_URL          the address of the API of Resend, https://api.resend.com when it is not set
  SATELLE_SERVER_SLACK_URL           the address of Slack, ` + slack.Site + ` when it is not set
  SATELLE_SERVER_GITHUB_URL          the address of GitHub, ` + github.Site + ` when it is not set
  SATELLE_SERVER_GITHUB_API_URL      the address of its API, ` + github.API + ` when it is not set
  GOMEMLIMIT                         the memory limit of Go, such as 700MiB; three quarters of the memory of the machine, or of its container when that has less, when it is not set`

func main() {
	service.Program{Name: cloud.ServerName, Version: Version, Commit: Commit, Usage: usage, Address: "127.0.0.1:27652", Open: open}.Main()
}

func mailSettings(s *service.Service) (m post.Settings, on bool, err error) {
	if !s.AllOf("the server has no mail", map[string]*string{mailKey: &m.Key, mailSecret: &m.Secret, mailDomain: &m.Domain}) {
		return m, false, nil
	}
	m.Origin = post.Origin
	if os.Getenv(mailOrigin) != "" {
		m.Origin, err = service.Origin(mailOrigin)
	}
	return m, true, err
}

func open(ctx context.Context, s *service.Service) (service.Work, error) {
	limitMemory(s.Log)
	var none service.Work
	c := web.Config{Version: Version}
	var setup store.Setup
	var issuer, client, secret string
	for _, setting := range []struct {
		name string
		read func(string) (string, error)
		into *string
	}{
		{"BASE_URL", service.Origin, &c.Base},
		{"OIDC_ISSUER", service.Setting, &issuer},
		{"OIDC_CLIENT_ID", service.Setting, &client},
		{"OIDC_CLIENT_SECRET", service.Setting, &secret},
		{"OIDC_NAMESPACE", service.Setting, &c.Namespace},
		{"OWNER_EMAIL", service.Setting, &c.Email},
		{"OWNER_PRINCIPAL", service.Setting, &c.Principal},
		{"DATABASE_URL", service.Setting, &setup.Address},
	} {
		var err error
		if *setting.into, err = setting.read("SATELLE_SERVER_" + setting.name); err != nil {
			return none, err
		}
	}
	var err error
	if c.Former, err = formers(c.Base); err != nil {
		return none, err
	}
	if c.Leads, c.Ended, err = versionOne(c.Base, c.Former); err != nil {
		return none, err
	}
	if os.Getenv(hubSetting) != "" {
		var err error
		if c.Hub, err = service.Origin(hubSetting); err != nil {
			return none, err
		}
	}
	if os.Getenv(hubLogin) != "" || os.Getenv(hubPassword) != "" {
		var err error
		if setup.HubLogin, err = service.Setting(hubLogin); err != nil {
			return none, err
		}
		if setup.HubPassword, err = service.Setting(hubPassword); err != nil {
			return none, err
		}
		if strings.ContainsFunc(setup.HubPassword, func(r rune) bool { return r < ' ' || r > '~' }) {
			return none, fmt.Errorf("%s may hold only printable ASCII", hubPassword)
		}
	}
	mail, hasMail, err := mailSettings(s)
	if err != nil {
		return none, err
	}
	if c.Contents, err = s.OpenContents("SATELLE_SERVER_ATTACHMENTS_", "nobody can add files to an answer"); err != nil {
		return none, err
	}
	app, err := slackApp()
	if err != nil {
		return none, err
	}
	if c.GitHub, err = gitHub(); err != nil {
		return none, err
	}
	if setup.Checks, setup.CheckFactory, err = checks(); err != nil {
		return none, err
	}
	setup.Owner = store.Owner{Namespace: c.Namespace, Email: c.Email, Principal: c.Principal}
	opening, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	held, err := store.OpenServer(opening, setup, s.Report, s.Log)
	if err != nil {
		return none, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	if hasMail {
		mail.Base = c.Base
		if c.Mail, err = post.New(mail, held, s.Log); err != nil {
			held.Close()
			return none, fmt.Errorf("the settings of the mail: %w", err)
		}
	}
	hosts, err := store.OpenHub(s.Report.Under(ctx, service.KindMachine, "notices"), setup.Address, s.Report)
	if err != nil {
		held.Close()
		return none, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	held.As(Version)
	hosts.As(Version)
	provider := &oidc.RP{Issuer: issuer, ClientID: client, ClientSecret: secret, Log: s.Log}
	running, stop := context.WithCancel(ctx)
	var works sync.WaitGroup
	if c.Mail != nil {
		works.Go(func() { c.Mail.Run(running) })
	}
	if app != nil {
		c.Slack = slack.Start(app, held, s, c.Base, slack.Pause)
	}
	site := web.New(c, provider, s, held, machine.New(s, hosts, c.Contents))
	works.Go(func() { site.Run(running) })
	return service.Work{Handler: site, Elsewhere: site.Elsewhere, Known: hosts.Known, Tell: hosts.Tell, Close: func() {
		if c.Slack != nil {
			c.Slack.Close()
		}
		stop()
		works.Wait()
		hosts.Close()
		held.Close()
	}}, nil
}

func allOrNone(prefix string, keys map[string]*string) (set bool, err error) {
	for name := range keys {
		set = set || os.Getenv(prefix+name) != ""
	}
	if !set {
		return false, nil
	}
	for _, name := range slices.Sorted(maps.Keys(keys)) {
		if *keys[name], err = service.Setting(prefix + name); err != nil {
			return false, err
		}
	}
	return true, nil
}

func each(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

func besides(base, value, not string) (string, error) {
	address, err := cloud.Origin(value)
	if err != nil || !strings.HasPrefix(address, "https://") {
		return "", errors.New(not)
	}
	address = strings.TrimSuffix(address, ":443")
	if address == strings.TrimSuffix(base, ":443") {
		return "", errors.New("is the address in SATELLE_SERVER_BASE_URL")
	}
	return address, nil
}

func formers(base string) (former []string, err error) {
	set := os.Getenv(formerSetting)
	if strings.TrimSpace(set) == "" {
		return nil, nil
	}
	for i, value := range each(set) {
		address, err := besides(base, value, "is not an https address, such as https://old.satelle.example")
		if err != nil {
			return nil, fmt.Errorf("%s: value %d %w", formerSetting, i+1, err)
		}
		former = append(former, address)
	}
	if len(former) == 0 {
		return nil, fmt.Errorf("%s: it holds no address", formerSetting)
	}
	return former, nil
}

func versionOne(base string, former []string) (leads, ended []string, err error) {
	set := os.Getenv(parkedSetting)
	if strings.TrimSpace(set) == "" {
		return nil, nil, nil
	}
	const not = "is not an https address with =main or =ended, such as https://www.satelle.example=main"
	for i, value := range each(set) {
		refuse := func(says error) ([]string, []string, error) {
			return nil, nil, fmt.Errorf("%s: value %d %w", parkedSetting, i+1, says)
		}
		named, does, _ := strings.Cut(value, "=")
		if does != "main" && does != "ended" {
			return refuse(errors.New(not))
		}
		address, err := besides(base, named, not)
		switch {
		case err != nil:
			return refuse(err)
		case slices.Contains(former, address):
			return refuse(errors.New("is also in " + formerSetting))
		case slices.Contains(leads, address) || slices.Contains(ended, address):
			return refuse(errors.New("repeats an address"))
		case does == "main":
			leads = append(leads, address)
		default:
			ended = append(ended, address)
		}
	}
	if len(leads)+len(ended) == 0 {
		return nil, nil, fmt.Errorf("%s: it holds no address", parkedSetting)
	}
	return leads, ended, nil
}

func checks() (keys []ed25519.PublicKey, factory string, err error) {
	var values string
	set, err := allOrNone(checkSetting, map[string]*string{"KEYS": &values, "FACTORY": &factory})
	if err != nil || !set {
		return nil, "", err
	}
	for i, value := range each(values) {
		der, _ := base64.StdEncoding.DecodeString(value)
		parsed, _ := x509.ParsePKIXPublicKey(der)
		key, ok := parsed.(ed25519.PublicKey)
		if !ok {
			return nil, "", fmt.Errorf("%sKEYS: value %d is not the public half of an Ed25519 key", checkSetting, i+1)
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, "", fmt.Errorf("%sKEYS holds no key", checkSetting)
	}
	return keys, factory, nil
}

func elsewhere(setting string, into *string) (err error) {
	if os.Getenv(setting) != "" {
		*into, err = service.Origin(setting)
	}
	return err
}

func slackApp() (*slack.App, error) {
	app := &slack.App{URL: slack.Site}
	set, err := allOrNone(slackSetting, map[string]*string{"CLIENT_ID": &app.ClientID, "CLIENT_SECRET": &app.ClientSecret, "SIGNING_SECRET": &app.SigningSecret})
	if err != nil || !set {
		return nil, err
	}
	return app, elsewhere(slackSetting+"URL", &app.URL)
}

func gitHub() (*github.App, error) {
	app, key := github.App{URL: github.Site, API: github.API}, ""
	set, err := allOrNone(githubApp, map[string]*string{"ID": &app.ID, "SLUG": &app.Slug, "CLIENT_ID": &app.ClientID, "CLIENT_SECRET": &app.ClientSecret, "PRIVATE_KEY": &key})
	if err != nil || !set {
		return nil, err
	}
	if err := elsewhere(githubSite, &app.URL); err != nil {
		return nil, err
	}
	if err := elsewhere(githubAPI, &app.API); err != nil {
		return nil, err
	}
	app.WebhookSecret = strings.TrimSpace(os.Getenv(githubHook))
	made, err := github.New(app, key)
	if err != nil {
		return nil, fmt.Errorf("%s%w", githubApp, err)
	}
	return made, nil
}
