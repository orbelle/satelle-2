# Initial development brief

## Mandate

Build Satelle 2 from first principles in `orbelle/satelle.2`. Optimise for
quality at the source, unattended normal work and the simplest mechanism that
works across factories. The original objective remains authoritative through
decomposition, integration and release. A green backlog is not a product.

The development agent owns implementation decisions and delivery through the
initial release in this repository. Direct commits to `main` are permitted;
GitHub PR review is not required during this period. This is a bootstrap rule,
not the workflow every factory must adopt. Unit and integration tests are
required. Preserve organisation rules and person-only actions. No authority
is granted to alter existing factories, workspace bindings, protections or
production infrastructure, or to deploy over Satelle 1.x.

Use the first revision of [GOALS.md](GOALS.md) as the baseline. Only an
explicit owner decision changes an outcome, narrows its scope or removes it.
Record the decision, reason, old and new expectation in the same revision as
any approved change. Do not make a failing requirement disappear by changing
its test, cancelling a story or editing the checker. This restriction applies
to the acceptance standard; it does not require routine design approvals.

## Boundaries

| Responsibility | Owns | Does not own |
|---|---|---|
| Level 0 | Infrastructure, underlying authority and isolation | Development workflow |
| Level 1 | Machines, images, installed tools and operating environment | Production policy |
| Level 2 | Factory configuration, workflows, roles and gates | Infrastructure authority |
| Kernel | Generic enforcement, evidence and structural diagnostics | Domain decisions |
| Orchestrator | Scheduling, coordination, recovery and optimisation | Waiving obligations |
| Agent | Assigned work, detecting faults and proposing corrections | Certifying its own success |

The workflow is the authority within the limits of the authority granted to
it. The kernel must not be the workflow. A factory cannot grant itself rights
from another layer. A working connector is capability, not permission.

- **Kernel:** enforce declared transitions, gates, stops, evidence validity and
  authority. Expose enough state to diagnose a refusal and resume safely.
  Detect contradictions that can be proved from declarations.
- **Default substrate:** supply usable standard work for commissioning,
  intake, recovery, escalation and validating the complete objective.
- **Reusable packs:** supply optional domain checks, adapters and examples.
  A factory must explicitly select its policy. Local roles, thresholds, tools
  and provider rules must not become branches in kernel code.
- **Factory:** own local choices and overrides. Report suspect configuration
  with the location, consequence and smallest suggested correction.
  Distinguish a proven contradiction from an advisory or unused route.
  Never silently rewrite policy.

Prefer one generic mechanism and two different configurations as proof. Do
not build a second scheduler, approval service or release engine if declared
workflows and existing evidence suffice. Go is the starting toolchain, not a
requirement to reproduce 1.x internals, storage formats or command names.

## Normal work and abnormal work

Detect at the producing station. A known fault immediately prevents further
affected work, not just its final merge. Preserve the evidence and report
cause, scope, responsible role and permitted recovery. Continue unrelated
work. Review the cause, correct it at source and verify before resuming.
Repeated faults require a process correction and regression test.

Before interrupting a person, inspect the workflow, existing evidence and safe
remedies. Distinguish a **decision** (unsettled outcome), an **approval**
(reserved authority) and an **action** (only the person can perform it). One
viable solution can require approval or personal action. Do not manufacture
alternatives. Never infer a grant from credentials, silence or an old answer.

## Two workflows, two units of success

1. **Delivery in parallel, per story:** backlog → plan → code → unit tests →
   PR → approval. Return failed work to the responsible station. Approval
   identifies an exact change; it is not evidence of release.
2. **Shared CI/CD:** approved changes → merge candidate → integration tests →
   release. Bind evidence to the exact candidate, inputs and governing
   configuration. Isolate a proven failing change, send it back to coding,
   rebuild and retest the remainder. Do not guess a culprit in an interaction
   or infrastructure failure. Hold the affected candidate until resolved.

These are reference workflows for the product, not a GitHub requirement for
building this repository. Exercise them locally with a disposable forge and
release destination. Do not use live operator credentials in tests.

## Initial release

1. Use a clean checkout of the exact candidate. Compare the contract with its
   original revision and any authorised amendments. Record the commit, tool
   versions, configuration, test commands and artifact digest.
2. Run `make test` and `make release-check`. Capture each goal's observable
   result, including failure and recovery paths. No missing evidence, skipped
   outcomes, stale results or unresolved failures. Any candidate change
   invalidates the prior release evidence.
3. Have an independent evaluator (another agent is sufficient) rerun the
   candidate and challenge the evidence against every original goal. Include
   a negative control: remove a required input or invalidate an approval and
   observe refusal. Record discrepancies and return failures for correction.
   This is outcome validation, not a GitHub PR approval.
4. Publish only the demonstrated candidate in this repository. Include the
   result per goal, independent verdict, reproducible commands, limitations,
   compatibility and rollback notes. Never label a bootstrap as a release.
   Existing factory adoption and post-bootstrap governance are separate
   decisions. Do not assume indefinite direct-to-main authority.
