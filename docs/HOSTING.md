# Hub image contract and hosting runbook

One hosted writer serves many replicas. This repository (`orbelle/satelle-2`)
defines the container images (`satelle-hub.Dockerfile`, `satelle-server.Dockerfile`
and `satelle-site.Dockerfile`). satelle-2 builds and publishes the images on
the factory's machine, and its one GitHub workflow swaps them in by digest
(docs/RUN.md, Publish a release). A rollout is a swap of the image and nothing
else. satelle-2-infra owns apps, settings, secrets and tokens, and an app's
first deploy, and
infrastructure (`satelle-2-infra` for the hosted apps, or your own host)
owns runtime configuration, volumes, public addresses, TLS termination,
backups and teardown. Tests run in the factory's stations, never on GitHub.

The image has no shell, checkout, or Git. Git carries code; the hub carries the
ledger, authority grants, token lookup files, and blobs. **All principals can
read all ledger data and blobs.** Keep owner credentials off agent accounts.
Use a compatible `Satelle-Protocol` on all machines.

## The two services

`cmd/satelle-server` and `cmd/satelle-hub` are the services of the new engine.
Everything below this section describes the server before them, whose packages
are still here and are removed by a later story; its flags, settings and paths
do not apply to these two.

- `satelle-server` is for people: sign-in through the OpenID Connect provider
  (its redirect address is `SATELLE_SERVER_BASE_URL` + `/auth/callback`), the
  start page, the pages of each factory under `/f/`, and the sign-in of
  machines. `satelle-hub` is for machines: it takes the ledgers of the factories
  that have joined, and names one host of each factory prime, by the clock of
  the database. Only the prime's events are taken. After a schema update a hub of
  the release before goes on taking the events of a factory until its first
  prime is named.
- Each keeps no data on its machine, can run as several copies, and deploys
  alone. A copy of `satelle-server` holds in memory what it folded of a factory,
  reads only what is new for each page, and forgets a factory that nobody has
  read for 30 minutes. `SATELLE_SERVER_KEPT_MB` limits the memory for this: 384
  when it is not set, which fits a machine with 1 GB. Above the limit the
  factory used longest ago is forgotten first, and one that is larger than the
  limit is read whole for each page. `satelle_request_seconds` and
  `satelle_database_rows_total` of the metrics give the time and the rows of
  each page, by its route. Both take `--addr`, `--behind-proxy`, `--metrics-addr` and `--drain`.
  Each program run with no arguments lists its settings.
- `GET /healthz` of each says its name, version, commit, machine, whether its
  database answers, and the version of the schema of that database (0 when it
  cannot be read); it answers `503` when the database does not.
- Their tables are in the Postgres schema `cloud`. Start the server first, then
  the hub, then the site; nothing is done to the database before. Give
  `SATELLE_SERVER_DATABASE_URL` the administrator's login of the database: at each
  start the server checks the database, makes or updates the schema, and only
  then listens. When a check fails it ends with one line that names the check
  and what repairs it.
- `SATELLE_SERVER_HUB_LOGIN` and `SATELLE_SERVER_HUB_PASSWORD` are optional: the
  server makes that login for the hub and gives it only what the hub needs. The
  hub can also use the login of the server. A hub that starts first says in
  `/healthz` that its database is not ready, and works once the server is done.
- A new version of the schema adds and does not take away, so the running services
  go on. The database keeps the lowest version whose programs still work on it: a
  service works when its own version lies between that one and the version of the
  database. A version that takes something away raises the lowest one, in a
  release after the one that stopped using it.
- The account of `SATELLE_SERVER_OWNER_EMAIL` is super admin after every start.
  When the setting names another address, the sessions, machine sign-ins and keys
  of the earlier one end.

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
(`registry.fly.io/satelle-2-server`).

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
  the web pages, sign-in, the OAuth authorization server (host login, device login, lease credential exchange, token refresh), invitations and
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
  seeds over the blank ledger (`POST /v1/seed/replace-blank/sha256:<digest>`); the
  factory is created in Postgres and the bucket.
- Both read the same volume or the same `SATELLE_SERVER_DATABASE_URL`, so a
  token the server issued (browser sign-in, host login, device login) is
  accepted by the hub. With the server stopped, workers' sync, commands and
  claims through the hub go on; a new session's lease credential and a token
  refresh wait for the server.
