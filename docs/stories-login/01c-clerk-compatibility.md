# 01c Sign in through Clerk

**As** the owner, who chose Clerk as the hosted identity provider,
**I want** satelle-dev to complete a browser sign-in against a Clerk OAuth application,
**so that** the hosted server runs on Clerk without a provider-specific fork, and any provider meeting SPEC 17.3's provider requirements still works.

What landed in adb9954 (`server/auth/oidc.go`, `server/auth/signin.go`) already matches Clerk in discovery, scopes (`openid email profile`), PKCE S256, `client_secret_basic`, RS256, `nonce`, `aud` = client id, `email` and `email_verified` in the ID token. It fails on freshness: it sends `max_age=0` and refuses an ID token without `auth_time` ("id token has no auth_time (max_age=0)"), while Clerk's documentation lists no `auth_time` among the ID token's claims, its live discovery document omits it from `claims_supported`, and its authorize endpoint documents `prompt` (`none`, `login`, `consent`) and no `max_age`:

- https://clerk.com/docs/guides/configure/auth-strategies/oauth/single-sign-on ("The ID token includes the following standard claims": `iss`, `sub`, `aud`, `exp`, `iat`, `jti`; additional claims by scope: `nonce`, names, `picture`, `preferred_username`, `email`, `email_verified`, metadata, `org_id`)
- https://clerk.com/docs/reference/spec/fapi/2026-08-20.json (`GET /oauth/authorize`: "`login` (force re-authentication)")

So every Clerk sign-in is refused today. This story adds a freshness rule for such providers, sends `prompt=login`, and checks the callback's `iss` (Clerk advertises `authorization_response_iss_parameter_supported`).

## Acceptance criteria

Tests use `server/auth/oidctest` with a Clerk mode, never a real provider. In Clerk mode the fixture issuer behaves as Clerk documents:

- discovery at `/.well-known/openid-configuration` with `issuer` without a trailing slash, `id_token_signing_alg_values_supported` = [`RS256`], `claims_supported` = [`aud`, `email`, `email_verified`, `exp`, `family_name`, `given_name`, `iat`, `iss`, `name`, `picture`, `preferred_username`, `sub`], `code_challenge_methods_supported` = [`S256`], `token_endpoint_auth_methods_supported` = [`client_secret_basic`, `none`, `client_secret_post`], `authorization_response_iss_parameter_supported` = true, and a `userinfo_endpoint`;
- a JWKS of two RSA signing keys (2048 and 3072 bits, `use` `sig`, `alg` `RS256`) whose kids have the forms `ins_X` and `ins_X:jwk_Y`;
- `/authorize` ignores `max_age`, records a new authentication when `prompt=login` is sent, and redirects with `code`, `state` and `iss`;
- `/token` answers `access_token`, `refresh_token`, `id_token`, `token_type` and `expires_in` 86400; the ID token carries `iss`, `sub` (`user_…`), `aud` (the client id, a string), `iat`, `exp` (`iat` + 86400), `jti`, `nonce`, `email`, `email_verified` (a boolean) and `name`, and no `auth_time` and no `azp`.

1. Given satelle-dev against the Clerk-mode issuer, when a browser GETs `/auth/login`, then it is redirected to the issuer's `authorization_endpoint` with `response_type=code`, `client_id`, `redirect_uri` = `<base>/auth/callback`, `scope` = `openid email profile`, `state`, `nonce`, an S256 `code_challenge`, `max_age=0` and `prompt=login`.
2. Given the configured owner email signs in verified, when the callback runs, then the code is exchanged with HTTP Basic client credentials and the PKCE verifier, the RS256 ID token is verified with the key whose kid contains a colon, the account is recorded under (`SATELLE_DEV_OIDC_NAMESPACE`, `sub`), the owner is bound and a browser session starts, although the ID token has no `auth_time`.
3. Given an issuer whose discovery document has no `claims_supported` (the existing fixture) or lists `auth_time` in it, then an ID token without `auth_time`, or with one before the sign-in started, is refused as today. Given an issuer whose discovery document has `claims_supported` without `auth_time` (Clerk mode), then an ID token without `auth_time` is accepted only when its `iat` is no earlier than 60 seconds before the sign-in started, an ID token that does carry `auth_time` is checked as today, and satelle-dev logs once, at discovery, that freshness for this issuer rests on `prompt=login`.
4. Given a callback whose `iss` parameter differs from the configured issuer, then sign-in fails before the code is exchanged (the fixture's token endpoint sees no request); given `iss` equal to it, or absent, then sign-in proceeds.
5. Given `SATELLE_DEV_OIDC_ISSUER` with a trailing slash while the discovery document's `issuer` has none, then `/auth/login` answers 502 and the log line names both strings; the issuer is not normalised.
6. Given an ID token with `email_verified` false, or without `email` (a Clerk user who signed up without an email address), then the account is recorded without a verified email and no owner binding is made.
7. Given a successful sign-in, then neither the provider's access token nor its refresh token is stored under `/data/auth/` or written to a log line.
8. Given Clerk mode, an ID token with a kid absent from the JWKS, an `alg` other than RS256 or ES256, another `aud`, another `iss`, an `exp` in the past or another `nonce` is refused, as in story 01.
9. `go test -race -count=1 ./...` and `go vet ./...` pass.

## Files likely touched

`server/auth/signin.go` (`prompt=login`, the callback's `iss`), `server/auth/oidc.go` (`claims_supported` in `Provider`, the freshness rule), `server/auth/oidctest/oidctest.go` (Clerk mode), `server/server_test.go`.

## Out of scope

Calling Clerk's userinfo endpoint; Clerk Organizations (`user:org:read`, `org_id`); the device authorization grant at Clerk (satelle-dev runs its own, story 05); revoking the refresh token Clerk issues on every code grant (it lasts 10 years and satelle-dev discards it unused; revoking it at `/oauth/token/revoke` is a possible later hardening); creating anything in Clerk (the owner's steps are in `docs/HOSTING.md`).
