# 03 Install the GitHub App and link members, with the installer verified

## Description

As a workspace owner, I want to install the satelle-2 GitHub App on my organisation and link my members' repositories
from their declared origins, with the server checking that I can reach the installation, so that only repositories I
govern and can prove I reach are connected, and no person's token or App secret is ever stored or shown.

SPEC 24.5, 24.10 and 24.11.

## Acceptance criteria

1. Given SATELLE_DEV_GITHUB_APP_ID, _APP_SLUG, _APP_CLIENT_ID, _APP_PRIVATE_KEY, _APP_CLIENT_SECRET and _WEBHOOK_SECRET unset, when the integrations page is opened, then it says the App is not configured; given them set, then it offers "Install on GitHub" linking to https://github.com/apps/<slug>/installations/new?state=<workspace slug>.
2. Given the callback with installation_id and code, when the browser session's account is bound to a principal with role owner in the workspace, then the server reads GET /app/installations/{id} with an App JWT and GET /user/installations/{id}/repositories with the user token from the code, and links the installation to the workspace; given a 404 from the second call, then the link is refused and nothing is stored.
3. Given state naming a workspace the person does not own, or a person who is not an owner, when the callback runs, then no link is made: state only preselects and never authorises; given no state, then the callback lists the workspaces the person owns and links the one chosen through the same checks.
4. Given an installation already on the account, when the owner uses "Link an existing installation", then the OAuth authorize flow returns a code and the same checks link it; given one installation linked by owners of two workspaces, then both links exist and repeating a link changes nothing.
5. Given a linked installation, when the page lists members, then each member whose applied origin names a repository the installation lists (host, owner and name compared case-insensitively after removing userinfo, scheme or ssh form and a trailing .git) is offered for linking, and confirming records integration.linked (02); a member with no recorded origin is shown "not recorded (applied before origins were kept)" and cannot be linked.
6. Given installation and installation_repositories deliveries (deleted, suspend, unsuspend, removed) and a repository renamed or transferred, when processed by 04, then the server records integration.removed, integration.suspended, integration.resumed or integration.unlinked (reason provider), and updates a link's owner/name by repository id without a ledger event.
7. Given any call to GitHub, when it is made, then the JWT is minted for that call (at most 9 minutes) and each installation token is requested for one repository id and one permission and revoked after the call; a test with a fake GitHub asserts every token request's repositories and permissions and a revocation for each token.
8. Given marker values for the private key, webhook secret, client secret, every JWT, installation token and user token issued by the fake GitHub, when install, link and listing run, then no marker appears in the ledger, any blob, any database row, any web, MCP or /v1 response, any error message or the captured log (the credentials test of SPEC 24.5); provider error bodies are not logged, only status, class and request id.
9. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

02.

## Out of scope

Registering the App at GitHub and staging its secrets (the owner's and satelle-2-infra's acts). The webhook (04).
Changing 1.x's App (C14, a process item of the cut-over).
