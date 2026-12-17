# Workspaces and integrations: stories

Delivery order for SPEC 24: the hosted face of a factory is called a workspace, and integrations are one mechanism at
the workspace, GitHub first (issues into the inbox, check runs and issue status out). Each story is one coding
session in satelle-2, leaves the server working and is shippable alone in this order. No story moves a story between
stations, starts a dispatch or a gate run, or changes the live satelle-server (1.x).

Why this order: the words come first (01), so every later page, tool and table is named once; the mechanism (02) is
provider-neutral and testable with no provider; the App (03) needs the mechanism to link to; the webhook (04) needs
an installation to route from; issues into the inbox (05) need deliveries; source changes (06) need raised stories;
the outbox (07) is the outbound half of the processor 04 builds; check runs and issue status (08) need the outbox.

1. [01-workspace-words.md](01-workspace-words.md): the hosted product says workspace; a test holds the vocabulary.
2. [02-integration-mechanism.md](02-integration-mechanism.md): integration tables, the integration principal, configuration commands and their ledger events, listing on the web, MCP and CLI.
3. [03-github-app-install-and-link.md](03-github-app-install-and-link.md): the App's settings, JWT and per-call installation tokens, install and link with the installer verified, members linked by origin, the credentials test.
4. [04-webhook-and-deliveries.md](04-webhook-and-deliveries.md): the webhook, deliveries recorded before processing, the processor on LISTEN/NOTIFY and deadlines, missed deliveries recovered at start.
5. [05-issues-into-the-inbox.md](05-issues-into-the-inbox.md): a routed issue becomes story.new as the integration principal, with its source key and record, parked by default.
6. [06-source-changes.md](06-source-changes.md): source notes for later changes to the issue; marks in status and the inbox; revise from source.
7. [07-outbox.md](07-outbox.md): outbound rows in the event's transaction, backoff, rate limits, exhausted rows recorded and shown.
8. [08-check-runs-and-issue-status.md](08-check-runs-and-issue-status.md): check runs per gate result and one status comment on the source issue.

## Preconditions outside this set

- The hosted ledger in Postgres (SPEC 23 step C7: self-18, self-19, self-20) before 02: integration tables and the
  outbox share the ledger's database and transaction.
- web-02 (the workspace home) and web-07, web-07b and web-08 (MCP) before 02's web and MCP listing; edit them as
  SPEC 24.3 says before they are raised.
- docs/stories-inbox/03 (hub-03a, hub-03b: the inbox, park at submission) before 05; docs/stories-inbox/09 (hub-09)
  before 06's revise from source.
- docs/stories-login/08 (login-08) is not needed: every story here works for the one workspace at /v1 and for many.
- The owner registers the App satelle-2 (SPEC 24.10, docs/HOSTING.md) and satelle-2-infra stages its secrets before
  03 is used on the hosted server; 03's tests use a fake GitHub.

## Relation to the cut-over

SPEC 23 orders these after C7 and C9. satelle-2-factory links its members after it reaches the hosted hub (C8); the
second factory after C11, and until then uses its members' pr commands on its host (SPEC 24.13). C14 turns 1.x's App's
webhook off; the satelle-2 App's URLs move with the base at C17.

## Open questions

SPEC 24.16 lists them with recommendations: what else strained in 1.x, the routing label's name, a closed source for
a placed story, labels on the source issue, the App's name after validation, placed by default for private
repositories, Azure DevOps, and pull request events.
