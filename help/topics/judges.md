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

An approval gate's reviewer approves with APPROVED followed by one line per frozen criterion, in order:

    APPROVED
    AC1 gate:unit the holder test passes on this revision
    AC2 cmd/satelle/status.go:42 a free story prints no holder

Evidence is gate:NAME (a recorded result of another gate on the presented revision, never the approval gate itself), test:NAME (a test in the revision) or FILE:LINE
(a line of a file the diff base..revision changes). A missing criterion or evidence that does not exist makes the
verdict malformed, and it is asked again. The approval is the gate's ledger record (approval.recorded): each
criterion's evidence, the level, the approver's agent and family, and workflow_followed, every gate on the stations
since the last worktree station with its result for the presented revision. A gate result missing, stale (another
revision, policy or gate digest) or failed in enforce mode, a station skipped by a command, or a garbled RISK line is
a process failure: the highest declared level and its at_approval action apply, and with no [risk.levels] the
approval is refused and the item held (resume cause process). A member's pr command keeps the pull request as a record
of the approval (SATELLE_PR_ACTION open, then close once the release train lands it); no forge review is read.
From round two the prompt includes the last findings and rework diff. Unchanged
findings are deferred; if nothing else remains the gate passes. A rejected story returns with them; a passed one
raises one follow-up per finding once it lands (satelle help workflows).

