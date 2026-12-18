# Satelle 2 specification: appendix

Companion to [SPEC.md](SPEC.md). Section numbers refer to SPEC.md.

## Appendix A. File formats

### A.0 Repository layout (section 5)

Control repo (a single repo is the same, with itself as member self):

    .satelle/satelle.toml            tracked  name, hub, mode, members (origin, main, commands), jidoka, packs
    .satelle/agents.toml             tracked  harness launch commands, families, judge rosters
    .satelle/gates.toml, requests.toml, constitution.md, principles/*.md, workflows/*.toml   tracked
    .satelle/skills/<name>.md        tracked  (or skills/<name>/SKILL.md with scripts); scripts/ for named commands
    .satelle/members.local.toml      local    member checkout and worktree paths on this host
    .satelle/hub.local.toml          local    hub URL override and token file path for this machine
    .satelle/runtime/                local    replica, leases, outbox, blobs, context, logs; on the hub host, the ledger
    .claude/settings.json, .grok/hooks/satelle.json, .pi/extensions/satelle.ts, .cursor/hooks.json   tracked shims

Member repo: .satelle/factory.toml (tracked: factory = "<control repo origin>", hub = "<URL>"), .satelle/.gitignore
and the harness shims. Members carry no workflows, skills or ledger.

### A.1 Repository declarations (sections 4, 5)

    # satelle.toml after a blank satelle init
    name = "my-repo"
    mode = "observe"
    [members.self]
    origin = "git@github.com:me/my-repo.git"

    # satelle.toml of satelle-2-factory
    name = "satelle-2-factory"
    hub = "https://factory-host.lan:7443"    # omit on a single machine: the CLI opens the local store
    mode = "observe"                         # default; overridden per workflow, station, gate, [hooks.<harness>]
    packs = { jidoka-delivery = "1.0.0", release-train = "1.0.0", kaikaku = "1.0.0", andon = "1.0.0" }

    [members.self]
    origin = "git@github.com:orbelle/satelle-2-factory.git"
    [members.satelle-2]
    origin = "git@github.com:orbelle/satelle-2.git"
    main = "main"
    default_workflow = "delivery"
    [members.satelle-2.commands]            # named commands, run with sh -c in a worktree
    test = "go test -race -count=1 ./..."
    vet  = "go vet ./..."
    integration = "go test -race -count=1 -tags integration ./..."
    pr   = ".satelle/scripts/pr.sh"          # open or update the story's pull request (gh pr create / gh pr edit)
    land = ".satelle/scripts/land.sh"        # open and merge the release pull request as the landing identity

    [hooks.claude]
    mode = "observe"                         # promoted per harness (SPEC 10.2)

    [jidoka]
    repeat = 2                               # same fault signature twice in window opens a correction
    window = "14d"
    refusals = 3                             # refusals in one lease before a fault (enforce only)
    correction = "correction"                # workflow for correction items; unset: advisory no-process-route

    [principals.claude]                      # granted by satelle factory setup, as the owner; reviewed like any process change
    kind = "agent"                           # agent or person (a person may add os_user)
    roles = ["developer"]                    # builtin (operator, intake, driver, probe) or a station, gate or request role
    [principals.gemini]                      # owner is never declared: an agent never holds it, a person gets it at the hub
    kind = "agent"
    roles = ["reviewer"]

    # members.local.toml (machine-local, written by satelle member add)
    [members.satelle-2]
    checkout  = "/home/bob/Development/orbelle/satelle-2"
    worktrees = "/home/bob/Development/orbelle/satelle-2-wt"

    # hub.local.toml (machine-local)
    token_file = "~/.config/satelle/tokens/satelle-2-factory"
    host = "build-box"                       # optional: the host a joined serve records at the hub (default: hostname)

    # factory.toml in a member (tracked)
    factory = "git@github.com:orbelle/satelle-2-factory.git"
    hub = "https://factory-host.lan:7443"

    # agents.toml: a pool, and how sessions start (command lines illustrative; doctor --live checks them)
    [launchers]
    default = "hc"                           # hc: Herdr's hc run, an attachable and restartable terminal; or "headless"
    fallback = "headless"                    # used when no manager is installed or hc fails
    hc = ["hc", "run", "--name", "{session}", "--", "{launch}"]
    [agents.claude]
    harness = "claude"
    model = "sonnet"
    family = "anthropic"
    cost = "medium"                          # relative: low, medium, high
    suited_to = ["plan", "code", "recover"]  # task types a station may declare
    max_risk = "medium"                      # highest effective risk this agent may take
    max_parallel = 4
    launch = ["claude", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]
    max_arg_bytes = 98304                    # largest {prompt} argument; unset: the host's built-in value
    max_prompt_bytes = 400000                # largest start this agent takes; unset: no limit
    [agents.gemini]
    harness = "agy"
    model = "pro"
    family = "google"
    cost = "medium"
    suited_to = ["review", "screen"]
    max_risk = "high"
    launch = ["agy", "-p", "{prompt}"]
    read_only = true
    launcher = "headless"                    # per agent override
    [agents.grok]
    harness = "grok"
    model = "grok-code"
    family = "xai"
    cost = "low"
    suited_to = ["review", "screen"]
    max_risk = "medium"
    launch = ["grok", "-p", "{prompt}"]
    read_only = true

    [selection]                              # effective risk (SPEC 22.3 decision 1)
    escalate_on_rework = true                # each rejected round that returned the item raises it a level
    [[selection.risk]]                       # rules raise an item's risk; every condition must hold
    when = { member = "satelle-2-infra" }    # keys: member, category, kind (a name or a list), tags_any (a list)
    risk = "high"
    [[selection.risk]]
    when = { tags_any = ["surface:kernel", "surface:hub", "surface:auth"] }
    risk = "high"

    [rosters]                                # ordered; the first legal entry judges (SPEC 12.2)
    code-review = ["gemini", "grok"]
    screener = ["grok", "gemini"]
    [judges]
    session = "cold"                         # cold (default): a fresh session; "long": a long-running reviewer, weaker

Selection (SPEC 8.2): a station declares task and risk (or pins agent). The effective risk is the highest of the
station's, the story's own (A.2) and every matching [[selection.risk]] rule's (rule N is selection.risk[N], from 0);
with escalate_on_rework, each rejected round recorded at a station whose return is this one raises it one more level,
up to high. Nothing lowers it below the station's. The eligible agents are those suited to the task,
with max_risk at least the effective risk, installed, under max_parallel, and (for judges and approvers) of a family other
than every performer's; the cheapest wins, then the least recently used. The driver records agent.selected with the
station, task, the effective risk, risk_from (the source that set it: station, story or selection.risk[N], with
" + rework" when escalation raised it), risk_parts (every part considered), the candidates with the reason each was dropped, the choice and the rule. An empty set is a wait,
never a silent fallback to another family. A pinned agent stands, with the effective risk recorded; one whose
max_risk is below it is a wait with that reason. The session is named item-epoch so the operator can find it with hc.
Backups, unavailability patterns, cooldowns and probes are in SPEC 22.3.

Start limits. A start is every byte a launch delivers: the constitution, the principles the skill names, the
skill, the story, a rework's findings, a resume's log tail and the rest (a reviewer's start counts the diff as
its own part). max_arg_bytes and max_prompt_bytes are positive integers; validate errors at
agents.NAME.max_arg_bytes or agents.NAME.max_prompt_bytes on zero, a negative or a non-integer value. Unset,
max_arg_bytes is the host's built-in value: 98,304 bytes on Linux (three quarters of MAX_ARG_STRLEN 131,072,
measured 2026-12-16) and 24,576 bytes on an OS with no verified value (macOS and Windows today: under Windows'
32,767-character command line); unset, max_prompt_bytes sets no limit. The built-in table holds only verified
values, each with its source: Linux MAX_ARG_STRLEN 131,072 (measured) and grok's --system-prompt-file 512 KiB
(documented). A {prompt} argument over max_arg_bytes, or an argv and environment over the host's ARG_MAX (a
quarter of RLIMIT_STACK on Linux; unverified elsewhere, so not checked), sends the full start to the prompt file
and {prompt} becomes the pointer ("prompt by file: N bytes over max_arg_bytes M"); a launch that is over ARG_MAX
even with the pointer is not launched. A start over an agent's max_prompt_bytes is never launched and never cut:
a performer is dropped for the item ("start N bytes over max_prompt_bytes M" in agent.selected) and selection
goes on; a reviewer is passed over (its attempt recorded with cause size, cooling nothing) and the roster moves
on. With no agent left the item holds with obligation launch, naming each agent, the total, the limit and the
three largest parts; satelle unpark or a change to the applied policy releases it. agent.selected, session.launch
and every review attempt record start: parts, total, exec (the bytes of the expanded argv with the environment)
and delivery. Validate errors, at the member's constitution, when an agent that would receive a member's
constitutions (a performer of a station or an entry of a roster that member's workflows use) has a
max_prompt_bytes below the factory's and the member's constitution plus the largest skill and its principles it
takes there, and advises tight-start when that leaves under a quarter of max_prompt_bytes (satelle advisory
accept). satelle doctor --agents lists each agent's limits (declared, built-in or unverified default), the
largest start it would take now (a performer's at a station it performs, a reviewer's at a review station with a
current presentation) with its parts and headroom, warns under 10% headroom and fails a start that
would be refused.

Principals are not in any tracked file. The hub holds them, and a person sets them with satelle principal add
(person, OS user, roles; agent principals with roles such as developer, planner, intake, reviewer and screener; one
token per principal per machine). The reviewer agent principal (here grok, family xai) holds role reviewer, so it
approves claude's work; its forge token, used only by the driver to post its approvals, and the landing identity's
forge token live on the serve host and are placed by a person (credentials, SPEC 21).

    # gates.toml and a workflow: risk assessed after raise and at approval (SPEC 22.3 decision 6)
    [gates]
    risk = { kind = "assess", skill = "riskelle", roster = "assessors", panel = 1 }

    # workflows/delivery.toml
    [stations]
    backlog = { gates = ["story-shape", "risk"], return = "backlog", rounds = 2, next = "code" }
    [risk.levels.normal]
    at_raise = "proceed"                     # place the story
    at_approval = "proceed"                  # advance on the agent's approval
    [risk.levels.high]
    at_raise = "return"                      # back to the inbox with the findings: redo or split
    at_approval = "andon"                    # an Andon approval request for the exact revision
    request = "risky-approval"               # a requests.toml policy of mode approval
    selection = "high"                       # raises the effective risk (source assessment)

    # skills/riskelle.md front matter: levels ascending, the factors each verdict rates, the story section of paths
    +++
    levels = ["normal", "high"]
    factors = ["blast-radius", "validation"]
    paths = "Files likely touched"
    +++

### A.2 Story file

    +++
    title = "Report lease holder in status"
    member = "satelle-2"
    risk = "high"
    +++
    ## Intent
    Operators can see which agent holds each story.
    ## Acceptance
    - Given a leased story, when I run satelle status, then holder, station and epoch are shown.

Keys: title (required); member (default self; declared in satelle.toml before the first apply, in the applied
policy after it); workflow (optional: else the member's
default_workflow, else the only workflow of the item's kind); origin (for example bootstrap, SPEC 20); id (minted
and written back by story new, never chosen by the file); state and revision (only state = "done" with the landed
commit, only with origin = "bootstrap", only by the owner); category and tags (labels; the kind's shape may list the
allowed ones); risk (optional: low, medium or high; it raises the effective risk an agent must be allowed at every
station of the story and never lowers it below a station's, A.1; any other value is refused by story new). Unknown
keys are refused. ## Intent and ## Acceptance become fields and the whole body is kept.
story new records the file's repository path and a digest of its content without id, refuses a file whose id, path
or content is already in the ledger, and writes the minted id into the front matter; with [stories] keep_files =
false in satelle.toml it writes no id and removes the file from the working tree, and satelle serve removes a done
or cancelled story's file from the control checkout, recording story.file.removed with the path. Story ids are minted by
Satelle only: a file whose id the ledger lacks, or whose id is malformed, is refused (exit 1, nothing recorded)
and its id line must be removed. The tracked story directory (.satelle/stories) holds active and
backlog stories: satelle story archive [--dry-run] [--raised] [ID...] deletes from the working tree the files of done and
cancelled stories that still hold their story (its id, or content matching the recorded digest), one line per
file, writing nothing to the ledger (the person or the orchestrator commits the removal), and with --raised the
files of open stories too; satelle story export
ID [--out FILE] writes a story file from the ledger (front matter, the body as raised, or each field as its
section with criteria numbered) that parses back to the item's fields and criteria. A path stays raised after
its file is archived: story new refuses a new file there, naming the archived item. doctor reports finished
stories' files still present as an advisory.

### A.3 The jidoka-delivery workflow and gates (sections 6, 11, 12)

    # workflows/delivery.toml: Backlog -> Plan -> Code -> Unit tests -> PR -> Approval, rework to Code
    name = "delivery"
    kind = "story"
    prefix = "sto"
    version = 1
    start = "backlog"

    [stations]
    backlog = { gates = ["story-shape"], next = "plan" }    # a malformed story holds: advisory no-return-path
    plan = { role = "planner", task = "plan", risk = "low", skill = "plan", outputs = ["plan"], next = "code" }
    unit = { gates = ["unit", "vet"], return = "code", rounds = 3, next = "pr" }
    pr = { action = "rebase", command = "pr", gates = ["unit", "vet"], return = "code", rounds = 2, next = "approval" }
    approval = { gates = ["cold-review", "approve"], return = "code", rounds = 3, next = "approved" }
    approved = { wait = "candidate", next = "done" }       # release-train's approved-prs selects from here
    done = { terminal = true }

    [stations.code]
        role = "developer"
    task = "code"
    risk = "medium"                          # Satelle selects the agent from the pool; agent = "claude" pins one

    skill = "coder"
    worktree = true
    scope.write = ["**"]
    scope.deny = [".satelle/**", ".claude/**", ".grok/**", ".pi/**", ".cursor/**"]
    commands = ["test", "vet"]
    gates = ["scope"]
    return = "code"                          # rework: a rejected presentation comes back with its findings
    rounds = 3                               # rejected presentations before a fault
    next = "unit"

    # gates.toml
    [gates]
    story-shape = { kind = "check", builtin = "fields", fields = [
      { field = "intent", op = "present" }, { field = "acceptance", op = "matches", value = "(?m)^- Given .+ when .+ then " } ] }
    scope = { kind = "check", builtin = "scope" }              # git diff base..revision within the station scope
    unit = { kind = "check", command = "test", timeout = "15m" }
    vet = { kind = "check", command = "vet" }
    cold-review = { kind = "judge", skill = "code-review", roster = "code-review", panel = 1, combine = "all" }
    approve = { kind = "approval", role = "reviewer" }         # a reviewer agent of another family; never the operator
    [needs]
    unit = ["go"]

    # The risk default (pack version 3.0.0, delivery version 3; amended 2026-12-18, sto_e81eb55e)
    backlog = { gates = ["story-shape", "risk"], return = "backlog", rounds = 2, next = "code" }
    update = { action = "rebase", gates = ["unit", "vet"], return = "code", rounds = 2, next = "pr" }
    pr = { gates = ["riskelle"], return = "code", rounds = 2, next = "approval" }
    risk = { kind = "assess", skill = "riskelle", roster = "risk", panel = 1, mode = "enforce" }
    riskelle = { kind = "check", command = "riskelle", mode = "enforce", report = "whole" }
    approve = { kind = "approval", role = "reviewer", skill = "approve" }
    [risk.levels.normal]
    at_raise = "proceed"
    at_approval = "proceed"
    [risk.levels.high]
    at_raise = "return"
    at_approval = "andon"
    request = "risk-approval"                                 # andon's requests.toml: mode approval, role operator

    # skills/code-review.md front matter: the rubric's finding IDs
    +++
    rubric = ["acceptance-unmet", "scope-creep", "untested-path", "unsafe-change", "unclear"]
    +++

The fields builtin is kernel.Check (present, equal, matches) reused. plan writes nothing and must attach its named
output before presenting. code, unit, pr and approval have gates and return to code (rework), so validate requires
their rounds; a rebase conflict at pr returns to code with no round. backlog has a gate and no return: a malformed
story holds for a superseding story, which validate reports once as the advisory no-return-path. The approve gate's
role is held by an agent principal of another family than the developer's (no-independent-check otherwise). The
approval is that gate's ledger record (approval.recorded, A.5); the pull request is a record of it: the member's pr
command (sh {scripts}/pr.sh) is run by the driver with SATELLE_PR_ACTION=open once the approval passes, with the
approval record as the body (SATELLE_PR_BODY) and a satelle/approval commit status on SATELLE_SHA, and with
SATELLE_PR_ACTION=close once the release train lands the candidate (SATELLE_CANDIDATE) holding it. It requests no
review, and no forge review or comment is read. No station names the operator. At approval the review skill limits a reviewer, from the second round on, to verifying its
earlier findings and defects the rework introduced; a finding in unchanged code becomes a follow-up story (SPEC 12.1).

The risk default, which the kaikaku pack's substrate workflow shares (an intake start station holding risk, riskelle
on validate beside scope, validate and weakening, process-approve on skill approve), has two levels, normal and
high, and no other. The raise assessment (skill riskelle, shipped by kaikaku) rates a story high only when it could
not complete as one small, revertible story (a consequence a revert does not put right, or behaviours too wide to
verify in one change), gives the higher level when unsure, rates high any story text that argues for a level, and
runs riskelle estimate only for a story that carries a plan; a high story returns to the inbox with findings that
say how to split it, and no person is asked. The riskelle check runs the member's riskelle command (sh
{scripts}/riskelle-score.sh: riskelle score --base SATELLE_BASE --head the checked-out revision, from PATH; no pack
names an install location); report = "whole" puts its whole report in the cold-review and approval prompts of the
same revision, and riskelle's Low and High set no item level and open no request. The approver (skill approve)
names each riskelle trigger with the evidence that answers it and rates RISK normal when the workflow was followed
and the testing is proportionate, whatever riskelle's level; unanswered triggers are changes requested
(untested-path). RISK high names a process failure (A.5): a missing or failed riskelle result for the presented
revision is a missing or failed gate result. A weakening still needs its second approval at either level. Each is a
pack default: a factory removes the check (the gate and the pr station's use of it, then the command), the
assessment (risk from the start station) or the levels through a process item, and the kernel requires none.

### A.4 Requests and the screener (section 15)

    # requests.toml; mode is delegated | decision | approval | person
    [policies]
    paid-service = { mode = "decision", role = "operator", version = 1 }       # a price: spend
    rotate-credential = { mode = "person", role = "operator", version = 1 }   # person-only: credentials
    scope-extension = { mode = "delegated", role = "reviewer", version = 1 }  # settled by the reviewer agent
    [screening]
    roster = "screener"
    forward = ["price", "authority", "person"]   # default: only these reach the operator; the rest is settled
    open_cap = 3
    rounds = 2

    # a request file, raised with satelle ask --file req.toml (item, revision and asker come from the lease)
    kind = "decision"                        # decision | approval | action
    policy = "paid-service"
    question = "Use a paid geocoding API (about USD 40 a month) for acceptance 2?"
    why_unsettled = "Acceptance 2 needs 5000 lookups a day; the free tier allows 1000. Spend is the operator's."
    checked = ["requests.toml: paid-service is a decision", "no answer in scope for sto_1a2b3c4d"]
    evidence = ["attachment:plan", "evidence:unit@9f2c"]
    [[options]]
    id = "paid"
    label = "Subscribe to the paid tier"
    consequence = "About USD 40 a month; acceptance 2 met as written."
    [[options]]
    id = "cache"
    label = "Cache lookups and stay on the free tier"
    consequence = "No spend; one more story for the cache; acceptance 2 met up to 1000 new addresses a day."

An approval has no options; an action names what the person must do and the receipt expected.

### A.5 Evidence and verdicts (section 12)

    {"seq":1042,"prev":"sha256:8e1c…","item":"sto_1a2b3c4d","station":"unit","gate":"unit","kind":"check",
     "result":"reject","findings":[{"id":"TestLeaseHolder","text":"holder missing"}],
     "revision":"9f2c…","base":"41ab…","policy":"c03e…","gate_digest":"sha256:…",
     "actor":"satelle","actor_kind":"satelle","host":"factory-host","command":"go test -race -count=1 ./...",
     "exit":1,"output":"sha256:5d1e…","queued_ms":61000,"ms":48211}

    # a judge's verdict, on stdout as the last JSON object
    {"verdict":"reject","findings":[{"id":"untested-path","text":"No test covers an expired lease in status."}]}

A judge's evidence names, by digest, the exact prompt and context given (the rubric, item, diff, earlier findings, the
launcher and session name): {"prompt":"sha256:…","context":"sha256:…"}. A finding carries "scope": earlier,
introduced or unchanged; from round two an unchanged finding raises a follow-up story and cannot reject.

result is pass, reject or wait. A wait names its cause (quota, launch, busy, queue) and, when known, the reset time.

An assess judge's verdict is lines, never JSON: RISK LEVEL [REASON], one FACTOR LEVEL REASON per declared factor, and
any FINDING TEXT. An approval whose skill declares levels starts its verdict with RISK LEVEL REASON. Each is recorded as

    {"op":"risk.assessed","item":"sto_1a2b3c4d","actor":"gemini","actor_kind":"agent",
     "evidence":{"moment":"raise","gate":"risk","workflow":"delivery","level":"high","reason":"rewrites the ledger chain",
      "factors":[{"name":"blast-radius","level":"high","reason":"every factory's ledger"}],
      "findings":["split the chain migration from the reader change"],"judge":"gemini","family":"google",
      "prompt":"sha256:…","context":"sha256:…","output":"sha256:…","policy":"c03e…","base":"41ab…",
      "inbox_revision":1,"sha256":"…","mode":"enforce","action":"return"}}

At approval the moment is approval and the event adds the revision and the station; defect and failure = "workflow"
name a verdict that did not parse; action is proceed, return, andon or rejected.

An approving approver's verdict is lines:

    RISK normal tested in depth at unit
    APPROVED
    AC1 gate:unit the holder test passes on this revision
    AC2 cmd/satelle/status.go:42 a free story prints no holder

Evidence is gate:NAME (a recorded result of another gate on the presented revision), test:NAME or FILE:LINE (a file the diff
base..revision changes, a line it has). The kernel
records

    {"op":"approval.recorded","item":"sto_1a2b3c4d","station":"approval",
     "evidence":{"gate":"approve","workflow":"delivery","station":"approval","revision":"9f2c…","base":"41ab…",
      "policy":"c03e…","approver":"gemini","family":"google","session":"…",
      "criteria":[{"id":"AC1","evidence":"gate:unit the holder test passes on this revision"}],
      "level":"normal","action":"proceed",
      "workflow_followed":[{"station":"unit","gate":"unit","result":"pass","mode":"enforce","revision":"9f2c…",
       "policy":"c03e…","gate_digest":"sha256:…","event":1042}],
      "process_failures":[{"cause":"stale","station":"unit","gate":"unit","detail":"recorded for revision 77aa…"}],
      "refused":""}}

A process failure's cause is missing, stale, failed, skipped-station, garbled-rating or untraceable-change (a train
step at merge naming the commits). With a level declared the risk.assessed event at approval carries the highest
level with failure = "process"; with none, refused names the causes and the item is held (resume cause process).

### A.6 The release-train candidate workflow (section 14)

    # workflows/release.toml: Approved PRs -> Merge candidate -> Integration tests -> Release
    name = "release"
    kind = "candidate"
    prefix = "cnd"
    version = 1
    start = "approved-prs"
    [stations]
    approved-prs = { action = "select", select = { kind = "story", workflow = "delivery", station = "approved", min = 1, max = 5,
                     max_wait = "2h" }, lock = "member", next = "merge-candidate" }
    merge-candidate = { action = "merge", next = "integration-tests" }  # a conflict returns that story to code, no round
    integration-tests = { gates = ["integration"], action = "isolate", extract = "code", return = "merge-candidate",
                          rounds = 3, next = "release" }  # extract failure: culprit to code, rebuild the rest, retest
    release = { gates = ["release-approve"], action = "land", command = "land", next = "done" }
    done = { terminal = true }

    # gates.toml additions
    integration = { kind = "check", command = "integration", timeout = "30m" }
    release-approve = { kind = "approval", role = "reviewer" }  # a reviewer agent of another family than the authors

min and max_wait apply to a fresh candidate only: with min = 3 (G22), a rebuild after an extraction, or a
replacement for a held candidate, goes ahead with the two stories that remain. An interaction or infrastructure
verdict holds the candidate (no extraction) and the driver builds a replacement. At release the land command
opens the release pull request candidate/<id> into main; the reviewer agent approves the tested candidate and the
driver posts that approval to the pull request under the reviewer's forge identity; the land command then merges it
as the landing identity under branch protection and closes the story pull requests it carries. The kernel verifies that main contains
the tested sha and tree before moving the stories to done. No person approves or merges. The id4me pack's land
command does the same on Azure DevOps.

With post-land stations (SPEC 26) the release workflow continues after land, and the delivery workflow's stories
wait at landed until the last of them passes:

    # workflows/release.toml, post-land stations
    release = { gates = ["release-approve"], action = "land", command = "land", unproven = 1, next = "deploy" }
    deploy = { action = "run", command = "deploy", environment = "fly-staging", rounds = 1,
               recover = "deploy-failed", next = "break-glass" }
    break-glass = { action = "request", policy = "break-glass", environment = "azure-prd",
                    act = "Run scripts/breakglass/{candidate}.sh from main at {sha} with your one-time code.",
                    receipt = "the run's id from the break-glass log", verify = "breakglass-verify",
                    expires = "24h", rounds = 2, recover = "break-glass-failed", next = "done" }
    deploy-failed = { action = "recover", route = "follow-up", next = "done" }
    break-glass-failed = { action = "recover", route = "decide", policy = "post-land-failure", rounds = 2, next = "done" }
    done = { terminal = true }

    # workflows/delivery.toml
    approved = { wait = "candidate", next = "landed" }
    landed = { wait = "landed", return = "code", next = "done" }

    # requests.toml
    break-glass = { mode = "person", role = "operator", version = 1 }
    post-land-failure = { mode = "decision", role = "operator", version = 1 }

A recovery route is decide, follow-up or revert; a request's receipt is evidence, never the one-time code.

### A.7 The tui frame (section 16)

The screen, from this frame:

    satelle-2-factory  policy c03e1a  observe  hub ok  mine
    [Activity] Approvals Flow
    1 running  1 waiting  1 held  1 approvals  650 parked  48 queued  700 done
      Story        Progress   i/n Station State r:round/rej !:would-refuse Who/Wait
    In progress (2)
    > sto_1a2b3c4d [##>.....] 3/8 code running r2/3 !1 claude@nuc 7f3a Report lease holder in status
      sto_9c41a0e2 [###>....] 4/8 unit waiting r0/0 !0 - unit: quota Correct process
    Held (1)
      sto_0b3f2d11 [###>....] 4/8 unit held r3/3 !0 - tests Doctor reports drift
        why: rounds; failed tests; round 3/3
    Approvals waiting (1)
      req_5d1e approval sto_9c41a0e2 Approve the plan?
    Next (5 of 48 queued)
      ...
      +43 more queued (satelle story list)

The screen is the operator's activity and schedule, never the whole backlog: work in progress (running sessions,
gates deciding, waits retrying), held items needing attention with their reason, waiting approvals, then the next
five queued stories (in-flight ones, placed past their first station or returned after a rejection, before the
backlog). Parked, done and the rest of the queue are counts. r is the round at the current station over the
rejections across the story, so a story returned to an earlier station still shows the rounds it spent.

The frame, one per change with satelle tui --json:

    {"factory":"satelle-2-factory","policy":"c03e1a","mode":"observe","hub":{"ok":true,"age_ms":400},
     "at":"2026-12-15T12:41:07Z","view":"mine",
     "ledger":{"schema":3,"hub_id":"hub_9ab978cf3aeb62bb","seq":1042,"head":"sha256:8e1c…"},
     "stories":[{"id":"sto_1a2b3c4d","member":"satelle-2","title":"Report lease holder in status",
       "state":"running","station":"code","round":2,
       "route":["backlog","plan","code","unit","pr","approval","approved","done"],"progress":0.25,
       "rejections":3,"who":{"agent":"claude","host":"nuc","session":"7f3a…"},"waiting":null,"would_refuse":1,
       "since":"2026-12-15T12:30:02Z"}],
     "approvals":[{"id":"req_5d1e","kind":"approval","item":"sto_9c41a0e2","question":"…","options":[],
       "screening":{"verdict":"forward","screener":"agent:grok","family":"xai"}}],
     "counts":{"running":1,"gates":0,"waiting":1,"held":1,"approvals":1,"parked":650,"queued":48,"done":700,"cancelled":0}}

A held story carries "hold":{"station","reason","parked","recovery"}: reason is the hold's evidence, a person's
text as given or a structured record reduced to its cause, failed gates and round (never its outputs); parked
tells a person's park from a hold needing an operator. counts held excludes parked. since is when a story's
current state began: its live claim, or else its last event other than would_refuse; a done or cancelled story has none.

ledger is not on the screen: it names the ledger schema, hub ID, sequence and head hash the frame was folded from,
so a reader can tell which head it saw. policy is the applied revision ("" before the first apply; the full commit ID in the frame, six characters on the screen). An unplaced story
is queued with station "" and route []; a cancelled item has state cancelled; a bootstrap story recorded as landed
is done. status --json prints one frame; until the mine view is built (stage 9) view is all.

### A.8 Pack manifest

    # packs/jidoka-delivery/pack.toml
    name = "jidoka-delivery"
    version = "1.0.0"
    description = "Backlog, plan, code, unit tests, PR, approval by a reviewer agent; rework to code; stops at source."
    requires = ["kaikaku"]                   # added together; validate advises no-process-route without it
    files = ["workflows/delivery.toml", "gates.toml", "skills/plan.md", "skills/coder.md", "skills/code-review.md",
             "scripts/pr.sh"]
    [[questions]]
    key = "test"
    prompt = "Command that runs the unit tests"
    [[questions]]
    key = "pr"
    prompt = "Command that opens or updates a story's pull request (default: scripts/pr.sh with gh)"
    [[questions]]
    key = "judges"
    prompt = "Installed harnesses of another model family, in order of preference"

Files use {{key}} placeholders. pack add refuses to overwrite a file it did not write and records the version.

### A.9 Auto-mode generation (section 9.6)

Source: the applied revision's stations and named commands (name, argv template, target kind); no text is scanned.

    // .claude/settings.json: only the marked keys are Satelle's; the manifest lists them
    { "permissions": { "allow": ["Bash(gh pr create *)", "Bash(git push -u origin story/*)"],
                       "deny":  ["Bash(git push --force*)", "Bash(git push * main)"] } }
    // .satelle/harness/claude.manifest: policy revision, each entry's station and command id, entry count, bytes
    // inline per launch: claude --settings '{"autoMode":{"environment":["$defaults","..."],"allow":["$defaults",
    //   "At the land station: gh pr merge <n> --squash --match-head-commit <sha> on the story's own approved PR."],
    //   "soft_deny":["$defaults","..."],"hard_deny":["$defaults","..."]}}'

Pushes to main are unconditional (permissions.deny and hard_deny; landing merges a pull request and never pushes main);
a merge into main at a station that names the command is soft_deny prose, because a permission rule cannot name a station.
A station command that matches the never-list fails generation, naming the station. The classifier reads autoMode only
from user, managed and --settings configuration, never project settings, hence the inline --settings. permissions.allow in
a project applies only once the workspace is trusted (deny applies at once). Settings are rewritten with sorted keys, so
a hand-ordered file is reordered on install, content kept. Rule text names the exact argv shape and station; no dates, task ids or "the user granted". Unconditional never-list
entries go in permissions.deny and hard_deny; "unless a station names it" entries go in soft_deny. Uninstall removes
only manifest-matched entries. Per harness:

Generated only for a harness the applied policy requires (an agent's harness or [orchestrator] harness; amended
2026-12-17, sto_f73d337c); what was generated for one no longer required is removed by manifest.
The agy and Grok rows were amended 2026-12-18 (sto_f9208b0f): Satelle generates orchestrator rules for them in each
CLI's own permission mechanism, runtime files only; workers and reviewers keep their agents.toml launch lines.

| Harness | Generated | Where | Orchestrator | Without equivalent |
|---|---|---|---|---|
| Claude Code | permissions allow/deny; autoMode inline | repo .claude/settings.json; --settings | runtime/harness/<policy>/claude-orchestrator.json, started by satelle orchestrate with claude --settings FILE --permission-mode auto | interactive sessions outside Satelle do not see autoMode |
| agy | orchestrator only: permissions allow/deny, command(bin args) and read_file(path) | runtime/harness/<policy>/agy-orchestrator.json, never a workspace file | that file, holding only permissions.allow (the orchestrator's commands, then [orchestrator.agy] allow) and permissions.deny (the never-list as command(...) and read_file(...)), started by satelle orchestrate with agy --settings FILE --mode auto --prompt-interactive CONTEXT, never --dangerously-skip-permissions | refuses hooks and unsandboxed(...); never-list entries no rule expresses are listed in agy-orchestrator.unenforced.json and named by install, orchestrate and doctor (SPEC plans no agy hook); workspace .antigravity/settings.json widening keys are reported |
| Cursor | allow/deny in .cursor/cli.json if verified | repo | not built (harness-04) | none until verified |
| Grok | orchestrator only: deny, allow and rules text in Claude's rule syntax | runtime/harness/<policy>/grok-orchestrator.json, passed as flags | that file (deny: the never-list's identical strings; allow: the orchestrator's commands, then [orchestrator.grok] allow; rules: the orchestrator context and the whole never-list as prose), started by satelle orchestrate with grok --permission-mode auto --deny RULE... --allow RULE... --rules TEXT, never --always-approve or bypassPermissions | entries no rule expresses are listed in the file and named as unenforced until the Grok pre-action hook (stage 15) exists; a user-level [ui] permission_mode of always-approve is warned of until doctor --live records the flag wins; project .grok/config.toml [permission] allow is reported |
| pi | none | none | not built (harness-04) | pre-action hook refuses the never-list |

The orchestrator file's autoMode environment, allow, soft_deny and hard_deny each start with "$defaults"; [orchestrator]
allow and soft_deny in satelle.toml are appended after the generated entries, in order, within the 8 KB prose bound;
its hard_deny and permissions.deny equal the worker file's (kernel.NeverDeny and kernel.NeverProse).

doctor, per station command: render sample argv; verdict pass, would-prompt, blocked or unverified, with the
deciding rule (deny wins; allowed and denied is an error); reach check (hash of rules visible to an outside session);
staleness (revision, cap, overlapping hand entries reported, never deleted). doctor --classify (opt-in, costs model
calls) runs each command through claude -p in a throwaway auto-mode session.

## Appendix B. Gap table

Checked against the current tree (kernel/, factory/, cmd/satelle/, pool/, worker/, substrate/).

| Section | Exists in the current Go code | Must be built or changed |
|---|---|---|
| 3 Compiled process | substrate/delivery embeds a workflow.json and Validate enforces its action order; factory/story.go implements plan, code, unit, propose and approve actions; Config.Substrate selects delivery or workflows | Move both into packs as files. Keep the mechanisms they use. The kernel ships no workflow. |
| 3, 7 Ledger | factory/store.go: whole-state snapshot (state.json), flock, atomic rename, Sequence; schema 2 (store.go:21); events store actor, operation, subject, station and evidence, but no actor kind, session or host (types.go:73-76) | Schema 3: prefixed IDs, actor kind, session, host, event hash chain; items by declared kind. A factory runtime's ledger in SQLite (runtime/ledger.db: events, head and meta tables, compare-and-append on the head row, append-only triggers; factory/sqlitestore.go), state.json moved only by satelle ledger migrate --to sqlite (until then the file store, unchanged); satelle-server's volume keeps state.json (SPEC 22.4 decision 6, amended) |
| 4 Blank install, help, packs | cmd/satelle/project.go finds .satelle and inits blank state; no help topics or packs | Blank init as 4.1; context and session.seen hooks; help topics; pack list/show/add; Jidoka/Kaikaku advisories |
| 5 Layout | factory.json loading | Package policy: TOML at a Git revision; members, members.local, factory.toml, hub.local |
| 6 Workflows, gates | kernel: Flow, Station, Validate, Diagnose (validate.go:18-58), GuardRoute, Require; Check is a field predicate (types.go:23-24); factory/workflows.go:45-49 requires Failure to lead to a passive stop | Station agent, skill, scope, commands, gates, rounds, return, action, wait, mode; Failure becomes return (drop the passive-stop rule); command and judge gates beside Check; new validate errors and advisories inside Diagnose |
| 7 Hub and sync | pool/: POST /v1/command, GET /v1/snapshot, per-principal Basic auth, prohibited ops, body limit, client (pool.go:21-22) | /v1/events, /v1/blobs, event hash, replica, outbox, quarantine, hub ID |
| 8 Leases | factory/commands.go lease: claim, renew (extends Until), fence; default 300s when LeaseSeconds is 0 (commands.go:204-206), maximum 86400 (store.go:164-165) | Renewal by the driver for a live child and by hooks for interactive sessions |
| 8 Driver | worker/worker.go Once: claim, renew on a timer (96-107), run an adapter, fence (69-120); factory/dispatch.go chooses delivery operations | satelle serve sweep and satelle work, replacing Once's adapter with an agent launch; dispatch of agent and driver stations; pr-station rebase |
| 8 Binding, context | cmd/satelle bind-agent: a person binds a session ID by hand | Binding by first hook event from the leased worktree; package context with situations |
| 9 Hooks | install-hook and agent-hooks (main.go:79-80) write Claude and Grok project files (agents.go:29-64) for the factory checkout or a sibling only (43-48), with failure set to block (55-60); agent_events.go reads file_path or path, rejects REPL and shell (44-50) and unknown phases (149) | Shims for Claude incl. Code Mode, Grok, pi, Cursor; fail-open; wiring from the applied revision; home-directory refusal; tripwire; store integrity |
| 10 Modes, escape | none | Mode resolution; would_refuse; observe report and classify; person-only escape; Git reconciliation |
| 11 Items on Git | factory/story.go stores file maps and forge proposals (395-408) | Package gitx: worktree, branch, rebase, diff, merge, detached checkout, land; hub-checked push; pr and land commands |
| 12 Gates, evidence | The story unit station accepts the agent's own result=pass (story.go:409-416); ExecRunner (runner.go:19) runs the delivery probe adapter; delivery.go binds digests of file-map artifacts (126, 519) | Package gate: check in a clean checkout, judge with roster, approval, word; finding IDs; evidence blobs; waits; per-host queue |
| 12 Jidoka | hold, fault, resume in story.go and workflows.go | Signatures with finding IDs, classification rule, correction items, refusal limits, delegated recovery |
| 13 Kaikaku | configureWorkflows refuses incompatible change | Policy revision, apply transaction with rebase, versioned migration |
| 14 Delivery, goals | delivery.go isolation verdicts (194-240) and coverage; dispatch.go:71-72 idles while a candidate is held | Candidates on Git branches with trigger and lock; reuse the verdicts; extract a culprit and rebuild below min; replace a held candidate instead of idling; land by release pull request |
| 15 Andon | factory/decision.go: four modes, scopes, receipts (48-67) | requests.toml, request files, screening with rounds, caps, waiting state |
| 16 Monitor | cmd/satelle/views.go: a report only (37-57) | satelle tui and --json frame |
| 17 Servers | cmd/satelle-server-2 serves pool | Fold into satelle serve (local hub) and cmd/satelle-server (auth, factories, web UI, hosted /v1, MCP; SPEC 17.4), with the public pages in cmd/satelle-site (decision 17); shared ledger and protocol packages; separate release identities (appendix J) |
| 18 CLI | main.go: init, install-hook, hook, agent-hooks, check-agent, bind-agent, commission, diagnose, configure, example, commission-example, do, status, report, work, preview, stage, rollback | The section 18 set. Removed: do, bind-agent, install-hook, agent-hooks, check-agent, example, commission-example, configure, commission, diagnose, report, work -adapter, preview, stage, rollback |
| doctor | factory/adopt.go previews, stages and rolls back schema 1 to 2 adoption (29-39); no doctor checks | doctor checks and --fix for machine-local repairs; no adoption of v2.1 state (G13 proposed for removal, decision 4) |

## Appendix C. Proposed goals G14 to G29 (full scenarios)

**G14 Dispatch without a person.** Start satelle serve; no chat session runs. Submit a well-formed story. Observe a
lease, a worktree on story/<id> under the member's declared root, a fixture session whose context holds the
constitution, skill, acceptance and scope, a session bound at its first hook event, satelle done returning at once,
gates run by the driver, a fixture reviewer agent of another family approving, and the story at approved. No event
is attributed to a person. While its hooks run, a second session in the same worktree is refused writes (a
hook-dependent claim, SPEC 9.3). Kill the fixture session: the item is re-dispatched once, then faults as abandoned.

**G15 Scope holds in enforce.** With the scope hook check and scope gate in enforce and code scope src/**, an
in-scope file-tool edit succeeds and an out-of-scope one is refused. An out-of-scope shell write inside the worktree
or a declared checkout is caught by the tripwire; committed, it fails the scope gate and returns the story. Exceeding
the refusal limit holds the item while an unrelated story continues. Writes outside declared checkouts are out of
scope for this goal.

**G16 Gates execute their own checks.** An agent-recorded pass with a failing check fails the gate. An untracked
file that would make the check pass is ignored. A new commit invalidates a passing check. Evidence names revision,
policy and gate digest.

**G17 Independent judgement and recorded word.** validate refuses a roster with no entry outside the performer's
family. When the first judge reports quota, the next legal entry judges at once and no round is counted; with none
left the item waits until the earliest reset. A performer's approval is refused. At a remote hub a word gate refuses
an agent token and an answer older than the item's entry to the station.

**G18 Parallel stories in two members.** Three stories across two members run at once, each in its own worktree.
One check fails: the other two reach approved. A fourth story faults: only it stops. Members hold no workflow files.

**G19 Process change is an item.** A process item adds a gate to code, edits the hook wiring and remaps a
station while items are in flight. Its own gates and its session's hooks are the old policy's. Before apply nothing
changes. At apply, mapped items continue, items past code run the new gate, and an unmappable item makes apply
refuse without partial change. A second process item started in parallel is rebased at apply and also lands.
Removing a gate needs a second reviewer of another family; no operator is asked. Editing .satelle/ outside an item changes nothing; doctor reports drift.

**G20 Faults, not rejections, correct the process.** Twenty stories are rejected once each within rounds: no
correction opens. Two stories fault on the same gate with the same finding IDs: exactly one correction opens, linking
both. Unclassified observe events and unclassified findings do not count. With the correction landed, replaying the
original input stops at the source station.

**G21 Harness wiring per repository.** install writes only the repo's files, keeps unrelated settings and refuses a
home target. A worktree whose branch removes the PreToolUse registration still gets the applied wiring (Claude:
--settings; others: rewritten and tripwire-checked). With the binary removed, every fixture harness allows the tool
call, and the next run records hook.failed. Code Mode REPL is allowed under a lease with its changes checked by the
tripwire.

**G22 Shared delivery on Git.** Three approved stories and min = 3 trigger one candidate; a fourth approved story
waits for the lock. One story fails only in integration: it is extracted and returned to code with approval revoked,
the candidate is rebuilt from the other two at once (below min) and retested, and evidence of the first candidate
commit does not carry. A reviewer agent approves the release, the landing step merges the release pull request,
main contains exactly the tested commit once, and no event is a person's. A story whose patch is unchanged after
main moved keeps its approval. An interaction or infrastructure failure blames no story, holds the candidate, and a
replacement is built from other approved stories. A goal stays open until its objective gate passes on a landed
candidate.

**G23 Observe never blocks; escape is a person's.** Run G15's violations and G16's failing check in observe: every
story reaches approved and status --observe reports each would-refuse. Promote one gate by a process item: the same
violation is now refused. An escape from a session with SATELLE_ITEM set, from a non-interactive process, or with an
agent token at a remote hub is refused, and the agent's satelle fault --cause satelle is recorded. Locally this is
attribution, not authentication (SPEC 15.4): an agent that imitates those checks as the person's OS user is not
refused, and the goal claims no more. A person's escape of the gate is recorded, opens one correction and reverts at the end of its window.

**G24 The Andon cord is screened and bounded.** Raise four requests: one settled by an answer in scope, one asking to
waive a gate, one duplicate and one genuine decision. Only the last reaches Approvals; the first resumes its item
with a delegated answer citing the source; the second is refused; the third is returned. Raising the returned one
twice more faults the item with cause andon. Each screening is a request.screened event. With the screener
unavailable the next genuine request is forwarded marked unscreened.

**G25 One monitor model.** For a fixture factory with running, waiting, held and escaped stories, satelle tui
renders the frame tui --json emits, locally and with --hub. Answering from Approvals records the same event as
satelle answer; mine and all select the documented rows.

**G26 Many machines, one hub.** Two processes on separate replicas claim the same eligible story at once: one gets
the lease, the other none. A holder disconnected past its lease is fenced: its satelle push and present are refused
by the hub, its local commits become orphan/<id>-<epoch> on reconnection, and its outbox arrives as stale
observations. A raw git push by the fenced holder makes the new holder's next recorded push fail its lease: a fault
with cause diverged, the unrecorded tip kept as an orphan branch. A replica whose hub was restored from an older
backup is quarantined: it flushes no outbox, no event is merged, and pull --reset archives replica and outbox. Reads
work offline from the replica.

**G27 A blank kernel that leads to Jidoka.** In an empty repository, satelle init and install leave no workflow;
a fixture session is allowed every tool call, gets the context, and is recorded once. satelle validate on a
workflow with no rounds, no return, no independent judge and no process route reports each advisory. pack add
jidoka-delivery release-train kaikaku andon and a person's first apply produce a policy under which G14 passes;
with kaikaku's workflow in force, a second policy apply is refused.

**G28 Authority separated by workflow.** A fixture factory has a product member on the delivery workflow and an
infra member on its own workflow, with its own roles (infra-developer, infra-reviewer), principals and a fixture
cloud credential that exists only under a separate fixture host directory. An agent leased on a product code
station tries, with its own token, to claim an infra item, push or present an infra branch, approve an infra
presentation, answer an infra request and run an infra named command: each is refused at the hub (role or member)
or by the station's command list, and recorded. Neither the product session's environment nor any file readable
from its worktree holds the infra token or credential. Out of scope: an agent running as the infra host's OS user
(decision 11), which is why the merge of SPEC 17.2 waits for Level 0/1 separation.

**G29 Auto mode follows policy.** A fixture factory declares station command "gh pr create" in its applied revision.
Generation writes the marked permissions keys and manifest; in a Satelle-launched session (--settings inline) that
command is not blocked by auto mode, an undeclared command (for example "curl") gets no grant and doctor reports it
would-prompt, and a force push is denied. A second repository with a different revision shows none of the first's
rules in its settings, manifest or inline block. Uninstall removes only manifest entries and leaves a hand-added one.

## Appendix D. Sync protocol (section 7)

**Endpoints**, all under per-principal credentials, TLS off loopback (pool's rule):

| Endpoint | Purpose |
|---|---|
| POST /v1/command | Every write (existing). The result names the new head {seq, hash}. |
| GET /v1/snapshot | Full folded state at a head (existing). Protocol 2: no longer used by replicas (a join streams /v1/events from 0, SPEC 7.1); kept for --hub reads. |
| GET /v1/events?after=N[&wait=S][&fold=1\|active] | Events N+1 to head, at most 1000 per reply, with {hub, head}; wait long-polls up to S seconds. On the page that reaches the head, fold=1 carries the full fold as state (every item, without events), and protocol 2's fold=active carries the active fold as active {state, stubs, pinned}: state is the header with the active set's items in full, the manifest (each item's ID, item digest and stub digest) and the seal 2 integrity; stubs are {id, kind, station, title, finished} per other item, sorted by ID; pinned is Pinned(s), the pinned sequences ascending (SPEC 7.1). A ledger still sealed with seal 1 is resealed with seal 2 for the reply, and every fold=active reply, idle polls included, carries that seal 2 integrity as its integrity. hub.ActiveFold.Verify accepts it only if factory.VerifyPartial does and every manifest entry is exactly one held item or stub. A protocol 2 replica asks fold=active on every pull and long poll, and a join streams these pages from 0. Any other fold value is 400. |
| GET /v1/items/<id>?at=N | Protocol 2: one item at the hub's head, under the credentials of a pull: item (its fields as stored), digest (its manifest digest), events (every event whose subject it is, envelope and hash, oldest first) and blobs [{digest, size}] (each sha256 digest its fields or events cite that the hub's blob store holds, in order of first citation). An unknown item is 404, at past the hub's head 409 diverged, a missing at 400, a protocol 1 client 400. The client checks it with Reply.CheckItem against its manifest and chain index at the same head before use: the digest is the manifest entry, every event names the item and hashes to the index hash at its sequence, and the sequences are exactly the index rows naming it (SPEC 7.1 decision 5). |
| GET /v1/observations[?item=ID] | Protocol 2: the observe report and each harness's promotion evidence, computed at the hub over the chain and the observation log (SPEC 7.1 decision 6). The log itself is never served to replicas. |
| PUT /v1/blobs/sha256:<hex> | Upload a blob (default limit 16 MiB); idempotent; the hub verifies the digest. |
| GET /v1/blobs/sha256:<hex> | Read a blob (evidence output, attachments, logs). |

**Event.** {"seq":1042,"prev":"sha256:…","at":"…","actor":"claude","actor_kind":"agent","session":"7f3a…",
"host":"nuc","op":"present","item":"sto_1a2b3c4d","station":"code","epoch":7,"evidence":"…"}; hash =
"sha256:" + hex(sha256(prev || canonical JSON of the event without its hash)). The canonical form is fixed: keys in
the order seq, prev, at, actor, actor_kind, session, host, op, item, station, epoch, evidence, every key present
(empty strings and zero included), no HTML escaping, no trailing newline; the first event's prev is "". actor is
the principal name (or satelle, bootstrap or adoption, which are always actor_kind satelle); actor_kind (person,
agent or satelle) carries the kind, and kind:name is only a display form. evidence is a string (usually a JSON
document). item holds the event's subject: an item ID, or for ledger-level events the factory name (init), the
principal (principal.add), the hub ID (ledger.upgrade) or the policy commit (policy.apply). The hub ID, hub_<16 hex>, is minted at init and returned with every reply. Only events are chained: the
folded item fields in the snapshot are covered by store integrity (SPEC 9.4), not by the chain.

**Schema 2.** A v2.1 (schema 2) ledger stays readable: it is sealed into a chain in memory on read (legacy events
take their actor kind from the current authority; time, session and host stay empty) and the file is unchanged.
The first write upgrades the file to schema 3, mints a hub ID and records ledger.upgrade. Schema 1 still needs
adoption.

**Observation log** (SPEC 7, amended 2026-12-17, sto_dc54c163). On the hub host, runtime/observations/log.jsonl,
appended under runtime/observations/lock, never rewritten. One line per hook observation, every key present:
{"n":1,"id":"obs_…","at":"…","actor":"satelle","host":"nuc","session":"7f3a…","op":"would_refuse","subject":"sto_1a2b3c4d",
"epoch":7,"evidence":{…},"prev":""}; n counts lines from 1, id is the observation ID (a replica's outbox ID for a
late observation, whose evidence carries late, stale, observed_at and observation_id), evidence is the JSON object
itself, and prev is the hash of the line before ("" for line 1). A line's hash is "sha256:" + hex(sha256(the line's
bytes without the newline)). In the log: session.seen, hook.gap, hook.run, tripwire, would_refuse whose evidence
names a harness, and refused whose subject is not an item. In the chain: refused on an item, would_refuse from gates
and satelle commit (no harness), classify, and observe.anchor, whose evidence is {"line":N,"hash":"sha256:…",
"from":PREVIOUS_LINE,"counts":{"op":n,…},"totals":{"op":n,…}} (totals: the running total per operation since line
1; anchors written before ledger story 08 carry "offset":BYTES and no totals, and the first anchor after one without
totals counts from line 1). A late refused from a replica's outbox under a lease (lease_item and epoch set, the item
in the ledger) is a refused event in the chain on the lease item, late, and stale if the epoch is fenced.
session.seen is once per session and a late observation once per ID, both deduplicated from the log. The SQLite store
(table layout 2) keeps the same lines in ledger.db's observations table (line, id, hash, prev, at, actor, host,
session, op, subject, epoch, evidence; UNIQUE id; triggers refuse UPDATE and DELETE), and opening a layout 1
ledger.db or satelle ledger migrate --to sqlite moves an existing log.jsonl into it (the file is kept as
log.jsonl.imported). satelle-server's Postgres keeps them in hub_observations (ledger schema version 2), append-only
by trigger and sending no pg_notify. A line's hash is over its canonical JSON in every store. The log is not served on
/v1/events: replicas and agent sessions never pull it; GET /v1/observations serves the report computed over it.
Retention is a later story.

**Seed archive** (SPEC 7.1 decision 8, sto_039e00b0). satelle hub seed uploads one tar, at most 1 GiB (maxSeed), to
POST /v1/seed/sha256:<hex of the archive>. Format 2, which hub seed writes, holds these entries in order:
seed.json, exactly {"format":2}; state.json, the sealed state at the head without its events (Events null), at most
32 MiB (maxState); events.jsonl, every event from sequence 1 to that head, oldest first, one per line: the canonical
event above with ,"hash":"sha256:…" appended before its closing brace, then a newline; observations.jsonl, the
observation log's bytes, present only when the factory has a log; tokens/<id> in token-file mode; blobs/<hex>. The
parts are rendered through the factory's ledger store (its head and sealed state, then its events in pages), so any
store renders the same bytes, and the log is copied under its lock. The import reads events.jsonl line by line,
refusing a line that is not exactly that canonical form or does not continue the chain read so far; checks that the
last event is the head state.json is sealed to and that the seal holds (factory.CheckSealed); writes the chain and
state to the volume's file store; and verifies observations.jsonl's chain of line hashes and every observe.anchor
against the line it names. Any failure names the part and its first bad line, and nothing is published. Format 1, the
archive before format 2, has no seed.json and holds every event in state.json (so its 32 MiB limit bounds the whole
history); the import still accepts it, and it cannot carry events.jsonl or observations.jsonl. satelle hub seed URL
--check renders the archive without retiring the local writer and reports, under its seed size precondition, its
format, each part's size (tokens/ and blobs/ summed) and its head.

**Replica layout** (runtime/, machine-local): replica/replica.db, the replica's SQLite database (SPEC 7.1 decision
7); before protocol 2, replica/hub.json (hub ID, URL), replica/events.jsonl, replica/snapshot.json, replica/head,
which the first open by a protocol 2 binary migrates; replica/QUARANTINED while quarantined; leases/<item>.json
(item, epoch, until, base, policy, session); outbox.jsonl; blobs/<sha256> (the active set's blobs, fetched on read,
or at pull by a driver). On the hub host the ledger itself is the store directory and the replica is the store.

**replica.db** (package replica/replicadb, sto_62acd6c4) is opened through the SQLite driver and pragmas of the local
hub's ledger.db (modernc.org/sqlite, CGO_ENABLED=0: busy_timeout 10000, synchronous FULL, foreign_keys on) with a
rollback journal and auto_vacuum FULL, so a read writes no file and compaction returns its pages. PRAGMA
user_version is the table layout, 1; a higher one is a newer ledger. Its tables:

| Table | Rows |
|---|---|
| meta | one row: hub ID (fixed by trigger), URL, principal, schema, protocol, last checked (Unix ms) |
| head | one row: sequence and hash of the head, header (the state without Items, Events, Manifest and Integrity, as JSON), manifest (JSON), pinned (the pinned sequences, a JSON array) and seal (the seal 2 integrity) |
| chain | the index: one row per event from 1 to the head, sequence primary key, hash, op, item, actor, at; indexed by item; a trigger refuses an insert that does not follow the last row, and every UPDATE and DELETE |
| events | held bodies only: sequence, hash, canonical (the canonical event above): every event whose subject is in the active set, and every pinned event |
| items | every item: ID, digest (its manifest item digest), kind, station, title, finished (its stub) and fields, the item as stored in JSON for the active set and NULL for a stub |

A join, and pull --reset, verify every event's link with its body as its page arrives, build the replica from the
active fold at the head and write replica.db into a new directory that replaces runtime/replica. A pull of k events
verifies them onto the head, verifies the fold (hub.ActiveFold.Verify), fetches with GET /v1/items/<id> every held
item whose earlier events it does not hold (an item re-entering the active set, or one holding a pinned event) and
checks it with Reply.CheckItem against the new index, and then writes one transaction: the k index rows, the held
bodies (deleting every body neither held nor pinned), every item whose digest or held state changed (a stub's fields
become NULL) and the head and meta rows. A crash at any step leaves the old head; the commit is the new one. A fetch
answered at a later head pulls to it first. A no-op pull updates only meta's last checked.

**Checkpoint load.** Every read opens replica.db in one read transaction and checks, hashing no event: the table
layout; that the last chain row is the head row and the chain holds exactly head rows; that the header names meta's
hub; the seal 2 over the header and the manifest at the head (factory.VerifyPartial); each item row against its
manifest entry (its item digest and, for a held item, the digests of its fields and its stub, or for a stub, its stub
digest); that the manifest names no item the table lacks; and that each held body is the chain row at its sequence
(hash, op and item). Any failure quarantines the replica as before. satelle doctor --replica re-hashes every held body
against the chain index (ledger.HashOf, and its prev against the row before), compares the chain row at the hub's head
(or the hub's hash at the replica's head, when the hub is ahead) with the hub, and reports the database size, the
items held in full, the stubs, the index rows and the bodies held and pinned; a body that does not hash, or a hub
that disagrees, exits non-zero.

**Migration.** The first open of a runtime holding a protocol 1 replica (replica/snapshot.json present, no
replica.db) verifies events.jsonl and snapshot.json fully as before (factory.VerifyReplica), seals the state with seal
2, writes replica.db holding its index, active set and pinned bodies, pulls the active fold, and only then removes
snapshot.json, events.jsonl, head and hub.json. A crash or an unreachable hub before the removal leaves the old files,
and the next open starts over; a read in between reads replica.db.

**Protocol 2** (SPEC 7.1). hub.Protocol is 2. A client names its protocol in the Satelle-Protocol header, and the hub
answers in that protocol (reply and header) from hub.OldestProtocol to hub.Protocol; no header is hub.Protocol, and any
other value is 400 protocol mismatch. While hub.OldestProtocol is 1 (this release), a protocol 1 client gets the full
fold sealed with seal 1 computed for that reply (factory.Resealed, without the manifest), on /v1/snapshot and
/v1/events?fold=1, and every reply's integrity is that seal 1 digest, so the VerifyReplica of a protocol 1 build
accepts it; fold=active and /v1/items are 400 for it. The hub computes the seal 1 fold and the active fold once per
head. The release after sets hub.OldestProtocol to 2: a protocol 1 client is then refused with 400, in a protocol 1
reply so that it prints the message, "protocol 1 is no longer served: ... upgrade satelle on this machine to a build
of protocol 2 (satelle update)". A protocol 2 client that meets a protocol 1 hub reports that the hub must be
upgraded (hub.ErrHubUpgrade).

**When the CLI and hooks move data:**

| Moment | Pull | Push |
|---|---|---|
| A read command (status, context, log) | if the replica is older than 2s | flush the outbox if non-empty, never in quarantine |
| satelle push | after, to the head named in the result | the push command (epoch, from, to), then git push --force-with-lease, then confirm |
| A write command | after, to the head named in the result | blobs, then the command; flush the outbox |
| SessionStart hook | once, 1s budget; on failure use the replica and say how old it is | flush the outbox, same budget |
| PreToolUse hook | never: the decision uses the lease file and the replica | never |
| After-action hook | never | tripwire results to the outbox; renew when a third of an interactive lease has passed |
| satelle tui | long-poll with wait=25s | answers and classifications |
| satelle serve, satelle work | continuous; a joined serve long-polls with wait=25s and applies the reply, retrying a failure after 1s to 30s | renewals on a timer at a third of the lease (worker.Once's ticker) |

**Push.** push {item, epoch, from, to} is refused for a stale epoch and otherwise records to as pending; the client
runs git push --force-with-lease=story/<id>:<from> and confirms. A failed lease reports the remote tip, and the hub
records a fault with cause diverged, keeping that tip as orphan/<id>-<epoch>. At fence the hub records the branch
tip (git ls-remote on the serve host) as the next holder's from.

**Claim.** claim {member, station?, agent} returns {item, epoch, until, base, policy} or nothing. The machine refuses
to launch if its fetched control repo is not at the returned policy, and releases the claim. The lease file is
written before launch and removed on release.

**Hosts and the inbox (SPEC 22.6).** Commands added by docs/stories-inbox/:

| Command | Body | Effect |
|---|---|---|
| host.register | {host, os, arch, build {version, commit}, members [{name, state}], clis [{harness, binary, version}], programs [{name, digest, version}], slots {performer, gate, review, host_factories}, service, doctor {checks [{check, status}], at, digest}, separation} | Upserts the host's record (hub state outside the chain, bound to the credential's grant); records host.registered when the host is new or a cited field changed. The principal, grant and label come from the credential |
| host.renew | {host, free_performer} | Refreshes the record's renewal time; writes no event |
| host.leave | {host} | Records host.left and drops the record |
| host.expired | {host, driver_epoch} | The primary only: records host.expired for a host unrenewed for 300 s |
| item.take | {item, host} | Binds a placed story to the calling host (unbound, or its host expired more than [driver] rehost ago, recording from, to, station and reason) |
| story.revise | {id, story, why} | Records a new revision of an inbox story (previous and new content digests, the previous body as a blob) and places it when its start gates pass and it is not parked; refused once placed |

**Integrations (SPEC 24).** Commands added by docs/stories-integrations/, each in the default-deny table of SPEC 22.5.
The provider-side ones are applied only by the server in-process as the workspace's integration principal; no
credential can send them over /v1.

| Command | Body | Effect |
|---|---|---|
| integration.add | {provider} | Owner only: records integration.added and adds the integration principal (role intake, no grant) |
| integration.link | {provider, member, repository_id} | Owner only: the repository must be listed by a linked installation and be the member's origin; records integration.linked |
| integration.unlink | {provider, member} | Owner only (or the server, reason provider or policy): records integration.unlinked |
| integration.route | {provider, member, label, submit, workflow, post_status} | Owner only: records integration.routed (reason owner); submit placed is refused for a public repository. The server alone, in-process as the integration principal, also records integration.routed (reason publicized) turning submit back to parked on a repository publicized event (SPEC 24.12) |
| integration.remove | {provider} | Owner only (or the server when the installation is deleted): records integration.removed |
| integration.retry | {row} | Owner or operator: resets a failed delivery or outbox row's attempts |
| source.note | {item, event, action, delivery, text_blob?} | Integration principal only, for an item whose source is its own: records the note; changes no field, criterion or station |

story.new from the integration principal is recorded with actor_kind agent, one of the three kinds above (a non-person
principal), host github and session the delivery id; actor_kind gains no value, so replicas verify it unchanged. It carries a source key in story.source (github:<repository id>#<issue
number>) and a source record {provider, repository_id, repository, issue, url, delivery, event, action, author,
labeller}; factory.NewStory refuses a source key already raised. Server endpoints outside the chain:
GET /v1/integrations (any bound principal; never a secret or a raw delivery body), POST /github/webhook (24.12) and
GET /integrations/github/installed (the App's callback, 24.11).

claim gains the binding: a claim of an unbound placed story binds it to the claiming host; a claim of a story bound
to another host is refused with 409. Gate results, verdicts, rebase records and train steps carry the host stamp
{host, label, os, arch, build, record digest}.

**Driver commands (SPEC 22.1 decision 1, 22.5 decision 3; docs/stories-self-hosting/09).** The driver records
every act through one driver-ledger interface (driver.Ledger): factory.Factory serves it on the hub host and a
joined replica (replica.Store) serves it with these /v1 commands, each applied at the hub by the same factory
method. Every one needs an actor with role driver (403 otherwise; a lease credential is refused with 403 before
that) and an epoch equal to the item's current one (409 fenced otherwise; policy.apply-overdue, policy.apply-drop and
driver.updated name no item, and agent.recovered and agent.unavailable only when their subject is an item). The arguments travel
in act; a command naming an evidence blob the hub does not hold is refused with 409, so the client uploads it
first (PUT /v1/blobs), and a blob store the hub cannot reach answers 503, a wait. Replies carry commands: 3, the hub's command set; a client whose driver command an older hub
refuses (400 or 409, no command set) reports the hub's protocol and command set and that the hub must be upgraded.

| Command | act | Factory method |
|---|---|---|
| claim {item, for, selection} | | Claim: agent.selected, then the lease with owner for, dispatcher the driver principal and its host (the command's origin host); a claim carrying for or a selection needs role driver (403 otherwise), and is refused unless for is declared and holds the station's role; a driver dispatching to itself names itself as for |
| session.launch {dispatched: true} | run, launch (evidence) | RecordLaunch; the run records its dispatcher |
| session.state {dispatched: true} | state, group, cause | SetRunState, only for a run the driver principal dispatched; a run another host's claim superseded (session.superseded) is settled at its own epoch, not the item's |
| session.adopt | driver, cause | AdoptRun, only for a run the driver principal dispatched |
| lease.lapse | cause, redispatch, detail | Lapse |
| lease.lapse-unavailable | unavailable, declared, detail | LapseUnavailable |
| agent.unavailable | station, unavailable, declared | RecordProbeUnavailable |
| agent.recovered | station, recovered | RecordRecovered |
| launch.hold, launch.release | station, cause, detail | LaunchHold, ReleaseLaunchHold |
| driver.wait, driver.wait-quota | station, cause, reset | DriverWait, DriverWaitQuota |
| driver.hold, driver.hold-infrastructure | station, cause, agents | DriverHold, InfrastructureHold |
| judge.verdict | station, verdict | RecordVerdict |
| gate.results, gate.reviews, gate.advance | pre, results, declarations (gate.reviews: each unavailable reviewer's declared unavailability, by agent, which sets its cooldown and is not recorded) | RecordChecksAt, RecordReviewsAt, AdvanceUngatedAt |
| driver.rebase, driver.rebase-conflict | pre, rebase or conflict | RecordRebaseAt, RecordRebaseConflictAt |
| item.reconcile | pre, reconcile | RecordReconcileAt |
| policy.apply-overdue, policy.apply-drop | seq, limit, cause | RecordApplyOverdue, DropPendingApply |
| story.file.removed | path | RecordStoryFileRemoved |
| driver.updated | updated (from, to, path; the hub records the command's origin host) | RecordDriverUpdated |
| improvement.finding | improvement (agent, family, output, reply); the reply carries the outcome | RecordImprovement |
| improvement.wait | cause, reason | RecordImprovementWait |
| improvement.failed | failure (agent, family, cause, reason, output) | RecordImprovementFailure |

pre is the precondition the driver read, as values: hub, policy revision, item epoch, presented revision, the item's
digest (its fields but its session) and, for reviews, the authority's digest. The hub refuses with 409 a command whose
precondition no longer holds, and the local store runs the same check (factory.Precondition), so both paths share it.
renew, worktree and release accept the
lease's dispatcher as well as its owner, lease.orphan is the claimant's (the dispatcher of a dispatched lease), and
each refuses a driver that did not dispatch the lease. A pending policy
apply is applied by the hub host's driver, and risk.assessed is recorded only by the hub host's driver (no hub command
records it); a joined driver leaves both to the hub.

**Driver lease (SPEC 22.1 decision 3; docs/stories-self-hosting/11).** The hub holds one driver lease per factory
in the state's DriverLease: epoch, holder (the driver principal), host, the build's version and commit, since, until
and released. Its holder is the primary: it runs gates, judges, approvals, lapse and wait sweeps and trains; every other
serve is a standby that dispatches agent stations only. Each needs role driver and is not a person (403 otherwise, naming
the role); satelle on the hub host may hold it.

| Command | Arguments | Factory method |
|---|---|---|
| driver.claim | driver {host, version, commit, report?} | ClaimDriver: refused (409, the driver lease is held) while another host's serve holds it live; otherwise the next epoch, recording the build. The one serve of the holding host may claim it again, which moves the epoch on and keeps its last report |
| driver.renew | epoch, driver {host, version, commit, report?} | RenewDriver: extends it by 300 s and records the build; refused as fenced unless the epoch, holder and host are the lease's and it has not expired |
| driver.release | epoch, driver {host} | ReleaseDriver: the lease ends now, so a standby claims it at its next sweep |
| driver.report | driver {host, max_parallel, ready} | ReportDriver: records the host's [driver] max_parallel and whether its last sweep could start a queued story (or was full); any serve with role driver sends it, primary or standby, on a change and at least once a minute |

A command may carry driver_epoch: the primary sends its epoch on every act it records as primary. The hub applies it
with factory.Factory.DriverEpoch set, and every write checks it under the store lock (State.DriverFence): an epoch that
is not the lease's, or a released lease, is refused with 409 as fenced (driver epoch fenced) and records nothing. A
fenced primary becomes a standby, records nothing more as primary and keeps supervising and renewing the item leases of
the sessions it launched; a gate run whose result was refused is discarded and the new primary runs it again on the same
revision. satelle serve --once holds no lease: its one sweep is the primary's unless another host's serve holds the lease
live, and then a standby's. driver.claim, driver.renew, driver.release and driver_epoch need command set 3. status --json and tui show the
lease as primary (holder, host, epoch, build, until, live). A primary's claim or renewal carries a report at most once a
minute: report {build (the build kind, release or dev), agents (each agent's availability as that serve sees it)}; the hub
stamps it with its time and keeps the last one on the lease, so status --json's primary also carries build, reported and
agents, and the factory web page shows the report and its age, or that no driver is reporting once five minutes pass
without one.

**Joined hosts share the work list (sto_4807555d).** A host is live while its last driver.report is under two minutes
old. A host's running sessions are the live performer leases claimed from it (the lease's host): gate runs, reviews,
trains and interactive sessions are not sessions here, and each host counts its sessions against its own
max_parallel. A serve claims a new story only while it runs no more sessions than every other live host that is ready
and has a free slot, so two such hosts never run more than one session apart; a host that is full, not live or not
ready is not waited for, and a serve held back sweeps again within a quarter of its interval (or at the 5 s floor when
joined) and logs the host it waits for once. status --json carries hosts (host, running, max_parallel, primary,
ready) and status, tui and the factory page show them as a hosts line.

**Late observations.** Outbox entries carry local time and lease epoch. The hub records each as observed with late:
true, and stale: true if the epoch is fenced: in the observation log, except an enforce refusal under a lease, which is
a refused event in the chain on that item (SPEC 7.1 decision 6). A late tripwire hit under the current epoch has its
normal effect.

**Quarantine.** On a hub ID mismatch, or a hash at the replica's own sequence that differs from the hub's, the CLI
writes replica/QUARANTINED with both heads, refuses every command but read-only ones (marked stale) and satelle
pull --reset, and flushes no outbox. pull --reset, which a person runs, archives runtime/replica and the outbox to
replica-<time>, joins afresh from event 0, and records replica.diverged at the hub with both heads, the archived path and the
outbox digest; archived observations are never merged as events.

**Hub reads.** A hub process (satelle serve's /v1 handler, satelle hub serve) keeps one verified State per
ledger in memory (factory.View). Each /v1 request reads only the head: state.json's identity, size and
modification time for the file store, the head (LoadHead) for any other store. Only a moved head is read again:
the whole file for the file store, which holds the chain and the state in one document, and only the events after
the cached head, verified onto its chain, for a store that reads events by sequence. A head that does not extend
the cached chain (a ledger restored from a backup) is never spliced onto it: the store is loaded and verified
whole, and a replica ahead of it is refused as diverged. Every long poll waits on that one view: a commit through
the hub wakes them all from the one read of its new head; a commit by another process on the host (the CLI and
hooks open the local store directly) is noticed by one head watcher per ledger, which probes the head on any
commit made in the process and every 200 ms, runs only while a poll waits, and wakes them all. Where the hub has
an announcer of appends (satelle-server's Postgres LISTEN/NOTIFY listener, Server.Changes), the watcher probes the
head on each notice and every 5 s instead. A wait that ends with no commit returns an empty page at the same head
and reads nothing from the store.

**Scale note.** Events lived inside state.json and every save rewrote the file. Measured to matter on 2026-12-16
(ledger-01: 5.4 MB, 6,402 events, about 4 MB a day, 41 to 49 ms to load), a factory runtime's events moved to SQLite
(runtime/ledger.db, one row per event and the sealed state in one head row; SPEC 22.4 decision 6, amended) without
changing the protocol. A hosted volume still keeps state.json. Hook observations leave the chain for the observation
log above (SPEC 7.1 decision 6) and replicas hold only the active set (SPEC 7.1).

**Credentials.** Each machine holds one token per principal it acts for. The driver passes the agent principal's
token file to the session it launches (SATELLE_TOKEN_FILE). A person's token on the same OS user is readable by an
agent running as that user; this is the attribution limit (SPEC 15.4, decision 12). Forge tokens for the reviewer
agent (to post approvals) and the landing identity (to merge) are held only on the serve host and used only by the
driver; story sessions get neither.

## Appendix E. Hooks per harness (section 9)

| Harness | Wiring file | Events | Pre-action fields | Refusal | On hook failure | After-action |
|---|---|---|---|---|---|---|
| Claude Code | .claude/settings.json | SessionStart, UserPromptSubmit, PreToolUse, Stop, SessionEnd; PostToolUse only once the tripwire exists (stage 4) | session_id, cwd, tool_name, tool_input.file_path or .command | JSON hookSpecificOutput.permissionDecision = "deny", exit 0 | non-zero other than 2: non-blocking error | PostToolUse |
| Claude Code Mode | same | same | tool_name REPL; tool_input.code (the JavaScript source); tool calls the script makes through the harness are presented again as Write, Bash and so on | same | same | PostToolUse |
| Grok | .grok/hooks/satelle.json | lifecycle and pre-tool groups, aliases normalised | sessionId, workspaceRoot, toolName, toolInput.path or command text | decision JSON | failClosed = false | Stop |
| pi | .pi/extensions/satelle.ts | session_start, before_agent_start, tool_call, agent_settled | tool name, path, bash command | the extension's block result | 2s timeout; allow on error | agent_settled |
| Cursor | .cursor/hooks.json | sessionStart, beforeSubmitPrompt, preToolUse (Write, Delete, Shell), stop | tool, path, command | permission deny JSON | proceeds | stop |

What the pre-action hook sees, and what it cannot:

| Harness | Pre-action input the hook sees | Invisible to the pre-action hook | After-action point |
|---|---|---|---|
| Claude Code file tools | tool_input.file_path | bytes written | PostToolUse |
| Claude Code Bash | tool_input.command (text) | every path the command writes | PostToolUse |
| Claude Code Mode | tool_input of the REPL tool: one JavaScript source string | every path the script writes directly (not through a harness tool), in any repo or home | PostToolUse |
| Grok | file tool path (toolInput.path); shell command text | shell writes | Stop only |
| pi | edit/write path and bash text at tool_call | bash writes | agent_settled |
| Cursor | Write/Delete path; Shell command text | shell writes; with sandboxing the hub may be unreachable | stop |

Stop fires at the end of every turn, so session.seen (start and end HEAD) is written by SessionEnd, with a sweep at the
next SessionStart for a session silent 6h. In observe mode a Claude hook prints no decision: a printed allow would bypass
the user's permission prompts. A hook gap (missing binary, crash, timeout) is appended to runtime/hook-gaps.log and drained,
under a lock, by the next satelle hook run (doctor does too, stage 5). Field names are as observed in 1.x and in agent_events.go, except the Code Mode field, which doctor --live must
confirm; each harness's names are rechecked per version by doctor --live against a recorded fixture. The current
registration (agents.go:52-61) appends "|| exit 2" and sets blocking on failure; both are removed. The Claude
settings file passed with --settings is generated from the applied policy revision under runtime/harness/<policy>/.

## Appendix F. Packs, and what migrates from 1.x

Packs live in this repository under packs/<name>/ and are embedded in the binary; Git URL packs come later
(decision 10). No default pack names the operator as approver. The reference packs are the substrate of the Satelle factory and the id4me factories, rebuilt
on Jidoka workflows. Satelle 1.x is open source (orbelle/satelle; substrate in satelle-factory/.satelle); v2 has no
compatibility obligation, so content is migrated and mechanism is not.

### F.1 Pack contents

| Pack | Files |
|---|---|
| starter | workflows/story.toml (code → approval → done, rework to code, rounds declared), gates.toml (scope, test, one judge, approval by a reviewer agent), skills coder and review, requests.toml with the default forward posture |
| jidoka-delivery | A.3: backlog (story-shape, the risk assessment) → code → unit → update → pr (the riskelle check) → approval, rework to code; levels normal and high; skills coder, code-review (rubric IDs); scripts/pr.sh; principles jidoka, story-shape; requires kaikaku |
| kaikaku | workflows/substrate.toml (intake (the risk assessment) → propose → validate (with the riskelle check) → review → land → apply → done), workflows/correction.toml (acceptance template with the regression replay), gates risk, policy-validate, migration-preview, weakening, riskelle, constitution judge, process approval by a reviewer agent on skill approve (a second reviewer of another family when weakening, at either level); skills substrate, recover, constitution-review, riskelle (the raise assessment), approve (the approver's assessment); scripts land.sh, riskelle-score.sh; constitution.md template; principles mechanism-vs-substrate, reference-not-restate; requires andon |
| andon | requests.toml (A.4, forward = price, authority, person; risk-approval of mode approval, role operator, which the screener forwards and never settles), skills/screener.md (the seven checks as rubric IDs), principles/operator-rulings.md template the screener cites |
| release-train | workflows/release.toml (A.6: approved-prs → merge-candidate → integration-tests → release, extract failure to code), workflows/goal.toml (objective judge, coverage builtin), gates integration, release-approve and objective, scripts/land.sh, skill objective-review |
| satelle-factory | The five above, members self and satelle-2, Go commands (test, vet, race, integration), the 1.x principles and rubrics below, version-stamp and changelog checks, a land command that merges the release pull request, then tags and publishes satelle and satelle-server under their own release identities |
| id4me-factory | Members (admin.app, azure with stricter roles, pipelines, service.api, user.service and others), workflows intake (Jira-backed), delivery (PR landing on Azure DevOps), release (batch), promote-qa and promote-prd (production promotion is a person action with a receipt), docs; id4me skills and principles |

### F.2 From the 1.x satelle-factory substrate

| 1.x | Becomes |
|---|---|
| constitution.md | kaikaku template; satelle-factory constitution |
| principles: jidoka, story-shape, mechanism-vs-substrate, reviewer-order, agent-alt-reviewer, broken-windows, start-small, reference-not-restate, illegal-states, diagnostic-discipline, agile-increments, group-related-stories, no-comments, operator-rulings | Pack principles, text kept, references to seats, parks and sync removed |
| skills plan, coder, substrate | Pack skills of the same names |
| block-breaker | recover skill (delegated recovery at a hold) |
| story-review, story-plan-review, code-ac-review, reference-review, constitution-review, security-review | Judge skills with rubric IDs; security review no longer hunts shell bypasses |
| request-review, request-risk-review, independent-answerer | The screener skill (andon) |
| risk-assess-review, risk-tier-record, and riskelle's 1.x wiring (riskelle-risk-review) | The kaikaku skills riskelle (the raise assessment: complexity and impact as the breadth and consequence factors, the higher level for a factor it cannot see, a High estimate returned to be split) and approve; the riskelle check and scripts/riskelle-score.sh (amended 2026-12-18, sto_e81eb55e) |
| story-shape-check | fields gate (kernel.Check) |
| plan-touches-check, format-vet, build-unit, integration-check, version-stamp, changelog-entry | Named commands and check gates in satelle-factory |
| story-done-review, children-closed-check, epic-ready-review | Goal objective judge and coverage builtin |
| workflows delivery, substrate, epic; queues release-satelle and release; release skill | jidoka-delivery, kaikaku, goal, release-train with the land command |
| requests decision, approval, action | andon requests.toml |

**Replaced by kernel mechanism** (the skill is dropped): judge-differs-from-performer (validate rule), tree-unchanged
and definition-unchanged (clean checkout, frozen acceptance), replan-base and pr-ready (pr-station rebase), substrate-
validate (policy-validate), substrate-paths (scope), landed-check (land verification), verdict-notes and verdict-
reference (verdict JSON with finding IDs), review-select (rosters), tidy (doctor --fix), resolution-check and
resolution-review (resume rechecks), story-cancel-review and story-blocked-review (cancel and hold are recorded acts).

**Left behind:** tasks, executions, queues, standing and runbook; routing rules; repos/<target>/ part overlays (one
policy with per-member settings); drift, drift-node, release-node, probe, secret-probe, orchestrator-review,
problem-solve, idea and block-breaker workflows; session.md, auto-mode.md, session-exceptions.toml, volatile.toml,
doctor.toml, init.toml, harness.toml, remotes/; node and sprite skills; the verify-* mutation suite (a candidate for
a later pack); escaped-defect-check (the correction's regression replay covers it); gate-status-publish and
pr-gates (a land command may publish); judge-quota bookkeeping; seats; edit-gate shell scanning; satelled and sync.

### F.3 From the id4me factories

id4me.factory's intake, standing and substrate workflows and each member's overlay (delivery, docs, promote,
promote-qa, promote-prd, release, substrate) become one id4me-factory policy: intake and delivery as above;
promote-qa and promote-prd keep their waits on CD runs as typed waits, and the production step is a person request
with a receipt, never an agent action. Skills: jira-ensure, jira-check and jira-close become check commands
(credentials machine-local); pr-open-check, pr-land, pr-approved and pr-land-ready become the land command and an
approval gate; deploy-*, promote-*-route and release-* checks stay checks; story-blocked-review, story-cancel-review,
verdict-* and stale-story checks are replaced by kernel mechanism. Principles id4me-* are kept;
reviewer-model-independence becomes the validate rule; approvals-by-risk informs the screener's risk rating.
id4me.planning's default workflow and id4me.search.service's step/done workflows are not migrated.

## Appendix G. The first conversation

In an existing Go repository on GitHub after satelle init and satelle install --harness claude. The session-start
context said: no workflows, Satelle records sessions and refuses nothing, see satelle help.

    User:  I want changes here planned, tested and independently reviewed before they reach main.
    Agent: (runs satelle help start, satelle pack list, satelle doctor --agents)
           jidoka-delivery takes each story through backlog, plan, code, unit tests, a pull request and approval;
           release-train merges approved pull requests into one candidate, runs integration tests and releases;
           kaikaku changes the process through reviewed items; andon screens questions so that only spend,
           reserved authority and person-only actions reach you. Installed: claude (Anthropic) and grok (xAI), so
           grok reviews and approves claude's work. Which command runs the tests?
    User:  go test ./...
    Agent: (runs satelle pack add jidoka-delivery release-train kaikaku andon --set test="go test ./..."
           --dry-run) It writes the agent pool in agents.toml (claude and grok, each with family, cost, suited-to tasks and
           highest risk), judge rosters, launchers and stations that declare task and risk; selection picks grok, the other
           family, to review and approve claude's work. Code may write anything except .satelle/ and harness files; unit runs test
           and vet; pr rebases and opens a pull request; grok judges and approves, and a rejection returns the
           story to code; three failed rounds hold it. Releases land through a release pull request merged by the
           landing step. Everything starts in observe. One advisory, no-return-path: a story failing story-shape
           in backlog is held, not returned, and is replaced by a superseding story. The advisory is listed by
           satelle validate until the owner accepts it once with satelle advisory accept (recorded with who and why). Go ahead?
    User:  Yes.
    Agent: (writes the files on branch satelle/setup, commits, runs satelle validate --rev HEAD: no errors, the
           advisory still listed) and opens a pull request to main. Three things need you, because they are credentials and security settings:
           GitHub identities for grok's approvals and for landing, with their tokens placed on this host
           (satelle principal add); then branch protection on main requiring one approval; then, once the pull request
           is merged, satelle policy apply on the merged tip of main, the control branch (a branch that is not that tip is
           refused). Start satelle serve and tell me the first story.

The first apply brings kaikaku's workflow into force, so a second satelle policy apply is refused: further process
changes are kaikaku items, approved by a reviewer agent.

## Appendix H. Adopted from, distinct from

The direct competitor is Warp Factories (cloud control plane, prose blueprints judged by an LLM foreman, per-run
sandboxes). OpenRig is a local, open-source orchestrator of persistent CLI agent teams in tmux.

**Adopted.** From OpenRig: evidence separate from judgement (12.1); typed waits with a sweep (8.1, 12.2); context
by situation (8.2); a pre-launch posture view (validate --plan); reset-aware provider retry (rosters, 12.2); a
terminal monitor (16). From Warp: MCP intake (17); self-improvement that links each process fix to the failures it
addresses, and pinned-revision replays as regression checks (12.4); process files in Git with pinned runs (13).

**Distinct.** Gates are deterministic or independently judged and recorded against the revision; Warp's transitions
are prose judged by its coordinator and OpenRig trusts an agent's self-reported exit. Holds are scoped to the item,
with a candidate train and culprit isolation; neither has a merge-candidate stage. One hub ledger binds every claim,
gate, approval and landing. Process change is governed and judged by the policy in force, with migration; Warp
applies on merge, OpenRig edits live rigs. Independent judges are a validate rule, not advice. Per-story worktrees
are enforced. Local-first, MIT, no per-hour fee. The enforcement boundary is stated per harness, adopted in observe
and promoted per gate and harness.

## Appendix I. Kept and dropped

**Kept from v2:** the transactional store and its lock (factory/store.go); leases, epochs and fencing; authority
separate from workflow; item-scoped hold, fault and resume; independent approval; goals that cannot close on child
status; the four request modes with scoped answers and receipts (factory/decision.go); kernel.Diagnose with
location, consequence and repair; the candidate isolation verdicts (factory/delivery.go); the /v1 HTTP transport
with per-principal credentials (pool/); worker.Once's claim, renew and fence loop.

**Kept from 1.x:** stories with frozen acceptance; repo-owned TOML workflows; gate kinds (deterministic check, cold
judge of another family, operator's word); skills, constitution, principles; parallel stories in worktrees;
per-repo harness wiring; doctor; ID prefixes; most substrate content, as packs (appendix F).

| Dropped | From | Reason |
|---|---|---|
| Compiled process: substrate/delivery's embedded workflow and action-order check; story.go's plan, code, unit, propose actions | v2 | Process is substrate. The mechanisms they used stay. |
| Host types transitions as JSON (do), binds session IDs by hand, runs tests and commits | v2 | The operator became the throughput limit. |
| Exact tool names per station (kernel.GuardTool), no shell, a session per station | v2 | Unworkable for coding; excluded Code Mode. Globs, named commands, heartbeat leases renewed by the driver. |
| Station adapter executables (work -adapter) | v2 | Agents perform stations; gates run checks. |
| A new workflow key for every incompatible change | v2 | Versioned workflows with declared migration. |
| "Never sync ledgers" | v2.1 | Many machines need the ledger. One hub writes; machines hold verified replicas. |
| Tasks, executions, queues, seats, liveness guessing | 1.x | Stranded runs blocked batches. Candidates are items; leases bind worktree and session. |
| Category routing rules, part overlays, drift workflows | 1.x | Order-dependent and drifting. Intake names a workflow; one policy. |
| satelled, per-item chains, sync timers, chain adoption | 1.x | A daemon per user and per-item forks. |
| Shell-write inference in the edit gate | 1.x | Noisy and endless. Diff verification and a tripwire. |
| Hooks that fail closed; the escape file | 1.x, rev 1 | A crash stopped work. Hooks fail open; gates are the backstop. |
| Parking rounds, block-breaker task, orchestrator review | 1.x | Rounds raise a fault; delegated recovery; the driver replaces the orchestrator. |
| User-level hooks, auto-mode guidance, epic, update and upgrade | 1.x | Hooks per repo; goal replaces epic; doctor and install replace update. |
| cmd/satelle-server-2 as a third binary; a separate server repository | v2, 1.x | Protocol changes landed twice. Two binaries from one repository share the packages (SPEC 17). |
| Projects, intake projects, item migration between projects; rev 1's outbound link with an intent queue | 1.x, rev 1 | No workspaces: the server's factory replaces them (SPEC 17.4.1); satelle.dev is a factory's hub or not involved; 1.x stories are imported once (17.4.7). |

## Appendix J. Module layout and releases (section 17)

One Go module, github.com/orbelle/satelle/v2. Packages move from today's tree as shown; names are a direction, not
a freeze.

    cmd/satelle/       binary satelle: the CLI, serve (local hub and driver), work, tui, hooks
    cmd/satelle-server/   binary satelle-server: signed-out page, auth, /account, factories, web UI, hosted /v1 hub, MCP (SPEC 17.4)
    cmd/satelle-site/  binary satelle-site: the public site, stateless; help topics read from help/ (SPEC 17.4.2)
    kernel/            workflow interpreter, Diagnose, validate errors and advisories (no I/O)
    ledger/            store, events, hash chain, snapshot fold, blobs (from factory/store.go)
    protocol/          /v1 types, handler, client, credentials, protocol version (from pool/)
    replica/           replica, outbox, quarantine
    policy/            TOML at a Git revision; packs/<name>/ embedded
    frame/             the tui and --json frame model, shared by satelle tui and the web UI
    gitx/ gate/ hook/ driver/ tui/ migrate/  satelle only
    server/ (accounts, factories, web, mcp)  satelle-server only
    server/integrations/          satelle-server only: the integration mechanism (tables, deliveries, outbox, processor; SPEC 24)
    server/integrations/github/   satelle-server only: the GitHub App (JWT, installation tokens, webhook, install and link)
    site/              satelle-site only: page handlers; the docs pages render help/'s topics
    web/assets/        CSS, design tokens, fonts, layout partials; embedded by satelle-server and satelle-site

Import rules, checked by a test over go list -deps: cmd/satelle imports nothing under server/ or site/; cmd/satelle-server
imports nothing under driver/, gate/, hook/, gitx/, tui/ or site/; cmd/satelle-site imports only site/, web/assets/
and the standard library, plus help/ for the one embedded copy of the help text (help/ itself imports only the
standard library, so it brings text and nothing else), so it can hold no ledger, session or secret. satelle and satelle-server both import ledger/, protocol/, policy/ and frame/ (satelle-site imports none of
them), so a protocol or ledger change is one commit tested against both binaries. cmd/satelle-server-2 is removed at stage 6;
its handler becomes protocol/.

Releases: satelle takes the module's tags (v2.x.y, so go install works) and ships per-platform binaries;
satelle-server is tagged satelle-server/vX.Y.Z and ships its binary or container image; satelle-site is tagged
satelle-site/vX.Y.Z and ships its container image (SPEC 17.1). Each has its own version stamp,
changelog and artifact digest, and release evidence binds the exact commit. /v1 replies carry {protocol: N}; a
client and a hub with different N refuse each other with both versions named; CI runs the current satelle against
the last released satelle-server, and the reverse.

## Appendix K. 1.x failures and Satelle 2 responses (section 2)

Numbers in parentheses are SPEC sections.

| 1.x failure | Satelle 2 response |
|---|---|
| Judge quota exhausted (977 gate notes, 116 stories); fallback order rewritten four times | One ordered judge roster per gate; quota moves to the next legal judge and records a wait, never a round (12) |
| A security judge found a new shell bypass each round (sto_25ac5d0f: 16 rejections) | No shell-string scanning; rounds on every judging station; diff verification at the gate (9, 12) |
| Suite-lock waits and "database busy" counted as rejections | Per-host gate queue outside the timeout and round count (12) |
| Stalls of 24 to 42h before a first seat; 21 written handovers | The driver is satelle serve, not a chat; heartbeat leases; abandonment is a fault (8) |
| Stale bases, merge-main resets, candidates failing only together | Rebase to main before review, no round spent; one candidate at a time; culprit isolation (11, 14) |
| A branch could edit the gate judging it (sto_572e7f33, 36h) | Policy and hook wiring from the applied revision; process items judged by the policy in force (9, 13) |
| 34 drift stories for 33 releases; substrate copied per product | One policy in the control repo; members carry none; pack versions are a doctor finding, not a story (4, 5) |
| Every event carried one identity | Events record actor, actor kind (person, agent, satelle), harness session and host |
| Ownership lost between machines; satelled mirrors, sync timers, divergent chains | One hub per factory serialises claims; machines hold a verified replica; divergence stops, never merges (7) |
| 155 cancels each through gates; 24 requests opened, none answered | Bulk cancel is one recorded act; requests screened, capped and round-limited (15) |
| 13 of 17 operator requests settled by a ruling, a duplicate, a one-option question or quota | The screener checks whether a request is really unsettled, and settles or returns the rest (15) |
| Every CLI protocol change replicated in a separate server repo | One repository: CLI, serve and the satelle.dev server share ledger and protocol packages (17) |
| Satelle 2 itself bootstrapped with hooks parked | Hooks never fail closed; observe before enforce; escape is a person's recorded act (9, 10) |

## Appendix L. CLI listing (section 18)

    Setup      satelle init | install --harness LIST | member add NAME --checkout P --worktrees W
               satelle pack list | show NAME | add NAME... [--set K=V] [--dry-run]
               satelle validate [--rev REV] [--plan] | doctor [--live] [--agents] [--fix] | help [TOPIC] [--json]
               satelle factory doctor [--json] [--root DIR]   read-only: this host's control checkout, substrate,
                                                              members, agent CLIs and hub, each with its fix
               satelle factory setup [--no-clone] [--root DIR]   a clone to a running factory: joins the hub
                                                              satelle.toml names or creates the first ledger, grants
                                                              [principals], the first apply, members, harness rules,
                                                              doctor; one line per step, idempotent (4.1)
               satelle policy apply REV [--branch B]   the owner; refused once a workflow with an apply station is applied
               satelle principal add NAME --kind person|agent --roles R,... [--os-user U]   a person, at the hub
    Driver     satelle serve [--hub URL] | work --hub URL [--max N]
    Intake     satelle story new FILE | goal new FILE     any principal with role intake, person or agent
               satelle story done ID --revision SHA       the owner: a bootstrap story whose work already landed
               satelle story import-1x FILE --member M [--dry-run] [--allow-unverified]   the owner: 1.x stories, once (SPEC 17.4.7)
               satelle story export-1x --server URL --token-file F --project P --out DIR [--verify MANIFEST]   read-only, 1.x's MCP read tools (SPEC 23.8)
    Cut-over   satelle migrate-1x member CHECKOUT --from V1CONTROL --into V2CONTROL [--name N] [--v1-bin P] [--dry-run]
               satelle migrate-1x self CHECKOUT | control V1CONTROL [--v1-bin P] [--dry-run]
               satelle migrate-1x restore RECORD [--v1-bin P] [--dry-run] | list   the owner: a repository off 1.x and back (SPEC 23.7)
               satelle migrate-1x parked --record ITEM | --clear [--dry-run]   the owner: this host's parked marker (SPEC 23.7, 23.11)
    Operator   satelle open ITEM | answer REQ ANSWER [--receipt]
               satelle resume ID --evidence E | cancel (ID... | --before DATE --state S) --reason R   one recorded act
               satelle escape --reason R (--item ID | --gate G | --all) [--for D] | classify EVENT (tp|fp)
    Read       satelle tui [--json] [--all] | status [ID] [--observe] [--json] | log ID | pull [--reset]
    Message    satelle msg send --item ID --kind K --file F | msg list --item ID [--unread]   (stage 6a)
    Agent      satelle context | run NAME | commit -m M | push | attach NAME FILE | done | fault ... | ask --file F
    Harness    satelle hook HARNESS EVENT

## Appendix M. Policy apply in the bootstrap, and messaging (sections 4.4, 8.4, 11, 13)

### M.1 Policy apply until landing and migration are built

- **Who.** apply requires a person principal with role owner and no SATELLE_ITEM. There is no interactive-terminal check:
  that is specified for answer and escape (15.4), and the bootstrap runs apply non-interactively, so it is attribution only.
- **What it accepts.** Only the tip of the control branch, local or origin (a revision on another branch, HEAD or a SHA that is not
  the tip is refused with the ledger unchanged). The owner names the branch at the first apply (--branch, default main); the
  ledger records it with the policy.apply event; a later apply uses the recorded one and refuses a different --branch. A candidate
  whose members.self.main differs is refused: moving the control branch is a migration, not built.
- **What it checks.** kernel.Diagnose, including kind prefixes (three lowercase letters, one per kind, unshared; req stays on
  kind request; sto is story's prefix until that kind is redeclared); a changed workflow needs a higher version; members must be declared; until migration (stage 10)
  it refuses a change to a workflow with active items, removing a station or a member they stand on, changing the prefix of a
  kind with items, and dropping a command an active item's workflow needs. A commission after an applied policy is refused.
- **Placement.** Named workflow, else the member's default_workflow, else the kind's only workflow; never a workflow whose commands,
  station or gate, the member does not declare (the story stays unplaced and apply reports it). No gate runs at placement.
- **The ledger's copy.** The ledger keeps the applied workflows (State.Policy: revision, name, mode, workflows, member and workflow
  missing commands) for placement, intake and the frame, so none reads the working tree after the first apply. Live decisions
  still read git show at the revision (9.2).
- **Finished stories** (story done, or a bootstrap story recorded done) are history: they pin no workflow, and keep the station and
  route of the version they finished on.
- **Intake.** A story file is recorded with its repository-relative source and a digest of its content without id; a file whose id,
  source or content is already in the ledger is refused, a file carrying an id the ledger never minted is refused, and the minted id is written back only if the file is unchanged and regular.
  story done ID --revision SHA is the owner's, for a bootstrap story whose work already landed.
- **Ledger-level events** carry as subject the factory name (init), the principal (principal.add), the hub ID (ledger.upgrade) or
  the policy commit (policy.apply). principal.add records the granting actor's kind from before the grant.
- **Not built:** landing at apply, principal removal, pack list, show and add (stage 16), migration.

### M.2 Messaging (section 8.4)

Source: a study of OpenRig's messaging and the lessons in competition notes. Satelle never uses terminal keystrokes or screen
scraping as a control plane between agents; a terminal manager only lets a person attach.

- **Events.** msg.sent {item, epoch, msg_id, kind, to_item, to_role?, revision?, ref_event?, body | body_blob (over 4 KiB)} and
  msg.delivered {msg_id, to_session, to_epoch, channel: hook | context}, written by POST /v1/command and replicated by the sync of
  appendix D. The sender is the hub-authenticated principal and lease epoch, never a client-supplied field.
- **Kinds (closed):** handoff.note, advisory.note, rework.findings, recovery.hint, operator.note; the driver also sends hold.notice,
  request.answered and cancel.notice. No raw mode, no slash-command text, no broadcast; the substitute is item-scoped driver events.
- **Who may send:** the driver to any leased item; a leased agent to its own item's next lease (handoff.note); advisory.note across
  items only where substrate allows it, per (from_role, to_role, kind), within one member and workflow; a person to any item as
  operator.note (distinct from answer and escape). **Refused by the kernel:** any performer to a judge, reviewer-approver,
  screener, or another workflow's member (cold review, G17, G28).
    [messaging]
    allow = [ { from_role = "developer", to_role = "developer", kind = "advisory.note" } ]
- **Delivery.** satelle context and the fail-open SessionStart hook (after compaction too), and UserPromptSubmit for an interactive
  session, read undelivered msg.sent events addressed to the bound item from the replica (a handoff goes to the next lease of to_item, any later epoch than the sender's, which does not exist yet at send) and inject them, framed
  <satelle-message id kind from authority="none"> as informational, then record msg.delivered (honest: handed to the hook). No
  waiter process. A terminal manager may type a pointer (satelle msg list --unread) into an idle terminal, never a message body.
- **Non-authority.** No handler advances a station, passes or waives a gate, grants scope, answers a request or alters a lease
  because of a message; station policy and acceptance override any message.
- **First step (stage 6a):** the two events in ledger schema 3, hub validation with default deny, send and list, rendering in context
  and SessionStart, and the driver emitting rework.findings, request.answered and recovery.hint on transitions.