- Each binary has its own image and version line, stamped by
  `scripts/build-satelle-hub.sh` and `scripts/build-satelle-server.sh` with the
  release version and commit of the one commit they are built from:
  `satelle-hub version 2.2.107 commit <full SHA>` beside
  `satelle-server version 2.2.107 commit <full SHA>`.

**The public surface** (owner decision, December 2026, amended by the split
above): every host's login and every browser go to the server (`satelle-server`,
which the owner also calls satelle-2-server), the issuer of every token.
The hub protocol is served by satelle-hub, which workers reach with those
tokens, and still by the server for clients that name it; both write the one
ledger through the same store (the volume's lock or Postgres). `satelle-hub serve --token-files` remains for
self-hosted use and is never the hosted surface. Where satelle-hub runs and which address workers use are
infrastructure's (satelle-2-infra).

**The factory at the server** (SPEC 17.4.1): a signed-in browser is sent
from `/` to `/f`, which lists the factory the account is bound in (its slug,
the account's principal and roles, and the activity counts), or says how a
person is added (`POST /v1/invitations`). `/f/<slug>` is the factory's live
activity, and `/f/<slug>/members` its members and
principals; both need a browser bound to a principal of the factory. The
slug is `SATELLE_SERVER_FACTORY` (set it on a hosted deployment) or, unset, the
applied policy's name. While the volume awaits its owner, or no policy is
applied and the setting is unset, `/f` says so and every `/f/<slug>` page
answers 503.

**Stories are raised from the terminal or through MCP** (the owner's ruling,
2026-12-18): the command `story.new` over the hub's `/v1` API, or the MCP tool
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

**Release and rollout** (owner ruling 2026-12-22): satelle-2 owns its images
and their rollout; satelle-2-infra owns apps, settings, secrets and tokens.
The factory's machine builds `satelle-2-server:<commit>`,
`satelle-2-hub:<commit>` and `satelle-2-site:<commit>` and publishes them as
archives of the GitHub release. `.github/workflows/deploy.yml` checks each
archive's sha256, pushes it to `registry.fly.io` and swaps it in by digest,
the server first, then the hub, then the site. It cannot change a setting: a
difference in the app's configuration fails the run
(`cmd/regression/workflow_test.go`, `cmd/dist/scripts_test.go`). GitHub builds
nothing and runs no tests. The commands are in docs/RUN.md, Publish a release.

History note (retired, story sto_b1a7c305): `.github/workflows/image.yml` is
removed. Its `deploy` job swapped the token-file hub image
from GitHub's container registry into the app named by the repository variable
`HUB_FLY_APP` in the `hub-production` GitHub environment, the retired
satelle-hub trial; its `image` and `image-dev` jobs pushed
the hub image and an image of the server under its retired name to GitHub's
container registry, which nothing consumed. Tags already pushed there stay but
are no longer updated; no satelle-2 image is published there. Deleting
the `hub-production` environment and the `HUB_FLY_APP` variable is the
owner's act.

## Two authentication modes

- **Sign-in mode (target, SPEC 17.3).** A
  separate image, built from `satelle-server.Dockerfile`, runs `satelle-server serve`
  (`cmd/satelle-server`): a landing page,
  sign-in through the upstream OpenID Connect provider (for the hosted
  deployment, an OAuth application of the owner's Clerk production instance;
  any provider meeting the provider requirements of SPEC 17.3 works) and the
  hub. Identities are not shared with satelle.dev (version 1 uses WorkOS). A person signs in with a browser; a
  headless machine signs in as a device, which a person approves in a browser; the driver gives each agent session
  a lease credential. Nobody carries a token file, and there is no seed token.
  The live satelle-server (version 1) is not changed or contacted.
- **Token-file mode.** `satelle-hub serve --token-files` also accepts the
  per-machine bearer files a volume already holds. It is a transition: an
  existing volume moves to sign-in.

Sign-in mode is delivered in steps. Its first step (story 01a) is the
`satelle-server` binary and image: the landing page, `/healthz`, browser sign-in
at `/auth/login` (the owner binding by `SATELLE_SERVER_OWNER_EMAIL` and
`SATELLE_SERVER_OWNER_PRINCIPAL`, kept under `/data/auth/` or, with
`SATELLE_SERVER_DATABASE_URL`, in Postgres) and `/v1` for sign-in
tokens and, with `--token-files`, existing token files. An empty volume is
claimed by sign-in and seeded or started with it (story 04, below).

Its second step (story 01b) is the login of a host. satelle-server is the CLI's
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
| `POST /oauth/token` (AI client) | `authorization_code` with the client's code, `code_verifier`, `client_id`, `redirect_uri` and `resource` = `<base>/mcp` starts a grant of kind `mcp` naming the account, the client (id and name), the factories ticked and the scope, and returns an opaque access token (1h), a rotating refresh token (lapses after 30 days unused) and `scope`. `refresh_token` needs the grant's own `client_id` and `resource` = `<base>/mcp`; a `scope` beyond the grant's is `invalid_scope`, and the factories and scope never change. A token of an MCP grant is refused at `/v1`, and a CLI refresh token is not an AI client's (nor the reverse) |
| `POST /mcp` | MCP over streamable HTTP (story web-07b), stateless (no session id): one JSON-RPC message per POST, a request answered as `application/json`, a notification or response `202`; `initialize` (server name `satelle-server`, its version, capability `tools`), `ping`, `tools/list` and `tools/call` (the read tools of story web-08, all of scope `satelle.read`: `get_guide`, `list_factories`, `list_members`, `list_items` (limit at most 200, `next_cursor`), `get_item`, `get_attachment` (a blob the item's own events cite by `frame.Cited`, text or base64 up to 1 MiB), `get_ledger`, `status`, `list_requests` and `story_template` (the applied story shape's sections, criteria section, categories, `require_category`, tags and members); and `create_story` of scope `satelle.write` (story web-09), which composes the story's body from its sections, refuses an unknown argument or undeclared heading and a section that would not read back, and applies `story.new` through the same in-process hub entry the web's actions use, as the bound person with host `mcp` and session the grant id (with `park` true, the story is raised parked in the inbox); and `revise_story` of scope `satelle.write` (story inbox-09), which applies `story.revise` to a story still in the inbox the same way, member, workflow, tags and category keeping their current values when left out, and refuses a placed story with the superseding route (`create_story`, then cancel the old story as superseded by the new one), re-checking under the store's lock that the grant is live, still names the factory and `satelle.write`, and that the account is still bound to the principal; and `confirm_story` of scope `satelle.write`, which applies `story.confirm` to an unconfirmed story the same way, for a principal with role orchestrator, operator or owner, as the story page's Confirm button (`POST /f/<factory>/stories/<id>/confirm`) does (raising never queues a story: every story `create_story` raises waits unconfirmed until it is confirmed); and `tag_story`, `park_story` and `unpark_story` of scope `satelle.write` (story sto_4cab1009), which apply `story.tag` with the tags added and removed, and `park` and `unpark` with the reason given, for a principal holding role orchestrator or operator, re-checked under the store's lock, and answer a refusal (a live lease, say) with the hub's own refusal text). Only an `Authorization: Bearer` access token of an MCP grant is read; a browser cookie is ignored and a `/v1` token refused. No or a bad bearer answers `401` with `WWW-Authenticate: Bearer resource_metadata="<base>/.well-known/oauth-protected-resource/mcp", scope="satelle.read satelle.write"`. An `Origin` that is neither `<base>` nor one in `SATELLE_SERVER_MCP_ORIGINS` answers `403`; no `Origin` is allowed. An `MCP-Protocol-Version` other than `2025-11-25`, `2025-06-18` or `2025-03-26` answers `400`; a batch `400`. A tool that writes called with a `satelle.read` grant answers `403` with `WWW-Authenticate: Bearer error="insufficient_scope", scope="satelle.read satelle.write", resource_metadata=...`; a factory the grant does not name, or a principal not bound as a person there, is a tool result with `isError`. The grant is read at every call, so a revoked grant answers `401` and a factory removed by `DELETE /v1/grants/ID` is refused at the next call. `GET` (and any other method) answers `405` |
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
(logout, `DELETE /v1/grants/ID`) deletes it and its tokens, so the next
request with any of them gets 401. Access tokens issued before grants existed
are refused: sign in again once. An account bound to no principal still
receives a token, which `/v1` answers with 403 `not a member of this
factory`; the CLI stores nothing for it.

The client half is in `hub/login.go`, `hub/device.go` and
`hub/credentials.go`. It reads the hub's metadata from the RFC 9728 well-known
URI (computed by inserting `/.well-known/oauth-protected-resource` between the
hub URL's origin and its resource path), runs PKCE `S256` with a loopback
listener on `127.0.0.1` (which refuses a callback whose `state` is missing or
differs, without a token request), and stores the credential in
`$XDG_CONFIG_HOME/satelle/hubs.toml` (mode `0600`; not 1.x's
`credentials.toml`), the host's one entry for that hub, holding the
access and refresh tokens; a new sign-in replaces it and revokes its grant. On a
401 from any `/v1` call (long polls included) the client takes an exclusive lock
on the sibling `hubs.toml.lock`, re-reads its entry (using the pair if another
process already rotated it), otherwise redeems the refresh token once, writes
the rotated pair by rename and retries the call once. A refresh is refused
when the token is 30 days unused, revoked or reused. A logout
deletes the entry first and then posts its refresh token to `/oauth/revoke`.

Its fourth step (story 04) claims an empty volume by sign-in; no seed token
is generated, staged, delivered or unset, and satelle-server never reads
`SATELLE_SEED_TOKEN`. A volume is empty when it holds nothing but
`lost+found`, transient `.incoming-seed-*` directories and `auth/` (the
sign-in store, which the owner's sign-in writes before the seed). On an empty
volume satelle-server refuses to start unless both `SATELLE_SERVER_OWNER_EMAIL` and
`SATELLE_SERVER_OWNER_PRINCIPAL` are set, and then:

- `/healthz` answers `200`, and every `/v1` route but seed and init answers
  `503` `awaiting owner`.
- The first sign-in (browser or host login) whose verified email equals
  `SATELLE_SERVER_OWNER_EMAIL` (compared case-insensitively) binds that account
  to `SATELLE_SERVER_OWNER_PRINCIPAL` as the **pending owner**. Another account,
  or the owner email unverified, binds nothing. `POST /oauth/token` names
  the pending owner's principal in `principal`, so a host's login can store the
  credential under (`<base>/v1`, that principal) although `/v1` still
  answers `503`.
- Seed (`GET /v1/seed`, `POST /v1/seed/sha256:<digest>`) and init
  (`POST /v1/init`) answer `401` without a valid bearer and `403` to any
  account but the pending owner.
- The seed's archive carries no
  `tokens/` directory. The hub accepts it
  only if the pending owner's principal is a person with role `owner` on the
  seeded ledger, and refuses an archive with a `tokens/` entry unless
  satelle-server was started with `--token-files`.
- Init starts a blank schema 3 ledger whose owner is the pending owner's
  principal, a person with roles `owner`, `operator` and `intake`.
- Over a blank ledger, `POST /v1/seed/replace-blank/sha256:<digest>` archives
  the blank ledger (with Postgres it marks the blank factory's `hub_factories`
  row archived and inserts the seeded factory's row, changing no event or head;
  on a volume it moves `authority/` aside to `archived-HUB-SEQ/`) and records
  `hub.seeded` naming the archived head. Only the bound owner's own sign-in may
  do this, and a hub holding any other event, or any blob, refuses with 409.
  `POST /v1/seed/replace-unseeded/sha256:<digest>` does the same to a hub never
  seeded that holds only events people recorded, and `hub.seeded` lists the
  archived stories.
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
- **Version:** `satelle-hub.version` in `.version` holds the line
  (`MAJOR.MINOR`). The sign-in-mode hub image (`satelle-hub.Dockerfile`, by
  `scripts/build-satelle-hub.sh`), the server image
  (`satelle-server.Dockerfile`, by `scripts/build-satelle-server.sh`),
  `make build` and published releases stamp `MAJOR.MINOR.N`, the release
  version of the commit they are built from (docs/RUN.md, Version
  numbering).
- **Build:** static Linux binary (`CGO_ENABLED=0`) in a `scratch` image.
- **Server image (hosted, sign-in mode):** built from `satelle-server.Dockerfile`
  (also `scratch`, plus the builder's CA roots at
  `/etc/ssl/certs/ca-certificates.crt`, because satelle-server makes outbound
  HTTPS calls to the OpenID Connect provider: discovery, keys, code exchange)
  by `scripts/release/build.sh` as `satelle-2-server:<commit>` and saved as the
  archive `release.json` names; the deploy workflow swaps it in by digest.
- **Site image (public pages, SPEC 17.4.2):** `satelle-site`, built from
  `satelle-site.Dockerfile` (`scratch`, no CA roots: it makes no outbound
  call) by `scripts/build-satelle-site.sh`, stamped with the release version
  `MAJOR.MINOR.N` and the commit like the server, by
  `scripts/release/build.sh` as `satelle-2-site:<commit>` and saved as the
  archive `release.json` names; the deploy workflow swaps it in by digest. It has no tag of its own. It runs as `10001:10001`
  with `ENTRYPOINT ["/satelle-site", "serve"]` and
  `CMD ["--addr", "0.0.0.0:8080"]`, answers `GET /healthz` with `200` and a
  JSON body naming its name, version, commit and machine (`FLY_MACHINE_ID`),
  and takes one setting, `SATELLE_SITE_SERVER_URL` (the server's origin, checked
  like `SATELLE_SERVER_BASE_URL`; a missing or malformed value stops it). It has
  no volume, no secret and no cookie, so it binds every IPv4 address: what it
  serves is public. Its Fly app and DNS are infrastructure's (story web-01b).

### Process, user, and flags

- **User:** non-root UID/GID `10001:10001`.
- **Entrypoint:** `["/satelle-hub", "serve"]` (`satelle-hub`) and
  `["/satelle-server", "serve"]` (`satelle-server`, sign-in mode, no volume).
- **Default command (proxy mode):**
  `["--behind-proxy", "--addr", "private:8080", "--data", "/data"]`;
  `satelle-server`'s is `["--behind-proxy", "--addr", "private:8080",
  "--metrics-addr", "private:9091"]`, and its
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
- **Request summary:** the body's `summary` carries `last_5m` and `last_60m`,
  each with `routes` (per route: `requests`, `statuses` counted by status
  code with `200`, `409` and `503` always present, `steps` giving the
  `median_seconds` and `p95_seconds` of `total`, `load`, `commit`, `postgres`
  and `held`, and `cpu_seconds` and `gc_cpu_seconds`), `process_cpu_seconds`,
  `process_gc_cpu_seconds`, `heap_in_use_bytes`, `commands` by outcome
  (`committed`, `refused`, `shed`, `no-op`, `unavailable`) and `refusals`
  counted by reason (the command's operation, its status and a named cause
  such as `fenced`). Routes are named as the request log names them
  (`POST /v1/command`, `POST /mcp get_item`), so it names no principal, item
  or secret. The MCP tool `get_diagnostics` returns the same summary. A
  request's CPU is the process CPU spent while it ran, shared among the
  requests running then.
- **Pre-seed behaviour:** returns `200 OK` even when `/data` is empty and
  awaiting its owner, so
  the first deploy becomes healthy before seeding.
- **Recommended probe:** `GET /healthz`, interval `15s`, timeout `3s`, grace
  period `10s`. A machine whose Postgres or bucket stops answering fails its
  check. Verify ledger continuity with an authenticated `GET /v1/events`.
- **Release validation:** after a deploy of commit `C`, an operator can
  validate every machine with `go run ./cmd/validate-release -url
  https://v2.satelle.dev -commit C -machines <id>,<id>`, naming every machine
  listed after the deploy. It asks each machine's `/healthz` through the proxy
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
  per route, the `requests`, `per_second`, `mean_seconds`, `p95_seconds`,
  `max_seconds`, `cpu_seconds` and `gc_cpu_seconds` of every route), `usage`
  (`last_5m` and `last_60m`: `cpu_seconds`, the process CPU in the window, as
  `request_cpu_seconds` spent while a request was in flight and
  `background_cpu_seconds` while none was, `gc_cpu_seconds` with
  `background_gc_cpu_seconds`, and `commands` by outcome: `committed`,
  `refused`, `shed`, `no-op` and `unavailable`), `process` (the process's
  `cpu_seconds`, `gc_cpu_seconds`, `background_cpu_seconds` and
  `background_gc_cpu_seconds` since it started), `heap` (`in_use_bytes`,
  `objects_bytes`, `gc_cycles`) and `ledger` (the head's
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
  release gives the commit: `MAJOR.MINOR.N` (docs/RUN.md, Version
  numbering), so a release commit's server and its `satelle` print the same
  version. A release passes it as the `VERSION` build argument; without one it
  is read from the build context's Git history. The commit comes
  from the `COMMIT` build argument (`docker build --build-arg COMMIT=<sha>`),
  else from the context's `HEAD`; `satelle-server version` prints both, as
  `satelle-server version 2.2.107 commit <full SHA>`. A `go build` inside the
  repository stamps `dev` and falls back to the commit Go records.

### Request timing and metrics

satelle-server measures its own requests, so a slow hub is diagnosed from its
numbers rather than inferred.

- **Request log:** when any request ends (`/v1`, `/mcp`, the `/f/` pages,
  sign-in and OAuth, `/healthz`), one line names its route (the method and the
  first two path segments, such as `POST /v1/command`, `GET /v1/items` or
  `GET /f/<slug>`; a long poll, `GET /v1/events` with a non-zero `wait`, is
  `GET /v1/events?wait`; an MCP request adds its tool, or the JSON-RPC method
  when it calls none, as `POST /mcp get_item`; a path no handler serves is
  `unmatched`), its status, its total time, the process CPU and garbage
  collector CPU spent on it (`cpu`, `gc_cpu`), the time spent loading state,
  committing and waiting on Postgres, and for a hub command its `outcome`:

      INFO request route="POST /v1/command" status=200 total=1.449s cpu=4.12ms gc_cpu=310µs load=11.081ms commit=920.956ms postgres=911.436ms held=0s outcome=committed

  Go measures no CPU per goroutine, so the process's CPU (`getrusage`) and its
  garbage collector's CPU are read at each request's start and end and the
  CPU since the last reading is split evenly among the requests in flight; a
  long poll waiting for a commit takes a share only when no other request is
  in flight. CPU spent while no request is in flight is background CPU,
  reported by the diagnostics and the metrics. The routes' CPU and the
  background CPU sum to the process's CPU.

  `load` is reading and decoding the head's state and events from the ledger
  in Postgres (`commit` encoding and committing a transaction there; both are
  zero for a ledger on the volume). `postgres` is every query, batch and
  connection wait the request made on either pool (sign-in records and the
  ledger), so it overlaps `load` and `commit`. `held` is the time a long poll
  waited for a commit. Every request's line is at `INFO`. A command's
  `outcome` is `committed` (it wrote to the ledger), `no-op` (it answered
  without writing), `refused` (a `4xx`), `shed` (refused with `Retry-After`
  before it ran) or `unavailable` (any other `5xx`).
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
  satelle-server. Unset, no metrics listener is opened. The image's default
  command passes `--metrics-addr private:9091`, so on Fly only a `[metrics]`
  section with `port = 9091` and `path = "/metrics"` is added. The same
  listener serves Go's profiles under `/debug/pprof/` (`profile` for CPU,
  `heap`, `allocs`, `goroutine`, `trace`), read over the private network, for
  example `go tool pprof http://[<6PN address>]:9091/debug/pprof/profile?seconds=30`.
  It serves:

  | Metric | Type | Meaning |
  |---|---|---|
  | `satelle_request_duration_seconds{route}` | histogram | Total time of each request, by route (at most 64 routes; more are counted as `other`) |
  | `satelle_request_cpu_seconds_total{route}` | counter | Process CPU spent on requests, by route, split as in the request log |
  | `satelle_request_gc_cpu_seconds_total{route}` | counter | Garbage collector CPU spent on requests, by route |
  | `satelle_process_cpu_seconds_total` | counter | The process's user and system CPU |
  | `satelle_process_gc_cpu_seconds_total` | counter | The garbage collector's CPU |
  | `satelle_background_cpu_seconds_total` | counter | Process CPU spent while no request was in flight |
  | `satelle_commands_total{outcome}` | counter | Hub commands by outcome |
  | `satelle_go_heap_in_use_bytes` | gauge | Bytes in in-use heap spans |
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

`satelle-server serve` reads these. No seed token is among them:
`SATELLE_SEED_TOKEN` is never read. The retired `SATELLE_DEV_*` prefix is never read: if any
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
| `SATELLE_SERVER_SUPER_ADMINS` | Setting | Optional: the server's super admins, comma-separated, each `EMAIL` or `PRINCIPAL=EMAIL` (a bare email is the owner principal when it is the owner email, else the email's local part). At start each listed principal is made a person with role owner on every factory the server serves, recorded once on the ledger (`principal.add` by `satelle` with `super_admin`); a verified sign-in with a listed email binds to its principal; `GET /v1/members` lists them. Set from the secret store, never written into code or stories |
| `SATELLE_SERVER_FACTORY` | Setting (optional; set it on a hosted deployment) | The factory's slug, which names it in `/f/<slug>`: 1 to 63 lower-case letters, digits and hyphens; any other value stops satelle-server, naming the setting. Unset, the slug is the applied policy's name (lower-cased, every other character replaced by `-`, at most 63), so renaming the policy moves every link; a hosted deployment therefore sets it, and the slug never moves when a policy is renamed |
| `SATELLE_SERVER_MCP_ORIGINS` | Setting (optional) | Origins besides `<base>` whose browser pages may call `/mcp`, separated by commas or spaces; each is checked like `SATELLE_SERVER_BASE_URL` and a malformed one stops satelle-server. Unset, only `<base>` and requests without an `Origin` (non-browser clients) are allowed |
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
  `POST /v1/init` creates the factory in Postgres; a seed is
  refused (409), since a seed is imported into the database, not unpacked on
  the volume. A database holding more than one factory is refused at start
  until factories are addressed by path.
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
  starts, logs the failure, and the factory refuses every read and write.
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
  `/data/hosted/blobs/` with the ledger in Postgres).

