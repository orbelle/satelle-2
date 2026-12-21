# Hub image contract and hosting runbook

One hosted writer serves many replicas. This repository (`orbelle/satelle-2`)
defines the container images (the root `Dockerfile`, `satelle-hub.Dockerfile`
and `satelle-server.Dockerfile`). Its `Release` workflow deploys the hosted
server image of each release; infrastructure (`satelle-2-infra` for the hosted
server, or your own host) owns runtime configuration, volumes, public
addresses, TLS termination, secrets, backups, and teardown, and deploys any
other image.

The image has no shell, checkout, or Git. Git carries code; the hub carries the
ledger, authority grants, token lookup files, and blobs. **All principals can
read all ledger data and blobs.** Keep owner credentials off agent accounts.
Use the same Satelle build (or compatible `Satelle-Protocol`) on all machines.

## Naming and the public surface

**Naming** (owner decision, December 2026): Satelle 2 has two components, the
hub (`satelle-hub`, the internal ledger writer) and the server
(`satelle-server`, the public service with sign-in, the landing page and the
hub protocol). The server's binary (`cmd/satelle-server`), its
`satelle-server.Dockerfile` and its `SATELLE_SERVER_*` settings carry that
name; they were renamed from `satelle-dev`, which is retired.
Hosted names that would collide with 1.x, which still owns `satelle-server`
(its Fly app, repository and image), use an interim name with a 2: the
server's app and its image are `satelle-2-server`
(`ghcr.io/orbelle/satelle-2-server`).

