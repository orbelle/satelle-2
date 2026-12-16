# 02 Factories replace workspaces at the server

**As** a person bound to a principal of a hosted factory,
**I want** to see my factories and open one to see its live activity and members,
**so that** the factory, not a workspace, is what I reach online.

## Acceptance criteria

1. Given SATELLE_DEV_FACTORY unset, then the factory's slug is the applied policy's name (lower-cased, characters outside a-z, 0-9 and - replaced by -, at most 63); given it set to a valid slug, then that; given an invalid value, then satelle-dev refuses to start, naming the setting. HOSTING.md tells hosted deployments to set it, so the slug never moves when a policy is renamed.
2. Given SATELLE_DEV_FACTORY unset and no slug yet, because the volume is awaiting its owner (no state.json; server.Claim) or the ledger has no applied policy (after hub init, State.Policy nil), then /f shows the factory as "awaiting its owner" or "no policy applied yet" with what to do next and no link, and every /f/<anything> answers 503 naming the cause; once a policy is applied the slug appears without a restart.
3. Given a browser bound to a principal of the factory, when it opens /f, then it lists the factory with its slug, the principal and its roles, and the frame's counts; given an account bound to none, then /f says so and names `satelle hub invite` as how a person is added.
4. Given GET /f/<slug> by a bound browser, then it shows the activity frame as satelle tui does (A.7: in progress, held with reasons, approvals waiting, the next five queued, counts), built by frame.Build from the hub's snapshot, with the ledger head (sequence and hash) it was folded from.
5. Given JavaScript on, then the home page long-polls (25 s) and redraws when the head moves; with JavaScript off, a reload link shows the head it was built at.
6. Given policy.apply, then the applied policy records Origins (member name to origin, userinfo stripped) beside Members in factory.AppliedPolicy, omitted when empty; a test opens a state.json sealed before the field existed and its integrity digest still holds, and the next apply fills Origins.
7. Given GET /f/<slug>/members, then it lists the applied policy's members (name, origin, which is the control repository) and the ledger's principals with kind and roles; an origin the applied policy does not record shows "not recorded (applied before origins were kept)"; an owner also sees whether each person principal is bound, and nobody sees an email.
8. Given an account not bound in the factory, then every /f/<slug> page answers 403 "not a member of this factory"; given no session, then they redirect to sign in and back; given an unknown slug, then 404.
9. Given the repository's docs and pages, then "workspace" appears only where 1.x is described (a test greps server/ templates and docs/HOSTING.md).
10. `go test -race -count=1 ./...` and `go vet ./...` pass.

On the Postgres store (SPEC 22.4), "no state.json" in AC 2 reads as no hub_factories row, and the snapshot of AC 4 is the state stored at the head (22.4 decision 1), not a fold.

## Files likely touched

`server/web/`, `server/server.go`, `server/factory.go` (slug, binding lookup), `factory/types.go` and `factory/policy.go` (Origins in AppliedPolicy), `frame/` (read only), `docs/HOSTING.md`.

## Out of scope

Many factories and Postgres (stories-login 08); the story list (03); creating factories from the web.