No other secrets are read by the hub image:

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

### Resource needs

- **Compute:** 1 shared vCPU, `256 MB` RAM minimum (`512 MB` if hosting large
  ledgers or frequent blob/seed transfers; seed archives cap at `1 GiB`,
  the sealed `state.json` in them at `32 MiB`, blobs at `16 MiB`; the import
  holds the seeded chain in memory while it verifies it).
- **Storage:** `1 GB` encrypted volume at `/data` to start, resized as ledger
  history and blobs grow.
- **Availability:** keep the single machine always running (disable auto-stop)
  so reads and long polls (up to 30s) do
  not stall on cold starts.

### Load requirement

The hub carries the factory's declared hosts times their `max_parallel`
sessions within its machine's CPU baseline (SPEC, Hosting). A shared-cpu-1x
machine's baseline is 1/16 of its CPU; above it the machine spends its quota
balance and is then throttled. The server load test (docs/RUN.md)
measures it.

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
  then verify continuity: `GET /v1/hub` names the same hub and a head no
  earlier than before.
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

Register a confidential OIDC client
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
2. Run the first deploy with the hub image, immediate replace strategy, no HA
   (count `1`), and no auto-stop.
3. Confirm `curl -fsS "$URL/healthz"` returns HTTP `200` naming the deployed
   commit and hand the public HTTPS URL to the operator.