**Two binaries from one repository** (the owner's ruling, 2026-12-20): the
hub and the server are built and deployed apart, so a web change never
restarts the hub and each scales on its own.

- `satelle-hub` (`cmd/satelle-hub`, `satelle-hub.Dockerfile`) serves the
  workers' `/v1/` protocol, `/healthz` and its build information
  (`GET /v1/info`, named `satelle-hub`) and nothing else: every other path
  answers `404`. It takes `--addr`, `--data`, `--behind-proxy`, `--tls-cert`,
  `--tls-key`, `--token-files` and `--metrics-addr`, and reads `SATELLE_SERVER_BASE_URL` (the server's
  origin, which invitations made over `/v1` name), `SATELLE_SERVER_DATABASE_URL`,
  `SATELLE_SERVER_FACTORY` and `SATELLE_SERVER_BLOB_BUCKET` and
  `SATELLE_SERVER_BLOB_ENDPOINT`. It needs no OpenID Connect or owner setting
  and binds no owner: the server's sign-in binds it, and the hub reads the
  binding.
- `satelle-server` (`cmd/satelle-server`, `satelle-server.Dockerfile`) serves
  the web pages, sign-in, the OAuth authorization server (`satelle login`,
  device login, lease credential exchange, token refresh), invitations and
  MCP, and `/v1` for clients that still name it.
- `satelle-server` keeps no local data (the owner's ruling, 2026-12-20): its
  factory ledger, sign-ins and sessions are in `SATELLE_SERVER_DATABASE_URL`
  and its blobs in `SATELLE_SERVER_BLOB_BUCKET`, both required; either unset
  stops it, naming the setting. It has no `--data` flag and no volume mode:
  `--data`, `--token-files` and `--import-auth-files` stop it, naming the flag
  as retired. It writes only to a scratch directory under the temporary
  directory (`TMPDIR`, else `/tmp`): the upload spool and a seed being
  unpacked, removed when it stops. It runs on a read-only root file system with
  only `/tmp` writable, and any machine can replace another in a rolling
  deploy, losing nothing with the first machine's disk. On a database that
  holds no factory, the owner signs in and inits (`POST /v1/init`) or inits and
  seeds over the blank ledger (`satelle hub seed URL --replace-blank`); the
  factory is created in Postgres and the bucket.
- Both read the same volume or the same `SATELLE_SERVER_DATABASE_URL`, so a
  token the server issued (browser sign-in, `satelle login`, device login) is
  accepted by the hub. With the server stopped, workers' sync, commands and
  claims through the hub go on; a new session's lease credential and a token
  refresh wait for the server.
- Each binary has its own image and version line, stamped by
  `scripts/build-satelle-hub.sh` and `scripts/build-satelle-server.sh` with the
  release version and commit of the one commit they are built from:
  `satelle-hub version 2.2.107 commit <full SHA>` beside
  `satelle-server version 2.2.107 commit <full SHA>`.

**The public surface** (owner decision, December 2026, amended by the split
above): `satelle login` and every browser go to the server (`satelle-server`,
which the owner also calls satelle-2-server), the issuer of every token.
The hub protocol is served by satelle-hub, which workers reach with those
tokens, and still by the server for clients that name it; both write the one
ledger through the same store (the volume's lock or Postgres). `satelle hub
serve` with token files remains for local and self-hosted use and is never the
hosted surface. Where satelle-hub runs and which address workers use are
infrastructure's (satelle-2-infra).

**The factory at the server** (SPEC 17.4.1): a signed-in browser is sent
from `/` to `/f`, which lists the factory the account is bound in (its slug,
the account's principal and roles, and the activity counts), or says how a
person is added (`satelle hub invite`). `/f/<slug>` is the factory's live
activity, as `satelle tui` shows it, and `/f/<slug>/members` its members and
principals; both need a browser bound to a principal of the factory. The
slug is `SATELLE_SERVER_FACTORY` (set it on a hosted deployment) or, unset, the
applied policy's name. While the volume awaits its owner, or no policy is
applied and the setting is unset, `/f` says so and every `/f/<slug>` page
answers 503.

**Stories are raised from the terminal or through MCP** (the owner's ruling,
2026-12-18): `satelle story new` over the hub's `/v1` API, or the MCP tool
`create_story`, where the story's shape gate and confirmation apply. No server
page offers story creation (no link, button or form raises one), and a `POST`
carrying a story to any web route (the former `/f/<slug>/stories/new`
included) answers `404` or `405` and records nothing.

**The inbox from the web** (story inbox-09): the item page of a story still in
the inbox shows its inbox state (submitted, assessing, parked, returned with
its findings and the revision they were found on, or held), its revision
history, and, for a person with role intake or operator, a revise form filled
from the current revision. The form posts to `/f/<slug>/stories/<id>/revise`
(a `GET` there answers `303` to the item page); it acts only on a `POST` with
the session's CSRF token and `Origin`, after a confirmation page, and applies
`story.revise` through the same in-process hub entry as the person, host
`web`. A placed story's page has no control that edits it.

**Image build, no deploy** (owner ruling 2026-12-21, story sto_e5050ad1,
superseding the deploy jobs of stories sto_c1497fc7 and sto_55910e27):
satelle-2 ships product and deploys nothing; satelle-2-infra deploys every
app and holds every deploy credential. The `images` job of the `Release`
workflow (`.github/workflows/release.yml`) runs the site's link check and page
render check (`TestLinkCheck` and `TestPageRenderCheck` in `site/`) at the
release commit, builds `satelle-server.Dockerfile` and `satelle-site.Dockerfile`
once there and pushes `ghcr.io/orbelle/satelle-2-server:<commit>` and
`ghcr.io/orbelle/satelle-2-site:<commit>`, signed in with the run's own
`GITHUB_TOKEN` (`packages: write`), so a product change never needs a deploy
secret. Each package grants orbelle/satelle-2 the Write role (a one-time
package setting an owner of the organisation makes). The release job then
publishes the release with `images.json` (the tag, the commit and each image
by digest), not marked latest: that publication is the hand-off to
satelle-2-infra, which pulls the images, deploys them and validates them. Once
the server at the commit is deployed and validated, satelle-2-infra reports it
by dispatching the `Latest` workflow (`.github/workflows/latest.yml`) with the
commit; it requires a release tag on that commit of main, requires
`https://v2.satelle.dev/healthz` to name the commit and
`https://v2.satelle.dev/v1/hub` to report the command set of the build
(`go run ./cmd/dist -commands`), and only then marks the release latest,
unless a later version already is. Until then hosts do not update to it. The
workflows name no deploy token, deploy tool or app and check no machine
(`cmd/regression/release_images_test.go`), and this repository holds no
`fly.toml`.

History note (retired, story sto_b1a7c305): `.github/workflows/image.yml` is
removed. Its `deploy` job swapped the token-file hub image
`ghcr.io/orbelle/satelle-hub` into the app named by the repository variable
`HUB_FLY_APP` in the `hub-production` GitHub environment, the retired
satelle-hub trial; its `image` and `image-dev` jobs pushed
`ghcr.io/orbelle/satelle-hub` and a GHCR image of the server under its retired
name, which nothing consumed. Tags already pushed there stay but are no longer updated. Deleting
the `hub-production` environment and the `HUB_FLY_APP` variable is the
owner's act.

## Two authentication modes

- **Sign-in mode (target, SPEC 17.3).** A
  separate image, built from `satelle-server.Dockerfile`, runs `satelle-server serve`
  (`cmd/satelle-server`): a landing page,
  sign-in through the upstream OpenID Connect provider (for the hosted
  deployment, an OAuth application of the owner's Clerk production instance;
  any provider meeting the provider requirements of SPEC 17.3 works) and the
  hub. Identities are not shared with satelle.dev (version 1 uses WorkOS). People run
  `satelle login URL`; headless machines run `satelle login URL --device`
  and a person approves them in a browser; the driver gives each agent session
  a lease credential. Nobody carries a token file, and there is no seed token.
  The live satelle-server (version 1) is not changed or contacted.
- **Token-file mode (current).** `satelle hub serve` with per-machine bearer
  files and a one-time seed token, as the rest of this document describes. It
  remains for local hubs and self-hosted hubs without an identity provider, and
  satelle-server accepts it only with `--token-files` while an existing volume
  moves to sign-in.

Sign-in mode is delivered in steps. Its first step (story 01a) is the
`satelle-server` binary and image: the landing page, `/healthz`, browser sign-in
at `/auth/login` (the owner binding by `SATELLE_SERVER_OWNER_EMAIL` and
`SATELLE_SERVER_OWNER_PRINCIPAL`, kept under `/data/auth/` or, with
`SATELLE_SERVER_DATABASE_URL`, in Postgres) and `/v1` for sign-in
tokens and, with `--token-files`, existing token files. An empty volume is
claimed by sign-in and seeded or started with it (story 04, below).

Its second step (story 01b) is `satelle login`. satelle-server is the CLI's
OAuth authorization server:

| Endpoint | What it does |
|---|---|
| `GET /.well-known/oauth-protected-resource/v1` | RFC 9728 metadata of the resource `<base>/v1`: `resource`, `authorization_servers` = `[<base>]`, `satelle_client_id` = `satelle-cli` |
| `GET /.well-known/oauth-authorization-server` | RFC 8414 metadata: `issuer` = `<base>`, the authorization, token and revocation endpoints, `grant_types_supported` = `["authorization_code", "refresh_token"]`, `code_challenge_methods_supported` = `["S256"]` |
| `GET /oauth/authorize` | Public client `satelle-cli` only: `response_type=code`, a non-empty `state`, PKCE `S256`, `resource` = `<base>/v1` and a `redirect_uri` of exactly `http://127.0.0.1:PORT/callback`; anything else answers 400 and never reaches the provider. A valid request starts the upstream sign-in (the same flow cookie and checks as `/auth/login`), and the callback returns a single-use code with `state` unchanged to the CLI's loopback listener |
| `POST /oauth/device_authorization` | RFC 8628 for `satelle-cli` (story 05): `resource` = `<base>/v1`, `host` (the machine's label) and optionally `principal` (the principal asked for; else the approving person's own). Returns `device_code`, `user_code` (`XXXX-XXXX`), `verification_uri` = `<base>/device`, `expires_in` (600) and `interval` (5). Pending requests are held in memory beside the `/data/auth/` files, or in Postgres with `SATELLE_SERVER_DATABASE_URL` (so any machine polls or approves them) |
| `GET`/`POST /device` | The code-entry page. `GET` only renders (a sign-in link that returns here, or the code form); a code is looked up, approved or denied only by `POST` with the session's CSRF token and `Origin` = `<base>`. The page shows the host label and the principal asked for. A person approves their own principal; only a person with role owner approves an agent principal; nobody approves another person. 5 wrong or unknown codes from one session or account lock it out with 429 for 15 minutes |
| `POST /oauth/token` | `authorization_code`: a code redeems once, within 60 seconds, with its `code_verifier` and the `client_id`, `redirect_uri` and `resource` of its request (otherwise `invalid_grant`); it starts a grant (kind `person`, labelled with the optional `host_label`). `refresh_token` (client `satelle-cli`): a refresh token redeems once and rotates. Both return an opaque access token lasting 1h, an opaque refresh token, and `principal`, the principal the account is bound to. The device code grant answers `authorization_pending`, `slow_down`, `access_denied`, `expired_token`, or once approved starts a device grant: an access token of kind `device` for the principal, with its host label, lasting 30 days, with no refresh token. Token exchange (RFC 8693, story login-06), for the driver: `subject_token` = the driver principal's device grant (`subject_token_type` access token), `client_id` = `satelle-cli`, and `principal`, `item` and `epoch` naming the lease the driver claimed for an agent (`claim` with `for`, which records the driver principal as the lease's dispatcher). It mints a lease credential (kind `lease`) only for a live lease of that item and epoch owned by that principal and dispatched by that driver principal (a principal with role `driver`); anything else answers 403 and mints nothing |
| `POST /oauth/revoke` | RFC 7009 for client `satelle-cli`: an access or refresh token revokes its whole grant; an unknown token answers 200 |
| `GET /.well-known/oauth-protected-resource/mcp` | RFC 9728 metadata of the MCP resource (story web-07): `resource` = `<base>/mcp`, `authorization_servers` = `[<base>]`, `scopes_supported` = `["satelle.read", "satelle.write"]`. The authorization-server metadata also names `registration_endpoint` = `<base>/oauth/register` and `client_id_metadata_document_supported` = `true` |
| `POST /oauth/register` | RFC 7591 registration of an AI client: only public clients (`token_endpoint_auth_method` `none`, no secret), `grant_types` including `authorization_code`, of which only `authorization_code` and `refresh_token` are kept and any other listed type is dropped (both when absent), `redirect_uris` (1 to 10) each an HTTPS URL or `http` on `127.0.0.1`, `[::1]` or `localhost` at any port, never userinfo or a fragment; anything else answers 400. 10 registrations per source an hour (the source is `Fly-Client-IP`, set by the Fly proxy, else the peer address) answer 429 beyond; 1000 live registrations answer 503 beyond; a registration lapses 30 days after its last use (authorize, token or refresh). Kept under `/data/auth/clients/`, or table `auth_mcp_clients` |
| `GET /oauth/authorize` (AI client) | A `client_id` other than `satelle-cli` is an AI client: a registered `client_id`, or an `https` URL naming a client ID metadata document. The URL must have a non-empty path other than `/`, no userinfo, query, fragment or dot segments, and a host name (no IP literal); the document is fetched with no redirect, within 5 s and at most 64 KiB, by a dialer that refuses at the socket any address that is not global unicast (loopback, RFC 1918, `100.64.0.0/10`, link-local, `fc00::/7` including Fly's `fdaa::/16`, multicast, unspecified; IPv4-mapped addresses unmapped first), and refused unless its `client_id` is the URL character for character, it is a public client, its grant types include `authorization_code` (only it and `refresh_token` are kept; other listed types are dropped) and every redirect URI meets the registration rule. PKCE `S256`, `resource` = `<base>/mcp` and a `redirect_uri` the client declares exactly are required; `scope` is within `satelle.read satelle.write` (both when absent). An invalid request answers 400 and an error page, never a redirect; a valid one starts the upstream sign-in |
| `GET`/`POST /oauth/consent` | After the upstream sign-in of an AI client (which also signs the browser in), the consent page names the client and its redirect host (both unverified), the factories the account is bound in as a person and the scope. The pending consent is bound to that browser session, single use and lasts 10 minutes. Only `POST` with the session's CSRF token and `Origin` = `<base>` acts: `deny` returns `error=access_denied`; `allow` with the factories ticked issues a code (60 s) to the client's redirect with `state` and `iss`; ticking none, or one the account is not bound in, issues nothing. An account bound to an agent principal is offered no factory |
| `POST /oauth/token` (AI client) | `authorization_code` with the client's code, `code_verifier`, `client_id`, `redirect_uri` and `resource` = `<base>/mcp` starts a grant of kind `mcp` naming the account, the client (id and name), the factories ticked and the scope, and returns an access token (signed, ten minutes, audience `satelle:mcp`, when the server holds a signing key; otherwise opaque, 1h), a rotating refresh token (lapses after 30 days unused) and `scope`. `refresh_token` needs the grant's own `client_id` and `resource` = `<base>/mcp`; a `scope` beyond the grant's is `invalid_scope`, and the factories and scope never change. A token of an MCP grant is refused at `/v1`, and a CLI refresh token is not an AI client's (nor the reverse) |
| `POST /mcp` | MCP over streamable HTTP (story web-07b), stateless (no session id): one JSON-RPC message per POST, a request answered as `application/json`, a notification or response `202`; `initialize` (server name `satelle-server`, its version, capability `tools`), `ping`, `tools/list` and `tools/call` (the read tools of story web-08, all of scope `satelle.read`: `get_guide`, `list_factories`, `list_members`, `list_items` (limit at most 200, `next_cursor`), `get_item`, `get_attachment` (a blob the item's own events cite by `frame.Cited`, text or base64 up to 1 MiB), `get_ledger`, `status`, `list_requests` and `story_template` (the applied story shape's sections, criteria section, categories, `require_category`, tags and members); and `create_story` of scope `satelle.write` (story web-09), which composes the story's body from its sections, refuses an unknown argument or undeclared heading and a section that would not read back, and applies `story.new` through the same in-process hub entry the web's actions use, as the bound person with host `mcp` and session the grant id (with `park` true, the story is raised parked in the inbox); and `revise_story` of scope `satelle.write` (story inbox-09), which applies `story.revise` to a story still in the inbox the same way, member, workflow, tags and category keeping their current values when left out, and refuses a placed story with the superseding route (`create_story`, then `satelle story cancel OLD --superseded-by NEW`), re-checking under the store's lock that the grant is live, still names the factory and `satelle.write`, and that the account is still bound to the principal; and `confirm_story` of scope `satelle.write`, which applies `story.confirm` to an unconfirmed story the same way, for a principal with role orchestrator, operator or owner, as the story page's Confirm button (`POST /f/<factory>/stories/<id>/confirm`) does (raising never queues a story: every story `create_story` raises waits unconfirmed until it is confirmed); and `tag_story`, `park_story` and `unpark_story` of scope `satelle.write` (story sto_4cab1009), which apply `story.tag` with the tags added and removed, as `satelle story tag ID --add TAG --rm TAG` records it, and `park` and `unpark` with the reason given, as `satelle park ID --why REASON` and `satelle unpark ID --why REASON` record them, for a principal holding role orchestrator or operator, re-checked under the store's lock, and answer a refusal (a live lease, say) with the command line's own refusal text). Only an `Authorization: Bearer` access token of an MCP grant is read; a browser cookie is ignored and a `/v1` token refused. No or a bad bearer answers `401` with `WWW-Authenticate: Bearer resource_metadata="<base>/.well-known/oauth-protected-resource/mcp", scope="satelle.read satelle.write"`. An `Origin` that is neither `<base>` nor one in `SATELLE_SERVER_MCP_ORIGINS` answers `403`; no `Origin` is allowed. An `MCP-Protocol-Version` other than `2025-11-25`, `2025-06-18` or `2025-03-26` answers `400`; a batch `400`. A tool that writes called with a `satelle.read` grant answers `403` with `WWW-Authenticate: Bearer error="insufficient_scope", scope="satelle.read satelle.write", resource_metadata=...`; a factory the grant does not name, or a principal not bound as a person there, is a tool result with `isError`. A signed token is verified in memory at every call and its grant read once per token (an opaque one's at every call): a revoked grant answers `401` at once by the deny list, and a factory removed by `satelle hub grants rm` is refused at the next call, as the removal drops the grant read. This read, once per token on web's MCP endpoint, is the stated exception to no lookup on the request path; `/v1` makes none. `GET` (and any other method) answers `405` |
| `GET /v1/whoami` | The bearer's principal, its kind (person or agent), roles and credential kind |
| `GET /v1/grants`, `DELETE /v1/grants/ID` | Sign-in, device and MCP grants (id, principal, kind, host label, created, last used; an MCP grant also its client id and name, factories and scope): an owner lists and revokes any grant of the factory, another person only their own (403 removing another's); an agent principal or lease credential gets 403. MCP grants are listed for the factory when they name it. A person removing their own MCP grant ends it whole; an owner removing another person's MCP grant that also names other factories takes only this factory out of it, and the grant keeps the others. A revoked MCP grant's record (account, client id and name, factories, scope, created, revoked) is kept under `/data/auth/revoked/`, or table `auth_revoked_grants`. `/account/connections` lists the account's MCP grants beside its CLI and device sign-ins and revokes them by `POST` with CSRF and `Origin` checks |

A lease credential acts at `/v1` as its agent principal on its own item and
epoch only, and only while that lease is live: it is refused (401) at the
first request after the lease is fenced, released or expires, and lives on
while the lease is renewed. It may send only `lease.check`, `renew`, `bind`,
`push`, `pushed`, `push.diverged`, `present`, `lease.cannot`, `request.ask`,
`fault.record` and `observe`; everything else, and any other item or epoch, answers 403. The driver writes it to
`runtime/credentials/<item>-<epoch>` (mode 0600) and passes it to the
session as `SATELLE_TOKEN_FILE`; the session never holds the device grant
or a person's sign-in. Revoking the driver's device grant ends the lease
credentials minted from it.

Every code and token is stored (under `/data/auth/`, or in Postgres) only as
its SHA-256 digest and never logged. An access or refresh token names its
grant, whose record (`/data/auth/grants/`, or table `auth_signin_grants`)
holds the account, principal, kind, host label, created and last used. Access
tokens last 1h. Refresh tokens rotate on every use and lapse after 30 days
unused; presenting a rotated refresh token (a sign of theft) answers
`invalid_grant` and revokes every token of its grant. Revoking a grant
(logout, `satelle hub grants rm`) deletes it and its tokens, so the next
request with any of them gets 401. Access tokens issued before grants existed
are refused: sign in again once. An account bound to no principal still
receives a token, which `/v1` answers with 403 `not a member of this
factory`; the CLI stores nothing for it.

On a person's machine:

    satelle login "$URL" [--no-browser] [--ca FILE]   # opens the browser (or prints the URL); HTTPS unless loopback
    satelle login "$URL" --device [--as worker]       # the browser is elsewhere: approve the printed code at <base>/device
    satelle sync
    satelle whoami                                    # hub URL, principal, kind, roles
    satelle logout "$URL"                             # revokes the grant at the hub, deletes this machine's entry

`satelle login` reads the hub's metadata from the RFC 9728 well-known URI
(computed by inserting `/.well-known/oauth-protected-resource` between the
hub URL's origin and its resource path), runs PKCE `S256` with a loopback
listener on `127.0.0.1` (which refuses a callback whose `state` is missing or
differs, without a token request), and stores the credential in
`$XDG_CONFIG_HOME/satelle/hubs.toml` (mode `0600`; not 1.x's
`credentials.toml`), one `person` entry per (resource, principal) holding the
access and refresh tokens, printing
`Signed in to URL as PRINCIPAL`. In a control checkout not yet joined it also
joins: `.satelle/hub.local.toml` records the URL with `auth = "login"` and no
`token_file`, and no file under `.satelle/` holds the bearer. A checkout
already joined with a token file keeps its settings and token file untouched.
For a remote hub every command uses, in order, `SATELLE_TOKEN_FILE`, the
sign-in credential in `hubs.toml`, then `hub.local.toml`'s token file. On a
401 from any `/v1` call (long polls included) the CLI takes an exclusive lock
on the sibling `hubs.toml.lock`, re-reads its entry (using the pair if another
process already rotated it), otherwise redeems the refresh token once, writes
the rotated pair by rename and retries the call once; a refused refresh (30
days unused, revoked, or reused) names `satelle login URL`. `satelle logout`
deletes the entry first and then posts its refresh token to `/oauth/revoke`;
when the hub cannot be reached it says the server-side revocation was not
confirmed (revoke the grant with `satelle hub grants rm` from another
sign-in). After logout a sign-in checkout's commands fail naming
`satelle login URL`.

Its fourth step (story 04) claims an empty volume by sign-in; no seed token
is generated, staged, delivered or unset, and satelle-server never reads
`SATELLE_SEED_TOKEN`. A volume is empty when it holds nothing but
`lost+found`, transient `.incoming-seed-*` directories and `auth/` (the
sign-in store, which the owner's sign-in writes before the seed). On an empty
volume satelle-server refuses to start unless both `SATELLE_SERVER_OWNER_EMAIL` and
`SATELLE_SERVER_OWNER_PRINCIPAL` are set, and then:

- `/healthz` answers `200`, and every `/v1` route but seed and init answers
  `503` `awaiting owner`.
- The first sign-in (browser or `satelle login`) whose verified email equals
  `SATELLE_SERVER_OWNER_EMAIL` (compared case-insensitively) binds that account
  to `SATELLE_SERVER_OWNER_PRINCIPAL` as the **pending owner**. Another account,
  or the owner email unverified, binds nothing. `POST /oauth/token` names
  the pending owner's principal in `principal`, so `satelle login` stores the
  credential under (`<base>/v1`, that principal) although `/v1` still
  answers `503`; it does not join, and says the hub awaits its owner.
- Seed (`GET /v1/seed`, `POST /v1/seed/sha256:<digest>`) and init
  (`POST /v1/init`) answer `401` without a valid bearer and `403` to any
  account but the pending owner.
- `satelle hub seed "$URL"` (no `--token-file`) uploads the control
  checkout's ledger with the sign-in credential. The archive carries no
  `tokens/` directory, so no `hub token add` comes first. The hub accepts it
  only if the pending owner's principal is a person with role `owner` on the
  seeded ledger, and refuses an archive with a `tokens/` entry unless
  satelle-server was started with `--token-files`. The local writer is retired
  as in token-file mode, then `hub seed` joins the checkout
  (`.satelle/hub.local.toml` with `auth = "login"` and no token file, the
  initial replica pulled).
- `satelle hub init "$URL"`, in a control checkout with no local ledger, has
  the hub start a blank schema 3 ledger whose owner is the pending owner's
  principal, a person with roles `owner`, `operator` and `intake`, and joins
  the checkout the same way.
- Once seeded or initialised the volume is no longer empty: seed and init are
  unknown endpoints (`404`), seeding never reopens, and because an owner is
  bound the owner settings never bind anyone again (changing or emptying them
  binds no one). A pending owner bound before a restart stays bound.

## Image contract (consumed by infrastructure)

### Image and tags

- **Hub image (sign-in mode):** `satelle-hub`, built from
  `satelle-hub.Dockerfile` (`scratch`, plus the builder's CA roots for a blob
  bucket over HTTPS) by `scripts/build-satelle-hub.sh`, stamped like the server
  image, with `ENTRYPOINT ["/satelle-hub", "serve"]` and the same default
  command and user.
- **Token-file hub image** (`satelle hub serve`; local and self-hosted, not the
  hosted surface, see above): built from the root `Dockerfile` by whoever
  hosts it (`docker build .`); no workflow in this repository builds or
  publishes it. It is distinct from `satelle`, the CLI, and `satelle-server`,
  version 1. Label your build with the OCI `source` and `revision` of
  `orbelle/satelle-2` and tag it with the commit SHA and, if you like, the
  version.
- **Version:** `satelle-hub.version` in `.version` holds the line
  (`MAJOR.MINOR`). The sign-in-mode hub image (`satelle-hub.Dockerfile`, by
  `scripts/build-satelle-hub.sh`), the server image
  (`satelle-server.Dockerfile`, by `scripts/build-satelle-server.sh`),
  `make build` and published releases stamp `MAJOR.MINOR.N`, the release
  version of the commit they are built from (docs/RUN.md, Version
  numbering). Only the token-file hub image built from the root
  `Dockerfile` stamps `MAJOR.MINOR.0-dev` as `main.Version`.
- **Build:** static Linux binary (`CGO_ENABLED=0`) in a `scratch` image.
- **Server image (hosted, sign-in mode):** built from `satelle-server.Dockerfile`
  (also `scratch`, plus the builder's CA roots at
  `/etc/ssl/certs/ca-certificates.crt`, because satelle-server makes outbound
  HTTPS calls to the OpenID Connect provider: discovery, keys, code exchange)
  by the `Release` workflow at each release commit and pushed to
  `ghcr.io/orbelle/satelle-2-server:<commit>`; satelle-2-infra deploys it.
- **Site image (public pages, SPEC 17.4.2):** `satelle-site`, built from
  `satelle-site.Dockerfile` (`scratch`, no CA roots: it makes no outbound
  call) by `scripts/build-satelle-site.sh`, stamped with the release version
  `MAJOR.MINOR.N` and the commit like the server, by the `Release` workflow at
  each release commit and pushed to `ghcr.io/orbelle/satelle-2-site:<commit>`;
  satelle-2-infra deploys it. It has no tag of its own. It runs as `10001:10001`
  with `ENTRYPOINT ["/satelle-site", "serve"]` and
  `CMD ["--addr", "0.0.0.0:8080"]`, answers `GET /healthz` with `200` and a
  JSON body naming its name, version, commit and machine (`FLY_MACHINE_ID`),
  and takes one setting, `SATELLE_SITE_SERVER_URL` (the server's origin, checked
  like `SATELLE_SERVER_BASE_URL`; a missing or malformed value stops it). It has
  no volume, no secret and no cookie, so it binds every IPv4 address: what it
  serves is public. Its Fly app and DNS are infrastructure's (story web-01b).

### Process, user, and flags

- **User:** non-root UID/GID `10001:10001`.
- **Entrypoint:** `["/satelle", "hub", "serve"]` (token-file mode);
  `["/satelle-hub", "serve"]` (`satelle-hub`, sign-in mode) and
  `["/satelle-server", "serve"]` (`satelle-server`, sign-in mode, no volume).
- **Default command (proxy mode):**
  `["--behind-proxy", "--addr", "private:8080", "--data", "/data"]`;
  `satelle-server`'s is `["--behind-proxy", "--addr", "private:8080"]`, and its
  image holds an empty `/tmp` writable by every user
- **Proxy mode behaviour:**
  - `--addr private:8080` listens on **every** private (RFC1918) IPv4 address
    of the machine, one IPv4-only (`tcp4`) listener each, all serving the same
    handler and shut down together. A Fly machine carries several private IPv4
    addresses plus a 6PN IPv6 address; Fly's documentation says "Fly Proxy
    reaches services through a private IPv4 address on each VM"
    (https://fly.io/docs/networking/app-services/), so no wildcard or IPv6
    socket is needed. It refuses to start when the machine has no private IPv4
    address. Never bound: wildcard (`0.0.0.0`, `[::]`), public IPv4, any IPv6
    address (so the organisation's 6PN network cannot reach the plain-HTTP
    port), loopback excepted only when named explicitly. An explicit
    `--addr IP:PORT` must be a private or loopback IPv4 and yields one listener.
  - Expects a trusted upstream proxy on the private network that terminates
    HTTPS on port 443 (`force_https`) and overwrites `X-Forwarded-Proto` with
    `https`. Requests to endpoints other than `/healthz` without a single
    `X-Forwarded-Proto: https` header are rejected with HTTP `403`. The header
    is a transport sanity check, not authentication; restrict network access to
    the private listener to the proxy alone.
- **Signals and timeouts:** on `SIGINT` or `SIGTERM` it drains: it closes its
  listeners at once, so it accepts no new request, answers every long poll
  with the head it holds, lets the requests in flight finish and exits within
  `--drain` (default `25s`, inside a 30 second `kill_timeout`), cutting any
  request still open then. HTTP timeouts are `ReadHeaderTimeout: 5s`,
  `ReadTimeout: 5m`, `IdleTimeout: 1m`.
- **Deploys without an outage:** with two machines on one database, a client
  sees no failed request while one restarts. The client resends a read, a blob
  upload and a command that met a refused, reset or closed connection, a reply
  cut short, or a proxy's `502`, `503` or `504` for up to 5 seconds. Every
  command carries an `Idempotency-Key` header; the hub records the key with
  the events it commits and then keeps the reply it sent (`hub_commands` in
  Postgres, a file per key under `commands/` in a local hub's data directory,
  kept 24 hours), so a resent command commits nothing again and is answered
  with the same reply, naming the committed event (`committed`, with
  `replayed`). A resend that arrives while the machine that committed it is
  still keeping its reply waits up to 3 seconds after the commit for it; a
  reply never kept, because that machine stopped or its write failed, is
  rebuilt from the ledger (the item the committed event names) and says so in
  `warning`. A `token.add` reply is never kept, since a token's secret is
  shown once: resent, it is refused naming the committed event.
- **Direct-TLS alternative (self-hosted without a proxy):** override `CMD` to
  `--addr <host>:8443 --data /data --tls-cert <cert> --tls-key <key>`
  (`satelle-server`: `--addr <host>:8443 --tls-cert <cert> --tls-key <key>`).
  `--behind-proxy` and `--tls-cert`/`--tls-key` are mutually exclusive.

### Listening port

- **Internal port:** TCP `8080` (`EXPOSE 8080`) on each of the container's private IPv4
  addresses.
- **Public ingress:** HTTPS on TCP `443` terminated at the upstream proxy,
  forwarding HTTP to internal port `8080`. A shared IPv4 address (plus IPv6)
  is sufficient; no dedicated IPv4 is required in proxy mode.

### Health check

- **Path:** `GET /healthz`, unauthenticated, with no `Satelle-Hub` or
  `Satelle-Protocol` headers.
- **Checks:** `/healthz` checks the infrastructure the server runs on, not
  only that the process is alive. It answers `200 OK` only when the ledger in
  Postgres answers a query and the blob bucket answers a read, each within
  its timeout (2 s, run together); otherwise `503 Service Unavailable` naming
  each failing dependency. The bucket read is a `GET` of the empty blob's
  key: an object or `NoSuchKey` is an answer, while `NoSuchBucket`, a denial
  or any other error fails it. A caller that hangs up before the answer
  changes nothing and is not logged. A dependency the server does not use (a ledger or
  blobs on the volume) is reported as `"not used"` and does not fail it.
- **Body:** JSON naming the build and the dependencies, never a secret,
  address, bucket, URL or credential:

      {"status":"ok","name":"satelle-server","version":"2.2.107","commit":"<full SHA>","commands":5,"machine":"<FLY_MACHINE_ID>",
       "checks":{"postgres":{"status":"ok","store":"postgres","round_trip_seconds":0.0012},"blobs":{"status":"ok","store":"tigris","round_trip_seconds":0.021}}}

  `commands` is the hub command set the build serves, and `machine` is the
  machine's `FLY_MACHINE_ID` when set. A `503` sets `"status":"unavailable"`
  and `"failing":["postgres"]` (or `blobs`), with that check's status
  `timeout` or `unreachable`; the cause, with the error, is logged once when
  the failing set changes (`healthz: unavailable: ...`) and again when every
  dependency answers.
- **Pre-seed behaviour:** returns `200 OK` even when `/data` is empty and
  awaiting its one-time seed (token-file mode) or its owner (sign-in mode), so
  the first deploy becomes healthy before seeding.
- **Recommended probe:** `GET /healthz`, interval `15s`, timeout `3s`, grace
  period `10s`. A machine whose Postgres or bucket stops answering fails its
  check. Verify ledger continuity with an authenticated `satelle sync` and
  `satelle status --json`.
- **Release validation:** after satelle-2-infra deploys commit `C`, it can
  validate it with `go run ./cmd/validate-release -url
  https://v2.satelle.dev -commit C -machines <id>,<id>`, naming every machine
  it listed after the deploy, before it reports the server deployed and
  validated (the `Latest` workflow). It asks each machine's `/healthz` through the proxy
  (`Fly-Force-Instance-Id`, so it needs no Fly CLI or token) until every one
  answers `200` naming commit `C` from that machine, and otherwise fails the
  run after `-timeout` (default `5m`) naming each machine still short of it
  and why: the failing dependency, another commit, or no answer.

### Diagnostics

- **Path:** `GET /v1/diagnostics` with `Authorization: Bearer <token>` of a
  person or agent principal of the factory (a sign-in token, an agent's
  device token or, with `--token-files`, a hub token file). Without a bearer,
  or with one the server does not know, or with more than one
  `Authorization` header, it answers `401`; a known account not bound in the
  factory, or a lease credential, gets `403`.
- **MCP:** the `get_diagnostics` tool answers the same report to any MCP
  connection with scope `satelle.read`.
- **Report:** JSON with the build (`version`, `commit`, `commands`,
  `machine`), `uptime` (`machine_seconds` from `/proc/uptime`,
  `process_seconds`), `postgres` (status, `round_trip_seconds` of a query on
  the ledger, and `pool`: `max`, `total`, `acquired`, `idle`,
  `constructing`, `acquires`, `empty_waits`, `wait_seconds`), `blobs` (status
  and `round_trip_seconds` of a read), `requests` (`last_5m` and `last_60m`:
  per route, the `requests`, `per_second`, `mean_seconds`, `p95_seconds` and
  `max_seconds` of the measured `/v1` routes) and `ledger` (the head's
  `sequence` and `hash`, read within the same 2 s timeout and not read at
  all while Postgres fails its check, when it is `"unavailable"`). It names no secret, address or credential, so an
  agent diagnoses and monitors the server without the Fly CLI.

### Build information

- **Path:** `GET /v1/info`
- **Response:** unauthenticated HTTP `200 OK` with JSON
  `{"name":"satelle-server","version":"2.2.107","commit":"<full SHA>"}`, and
  at satelle-hub the same with `"name":"satelle-hub"`. A
  build without a version answers `"version":"dev"`, and `commit` is left out
  when the build does not know it.
- **Footer:** every server page's footer shows the same build, as
  `satelle-server 2.2.107 d542f57` (the commit's first seven characters).
- **Stamps:** `satelle-server.Dockerfile` runs `scripts/build-satelle-server.sh`,
  which stamps the version `go run ./cmd/dist -version` derives, the one the
  release workflow gives the commit: `MAJOR.MINOR.N`, N the landings of main
  since tag `vMAJOR.MINOR.0`, so a release commit's server and its `satelle`
  print the same version. The derivation reads the build context's Git
  history, so build from a clone that holds the line tag and main (with
  `origin/main` or `main`); without them the server is stamped
  `MAJOR.MINOR.0-dev`, and off main `MAJOR.MINOR.N-dev`. The commit comes
  from the `COMMIT` build argument (`docker build --build-arg COMMIT=<sha>`),
  else from the context's `HEAD`; `satelle-server version` prints both, as
  `satelle-server version 2.2.107 commit <full SHA>`. A `go build` inside the
  repository stamps `dev` and falls back to the commit Go records.

### Request timing and metrics

satelle-server measures its own requests, so a slow hub is diagnosed from its
numbers rather than inferred.

- **Request log:** when a `/v1` request ends, one line names its route (the
  method and the first two path segments, such as `POST /v1/command` or
  `GET /v1/items`; a long poll, `GET /v1/events` with a non-zero `wait`, is
  `GET /v1/events?wait`), its status, and its total time with the time spent
  loading state, committing and waiting on Postgres:

      INFO request route="POST /v1/command" status=200 total=1.449s load=11.081ms commit=920.956ms postgres=911.436ms held=0s

  `load` is reading and decoding the head's state and events from the ledger
  in Postgres (`commit` encoding and committing a transaction there; both are
  zero for a ledger on the volume). `postgres` is every query, batch and
  connection wait the request made on either pool (sign-in records and the
  ledger), so it overlaps `load` and `commit`. `held` is the time a long poll
  waited for a commit. The line is at `INFO` when the request's own time
  (`total` less `held`) exceeds 1 s, otherwise at `DEBUG`, which is written only
  with `SATELLE_SERVER_LOG_LEVEL=debug`.
- **Slow request warning:** when a request's own time exceeds 5 s, a second
  line names the route and its longest step: `load`, `commit`, `postgres`
  (Postgres outside load and commit, such as the advisory lock a write waits on)
  or `serve` (everything else: authentication, folding and encoding the
  reply):

      WARN slow request route="POST /v1/command" total=6.2s: the longest step was commit (5.9s)

  A long poll is not slow for waiting: its `held` time is left out of both
  thresholds.
- **Metrics:** `satelle-server serve --metrics-addr HOST:PORT` serves
  `GET /metrics` (Prometheus text format 0.0.4) on its own listener, never on
  the public handler. `--metrics-addr private:9091` listens on every private
  address of the machine (RFC1918 IPv4 and unique-local IPv6, so Fly's 6PN
  address too); `HOST:PORT` must be, or resolve only to, private or loopback
  addresses (`fly-local-6pn:9091`), and a wildcard or public address stops
  satelle-server. Unset, no metrics listener is opened. On Fly, add
  `--metrics-addr fly-local-6pn:9091` to the command and a `[metrics]` section
  with `port = 9091` and `path = "/metrics"`. It serves:

  | Metric | Type | Meaning |
  |---|---|---|
  | `satelle_request_duration_seconds{route}` | histogram | Total time of each `/v1` request, by route (at most 64 routes; more are counted as `other`) |
  | `satelle_ledger_load_duration_seconds` | histogram | Each read of the head state or events from the ledger in Postgres |
  | `satelle_ledger_commit_duration_seconds` | histogram | Each commit to the ledger in Postgres |
  | `satelle_ledger_state_bytes` | gauge | The folded state's size at the head, as last loaded or committed |
  | `satelle_go_heap_bytes` | gauge | Go heap objects, live and not yet swept |
  | `satelle_go_gc_pause_seconds` | histogram | The garbage collector's stop-the-world pauses |
  | `satelle_long_polls_open` | gauge | Long polls open now |

### Volume mount and persistence

- **Mount path:** `/data`, encrypted durable POSIX filesystem supporting
  `flock` and atomic rename, writable by UID/GID `10001:10001`.
- **What must persist across restarts and upgrades:**
  - `/data/authority/state.json` — schema 3 hash-chained ledger, folded state,
    principals, applied policy, and integrity seal (max 32 MiB at seed time).
  - `/data/authority/lock` — stable inode locked for every write transaction.
  - `/data/authority/tokens/<sha256>` — per-machine credential lookup files
    mapping bearer SHA-256 digests to principal names (never replicated).
  - `/data/authority/blobs/<sha256>` — content-addressed evidence, attachments,
    and uploaded policy trees (up to 16 MiB per blob). With
    `SATELLE_SERVER_BLOB_BUCKET` set they live in the bucket instead (see "Blobs
    in a bucket" below).
  - `/data/auth/` (sign-in mode) — accounts keyed on (namespace, subject),
    account-to-principal bindings, browser sessions, CLI authorization codes
    (`codes/`, 60 seconds, single use) and access tokens (`tokens/`), each
    secret stored only as its SHA-256. Never replicated and never in a seed.
    With `SATELLE_SERVER_DATABASE_URL` set these records live in Postgres
    instead (see "Sign-in records in Postgres" below) and `/data/auth/` is
    not written.
  - With `SATELLE_SERVER_DATABASE_URL` set, the factory's ledger lives in
    Postgres too unless the volume holds a ledger the database does not (see
    "The ledger in Postgres" below); its token files are then kept under
    `/data/hosted/`, and its blobs too unless `SATELLE_SERVER_BLOB_BUCKET` is
    set.
- **Compatibility:** pre-existing flat `/data/state.json` volumes are also
  opened directly without migration.
- **Pre-seed requirement:** a brand-new volume must be empty (only `lost+found`
  and transient `.incoming-seed-*` directories are ignored; in sign-in mode
  `auth/` is ignored too, since the pending owner's sign-in writes it before
  the seed).

### Environment variables and secrets

`satelle hub serve` reads only one environment variable:

| Name | Kind | Required | When it may be removed |
|---|---|---|---|
| `SATELLE_SEED_TOKEN` | Secret (64 lowercase hex chars, e.g. `openssl rand -hex 32`) | Only at first boot on an empty `/data` volume; without it, startup fails on an empty volume. | **Immediately after `satelle hub seed` succeeds** and the operator confirms the synced head. Once `/data/authority` (or `/data/state.json`) exists, the image ignores `SATELLE_SEED_TOKEN` and seeding cannot be reopened. |

In sign-in mode `satelle-server serve` reads these instead of `SATELLE_SEED_TOKEN`,
which it never reads. The retired `SATELLE_DEV_*` prefix is never read: if any
`SATELLE_DEV_*` variable is set, satelle-server refuses to start, naming each
one and the `SATELLE_SERVER_*` setting that replaces it.

| Name | Kind | Meaning |
|---|---|---|
| `SATELLE_SERVER_BASE_URL` | Setting | Public HTTPS origin; the issuer and resource (`<base>/v1`) derive from it |
| `SATELLE_SERVER_SITE_URL` | Setting (optional) | The public site's origin, linked from the signed-out page at `/`. Checked like `SATELLE_SERVER_BASE_URL` (HTTPS unless loopback, no path, query, fragment or userinfo); a malformed value stops satelle-server. Unset, no site link is shown |
| `SATELLE_SERVER_OIDC_ISSUER` | Setting | Upstream OpenID Connect issuer; endpoints and keys come from its discovery document |
| `SATELLE_SERVER_OIDC_CLIENT_ID` | Setting | satelle-server's own client at the provider, redirect URI `<base>/auth/callback` |
| `SATELLE_SERVER_OIDC_CLIENT_SECRET` | **Secret** | That client's secret |
| `SATELLE_SERVER_OIDC_NAMESPACE` | Setting | Name of the provider instance accounts are keyed under (`clerk` for the hosted deployment); never change it on a volume, since accounts and bindings are keyed under it |
| `SATELLE_SERVER_OWNER_EMAIL`, `SATELLE_SERVER_OWNER_PRINCIPAL` | Setting | The first sign-in with this verified email binds to this principal (owner claim; on an empty volume, the pending owner who seeds or inits it). Required on an empty volume and while no owner is bound; never read for binding once an owner is bound |
| `SATELLE_SERVER_SUPER_ADMINS` | Setting | Optional: the server's super admins, comma-separated, each `EMAIL` or `PRINCIPAL=EMAIL` (a bare email is the owner principal when it is the owner email, else the email's local part). At start each listed principal is made a person with role owner on the default factory, and on each other factory served when it is first loaded, recorded once per factory however many machines serve it (`principal.add` by `satelle` with `super_admin`, the one marker; nothing is added to the sealed principal record). On a factory other than the default, a principal of that name already there is raised only when this setting granted it before or it is bound there to the account the default factory binds to it; any other is another's, left as it is and logged. A verified sign-in with a listed email binds to its principal on the default and on each loaded factory that records its grant; a factory loaded later binds the admin as it loads, but only to the account the default binds to that principal when that account carries the admin's verified email (the sign-in's own check), and otherwise leaves it for the admin's next verified sign-in. A sign-in never loads a factory. `satelle hub members` lists them where granted. Set from the secret store, never written into code or stories |
| `SATELLE_SERVER_DEFAULT_FACTORY` | Setting (optional) | The hub ID of the factory the bare `/v1/` serves when the database holds several factory ledgers; unset, the oldest. A hub ID that is no factory of the database stops satelle-server, naming the setting. Every factory is served at `/f/<factory>/v1/` whatever it is |
| `SATELLE_SERVER_FACTORY` | Setting (optional; set it on a hosted deployment) | The factory's slug, which names it in `/f/<slug>`: 1 to 63 lower-case letters, digits and hyphens; any other value stops satelle-server, naming the setting. Unset, the slug is the applied policy's name (lower-cased, every other character replaced by `-`, at most 63), so renaming the policy moves every link; a hosted deployment therefore sets it, and the slug never moves when a policy is renamed |
| `SATELLE_SERVER_MCP_ORIGINS` | Setting (optional) | Origins besides `<base>` whose browser pages may call `/mcp`, separated by commas or spaces; each is checked like `SATELLE_SERVER_BASE_URL` and a malformed one stops satelle-server. Unset, only `<base>` and requests without an `Origin` (non-browser clients) are allowed |
| `SATELLE_SERVER_TOKEN_PUBLIC_KEYS` | Setting (optional) | The Ed25519 public keys every app verifies signed hub tokens with, `kid:key` (base64url) separated by commas; two during a key rotation. Web also publishes them at `/.well-known/jwks.json`. With neither this nor a signing key set, the server issues and accepts opaque tokens exactly as the release before signed tokens did, token files staying retired (logged at start as signed tokens off), so a deploy before the keys are set changes nothing (sto_3491dfaf). |
| `SATELLE_SERVER_TOKEN_SIGNING_KEY` | Secret (web only, optional) | The key web signs hub tokens with, `kid:seed` (the 32-byte Ed25519 seed, base64url); it must match a public key listed under the same id. An app with public keys and no signing key verifies tokens and issues none. Rotation: add the new public key to every app, switch web's signing key, remove the old public key ten minutes later. A token lives ten minutes; a host refreshes it at half life, with its own short deadline. |
| `SATELLE_SERVER_OPAQUE_TOKENS_UNTIL` | Setting (optional) | A date (`2006-01-02`, to its end, UTC) or RFC 3339 time after which an opaque access token is refused on `/v1` with a message naming `satelle update`. Unset, opaque tokens are accepted with no cut-off; either way each is counted in `satelle_opaque_tokens_total`, and the setting or its absence is logged at start. While opaque tokens are accepted, a host of the previous release keeps working: its device login gets the 30-day credential as before, and its driver's lease exchange gets the seven-day opaque lease credential, which it never re-mints. Set the date past the last host's update, and before a second factory is onboarded. |
| `SATELLE_SERVER_DATABASE_URL` | **Secret** (required by satelle-server; optional for satelle-hub) | A Postgres connection URL (`postgres://USER:PASSWORD@HOST:PORT/DB`). When set, the sign-in records live in that database instead of `/data/auth/`, and the factory's ledger too (see "The ledger in Postgres"). Unset, satelle-server does not start and names the setting; satelle-hub uses `/data/auth/` and the volume's ledger. Its password never appears in a log line or error |
| `SATELLE_SERVER_LOG_LEVEL` | Setting (optional) | `info` (the default) or `debug`; any other value stops satelle-server. At `debug` every `/v1` request is logged (see "Request timing and metrics") |
| `SATELLE_SERVER_BLOB_BUCKET` | Setting (required by satelle-server; optional for satelle-hub) | An S3-compatible bucket (Tigris) for blob bodies (see "Blobs in a bucket"). Needs `SATELLE_SERVER_DATABASE_URL`, where blobs are indexed; set without it, satelle-server does not start. Unset, satelle-server does not start and names the setting; satelle-hub keeps blobs on its volume |
| `SATELLE_SERVER_BLOB_ENDPOINT` | Setting (optional) | The bucket's S3 endpoint; default `https://fly.storage.tigris.dev`. Requests use path-style addressing |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` | **Secret** (with a bucket) | The bucket's access key pair, read by the standard AWS credential chain; `AWS_REGION` is optional and defaults to `auto` |

Registering the client at the provider and placing the secrets are
infrastructure's (Level 0). No signing key exists: satelle-server's tokens are
opaque and looked up by digest.

#### Sign-in records in Postgres

SPEC 17.3 keeps accounts, bindings, grants and invitations in one
Postgres database, so that more than one machine can serve sign-in. With
`SATELLE_SERVER_DATABASE_URL` set, satelle-server keeps there: accounts (keyed on
namespace and subject), account-to-principal bindings (the owner and the
pending owner included), grants (browser sessions, access tokens and device
grants, each only as the SHA-256 of its secret), CLI authorization codes,
pending device requests with the wrong-code counts of `/device`, and
invitations (the table exists; nothing issues invitations yet). The ledger
moves there too (next section).

No satelle-server keeps in memory anything another machine needs: upstream
sign-in flows and pending MCP consents are kept in `auth_notes` until used
or expired, the registration limit of `/oauth/register` and the once a
minute of Verify now count in `auth_attempts`, and the ledger page's last
chain check is a note too. A sign-in started on one machine finishes on
any, and any number of machines serve one database. What a machine holds
in memory is a cache it rebuilds from the database (the ledger's chain,
probed against the head row on every read) or the wake-ups of its own long
polls; `server/memory_test.go` lists each. Without a database these are
held in memory beside the `/data/auth/` files, on the one machine.

- **Start.** satelle-server connects and applies the versioned schema
  migrations it lacks (recorded in `auth_migrations`) in one transaction
  under a Postgres advisory lock, so machines starting together apply each
  migration once. A database whose schema is newer than the binary is
  refused. If the database cannot be reached or migrated, satelle-server does
  not start: the error names `SATELLE_SERVER_DATABASE_URL` (never its
  password), and it never falls back to the files.
- **The database user** needs to create tables in its schema (on the Fly
  Managed Postgres cluster, the `schema_admin` role of `satelle_server`).
- **Moving an existing volume** (`--import-auth-files`). When
  `/data/auth/` holds records and the database has none, start once with
  `satelle-server serve ... --import-auth-files`: every record (accounts,
  bindings, tokens, sessions, codes, grants, refresh tokens, invitations, MCP
  clients and revoked MCP grant records) is copied in one transaction, the counts
  are logged, and the import is recorded in `auth_imports`. The files are left
  in place and are never read again; later starts, with or without the flag,
  do not import again. Without the flag, satelle-server refuses to start while
  `/data/auth/` holds records that were never imported, and says to pass the
  flag or remove the files. An import goes only into an empty database.
  Pending device requests are not files and are not imported (a device
  waiting at the switch asks again).

#### The ledger in Postgres

SPEC 22.4 keeps each factory's ledger in the same database (package
`server/ledgerpg`), so the server no longer depends on one machine and one
volume for the record of the factory:

- **Tables.** `hub_factories` (one row per factory, keyed on its hub ID,
  with its name, schema, an `archived` flag and the last sequence and hash
  verified on load), `hub_events` (one row per event, primary key
  `(factory, seq)`, `UNIQUE (factory, prev_hash)` and `UNIQUE (factory,
  hash)`, with the canonical event bytes), `hub_heads` (one row per factory:
  the head sequence and hash, and the sealed state's header at that head:
  the state without its items and manifest), `hub_items` (one row per item
  of the state at the head: its stored JSON and its manifest entry, the item
  and stub digests; a commit writes the items it changed, not the state,
  since ledger schema version 5) and `hub_blobs` (the blob index:
  one row of factory, SHA-256 and size per blob a factory uploaded; see
  "Blobs in a bucket"). The migrations are recorded in
  `ledger_migrations` and applied under the same advisory lock as the
  sign-in schema.
- **Which ledger is served.** With the database holding one factory, that
  factory is served from Postgres (a volume ledger beside it is not read).
  With the database holding none and the volume holding a ledger, the volume's
  ledger stays in use, unchanged, until it is imported (a later release);
  the start says so in the log. With both empty, the pending owner's
  `POST /v1/init` creates the factory in Postgres; `satelle hub seed` is
  refused (409), since a seed is imported into the database, not unpacked on
  the volume.
- **Several factories in one database** (sto_5a4b199a). A database holding
  more than one factory ledger is served whole: the default factory (the
  oldest, or the hub ID `SATELLE_SERVER_DEFAULT_FACTORY` names) keeps the
  bare `/v1/` and the deployment's resource `<base>/v1`, so a
  single-factory deployment and its hosts change nothing; every factory,
  the default included, is also served at `/f/<factory>/v1/`, where
  `<factory>` is its hub ID or the slug of its name. A host of another
  factory uses the hub URL `<base>/f/<factory>` (the same URL as its
  pages), and signs in to that resource, `<base>/f/<factory>/v1`, whose
  metadata is at `/.well-known/oauth-protected-resource/f/<factory>/v1`.
  Only the default factory is loaded at start; each other factory's store,
  cached ledger, ledger view and story index are built on the first
  request that names it, and the live heap that load took is published as
  `satelle_factory_heap_bytes{factory="<hub ID>"}` (a chain of 28,293
  events took 53 MB, about 1.9 KB an event). Each factory has its own
  advisory locks, head and cache: a command for one never waits on another.
  Authentication is zero trust, and the token is the authentication: every
  sign-in grant, device grant, lease credential, binding, device request
  and invitation is one factory's, recorded with the hub ID of the factory
  it was issued for (the sign-in resource the CLI named, or the factory the
  device asked for). A token authenticates on that factory only and is
  refused (401) on every other, on every route, whatever its principal's
  name: nothing crosses factories by name, and the same principal name in
  two factories is two bindings, two people, with separate grants. A
  device request is decided only by a person bound in the factory it asks
  for, and a lease credential is minted only from that factory's device
  grant. Whether the approver may approve (role owner in that factory, for
  an agent principal) is checked once, at approval: a device grant approved
  by an owner later removed keeps working until it expires (30 days) or is
  revoked (`satelle hub grants rm`), as a single factory has always behaved.
  Removing an owner should therefore revoke the device grants they approved;
  signed tokens will check the approver again at each refresh. A browser session proves the account alone: a factory's pages
  serve it only where the account is bound, as the principal it is bound
  to there, and an MCP grant acts in each factory it names as the
  account's principal there. `/v1/grants` and `/v1/members` list and
  revoke a factory's own only, and `satelle hub members rm` removes the
  binding from that factory alone. Records written before factories were
  named (every existing token, grant and binding) are given to the default
  factory at start, so they act there and nowhere else. That factory is
  pinned in the database (`auth_legacy_factory`, created at the next start
  of a database that lacks it) at the first such start:
  a record naming no factory, including one an older server writes during
  a rolling deploy, stays the pinned factory's even after
  `SATELLE_SERVER_DEFAULT_FACTORY` names another default. The owner settings
  bind the default factory's owner only; another factory's first owner is
  bound by the operator, after which its owner invites its members. The
  super admins (`SATELLE_SERVER_SUPER_ADMINS`) hold role owner on the default
  factory from the server's start and on every other factory, from its
  first load, where their principal is theirs (new to its ledger, granted
  by the setting before, or bound there to their account), so they are a
  new factory's first owner with no operator step.
  With several factories, `/f`, the sign-in's list of a person's
  factories and device approval read each factory's principals from its
  head row (Postgres extracts the authority from the sealed state, read
  again only once the head moves) and load no factory's chain; a factory is
  loaded only by a request to its own `/f/<factory>` pages or hub.
  The ledger's connection pool, shared by every factory, is pgx's default
  for one factory and, for several, two connections a factory and two more,
  at most 24 (or pgx's default, if larger), sized at start; a factory added
  while the server runs is served without a restart, but the pool is
  resized only at the next start. A non-default factory's intake failures
  are logged against it.
- **Entry origin.** The host and session an entry records come from the
  verified token, found in the same lookup that authenticates the command.
  A command that leaves them out records the token's. The host is the one
  the grant was issued to (a device grant's host, its lease credentials', a
  sign-in's host label); a lease credential's session is the one bound to
  its lease. A command naming another host or session is a mismatch.
  Hosts fill their origin from `os.Hostname()` or the `host` of
  `hub.local.toml`, and a grant holds the label given at sign-in, so for
  one release a mismatch is recorded as sent, counted in
  `satelle_origin_mismatch_total{factory,field,outcome}` and logged
  (`origin recorded: factory … principal … grant …: the token names host
  "…", the command "…"`, at most once a minute for each principal, field
  and outcome, saying how many it held back), never refused. Once
  `SATELLE_SERVER_ENFORCE_ORIGIN=1` is set, the command is refused (403) and
  the message names the repair: sign in again from that host so its token
  is issued for the name it sends, or for a session, act from the session
  that bound the lease. A sign-in issued without a host label names no
  host, and its person is never refused for one. While observing, a host
  its command names is recorded, counted as `unvouched`; once enforced it
  is not recorded (`cleared`). A command authenticated by a token naming no
  host and naming none itself records no host, never the hub machine's
  name. The driver's host and the host `hub retire` names are checked only
  against a token that names a host.
  Exit test for turning enforcement on: over one working day, on every
  machine, `satelle_origin_mismatch_total` must not rise for outcome
  `recorded` or `unvouched` on any factory. Rerun `satelle login` (or
  `satelle login --device`) on each host the log names until it doesn't.
  Only then set `SATELLE_SERVER_ENFORCE_ORIGIN=1`. After that, a rise in
  `refused` is a host to sign in again and `cleared` a person signed in
  without a host label, neither refused. Today
  only a lease credential carries a session: other tokens name none, so
  the session their commands send is not yet verified (the session keys of
  the split design, section 7, close that). A token file names no host,
  and its commands' hosts stay as sent.
- **Commands.** Each command is a compare-and-append on the factory's head:
  satelle-server runs the kernel's transaction on the full state (every event
  included) and, in one Postgres transaction, inserts the new events after
  the head it loaded and moves the head row only where it still holds that
  head. A per-factory advisory lock is held from load to commit, so writers
  on every machine wait for each other; a commit that still finds the head
  moved writes nothing and the command runs again on the new head (at most
  three times, then it fails saying the factory kept moving).
- **Memory.** Each machine keeps the factory's full state in memory. On first
  load it reads the head row and every event, verifies the chain from the
  last verified sequence to the head, and checks the state's seal and its
  binding to the head; before each command it reads the head row and only
  the events after its cached head.
- **Append-only.** Triggers refuse `UPDATE`, `DELETE` and `TRUNCATE` on
  `hub_events`, an event that does not continue its chain, and any change
  of `hub_heads` other than a move to a higher sequence whose event exists.
  A chain or a state altered by other means (with the triggers disabled)
  fails verification when a machine loads the factory: satelle-server still
  starts, logs the failure, and the factory refuses every read and write,
  saying to run `satelle doctor --fix` against it.
- **Whole-state audit.** A commit checks and writes the items its
  transaction touched; one commit in `SATELLE_SERVER_LEDGER_AUDIT_EVERY`
  (default 20; `0` never, `1` every commit) also re-encodes every item
  against its manifest entry. A commit that fails it (an item written without
  an event naming it or a mark, a kernel bug) is refused and logged with the
  item, the next command reloads the state from the database, and
  `satelle_ledger_audit_mismatches_total{factory="…",kind="commit"}` counts
  it: alert on any value above zero. A refused command's held state is
  digested again every time; a command that changed nothing (a no-op) only
  on the same one-in-N sample, on a counter of its own, and a mismatch there
  refuses the command, reloads the state and counts as `kind="noop"`. Tests set the audit to
  every commit through the same setting.
- **Long polls across machines.** After each commit the append is announced
  with `pg_notify` on channel `satelle_ledger` (payload: factory, first and
  last sequence, a wake-up, never data). Each machine holds one listening
  connection and wakes the `GET /v1/events?after=N&wait=…` polls waiting on
  that factory, which then read `hub_events`. When the listening connection
  drops, every waiting poll is woken and reads what it missed, and again once
  it listens anew.

#### Blobs in a bucket

SPEC 22.4 decision 5 keeps blob bodies (evidence, prompts, attachments,
uploaded policy trees) in an S3-compatible bucket by content address, never
in Postgres and never on the volume. `SATELLE_SERVER_BLOB_BUCKET` selects it when
the factory's ledger is in Postgres; a volume ledger that is not yet imported
keeps its blobs on the volume, and the start says so in the log.

- **Keys.** `sha256/<sha[:2]>/<sha>`, so identical bytes are one object,
  shared by every factory that uploaded them.
- **Upload.** `PUT /v1/blobs/sha256:<sha>` reads at most 16 MiB (413 above
  it) and hashes the body as it spools to a server-side file under
  `/data/hosted/spool/`, removed once the request ends. Only when its SHA-256
  is the named digest is it written to its key with a conditional put
  (`If-None-Match: *`; an object already there holds the same bytes, since
  only verified bytes reach a key), and only then is (factory, SHA-256, size)
  recorded in `hub_blobs`. A mismatch, an empty body or a short one is
  refused with 400, and nothing reaches the key or the index. A factory
  records a digest only by uploading the whole body itself.
- **Reads.** `GET /v1/blobs/sha256:<sha>` streams the object through
  satelle-server only when the requesting factory recorded it; any other digest
  answers 404. No response carries a bucket URL or a presigned link.
- **Commands.** A command naming a blob its factory has not recorded (a
  policy tree, a digest given as evidence, a train step's evidence or
  outputs) is refused with 409, naming the blob: blobs go first.
- **Unreachable.** When the bucket or the index cannot be reached, the
  upload, the read and a command whose blob check needs them answer 503
  (`blob store unavailable`), which clients treat as the hub unreachable,
  never as a blob that is absent.
- **Without a bucket.** Blobs stay under `/data/authority/blobs/` (or
  `/data/hosted/blobs/` with the ledger in Postgres) as before, and
  `satelle serve`'s local hub is unchanged.

In token-file mode no other environment variables or secrets are read by the hub image:

- No TLS certificate/key secrets in proxy mode (TLS terminates upstream).
- No forge tokens or model API keys. The only database credential is
  satelle-server's optional `SATELLE_SERVER_DATABASE_URL` (sign-in mode).
- Principal bearer tokens are **not** environment variables; they live on
  `/data/authority/tokens/` and on each client machine.

#### The GitHub App (designed, SPEC 24; not built)

A hosted factory's GitHub integration (SPEC 24) uses
one App, satelle-2, registered by the owner. None of these is read by the
server until the App install story lands; without them the
integrations page says the App is not configured and `POST /github/webhook`
answers 503.

| Name | Kind | Meaning |
|---|---|---|
| `SATELLE_SERVER_GITHUB_APP_ID` | Setting | The App's id |
| `SATELLE_SERVER_GITHUB_APP_SLUG` | Setting | The App's slug, used only for the install URL |
| `SATELLE_SERVER_GITHUB_APP_CLIENT_ID` | Setting | The App's OAuth client id, for the installer check |
| `SATELLE_SERVER_GITHUB_APP_PRIVATE_KEY` | **Secret** | The App's private key (PEM); signs a JWT per call; never stored, logged or returned |
| `SATELLE_SERVER_GITHUB_APP_CLIENT_SECRET` | **Secret** | Exchanges the install flow's code for a user token used once and dropped |
| `SATELLE_SERVER_GITHUB_WEBHOOK_SECRET` | **Secret** | HMAC key of every delivery; a second value may be set during a rotation |
| `SATELLE_SERVER_GITHUB_EVENT_RETENTION` | Setting (Go duration, default `720h`) | How long a processed delivery's raw body is kept |

The secrets are generated straight into Infisical, owned by satelle-2-infra,
and staged to the server's app like the other secrets; they are never in the
database, the ledger or this repository. The App's settings at GitHub
(permissions Issues read and write, Checks read and write, Metadata read;
events issues and repository; webhook `<base>/github/webhook`; callback
`<base>/integrations/github/installed` with user authorization during
installation) are the owner's to set, and move with the base at the apex
move (SPEC 23, C17). The names take the `SATELLE_SERVER_` prefix with the
other settings (infra-06).

#### Forge landing credentials (designed, SPEC 25; not built): not the server's

A member whose landing is `forge-pr` (SPEC 25) lands by completing its
story's pull request on GitHub or Azure DevOps. The credentials that does it
belong to `satelle serve` on the host the story is bound to, never to this
image: satelle-server and the hub read none of them, no `SATELLE_SERVER_*`
setting names one, and they are never staged to the server's Fly app. The
GitHub App above (satelle-2) gains no pull request permission for it.

| Identity | GitHub | Azure DevOps | Which principal may use it |
|---|---|---|---|
| Land identity | A GitHub App the factory's owner registers on the member's organisation (not satelle-2): Pull requests and Contents read and write, Checks, Commit statuses, Administration and Metadata read; on no bypass list. Its **private key** is the secret | A Microsoft Entra service principal: Contribute and Contribute to pull requests on the member repositories, never a bypass permission or Force push. Its **certificate's private key** is the secret | The driver principal, in satelle serve on the bound host: open, read and complete the story's pull request |
| Review identity, one per reviewer | A machine user with write access and a fine-grained **token** (Pull requests read and write, Metadata read) | A Microsoft Entra service principal (Contribute to pull requests) and its **certificate's private key** | The driver principal, only to cast a verdict the reviewer it belongs to has recorded |

Where they are kept: each secret in a file of mode 0600 under serve's OS user
in `$XDG_CONFIG_HOME/satelle/forge/`, beside `hubs.toml`, named (never
valued) by the host's `.satelle/serve.local.toml` under
`[forge.identities.NAME]` with its provider and use (`land` or `review`).
Tokens are minted from them per call or held in memory for their lifetime
and never written. No value appears in the ledger, a blob, Git, a log line,
an agent session's environment or a check gate's environment. Issuing,
rotating and placing them is a person's act (SPEC 21, What needs a person).

### Resource needs

- **Compute:** 1 shared vCPU, `256 MB` RAM minimum (`512 MB` if hosting large
  ledgers or frequent blob/seed transfers; seed archives cap at `1 GiB`,
  the sealed `state.json` in them at `32 MiB`, blobs at `16 MiB`; the import
  holds the seeded chain in memory while it verifies it).
- **Storage:** `1 GB` encrypted volume at `/data` to start, resized as ledger
  history and blobs grow.
- **Availability:** keep the single machine always running (disable auto-stop)
  so CLI reads (2s refresh budget) and `satelle tui` long-polls (up to 30s) do
  not stall on cold starts.

### Load requirement and the load test

The hub carries the factory's declared hosts times their `max_parallel`
sessions within its machine's CPU baseline (SPEC, Hosting). A shared-cpu-1x
machine's baseline is 1/16 of its CPU; above it the machine spends its quota
balance and is then throttled.

`go run ./cmd/perf load` drives a hub at that load: each synthetic host
long-polls `GET /v1/events` (fold `changes`, the replica's 25 s wait) and runs
a sync pass (`wait=0`, fold `changes`) every 15 s, the first holds the driver
lease, and each session claims a story, records its worktree, renews its lease
every 100 s, sends a batch of 8 hook observations every 30 s, pushes 4 times
over 4 minutes, presents, reads the item and records the gate result through
the driver lease, then takes the next story. At 2 hosts with 3 sessions each
this mix writes about 1,330 ledger events per hour, the 1,240 to 1,380 events
per hour recorded in production on 2026-12-20. The stories are raised and
confirmed before the measured run: neither its routes nor the window of Fly's
metrics include them. It reports the ledger events per hour, p50 and p95 per
route and the errors, and exits 1 naming each failure:

- `cpu:` the app's mean CPU utilisation over the run exceeded `-baseline`;
- `5xx:` a route answered with a server error;
- `failed requests:` any other request failed;
- `p95:` a command's p95 exceeded `-command-p95` (2 s).

```sh
go run ./cmd/perf load -hub https://HUB -token-file TOKEN \
  -hosts 2 -sessions 3 -duration 10m \
  -member MEMBER -workflow WORKFLOW \
  -fly-app APP -fly-org ORG -fly-token-file FLY_READ_TOKEN
go run ./cmd/perf load -scratch -hosts 2 -sessions 3 -duration 10m
```

Run it against a scratch hub, never the factory's: it takes the driver lease
and raises stories. The token's principal needs roles `driver`, `intake`,
`orchestrator` and the start station's role, and the workflow's start station
needs a worktree. With `-fly-app` it reads `fly_instance_cpu` (utilisation and
steal, divided by the vCPUs it counts by `cpu_id`) and
`fly_instance_cpu_balance` from Fly's Prometheus API for the measured run,
after `-fly-settle` (30 s). `-scratch` serves a hub in the same process from
the code it was built from, which measures latency and events per hour but no
machine's CPU.

#### Baseline

The baseline at main `be2c923a` (2026-12-21): `perf load -scratch -hosts 2
-sessions 3 -duration 10m` at the production mix, on the hub in process on a
Linux workstation, passed with 207 ledger events in 10 minutes (1,242 events
per hour, the first 4 minutes holding no presentation), 12 of 18 stories
presented, no errors and no 5xx. Command p95: claim 125 ms, worktree 115 ms,
push 200 ms, push.confirm 215 ms, present 97 ms, gate.results 107 ms,
observe.batch 84 ms, renew 18 ms, release 114 ms, driver.renew 37 ms. A
scratch hub measures no machine's CPU, so this baseline holds no Fly CPU,
steal or quota balance; a run against a scratch hub on Fly with `-fly-app`
adds them.

### Single-machine, single-writer rule

- Run **exactly one machine and one volume per factory** (no high availability,
  never scale out). A ledger in Postgres no longer needs this rule (commits
  compare and append on the head, and appends reach every machine), and blobs
  leave the volume with `SATELLE_SERVER_BLOB_BUCKET`, but token files stay on the
  volume, so keep one machine until they move too.
- Use an **immediate** replace strategy (stop the running instance before
  starting the replacement on the same volume), never a rolling or blue-green
  deploy that runs two writers concurrently.
- Never revive a retired pre-seed local writer or start a second hub against a
  volume copy while the live hub is running.

### Upgrade and rollback by image tag

- **Upgrade:** replace the single machine in place with the target immutable
  image (for the hosted server, the image by digest that
  satelle-2-infra pins; for a self-built hub, your own `:<sha>` tag)
  using an immediate replace strategy. Confirm `GET /healthz` returns `200`,
  then verify continuity from a joined checkout with `satelle sync` and
  `satelle status --json`.
- **Rollback:** redeploy the previous known-good pinned image in place
  (immediate replace). Within the same ledger schema and protocol version
  (`Satelle-Protocol: 1`), rolling back the binary preserves all committed
  events on `/data` without data loss. **Do not** roll back the `/data` volume
  for a binary-only rollback; restoring an older volume snapshot diverges and
  quarantines every replica.

#### Release with ledger schema version 5 (item rows, sto_01d454b7)

This release changes the ledger schema in a way an image rollback alone
cannot undo:

- **Back up first.** Take a Postgres backup (a snapshot or `pg_dump` of the
  database) immediately before the deploy.
- **Deploy with no overlap.** Stop the old machine before the new one starts
  (immediate replace; never blue-green, rolling or canary). At its first start
  the new build moves every factory's state from `hub_heads.state` into
  `hub_heads.header` and `hub_items`, and the state column is then empty: an
  old process still running finds no state at its next load and refuses the
  factory until it is replaced. No data is damaged either way.
- **Rollback.** An older image refuses to start on schema version 5. To roll
  back: stop every server on the database, run the new image's
  `satelle-server ledger-rejoin` with `SATELLE_SERVER_DATABASE_URL` set (it
  joins each head's header and item rows back into `hub_heads.state` after
  verifying them against the head's seal, restores the version 4 trigger,
  drops `hub_items` and `hub_heads.header` and removes migration row 5, in
  one transaction), then deploy the previous image. A later start of this
  release moves the states into rows again. If `ledger-rejoin` refuses a
  factory as altered, restore the backup instead.

---

## Operator runbook

Steps below mark whether **Infrastructure** (`satelle-2-infra`) or the
**Operator** (factory owner) executes each action.

### 1. Provision and first deploy *(Infrastructure)*

**Sign-in mode:** in place of step 2 below, register a confidential OIDC client
for satelle-server at a provider meeting SPEC 17.3's provider requirements (redirect URI `<base>/auth/callback`, scopes
`openid email profile`), set the settings and the client secret from the table
above, and set `SATELLE_SERVER_OWNER_EMAIL` and `SATELLE_SERVER_OWNER_PRINCIPAL`.
No seed token is generated.

**Clerk (the hosted deployment).** The owner, in the Clerk Dashboard
(https://dashboard.clerk.com):

1. Selects the application's **Production** instance, creating it if needed
   (it needs a domain the owner controls and the DNS records the **Domains**
   page lists). Its issuer is the Frontend API URL, `https://clerk.<domain>`.
   A **Development** instance (issuer `https://<slug>.clerk.accounts.dev`) is
   for trials only: a relaxed security posture, 100 users by default, and its
   own user ids, so it needs its own namespace and volume.
2. Requires an email address, verified, for every user, so that ID tokens carry
   `email` and `email_verified: true` (the owner binding needs both).
3. Opens **OAuth applications**, selects **Add application**, then **Create
   OAuth application**: name `satelle-server`, scopes `openid`, `email` and
   `profile`. Copies the **Client Secret** from the dialog; Clerk shows it once.
4. On the application's page: copies the **Client ID**; adds the redirect URI
   `https://<host>/auth/callback` exactly; leaves **Public** off (a
   confidential client); makes sure **Require PKCE** is on (Clerk turns it on by
   default for newly created instances; check it on an older one). The consent
   screen may stay on.
5. Opens `<issuer>/.well-known/openid-configuration` and copies its `issuer`
   value exactly (Clerk's has no trailing slash).

The owner hands infrastructure `SATELLE_SERVER_OIDC_ISSUER` (that issuer),
`SATELLE_SERVER_OIDC_CLIENT_ID`, `SATELLE_SERVER_OIDC_CLIENT_SECRET` (privately, as
the secret), `SATELLE_SERVER_OIDC_NAMESPACE=clerk` and the redirect URI used.
Clerk's ID tokens carry no `auth_time` and its discovery document lists none
in `claims_supported`, so satelle-server rests freshness on `prompt=login` and the
ID token's `iat` and logs that once at discovery; it requires the callback's `iss`, which
Clerk advertises (RFC 9207).

Infrastructure provisions the host from the image contract above:

1. Create the single-machine app, public HTTPS endpoint (shared IPv4 + IPv6
   terminating TLS at the proxy and forwarding to private port `8080`), and an
   encrypted `/data` volume writable by UID/GID `10001:10001`.
2. Generate a one-time 64-hex `SATELLE_SEED_TOKEN` (`openssl rand -hex 32`),
   stage it as a secret on the app, and deliver it privately to the operator.
3. Run the first deploy with the hub image, immediate replace strategy, no HA
   (count `1`), and no auto-stop.
4. Confirm `curl -fsS "$URL/healthz"` returns HTTP `200` naming the deployed
   commit and hand the public HTTPS URL to the operator.

**Existing hosted volume:** infrastructure backs up the volume first, skips
volume creation and `SATELLE_SEED_TOKEN`, and deploys against the existing app
and volume (both legacy flat `/data` and `/data/authority` layouts work). For a
changed public URL, operators sync pending observations, compare heads, and
join fresh clones with their existing tokens — do not edit pinned URLs.

### 2. Seed the local ledger once *(Operator, then Infrastructure)*

**Sign-in mode:** the owner signs in and seeds with that credential; nothing
is issued, carried or unset afterwards. `satelle-server` refuses to start on an
empty volume unless `SATELLE_SERVER_OWNER_EMAIL` and
`SATELLE_SERVER_OWNER_PRINCIPAL` are set, and until the seed only the pending
owner reaches the seed and init endpoints (every other `/v1` route answers
503 `awaiting owner`):

    satelle login "$URL" [--ca FILE]     # stores the credential; the hub awaits its owner, so it does not join
    satelle hub seed "$URL" [--ca FILE]  # no token files in the archive; retires the local writer and joins with the sign-in
    satelle sync
    satelle status --json

Run them in the control checkout whose local ledger's owner (the principal
mapped to your OS user, a person with role `owner`) is
`SATELLE_SERVER_OWNER_PRINCIPAL`; `hub seed` checks this before it retires the
local writer. If the upload fails after retirement, retry `satelle hub seed`
at the **same URL**, as in token-file mode.

For a new factory with no local ledger (a fresh clone of the control
repository, without `.satelle/runtime/`), `satelle hub init "$URL"` replaces
`hub seed` and joins the same way.

#### Migration runbook: a factory's local ledger to the hosted hub

Moving a running factory's ledger (for example satelle-2-factory's) to the
hosted hub happens once, completely, with nothing in flight lost (SPEC 22.1,
migration). Run every step in the control checkout, as the owner whose OS user
init recorded.

1. **Check.** `satelle hub seed "$URL" --check` reports each precondition as
   `met`, `NOT MET` or `advisory`, with its repair, and changes nothing locally
   or at the hub. It exits 0 only when every precondition is met:
   - the hub's protocol version, the commands it serves (the driver commands
     and driver lease) and its features (device login, lease credentials);
   - whether it keeps the ledger in Postgres and blobs in Tigris (SPEC 22.4) or
     on its volume;
   - whether it awaits its owner, holds a blank ledger (then seed with
     `--replace-blank`), holds unseeded work (never seeded, only people's
     events: seed with `--replace-unseeded`, and the check lists the stories it
     archives) or holds work (never merged: use another hub);
   - serve stopped and drained, no live lease, no candidate between merge and
     land, no queued gate run, an empty outbox;
   - chain and store integrity (as `satelle doctor` checks);
   - the owner principal (a person with role `owner`, and the hub's owner), a
     principal with role `driver`, and a principal for every agent
     `agents.toml` declares at the applied revision, with roles;
   - the applied policy revision on the control repository's `origin`;
   - the ledger and blobs against the 1 GiB seed limit;
   - `.satelle/runtime.local.bak` Git-ignored (add `/runtime.local.bak/` to
     `.satelle/.gitignore`; `satelle init` writes it);
   - advisory: host paths (`/home/...`) in members' commands, to replace with
     `{scripts}` before a second machine drives.
2. **Drain.** `satelle serve --drain`, wait for serve to exit, and stop its
   service so nothing restarts it. Run the check again until it passes.
3. **Login.** `satelle login "$URL"` stores the owner's sign-in (a hub that
   awaits its owner binds it; it does not join yet).
4. **Seed.** `satelle hub seed "$URL"`, or `satelle hub seed "$URL"
   --replace-blank` for a hub claimed blank with `satelle hub init`. The seed
   copies `.satelle/runtime/` to `.satelle/runtime.local.bak` and prints the
   copy's head, retires the local writer, uploads, and joins the checkout with
   `auth = "login"`. Over a blank hub, the hub archives the blank ledger (with
   Postgres it marks the blank factory's `hub_factories` row archived and
   inserts the seeded factory's row, changing no event or head; on a volume it
   moves `authority/` aside to `archived-HUB-SEQ/`) and records `hub.seeded`
   naming the archived head. With a blob bucket, the seed's blobs go to the
   bucket and are indexed in `hub_blobs` under the seeded factory in the same
   transaction. Only the bound owner's own sign-in may do this: another
   principal, a device or a lease credential is refused with 403, and a hub
   holding any other event, or any blob, refuses with 409 naming it. A hub
   never seeded that holds only events people recorded (a stray story raised
   before the seed) reports `unseeded work`; `satelle hub seed "$URL"
   --replace-unseeded` archives its ledger the same way, keeping the blobs its
   stories attach, and `hub.seeded` lists the archived stories. A driver,
   lease, session, gate or train event, an event recorded by an agent, a
   blob no story attaches, or an earlier seed refuses it with 409. A seed
   imported directly onto the empty volume leaves `authority/SEEDED` (the
   seeded head), so that hub counts as seeded too, even when its ledger holds
   only its init events: `GET /v1/hub` reports it as work, and both
   `--replace-blank` and `--replace-unseeded` refuse it. An anonymous `GET /v1/hub`
   names only the state, never the events or stories.
5. **Device logins.** On the factory host, `satelle login "$URL" --device
   --as driver`, approved by the owner in a browser: the host's only device
   grant (agents act through the lease credentials the driver mints).
6. **Serve.** Start `satelle serve` (or `satelle service install`): it claims
   the driver lease and drives stories.
7. **Verify.** `satelle status --json` shows the seeded head at the hub, the
   same story count as before, and `hub.ok`.

**Going back.** Only while the hub has recorded nothing after the seeded head
(but `hub.seeded`), `satelle hub unseed --restore` first asks the hub to
retire the factory: it records `hub.retired` naming this host and refuses
every later write for it. Only after that answer does the CLI restore
`.satelle/runtime/` from `runtime.local.bak` (the joined replica is kept in
`runtime/unseeded-replica/`) and remove `hub.local.toml`. If the hub recorded
any later event, the retire is refused and nothing local changes: the hub's
ledger is the factory's and the backup is evidence. If no answer comes,
nothing local changes; run the command again. Once the hub has retired the
factory to one host, a restore on any other host is refused, even with a copy
of the backup. The hub and the local store never both accept writes for one
hub ID.

On an existing token-file volume, start satelle-server with `--token-files`; the
owner runs `satelle login "$URL"` (binding by the configured email), and
machines move one at a time.

**Token-file mode:**

**Operator:** in the control checkout stop drivers and any local listener,
finish live leases, back up `.satelle/runtime`, and note the hub ID and head
from `satelle status --json`. For a new factory run `satelle init` first and
commit the tracked `.satelle` files including `.gitignore`. Keep the private
key directory outside Git with mode `0700` and `umask 077`. As the local owner
(replace `ME` with the principal):

    satelle hub token add ME > "$KEYS/owner"
    satelle status --json
    satelle hub seed "$URL" --token-file "$KEYS/seed"
    satelle hub join "$URL" --token-file "$KEYS/owner"
    satelle sync
    satelle status --json

Compare the seed result and synced head to the head **after** issuing the owner
token. Seed validates the destination, prepares a locked copy (32 MiB state,
16 MiB per blob, 1 GiB archive), then writes `RETIRED` before uploading. Only a
complete verified store becomes live. If interrupted, try joining with the
owner token (it checks the retired prefix); if the volume is still empty, retry
`satelle hub seed` at the **same URL**. Never undo retirement or start a second
copy after an ambiguous result.

**Infrastructure:** once the operator confirms the synced head, unset
`SATELLE_SEED_TOKEN` from the hosted app. Both infrastructure and the operator
discard the seed token (it is a one-time bootstrap secret, not a login).

### 3. Join a machine, add machines, and administer *(Operator)*

**Sign-in mode** (target; invitations and device sign-in arrive with stories
03 and 05 and are not in this build; grants, whoami and logout revocation
are): a person is invited, a machine is approved:

    satelle hub invite ada --person --roles operator,intake   # owner; prints a one-time code and $URL/invite
    satelle login "$URL" --invite CODE                         # ada, in a fresh control clone
    satelle login "$URL" --device                              # on a build box; a person approves in a browser
    satelle hub grants ls                                      # owner: every sign-in, device and lease grant; others: their own
    satelle hub grants rm GRANT_ID                             # revoke; effective at the next request
    satelle logout "$URL"                                      # revoke this machine's grant and forget its entry

An owner approves a device for an agent principal (for example `worker`); the
driver on that machine then gives each agent session a lease credential that
expires with the lease. The token-file steps below do not apply.

**Token-file mode:**

From a joined owner checkout, now or later:

    satelle principal add worker --kind agent --roles developer,intake
    satelle hub token add worker > "$KEYS/worker"
    satelle hub token ls

Transfer the new token privately. In a fresh control clone on the target
machine:

    satelle hub join "$URL" --token-file /private/worker
    satelle sync
    satelle story list
    satelle member add self --checkout "$PWD" --worktrees "$PWD-wt"

`hub join` pins the URL, private token path, and optional CA path in ignored
`.satelle/hub.local.toml` and stores the bearer in `.satelle/runtime/hub.token`
(mode `0600`). For self-hosted hubs using direct TLS with a private CA, pass
`--ca /absolute/ca.pem` to `hub seed` and `hub join` and keep that CA file
available. A stale read is marked; run `satelle sync` explicitly for the latest
state. Only observations queue offline.

- **Principals:** repeating `satelle principal add` replaces roles. Revoke all
  tokens for a principal before changing its kind. Interactive `satelle open`
  requires a person with role `operator`.
- **Rotate a token:** note the old token ID from `satelle hub token ls` (the
  SHA-256 of the bearer without its trailing newline), issue another token for
  the same principal (`satelle hub token add`), replace the target machine's
  `.satelle/runtime/hub.token` atomically (mode `0600`), verify `satelle sync`,
  then revoke the old credential with `satelle hub token rm OLD_ID` using the
  full ID from `ls`. Never revoke the only usable owner credential; the active
  caller cannot revoke its own token.
- **Apply policy:** after merging and fetching the control branch, run
  `satelle policy apply main` as owner (use the recorded branch). The client
  checks the local or origin tip; the hub validates the uploaded TOML
  declarations and records the commit and manifest hash (it cannot attest Git
  history). Manual apply stops once an apply workflow governs. Workers fetch
  the applied commit separately. Hosted intake runs fields-only start gates;
  other stations need a driver, not the hub. Snapshots applied before hosted
  intake existed lack gate definitions — apply a newly merged revision before
  relying on hosted intake in those factories.

### 4. Back up, restore, and tear down *(Operator + Infrastructure)*

- **Back up:** the **Operator** records a synced head and quiesces writers;
  **Infrastructure** snapshots the whole `/data` volume and verifies snapshot
  integrity and retention (keeping an independent copy before destroying an
  app). A client replica lacks token records and may lack blobs.
- **Restore:** **Infrastructure** stops the live writer first and restores the
  volume snapshot into a single machine (never run two writers). An older or
  different head quarantines client replicas: the **Operator** inspects both
  histories before running `satelle pull --reset` on each affected machine.
  This archives the replica and outbox and records divergence; it does not
  merge lost work.
- **Tear down:** the **Operator** stops all clients; **Infrastructure** saves
  and verifies a final independent backup outside the app and destroys the app
  and volume; the **Operator** removes local credentials when no longer needed
  and never revives the pre-seed writer as a current copy.

## Cut-over from Satelle 1.x and the parked state

SPEC 23 orders the cut-over; this is the hosting part of it.

- **Order** (SPEC 23.9): sign-in records in Postgres (done); the rename of
  `satelle-dev` to `satelle-server` and its settings (infra-06 keeps
  `SATELLE_DEV_OIDC_CLIENT_SECRET` in Infisical until the validated record, so
  a pre-rename image can be redeployed); the ledger in Postgres and blobs in
  Tigris; the seed of satelle-2-factory; the web UI and MCP; many factories at
  one server; the second factory seeded at `/f/<slug>/v1`; and only after 1.x
  is parked, the move of the apex.
- **The move to app.satelle.dev** (SPEC 23.9): set `SATELLE_SERVER_BASE_URL=https://app.satelle.dev` and
  `SATELLE_SERVER_FORMER_BASE_URL=https://v2.satelle.dev` in one deploy,
  after adding `https://app.satelle.dev/auth/callback` to the Clerk
  application. For 90 days the former host serves every hub resource path
  (`/v1/...` and `/f/<slug>/v1/...` for each factory), their
  protected-resource metadata and `/oauth/token`, with a header naming the
  new base, and each CLI maps its resource to the same path at the new base,
  checks the hub ID and head there and follows it: CLI sign-ins and device grants keep working. Browser
  sessions sign in once more (cookies are host-only), and AI clients are
  reconnected at `https://app.satelle.dev/mcp`. After the window, remove the
  v2 callback from Clerk and the `v2.satelle.dev` record.
- **The apps keep their names**: `satelle-2-server` and `satelle-2-site`
  (SPEC 23.12). Fly app names are global and an app cannot be renamed, so
  `satelle-server` would need 1.x's app destroyed; infra-05 is not run.
- **1.x parked** (SPEC 23.11): no 1.x unit on any host, every 1.x project
  removed from `~/.satelle/config.toml`, the Fly machines of `satelle-server`
  and `satelle-vault` stopped, and a verified final backup of its database.
  Its apps, volumes, database, bucket, WorkOS client, Infisical project and
  repositories are kept until the retention end the owner sets in the parked
  record (recommended 180 days; repositories forever). The parked record is
  the owner's done of the park-1x story in satelle-2-factory's ledger.
  The 1.x machines are stopped at the freeze (C15), before the final import
  runs, and each 1.x host carries the parked marker (`satelle migrate-1x
  parked --record ITEM`), after which `migrate-1x restore` refuses there.
  Unparking before the retention end means starting the machines,
  reinstalling 1.x's units and `satelle migrate-1x parked --clear` on each
  host; nothing was deleted.
- **After the retention end** (satelle-server-infra, the owner's act): destroy
  the 1.x apps and volumes, the WorkOS client and the Infisical project, after
  one more verified backup kept outside Fly.

