# Landing through the forge's pull request: stories

Delivery order for SPEC 25: a member may declare landing = "forge-pr", and then its stories land by completing one
pull request per story on GitHub or Azure DevOps once the forge's policies pass. Satelle never pushes to a protected
branch in this mode and never uses a bypass permission. Each story is one behaviour and, after the spike, one coding
session in satelle-2, shippable alone in this order. No story changes a push member's landing.

Why this order: the spike (01) comes first because every later story relies on what each forge does with drafts,
votes, policy evaluation, merges and bypass, and corrects SPEC 25 where a forge differs. Identities (02) come before
any call that uses them. The State read (03) is the interface's core and needs only identities. The landing mode (04)
is configuration and validate, so later stories have a member to act on. The pull request (05) needs the mode and the
interface; the forge gate (06) needs a pull request to read; votes (07) need a published pull request and the gate to
wait on them; completing (08) needs the gate's pass at the land station.

1. [01-spike.md](01-spike.md): a scratch repository on GitHub and one on Azure DevOps, and a record of what each forge does for every call and setting SPEC 25 relies on.
2. [02-forge-identities.md](02-forge-identities.md): forge identities on the serve host, tokens minted per call, and the credentials test.
3. [03-forge-state.md](03-forge-state.md): the forge interface's State read for GitHub and Azure DevOps, with an unreachable forge classified as a wait.
4. [04-landing-mode.md](04-landing-mode.md): landing = "forge-pr" in satelle.toml and its validate rules.
5. [05-pull-request.md](05-pull-request.md): the story's pull request, opened as a draft at the first present, published, updated on rework, never a second.
6. [06-forge-gate.md](06-forge-gate.md): the forge gate's pass, fail, hold and wait, its per-item deadline and its evidence.
7. [07-votes.md](07-votes.md): a reviewer's recorded verdict cast as a forge vote by its review identity.
8. [08-complete.md](08-complete.md): landing by completing the pull request, the landed revision, the push guard, and refusals held with the forge's reason.

## Preconditions outside this set

- A scratch repository on each forge, and the land and review identities for them, issued by a person (SPEC 21, What
  needs a person: credentials) before 01.
- The release train (SPEC 14) and the update station (satelle help workflows, action = "rebase"), both built.

## Open questions

SPEC 25.10 lists them with recommendations: several stories per candidate, drafts and build validation, an App's
approval as GitHub's review identity, a webhook to wake a waiting gate, environments, and other forges.
