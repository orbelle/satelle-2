package oidctest

import (
	"testing"

	"github.com/orbelle/satelle/v2/cloud/oidctest"
)

const (
	ClerkKid      = oidctest.ClerkKid
	ClerkColonKid = oidctest.ClerkColonKid
)

var ClerkClaimsSupported = oidctest.ClerkClaimsSupported

type (
	Identity     = oidctest.Identity
	TokenRequest = oidctest.TokenRequest
	Issuer       = oidctest.Issuer
)

func New(t testing.TB, clientID, clientSecret string) *Issuer {
	t.Helper()
	return oidctest.New(t, clientID, clientSecret)
}

func NewClerk(t testing.TB, clientID, clientSecret string) *Issuer {
	t.Helper()
	return oidctest.NewClerk(t, clientID, clientSecret)
}