**Existing hosted volume:** infrastructure backs up the volume first, skips
volume creation, and deploys against the existing app
and volume (both legacy flat `/data` and `/data/authority` layouts work). 

### 2. Claim the hub *(Operator)*

The owner signs in, which binds the account to `SATELLE_SERVER_OWNER_PRINCIPAL`,
and starts the factory's ledger with `POST /v1/init`, or uploads one with
`POST /v1/seed/sha256:<digest>`. No seed token is issued, carried or unset.
After that:

- a person is invited with `POST /v1/invitations`, which answers a one-time
  code for `<base>/invite`;
- a machine signs in as a device, and an owner approves an agent principal
  for it at `<base>/device`;
- grants are listed with `GET /v1/grants` and revoked with
  `DELETE /v1/grants/ID`, effective at the next request.

### 3. Back up, restore, and tear down *(Operator + Infrastructure)*

- **Back up:** the **Operator** records a synced head and quiesces writers;
  **Infrastructure** snapshots the whole `/data` volume and verifies snapshot
  integrity and retention (keeping an independent copy before destroying an
  app). A client replica lacks token records and may lack blobs.
- **Restore:** **Infrastructure** stops the live writer first and restores the
  volume snapshot into a single machine (never run two writers). An older or
  different head diverges from what clients hold: the **Operator** inspects
  both histories before any client writes again.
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
  runs. Unparking before the retention end means starting the machines and
  reinstalling 1.x's units; nothing was deleted.
- **After the retention end** (satelle-server-infra, the owner's act): destroy
  the 1.x apps and volumes, the WorkOS client and the Infisical project, after
  one more verified backup kept outside Fly.

