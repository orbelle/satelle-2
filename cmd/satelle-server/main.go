package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/blob"
	"github.com/orbelle/satelle/v2/cloud/github"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/oidc"
	"github.com/orbelle/satelle/v2/cloud/pages"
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
	hubSetting   = "SATELLE_SERVER_HUB_URL"
	hubLogin     = "SATELLE_SERVER_HUB_LOGIN"
	hubPassword  = "SATELLE_SERVER_HUB_PASSWORD"
	keptSetting  = "SATELLE_SERVER_KEPT_MB"
	mailKey      = "SATELLE_SERVER_RESEND_KEY"
	mailSecret   = "SATELLE_SERVER_RESEND_WEBHOOK_SECRET"
	mailDomain   = "SATELLE_SERVER_MAIL_DOMAIN"
	mailOrigin   = "SATELLE_SERVER_RESEND_URL"
	slackSetting = "SATELLE_SERVER_SLACK_"
	githubApp    = "SATELLE_SERVER_GITHUB_APP_"
	githubHook   = "SATELLE_SERVER_GITHUB_WEBHOOK_SECRET"
	githubSite   = "SATELLE_SERVER_GITHUB_URL"
	githubAPI    = "SATELLE_SERVER_GITHUB_API_URL"
	filesBucket  = "SATELLE_SERVER_ATTACHMENTS_BUCKET"
	filesOrigin  = "SATELLE_SERVER_ATTACHMENTS_ENDPOINT"
	filesKey     = "SATELLE_SERVER_ATTACHMENTS_ACCESS_KEY_ID"
	filesSecret  = "SATELLE_SERVER_ATTACHMENTS_SECRET_ACCESS_KEY"
)

const usage = `usage: satelle-server serve [--addr HOST:PORT] [--behind-proxy] [--metrics-addr HOST:PORT] [--drain DURATION] | satelle-server version

The server is for people and machines: it signs both in, shows people their factories, and takes the ledgers of the factories that have joined.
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

This one is only needed while satelle-hub still runs beside the server:

  SATELLE_SERVER_HUB_URL             the address of that hub, which machines are told; when it is not set they are told SATELLE_SERVER_BASE_URL

Both or neither of these:

  SATELLE_SERVER_HUB_LOGIN           a database login of its own for the hub, which the server makes when it starts
  SATELLE_SERVER_HUB_PASSWORD        its password

The server takes and sends mail for the factories with all of these, and has no mail without one of them:

  SATELLE_SERVER_RESEND_KEY             a key of Resend with full access, because one that only sends cannot read mail
  SATELLE_SERVER_RESEND_WEBHOOK_SECRET  the signing secret of the webhook at Resend that posts to /hooks/resend
  SATELLE_SERVER_MAIL_DOMAIN            the domain of the addresses of the factories

People can add files to their answers with all of these, and cannot without one of them:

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

These have a default:

  SATELLE_SERVER_KEPT_MB             the most memory, in MB, for the factories whose pages were opened, 384 when it is not set; the one used longest ago goes first
  SATELLE_SERVER_RESEND_URL          the address of the API of Resend, https://api.resend.com when it is not set
  SATELLE_SERVER_SLACK_URL           the address of Slack, ` + slack.Site + ` when it is not set
  SATELLE_SERVER_GITHUB_URL          the address of GitHub, ` + github.Site + ` when it is not set
  SATELLE_SERVER_GITHUB_API_URL      the address of its API, ` + github.API + ` when it is not set`

func main() {
	service.Program{Name: cloud.ServerName, Version: Version, Commit: Commit, Usage: usage, Address: "127.0.0.1:27652", Open: open}.Main()
}

func allOf(s *service.Service, without string, settings map[string]*string) bool {
	var missing []string
	for name, into := range settings {
		if *into = strings.TrimSpace(os.Getenv(name)); *into == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 && len(missing) != len(settings) {
		slices.Sort(missing)
		s.Log.Printf("%s: not set is %s", without, strings.Join(missing, ", "))
	}
	return len(missing) == 0
}

func mailSettings(s *service.Service) (m post.Settings, on bool, err error) {
	if !allOf(s, "the server has no mail", map[string]*string{mailKey: &m.Key, mailSecret: &m.Secret, mailDomain: &m.Domain}) {
		return m, false, nil
	}
	m.Origin = post.Origin
	if os.Getenv(mailOrigin) != "" {
		m.Origin, err = service.Origin(mailOrigin)
	}
	return m, true, err
}

func contents(s *service.Service) (*blob.Store, error) {
	var b blob.Settings
	if !allOf(s, "nobody can add files to an answer", map[string]*string{filesBucket: &b.Bucket, filesOrigin: &b.Endpoint, filesKey: &b.KeyID, filesSecret: &b.Secret}) {
		return nil, nil
	}
	var err error
	if b.Endpoint, err = service.Origin(filesOrigin); err != nil {
		return nil, err
	}
	return blob.New(b)
}

func open(ctx context.Context, s *service.Service) (service.Work, error) {
	var none service.Work
	c := web.Config{Version: Version, Kept: pages.Kept}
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
	if value := os.Getenv(keptSetting); value != "" {
		most, err := strconv.ParseInt(value, 10, 32)
		if err != nil || most < 1 {
			return none, fmt.Errorf("%s is not a number of MB: %q", keptSetting, value)
		}
		c.Kept = most << 20
	}
	mail, hasMail, err := mailSettings(s)
	if err != nil {
		return none, err
	}
	if c.Contents, err = contents(s); err != nil {
		return none, err
	}
	app, err := slackApp()
	if err != nil {
		return none, err
	}
	if c.GitHub, err = gitHub(); err != nil {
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
	hosts, err := store.OpenHub(ctx, setup.Address, s.Report)
	if err != nil {
		held.Close()
		return none, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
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
	return service.Work{Handler: site, Known: hosts.Known, Close: func() {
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
