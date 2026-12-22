package auth

import "github.com/orbelle/satelle/v2/cloud/oidc"

const IATSkew = oidc.IATSkew

type (
	Provider = oidc.Provider
	IDClaims = oidc.IDClaims
	RP       = oidc.RP
)
