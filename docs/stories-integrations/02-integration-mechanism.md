# 02 Integrations as one mechanism at the workspace

## Description

As a workspace owner, I want to add, link, route and remove an integration on my workspace, each change recorded on
the ledger, and everyone in the workspace able to see what is configured, so that I know which repositories can raise
stories into the workspace and nothing but the owner can change that.

SPEC 24.4 and 22.5's rows for integrations.

## Acceptance criteria

1. Given satelle-dev with its Postgres database, when it starts, then the tables integrations, integration_installations, integration_installation_links, integration_repositories, integration_deliveries and integration_outbox exist, each workspace-scoped table referencing the workspace's hub_factories row, and integration_repositories is unique on (provider, repository id).
2. Given satelle-dev on the volume store (no database), when /w/<slug>/integrations, GET /v1/integrations or satelle hub integrations ls is used, then each answers that integrations need the database, and nothing else changes.
3. Given a person with role owner, when they run satelle hub integrations add github (or the web form), then integration.added is recorded and, in the same transaction, a non-person principal github with role intake and no other is added; no grant, token or lease credential is ever issued to it (an attempt to invite it, approve a device for it or exchange a lease for it is refused).
4. Given a provider with a linked installation listing repository R that is member M's origin, when the owner runs integration.link for M and R, then integration.linked is recorded with provider, installation id, member, repository id and owner/name and the default routing (label satelle, submit parked, the member's workflow, post status on); given a repository that is no member's origin, a repository no linked installation lists, or one linked to another workspace, then it is refused, the last naming neither that workspace nor its factory.
5. Given integration.route, integration.unlink and integration.remove from the owner, when applied, then integration.routed, integration.unlinked (reason owner) and integration.removed are recorded; given a policy.apply that drops member M, then M's link is unlinked with reason policy in the same transaction.
6. Given every credential kind (lease, driver, a person without role owner, an MCP grant), when any of integration.add, link, unlink, route or remove is sent, then the default-deny table refuses it (a table test walks every command against every kind); integration.retry is allowed to owner and operator only.
7. Given source.note, story.new with a source, or a provider-side integration event (including integration.routed with reason publicized) sent over /v1 by any credential, when received, then it is refused: only the server's in-process entry acting as the integration principal may apply them (a test proves no credential reaches them).
8. Given a bound principal, when they open /w/<slug>/integrations, call list_integrations (scope satelle.read) or run satelle hub integrations ls --json, then each shows the providers with state, installations, links with routing, the last 50 deliveries' outcomes and pending and failed outbox rows; none shows a key, token, secret or a delivery's raw body; an account bound to no principal gets 403.
9. Given the web page, when viewed by a non-owner, then it offers no control that changes configuration; given an owner, then each change acts only on POST after a confirmation page with the session's CSRF token and Origin.
10. Given satelle status and the tui, when an integration has failed rows, then they show "integrations: N failed".
11. Given the implementation in `satelle-2`, when `go test -race -count=1 ./...` and `go vet ./...` run, then both pass.

## Depends on

01; the hosted ledger in Postgres (C7: self-18, self-19, self-20); web-02 for the page and web-08 for the MCP tool
(without them those two criteria are met by the CLI and /v1 alone and the page and tool follow in those stories).

## Out of scope

Any provider: the tests use a provider stub registered only in the test binary. Installing or linking an
installation at GitHub (03). Deliveries and posts (04, 07).
