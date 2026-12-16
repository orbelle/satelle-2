# 01b Deploy the site as its own Fly app (infrastructure)

This story belongs to the infrastructure factory (satelle-server-infra, SPEC 17.2), not to satelle-2: its
authority (Fly, DNS, TLS) is Level 0. It is listed here because the site cannot ship without it.

**As** the owner,
**I want** the public site deployed as its own Fly app beside the server,
**so that** a public-page change deploys on land without restarting the hub (SPEC decision 17).

## Acceptance criteria

1. Given the infra repository, then a Fly app satelle-2-site runs the satelle-site image with no volume, no secrets and SATELLE_SITE_SERVER_URL set to the server's public base (https://v2.satelle.dev until v1 is parked), and the server's app sets SATELLE_DEV_SITE_URL to the site's host (https://satelle-2-site.fly.dev until cutover).
2. Given the app, then it answers on its own host (satelle-2-site.fly.dev) with a valid certificate, and /healthz answers 200.
3. Given the cutover plan, then it is written down and not run, and it moves every setting that names a host in one step (SPEC 17.4.2): satelle.dev's DNS moves from 1.x to satelle-2-site; the server's host moves from v2.satelle.dev to app.satelle.dev with a certificate; the server's SATELLE_DEV_BASE_URL becomes https://app.satelle.dev (every Origin check, the Clerk redirect_uri and the OAuth and MCP issuer and resource derive from it) and its SATELLE_DEV_SITE_URL becomes https://satelle.dev; the Clerk redirect URI becomes https://app.satelle.dev/auth/callback; the site's SATELLE_SITE_SERVER_URL becomes https://app.satelle.dev. The plan says whether CLI credentials and MCP grants issued under v2.satelle.dev keep working after the base changes and, where not, how people are told to sign in again and reconnect their AI clients, and it ends with a check that sign-in, `satelle login`, an MCP connection and a web POST work on the new host. The steps run only when v1 is parked, as a person action with a receipt.
4. Given a release tag satelle-site/vX.Y.Z, then the site's workflow deploys that image to satelle-2-site after its build, link check and page render check pass (deploy on land); the server's deploy is not triggered.
5. Given a failed site deploy, then the previous release keeps serving (Fly rolling deploy) and the server is unaffected.

## Files likely touched

In satelle-server-infra: the satelle-2-site app configuration, DNS records (staged), the site deploy workflow.

## Out of scope

The cutover itself (run when v1 is parked); the server's app and volume (unchanged).
