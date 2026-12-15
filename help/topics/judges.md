Judges: independent review by an agent of another model family, from an ordered roster.

MECHANISM

A judge gate launches a panel from its roster with the rubric skill, the item, the diff and the evidence, never the
performer's conversation. The first legal roster entry judges: a family different from every performer's on the
workflow, installed, not waiting on a quota reset. When it reports quota or cannot launch, the next legal entry
judges at once and no round is counted (infrastructure is not a verdict). A returned verdict is final for the round.
Run satelle judge ID once from the control repository after presentation at a review station. It prints JSON
with result pass, reject or wait and the gate evidence. A station may include checks. Observe logs the
hypothetical return or hold and advances; enforce returns until the Nth rejection (rounds=N), then holds.
A wait keeps the same presentation and spends no round. The driver owns retries and any later landing.

The first line is exactly APPROVED (alone) or CHANGES_REQUESTED followed by one or more lines:

    CHANGES_REQUESTED
    untested-path src/status.go:32 AC1,AC2 introduced No test covers an expired lease.

Each line is ID FILE:LINE CRITERIA SCOPE TEXT. Use rubric IDs (others are unclassified), repository-relative
paths without whitespace, positive line numbers and comma-separated acceptance IDs. Scope is earlier,
introduced or unchanged. The prompt includes the story sections, labels and numbered criteria. When
the ledger has numbered the story's criteria, citing an unknown ID makes the verdict malformed.
From round two the prompt includes the last findings and rework diff. Satelle
moves unchanged findings into a new story; if nothing remains the gate passes.

Headless launch takes argv from the applied policy. Only {prompt} (one argument; otherwise stdin), {session}
(a fresh ID) and {settings} are expanded for reviewers; validate rejects other placeholders such as {model}. Return
the verdict on stdout only. A verdict file beside the checkout is tampering and waits without a retry. A malformed
reply gets one fresh retry; a second malformed reply waits on that gate without consulting another reviewer.
Exit 75 signals quota; optionally print SATELLE-WAIT quota 2030-01-01T00:00:00Z or SATELLE-WAIT busy
with the reset time. Launch failure, timeout and quota try the next legal reviewer. Each gate.result
records reviews with prompt, context and raw output blob digests, including failed attempts.

Before launching any reviewer, Satelle compares the revision's harness wiring with the applied policy.
Changed wiring or tracked .satelle/runtime files cause a launch wait, even in observe mode. For Claude,
Satelle supplies --setting-sources user and inline --settings with hooks pinned to the running Satelle
binary. Omit those flags from launch or use --settings {settings} for the applied settings.

FORMAT: [rosters] in agents.toml; the gate names roster, skill, panel and combine.

~~~toml
# .satelle/agents.toml
[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}"]

[agents.gemini]
harness = "agy"
family = "google"
launch = ["agy", "-p", "{prompt}"]
read_only = true

[agents.grok]
harness = "grok"
family = "xai"
launch = ["grok", "-p", "{prompt}"]
read_only = true

[rosters]
code-review = ["gemini", "grok"]
~~~

~~~toml
# .satelle/gates.toml
[gates]
review = { kind = "judge", skill = "code-review", roster = "code-review", panel = 1, combine = "all" }
approve = { kind = "approval", role = "reviewer" }
~~~

Approval requires a separate verdict from an agent holding the role at the hub, never a person.
Specify roster and skill or inherit the companion judge's. Without a companion, a role-named roster
or, failing that, the declared agents in name order are filtered by family and role.

    # .satelle/skills/code-review.md front matter
    +++
    rubric = ["acceptance-unmet", "scope-creep", "untested-path", "unsafe-change", "unclear"]
    +++

DIAGNOSTICS

Error: a roster that cannot fill the panel outside the performers' families ("independent judgement is
impossible"); an approval gate lacking an independent reviewer agent in the roster ("the approval cannot run",
cannot be accepted away); an undeclared agent in a roster; a reviewer launch template using an unexpanded
placeholder such as {model}. Advisory no-independent-check: performers' work reaches no judge of another family.
A same-family-only roster is also an error that cannot be accepted away.
Ask the user which harnesses of another family are installed before choosing a roster.

STATUS IN THIS BUILD: cold headless review only; long sessions, forge posting and landing are not run here.