Headless launch takes argv from the applied policy. Only {prompt} (one argument; otherwise stdin), {prompt_file},
{session} (a fresh ID) and {settings} are expanded for reviewers; validate rejects other placeholders such as {model}.
Size rule: a {prompt} argument over the reviewer's max_arg_bytes (unset: 98,304 bytes on Linux, which refuses one
argument of 128 KiB, and 24,576 bytes where no value is verified; the review prompt embeds the diff), or an argv
and environment over the host's ARG_MAX, is not passed inline: Satelle writes the full prompt to a private file
(mode 0600, beside the read-only checkout, removed when the session ends) and {prompt} becomes a short pointer
naming that absolute path, telling the reviewer to read it completely, follow it exactly and print only the
verdict; the attempt's start records "prompt by file: N bytes over max_arg_bytes M". A launch over ARG_MAX even
with the pointer, or a review prompt over the reviewer's max_prompt_bytes, is never launched and never cut: the
reviewer is passed over (an attempt with cause size, naming the total, the limit and
the three largest parts, cooling nothing) and the roster moves to its next legal entry. Every attempt records its
start: the bytes of each part (constitution, skill, story, findings, diff, rest), the total and the bytes of the
argv with the environment. {prompt_file} always expands to
that file's path, for a harness that takes a file (with it and no {prompt}, nothing goes to stdin). The recorded
prompt evidence is always the full prompt, never the pointer. A smaller {prompt} is passed inline, byte for byte. Return
the verdict on stdout only. A verdict file beside the checkout is tampering and waits without a retry. A malformed
reply gets one fresh retry; a second malformed reply waits on that gate without consulting another reviewer.
Exit 75 signals quota; optionally print SATELLE-WAIT quota 2030-01-01T00:00:00Z or SATELLE-WAIT busy
with the reset time (also rate-limit, expired or auth). A reviewer that fails with that first line, or with
output matching its [agents.X.unavailable] output patterns, is unavailable for that cause. Launch failure,
timeout and quota try the next legal reviewer. Every attempt that gave no verdict is recorded as
agent.unavailable with the attempt (a ledger's earlier judge.unavailable events are read as the same state):
one agent has one quota whether it performs or judges, so a quota, rate limit, expiry, refused credential or
unrunnable program cools the agent for performer stations too (satelle help workflows), while a timeout or a
malformed verdict cools nothing. A review skips an agent until a known reset, whichever role reported it, and
asks an agent cooling only for its cooldown again at its next run (the roster fallback). A roster entry is
followed in place by its declared backups (backup = [...] in agents.toml; a backup's own backups are not
followed): a backup is asked only when its entry gives no verdict (cooling, unavailable), fills only its entry's
seat on a panel, and must be legal as any entry is, so a backup of a performer's family is dropped. Family is
the model's, not the harness's: gemini-grok (the grok CLI running a Gemini model, family google) reviews a
claude performer's work. The verdict's review attempt records fallback = true and instead_of naming the entry,
as does its agent.selected. Each gate.result
records reviews with prompt, context and raw output blob digests, including failed attempts. A wait that repeats
unchanged (same gate, cause and reset, no new vote) is retried but recorded once, and serve's log line names the
cause and reason. When every reviewer tried failed to exec for a reason a retry will not change (argument list too
long, executable not found or not executable, or a start over max_prompt_bytes), serve records it once and holds the item with obligation launch and
the reason (satelle status, satelle show, tui); it resumes when the applied policy, the satelle binary or the
agent's executable changes, or when a person runs satelle unpark ITEM.

Concurrent station reviews: a station's judge and approval gates (cold-review and approve, say) are independent
verdicts on one presentation, so they run concurrently and the station takes one review's latency, not their sum.
Their reviewer sessions are bounded by [driver] max_reviewers in satelle.toml (sessions at once on this host,
across every review the driver runs and across a station's gates; 0 or unset: the default, 2) and by each
roster agent's max_parallel (unset: no per-agent bound). With max_reviewers = 2
and two eligible agents, or one whose max_parallel is unset or at least 2, both gates' sessions run at once; with
max_reviewers = 1 or a sole agent at max_parallel = 1 they run one at a time. A quota or cooldown reset one gate's
reviewer reports is seen by its sibling. The results are recorded together, in the station's declared gate order,
whichever finishes first. Reviewers never take a performer slot ([driver] max_parallel): coding sessions are
dispatched while reviews run, and a story ready for review beyond max_reviewers waits without taking one.

Before launching any reviewer, Satelle compares the revision's harness wiring with the applied policy.
Changed wiring or tracked .satelle/runtime files cause a launch wait, even in observe mode. A changed
.claude/settings.json is accepted only when it and .satelle/harness/claude.manifest are exactly what the revision's
own policy generates and its other settings are unchanged; otherwise the wait names the file and the first differing
rule. A member other than the control repository is compared with its own main at the candidate's merge base, never
with the control's wiring: wiring the member's main already tracks passes unchanged, a candidate that adds or changes
a wiring file waits naming it, and one that removes a file passes only when the writing station's scope allows that
path. For Claude,
Satelle supplies --setting-sources user and inline --settings with hooks pinned to the running Satelle
binary. Omit those flags from launch or use --settings {settings} for the applied settings.

Risk assessment (gate kind assess, at a workflow's start station). Once a raised story passes its shape gate it
waits in the inbox, assessing, until a cold read-only judge rates it: the first legal entry of the gate's roster of a
family other than every performer family the workflow can dispatch and other than the raising agent's. Its prompt
holds the assess skill, the story and its criteria, the member's constitution and the paths of the story section
the skill's front matter names (paths = "Files likely touched"); it runs in a clean checkout of the member's main at
a recorded base. The skill's front matter declares levels (ascending) and factors. Reply on stdout with:

    RISK high rewrites the ledger chain
    blast-radius high every factory's ledger
    validation normal integration tests replay the chain
    FINDING split the chain migration from the reader change

The kernel records risk.assessed. No RISK line, an undeclared level or factor, a missing factor or text that does
not parse is the highest level, named as a workflow failure; quota or a failed launch is a wait, as for any judge.
The workflow's [risk.levels.LEVEL] says what follows: at_raise = "return" returns the story to the inbox with the
findings (satelle story revise sends a revision to be assessed again), "proceed" places it, and selection raises the
effective risk. An approval gate whose skill declares the same levels asks its reviewer for a first line
RISK LEVEL REASON; that level decides over the one at raise, and at_approval = "andon" (request = a policy of mode
approval) opens an Andon request for the exact revision and waits for a person's answer. satelle show ITEM and
satelle status list each assessment.

FORMAT: [rosters] in agents.toml; the gate names roster, skill, panel and combine.

~~~toml
# .satelle/agents.toml
[agents.claude]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]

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

An approval gate that names its own skill on a station with no judge gate is the station's code
review as well as its approval: one
reviewer session per round is given the diff, the checks and the frozen criteria as a judge is, and
returns its findings (a reject returns the story) or the approval. A station whose only review gate is
such an approval is valid and counts as the independent review. A role-only approval, skill inherited
or none, and any approval beside a judge gate, decide on the station's evidence and are not a second
code reviewer. A weakening report still
asks either for a second, independent approver.

    # one review per round
    approve = { kind = "approval", role = "reviewer", skill = "code-review", roster = "code-review" }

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
