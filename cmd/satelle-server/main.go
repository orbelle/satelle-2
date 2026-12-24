package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/cloud"
	"github.com/orbelle/satelle/v2/cloud/machine"
	"github.com/orbelle/satelle/v2/cloud/oidc"
	"github.com/orbelle/satelle/v2/cloud/pages"
	"github.com/orbelle/satelle/v2/cloud/service"
	"github.com/orbelle/satelle/v2/cloud/store"
	"github.com/orbelle/satelle/v2/cloud/web"
)

var (
	Version = "dev"
	Commit  = ""
)

const (
	hubSetting  = "SATELLE_SERVER_HUB_URL"
	hubLogin    = "SATELLE_SERVER_HUB_LOGIN"
	hubPassword = "SATELLE_SERVER_HUB_PASSWORD"
	keptSetting = "SATELLE_SERVER_KEPT_MB"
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

This one has a default:

  SATELLE_SERVER_KEPT_MB             the most memory, in MB, for the factories whose pages were opened, 384 when it is not set; the one used longest ago goes first`

func main() {
	service.Program{Name: cloud.ServerName, Version: Version, Commit: Commit, Usage: usage, Address: "127.0.0.1:27652", Open: open}.Main()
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
	setup.Owner = store.Owner{Namespace: c.Namespace, Email: c.Email, Principal: c.Principal}
	opening, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	held, err := store.OpenServer(opening, setup, s.Report, s.Log)
	if err != nil {
		return none, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	hosts, err := store.OpenHub(ctx, setup.Address, s.Report)
	if err != nil {
		held.Close()
		return none, fmt.Errorf("SATELLE_SERVER_DATABASE_URL: %w", err)
	}
	provider := &oidc.RP{Issuer: issuer, ClientID: client, ClientSecret: secret, Log: s.Log}
	return service.Work{Handler: web.New(c, provider, s, held, machine.New(s, hosts)), Known: hosts.Known, Close: func() {
		hosts.Close()
		held.Close()
	}}, nil
}
