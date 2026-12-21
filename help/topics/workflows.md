Declare a workflow: stations, routes, rounds and who performs each station.

MECHANISM

A workflow (.satelle/workflows/<name>.toml) moves items of one kind through stations. Each station either has an
agent (the driver launches it in the item's worktree) or none (the driver itself runs its gates or action). A
station presents when its work is done; its gates decide: pass follows next, a rejection follows return with
findings, and after rounds rejections the item faults and holds (Jidoka). A hold is a state of the item, not a
station. Any process can be a workflow: code delivery, a docs review, a deployment promotion.

Review findings and follow-ups: from round two a review finding in code the rework left unchanged (scope
unchanged) is deferred, not blocking. A review that rejects returns the story with every finding, deferred ones
included, so the story fixes them in its own rework and no follow-up is raised. A hold names only the gates that
failed. When a review station's gates pass and the story moves on, Satelle records what that pass deferred
(review.deferred, empty when nothing was), with each finding's gates and reviewers, a reused verdict's
included. Only a station's latest such record counts: a story that passes the station again after a return, a
re-presentation or a resume replaces it. When the story lands (a release train's landing or a land station)
Satelle raises one follow-up story per distinct finding (rubric ID and FILE:LINE) across those records, on the
parent's workflow and member, from the landed revision and naming every gate and reviewer that reported it
(review.follow-up). A story cancelled before it lands, or on a workflow that never lands, raises none; its
review.deferred records stay on its record.

FORMAT

    name, kind, prefix, version, start     identity: file name = name; prefix is 3 lowercase letters (IDs prefix_<8 hex>)
    mode                                   observe | enforce for the whole workflow (default: satelle.toml's)
    [stations.<name>]
      role, agent, skill                   who performs it; agent pins an agents.toml entry
      task, risk                           or the driver selects one from the pool by task and risk (low|medium|high)
      worktree, scope.write, scope.deny    a tree-writing station and the globs it may write
      commands                             named commands (satelle.toml members.<m>.commands) it may run
      outputs                              named attachments required before presenting
      reads                                records (satelle attach NAME) whose latest body the session and judges receive
      gates, return, rounds                obligations, where a rejection goes, rejections before a fault
      next, terminal, wait, action         route on; end; typed wait; a kernel Git action (rebase, select, merge, isolate, land, apply)
      command, extract, select, lock       action argument, culprit route, selection, candidate lock
      mode                                 per-station observe | enforce
      category                             where flow counts its items: backlog, plan, code, test, approved, merge,
                                           integration test or release; validate refuses any other
    [migrate.from.<version>] stations = { old = "new" }   station map when version increments

Flow categories: satelle status, satelle tui (Flow view) and the factory page show flow as one row per category in
that fixed order, with its items and load, each expanding to its stations in route order; a release train's
candidates count under their station's category. A station that declares no category takes its action's default:
select approved, merge merge, isolate integration test, land, run and apply release, rebase test; else a terminal
station, or a command station whose next station applies, release, a wait approved, an agent with a worktree code, an agent without one plan, the start station
backlog, any other test. validate reports the defaults as one default-category advisory per workflow.

Which workflow a new story goes on (satelle.toml, read from the applied policy, never the working tree):

    [members.<m>]       default_workflow = "delivery"
    [members.<m>.workflows]   feature = "delivery", docs = "docs", process = "substrate"   category -> workflow
    precedence: the story's own workflow = "...", else members.<m>.workflows.<its category>, else
    members.<m>.default_workflow, else the only workflow of kind story. Each routed workflow must be declared, of
    kind story, runnable by the member's commands, and its category listed in kinds/story.toml (when it lists any).

Which hosts claim a member's stories (satelle.toml):

    [members.<m>]       needs = ["flyctl"]   programs its stations need, each a program name or absolute path
    A satelle serve claims the member's stories only when each is on its PATH; a story no joined host can run waits
    naming the missing program and each host, and satelle factory doctor lists each joined host's programs.

Which members' sessions may run a program (satelle.toml):

    [[members.<m>.owns]] program = "flyctl", env = ["FLY_API_TOKEN"], config = ["FLY_CONFIG_DIR"]
    Only a session bound to the live lease of a story of member <m> runs the program: validate rejects a program
    two members own. Every other session (another member's story from satelle serve, satelle open or a recovery,
    an orchestrator session, or a session bound to no live lease) starts with each env variable another member
    declares unset and each such config variable pointing to an empty directory the session owns, so the program
    cannot authenticate; the claude SessionStart writes the same to CLAUDE_ENV_FILE and records a hook gap when
    it is unset. The claude session guard refuses the program as a command word (directly, after sudo, env, exec
    or command, by path, or inside $(...) or backticks, quoted or not) in enforce mode and records would_refuse
    in observe mode, naming the program and its member.

Which service each of a member's stories concerns (satelle.toml):

    [members.<m>]       services = ["web", "server", "hub", "cli", "platform"]   each a plain label, listed once
    Every story of the member then carries exactly one tag service:<name> naming one of them: story new, MCP
    create_story, story revise and story tag refuse none, an unknown one or two, naming the member's services. A
    member that declares no services takes no service tag. A story raised before its member declared services is
    shown with no service and keeps its place; satelle show, status --json and MCP get_item name each story's service.

The agent pool and launchers (agents.toml) and the driver (satelle.toml):

    [agents.<name>] harness, family, model, launch = [argv]
      performer placeholders: {prompt} {prompt_file} {settings} {session} {dir} {context} {log} {model} {item} {epoch}
      reviewer/judge placeholders: {prompt} {prompt_file} {session} {settings} only (validate rejects unexpanded placeholders)
      {prompt_file} is the path of a 0600 file holding the full prompt (a performer's is its {context} file); a
      {prompt} argument over max_arg_bytes, or an argv and environment over the host's ARG_MAX, becomes a short
      pointer to that file (read it completely, follow it exactly), recorded as "prompt by file: N bytes over
      max_arg_bytes M"; over ARG_MAX even with the pointer, nothing is launched
      cost (low|medium|high), suited_to = [task types], max_risk, max_parallel, read_only, launcher
      max_arg_bytes = 98304 (positive integer; unset: the host's built-in value, 98,304 bytes on Linux and
      24,576 bytes where no value is verified, macOS and Windows today), max_prompt_bytes = 400000 (positive
      integer; unset: no limit). A start over max_prompt_bytes is never launched and never cut: the agent is
      dropped for that item ("start N bytes over max_prompt_bytes M" in agent.selected) and selection goes on;
      with no agent left the item holds with obligation launch, naming each agent, the total, the limit and the
      three largest parts, until satelle unpark or a change to the applied policy. The whole start goes to the
      context file, measured by part (constitution, principles, skill, story, findings, resume, rest), and
      agent.selected and session.launch record the parts, the total and the bytes of the argv with the
      environment. Validate errors when an agent's max_prompt_bytes is below the constitutions it receives
      plus its largest skill and principles, and advises tight-start under a quarter left. satelle doctor
      --agents lists the limits, the largest open start (performed or reviewed) and its headroom (warning under 10%)
    [launchers] default = "hc", fallback = "headless", hc = { start = [..., "{launch}"], alive = [probe argv] }
      a launcher's start command wraps the agent's launch ("{launch}"); with alive, start returns at once
      and the session lives while the probe exits 0 (a terminal manager); headless is built in
    HEADLESS CLAUDE MODE: the driver runs every headless claude performer (harness claude, a launch with -p or
      --print) in --permission-mode auto, whatever mode the launch names: acceptEdits, default, plan, another mode
      or none becomes auto in place (appended, before any --, when none is named), and the launch's other
      arguments are unchanged; satelle doctor --agents shows and probes the performer argv the driver runs.
      Why: a headless claude session runs no command in any other mode, so a launcher mistake would leave
      every session unable to run git, satelle commit, push or done, including the substrate story that must
      fix that launcher; in mode auto the autoMode rules of the launch settings ({settings}) decide. A
      launch naming auto or bypassPermissions, or with --dangerously-skip-permissions, and a claude launch without
      -p run as declared. session.launch records mode = { flag, policy (the named mode, "" for none), used }, and
      satelle show (mode:) and the session log say the driver replaced it. Other harnesses and satelle open are
      launched as declared
    MEMBER SETTINGS: a claude performer the driver starts in a worktree of a member other than the control
      repository runs with --setting-sources user,local (first, replacing any the launch names), so the member's
      tracked .claude/settings.json is never loaded and only the generated --settings apply; claude reviewers
      already run with --setting-sources user. Launches into the control repository are unchanged. satelle
      factory doctor advises on each .claude file a member's main tracks; removing it in a story is the clean-up
    [driver] max_parallel = 2 (performer sessions at once on this host; reviewers never take one of these slots),
      max_reviewers = 2 (judge or approval runs holding a review slot at once on this host, and cold reviewer
      sessions at once across every review and a station's gates, which run concurrently; default 2; validate
      errors on a negative value at driver.max_reviewers; each reviewer agent's max_parallel bounds its own
      reviewer sessions too; a review run never takes the host check slot (gate.lock), so command checks keep
      running while long reviews are under way: satelle help gates, SLOTS), max_gates = 2 (gate runs, a station's
      check suite, at once on each host; a further run waits and satelle status names the limit; unset or 0: no
      limit; validate errors on a negative value), redispatch = 1 (lapses before a hold),
      git_name = "Satelle", git_email = "satelle@example.com" (the author and committer of the driver's own
      commits, a candidate's merge commits; both or neither, validate errors on one alone or a malformed value;
      default Satelle <satelle@localhost>, never the host's git config user.name and user.email),
      reload = ["binary", "policy"] (when satelle serve re-executes itself; unset: ["binary", "policy"]; []: never), restart = "2026-12-16"
      (an opaque value a policy change sets to ask for a re-execution, with "policy" in reload), member = "app"
      (the member whose main satelle status compares with the driver's build); see DRIVER SELF-RELOAD;
      check_caches = ["/var/tmp/factory/gocache"], check_cache_limit = "20G" (absolute cache directories the
      checks write, each kept under the limit: when none of the driver's checks or train passes runs, at most every
      10m, it removes a cache's least recently modified files until it fits and logs the bytes freed; units K, M,
      G, T; no limit: nothing is trimmed; validate errors on a malformed limit or a relative cache path),
      gate_hosts = { unit = ["agents-host"] } (per gate resource, the hosts whose satelle serve runs the command
      checks naming it: the first named host that is live runs a station's suite and records its results, with that
      host as their origin; the primary and hosts not named run none while one is live, the primary records a wait
      naming them while none is, and runs the suite itself once none has been live for a minute, the result's
      fallback saying why; no gate_hosts: the primary runs every gate; satelle help gates, SLOTS)
      pressure = { cpu = 30.0, io = 40.0 } (a percentage per /proc/pressure file: while its "some" avg60 is
      above the limit the host starts no new performer session and logs the pressure and the limit; gate runs,
      reviews and the train still run; an unreadable file is shown unread and holds nothing; validate errors on a
      limit not above 0 and at most 100),
      buffers = { unit = 4 } (per check resource or station, the work bound for it: the stories at a station
      that uses it plus the sessions in flight at stations upstream of it on their route; once that reaches the
      buffer no new session starts at those upstream stations, the wait naming the resource, the count and the
      buffer; stories past it and routes that do not use it start as usual; validate errors on a buffer below one
      or a name that is no station and no resource). With either set, a story returned for rework starts before
      one not yet started of the same priority. host.local.toml's [driver] pressure, buffers and pressure_dir
      (default /proc/pressure) override them for one host; status and tui show each host's pressure, limits,
      buffers with their counts and whether it holds sessions back; satelle status names a host over a pressure limit
      as the factory's constraint while work that can run on it waits
    [flow] open_limit = 50 (the factory's limit on open work; a positive integer, validate errors at
      flow.open_limit on zero, a negative or a non-integer value; no [flow] table or no key: no limit, there is no
      default). It bounds the unstarted backlog: the stories not yet started, those in the inbox (unconfirmed
      included) and those queued at their workflow's start station; a story at a later station (running, approved,
      waiting for the train) is not counted, nor is a cancelled story (one raised to record work done outside the
      factory and cancelled with --landed-at included). It applies to agent principals only: an agent's satelle
      story new at or above the limit raises the story unconfirmed into the inbox with the reason (over_limit on
      story.new), and only a principal holding a role over_limit_roles names confirms it (satelle story confirm
      ID), a person or an agent alike; below the limit it is raised as with no limit. A person, story new
      --superseding ID (an open story it replaces) and a story an open story names in its dependencies (## Depends
      on, a "Depends on:" line or a depends-on:ID tag, by path or file name) are raised as with no limit. satelle status (and --json,
      flow) shows the unstarted count against the limit in force, how it was computed (limit_in_force) and the
      stories waiting for a role to confirm them (awaiting_person), oldest first. Story new no longer defers;
      flow.deferred files an earlier limit deferred are still listed while waiting.
    [flow] open_days = 3 (optional, a positive integer; needs open_limit): the limit in force is the larger of
      open_limit and open_days times the stories done per day over the last 7 days (stories done, never
      cancelled, counted by their last advance, story done or story close in the window; rounded up).
    [flow] over_limit_roles = ["owner", "operator"] (the default): the roles whose holders confirm a story raised
      over the limit.
    Dependencies: a confirmed story whose ## Depends on section, "Depends on:" line or depends-on:ID tag names a story
      by id, path or file name waits at whatever station it is queued at (its start, or a later one it was
      confirmed, resumed or unparked at; any but a terminal or train station), whether satelle story confirm, the
      web or MCP confirm_story confirmed it, while that story is not done: no claim takes it, the driver records a
      wait naming it, and from the moment it is queued, before any sweep, satelle status and
      satelle show show the story waiting and the stories it waits for by id (satelle status --json: waits_for;
      satelle show --json: waits[].waits_for). The next sweep after they are done works it as any other. A named
      story superseded (story cancel --superseded-by, or story new --superseding) is replaced by its superseding story; one cancelled without a
      superseding story holds the waiting story (obligation dependency-cancelled, the cancelled story as
      evidence). story new and story revise refuse a story whose dependencies name it back, and satelle validate
      errors on such a cycle among the ledger's open stories, naming it.
      window = "14d" (the window velocity, dwell and complexity are measured over) and stale_age = "14d" (an item in
      backlog or in progress longer than this is listed stale by satelle status and satelle tui with its recovery);
      each a positive duration (d, h or m), validate errors at flow.window or flow.stale_age otherwise; no key: no
      velocity window and nothing is listed stale, there is no default.
      stale_after = "30d" (a story unconfirmed in the inbox, or queued unstarted at its workflow's start station,
      longer than this since it was raised, confirmed, placed or last kept is listed by satelle status --attention
      with its age, and the driver raises one decision request to the owner listing them: its keep option runs
      satelle story stale keep for every story listed, its archive option satelle story stale archive, which
      cancels them; one such request is open at a time). A positive duration, validate errors at flow.stale_after
      otherwise; no key: nothing is listed or raised. The request needs a requests.toml policy with role owner
      and mode decision (a person-mode policy is refused); without one the stories are still listed.
      [flow.limits] lead_time = "1d", [flow.limits.wait] code = "2h" and [flow.limits.rounds] code = 4 (the
      factory's limits on one story: its lead time from leaving the workflow's start station, the waiting of its
      current visit to a station, and its visits to a station; durations d, h or m, rounds a positive integer, each
      station one a workflow declares, validate errors at the key otherwise; no key: no limit). When an open story
      passes one, satelle serve records one flow.limit event naming the story, the limit, the measured value and
      the limit's value, once per limit (once per visit for a wait); satelle tui lists them at the top of its
      Activity view and satelle status --json under flow_limits. Waiting is the time a performer station holds
      no agent's claim before the story is presented (a lapsed or released lease waits again), and the visit less
      its gates' own ms elsewhere (checks run one after another, so their ms add; judges run together, so the
      longest counts).
    [kaizen] skill = "kaizen-review", roster = "kaizen", repeat = 2, workflow = "delivery" (member = "self"
      optional): when a story reaches done the kernel records improvement.due, and satelle serve gives one agent of
      the roster, cold, only that story's own ledger record (its events, time per station, rework rounds and the
      costs its events show, each with its signature) with the skill; the agent prints one JSON finding, recorded as
      improvement.finding: nothing to change, or one proposal naming the signature of the recurring cost it removes
      (workflow, station and gate with finding IDs, or a source such as wait or hold with its gate or cause) and the
      events that show it. The review never holds the story: a failed run is recorded as improvement.failed, an
      unavailable agent as improvement.wait (retried), and the story stays done. The filter raises a proposal as a
      story with origin = "improvement" on the workflow (member: member, else the reviewed story's) only once its
      signature appears in at least repeat done stories' records (else improvement.dropped with the count), merges
      it into an open proposal with the same signature (improvement.merged, not raised), and with the unstarted
      backlog at the open_limit records improvement.deferred. No [kaizen] table: no review runs; validate errors on a skill without roster,
      repeat or workflow, a non-positive repeat or an undeclared roster, workflow or member.
    [stories] keep_files = false (the ledger is the only copy of a raised story: story new removes the file it
      raised from, and satelle serve removes a done or cancelled story's file from the control checkout; absent or
      true keeps files and writes the id back; satelle help stories, WHERE A STORY LIVES).

    Forge pull requests: when a land action's push brings an open pull request's head commit to main, the forge
    (GitHub, for one) marks that pull request merged by the account whose credential pushed. To keep a person's
    account off automated landings, run the PR and land commands with a driver/bot credential (a bot account or
    GitHub App token; Satelle provisions none). Driver-opened pull requests take the story title, not the last
    commit subject. See satelle help release (DRIVER IDENTITY AND THE FORGE).

    Effective risk: a station's risk is raised by the story's own risk (front matter risk = "low|medium|high"),
    by every agents.toml [[selection.risk]] rule whose when matches the story (member, category, kind: a name
    or a list; tags_any: a list; every condition must hold), and, with [selection] escalate_on_rework = true,
    by one level for each rejected round recorded at a station that returns the story to this one, up to high.
    Nothing lowers it below the station's. satelle validate names a rule with an unknown when key or risk as
    selection.risk[N]. For example, so that infra and kernel stories, and reworks, go to the most capable model:

      [selection]
      escalate_on_rework = true
      [[selection.risk]]
      when = { member = "satelle-2-infra" }
      risk = "high"
      [[selection.risk]]
      when = { tags_any = ["surface:kernel", "surface:hub", "surface:auth"] }
      risk = "high"

    One harness with several models is several pool entries (claude-opus max_risk high cost high,
    claude-sonnet max_risk medium cost medium): the cheapest allowed at the effective risk wins.

    The driver selects: suited to the task, max_risk at least the effective risk, not read-only at a tree
    station, not cooling after an unavailable launch, installed, an agent principal with the station's role,
    under max_parallel; then the cheapest, then the least recently used. It records agent.selected with every
    candidate and why it was dropped, the effective risk, risk_from (station, story or selection.risk[N], with
    " + rework" when escalation raised it) and risk_parts. A pinned agent stands; one whose max_risk is below
    the effective risk is a wait with that reason.

    Unavailable agents: a launch is unavailable when its session exits 75, prints a first line SATELLE-WAIT
    quota|busy|rate-limit|expired|auth [RESET], cannot be executed (cause launch; also a shell exit 126 or 127
    before the session binds), or exits before its session binds with output matching one of the agent's
    [agents.X.unavailable] output patterns (Go regular expressions; the cause, expired, quota, rate-limit or
    auth, is read from what matched). The driver records agent.unavailable (agent, cause, reset, until, host,
    scope, the output as a blob) and the agent cools until the reset, else for its cooldown (default 30m,
    doubling at each consecutive unavailable launch up to 4h; its next successful launch resets the doubling).
    The lapse that follows has cause unavailable: it counts toward no abandonment (redispatch) and no round,
    the worktree is kept and the next session starts in situation resume. A cooling agent is dropped from
    selection as "unavailable until T (cause)"; with none eligible the item waits (driver.wait cause quota)
    until the earliest reset (a suited agent merely at max_parallel is a queued wait, not a quota one). After
    6 unavailable lapses of one item within 24h with no agent available to it since (a session that binds,
    presenting, a hold or an unpark starts afresh), and then 6h more with none available, the item holds with
    obligation infrastructure naming them (satelle unpark it once one is back). A quota, busy or rate-limit cools the agent on every host (a shared account); expired, auth and
    launch cool it only on the host where they happened. Judges record the same agent.unavailable (satelle help
    judges). validate errors on a pattern that does not compile or a cooldown that is not a positive duration.

    Backup agents: backup = ["b", "c"] on [agents.a] names other pool agents, in order, that stand in for a
    while it cools. When the agent selection would take (the station's pin, or the pool's cheapest, least
    recently used) is cooling, the driver walks its list and takes the first entry eligible by every rule above
    (suited to the station's task, max_risk, installed, a principal with the station's role, under its own
    max_parallel, not cooling); each entry passed over is recorded with why. With none eligible the pool's
    next agent is considered (a pinned station has none). A backup of a family new to the item is also
    dropped as "would leave no reviewer of another family" when a judge or approval roster still ahead in the
    workflow would then hold no entry of a family outside the item's performers. agent.selected records
    fallback = true, instead_of, the entry's position and why (for example "claude unavailable until T
    (quota); backup claude-api at position 1 of its list"). A backup whose launch proves unavailable cools and
    the item is dispatched again at once to the next entry; when the list is spent the item waits as above.
    Only the cooling agent's own list is followed (a backup's backups are not), so two agents may name each
    other. spend = "paid" marks an agent whose use is paid: status --json (backups, who.spend) and tui show
    it in use with the item it serves. validate errors on a backup that is undeclared, the agent itself or
    named twice, and on a spend other than "paid".

    Back to the primary: a cooling agent is offered no work until its reset or cooldown passes. Then, when a
    station (or a review roster) wants it, the driver runs its probe = [argv] once, if it declares one (a
    cheap command, no placeholders, run in the control checkout, 2m at most; exit 0 means available): exit 0
    records agent.recovered (by probe) and the agent is selected as before; any other end records
    agent.unavailable with role probe (the cause read as a launch's: SATELLE-WAIT, exit 75, a program that
    cannot run or the unavailable output patterns, else the cause it cooled under) and it cools again with
    its cooldown doubled. Either way the probe's output is a blob named by the event, and a probe runs at
    most once per cooling period per agent: a station that wants the agent while its probe runs waits for
    the outcome before it selects, and a probe stopped with the driver records nothing, so it runs again.
    The cooling that must pass is the longest one recorded, as status shows it. Without a probe its next
    real launch is the test: its session binding, its satelle done, or its verdict as a reviewer, records
    agent.recovered (by launch); only agent.recovered ends a recovery, and one recorded on another host
    does not end a host-scoped cooling. agent.recovered ends the doubling. Every selection tries the
    primary first, so the next station or round goes back to it; a session running on a backup is never
    interrupted. status --json (agents) and tui show each agent, one per line, as available (recovering
    while its probe or next launch is due), cooling until T (cause), or backup for X with the items it
    serves. validate errors on a probe whose first element is empty.

SCHEDULED TASKS: satelle.toml declares a schedule for a workflow of kind task, and the work repeats with no
person or outside push to start it:

    [schedules.daily]
    workflow = "nightly"
    every = "1d"
    offset = "2h"
    member = "self"

workflow names a workflow whose kind is "task". every is a positive count and a unit d, h or m. offset is
optional and shorter than every (here due at 02:00 UTC each day). member is optional when the factory declares
one member. Due times are every apart from the Unix epoch in UTC, shifted by offset. Only the serve that holds the driver
lease sweeps: when the latest due time has no run, it records task.due and one item of kind task is placed on
the workflow, with an ID derived from the task and the due time (tsk_ and eight hex of their digest). The hub
refuses a second run for the same task and due time, so a driver-lease handover never creates two; a stale
primary's create is fenced. After an outage only the latest due time gets a run, never the ones it missed. A
run is claimed, leased and gated like any item: a worker that stops lets its lease lapse and another worker
finishes it, and it reaches done once. When the next due time arrives and the previous run is not done (it
failed a gate, or is still at a station), that run is held (task-superseded) with evidence naming the next
run, its rejections and the failed gate results, and the new run is created. validate errors on a schedule
naming an undeclared workflow, a workflow of another kind, an undeclared member, or an unreadable every or
offset. status --json lists tasks: each task with its workflow, every, last_run, last_due, result (done,
cancelled, held, running or waiting), station and next_due.

A schedule with moved = true raises a run only when its member's main has moved: at each due time the primary
reads the tip of main, and raises one item for that tip (its revision) when no item is open on the workflow and
the task's last run was raised for another commit. Such a schedule may name a workflow of any kind, such as
publish, and never supersedes a run.

PUBLISHING AS A WORKFLOW: a station with action = "run" and actions = "FILE" (a GitHub Actions workflow of the
member's github.com origin, such as regression.yml) is the primary's: when an item reaches it, satelle serve
dispatches the workflow on main with commit set to the item's commit (gh workflow run). It records the dispatch
in the ledger before gh runs (run.requested, naming the runs already on the commit), so a restarted or new
primary finds the run it started and never dispatches it twice; a request whose run does not appear within 15
minutes is dispatched again. It records the run (run.dispatched), waits for it across sweeps, and records its
conclusion (run.concluded) and its run id, URL and conclusion as the station's gate result. success moves the item to next; any other conclusion holds it there (run-failed) with the failing job
and step as evidence, and no later station runs. A station with action = "update" waits for every joined worker:
each worker behind the item's commit updates and reloads at its next pause between sweeps ([driver] update =
"release"), and reports its version and commit; the item moves on once every live worker reports the item's
commit (fleet.updated). The publish pack (satelle help packs) ships the publish workflow: regression (the
Regression run), publish (the Release run, which publishes the release and its images and deploys nothing; the
infrastructure deploys them), verify (every server machine's /healthz names the commit and command set, in the
Satelle-Commit and Satelle-Commands headers) and update. When a workflow declares such stations, an agent session's gh workflow run of those
workflows and satelle update are refused in every mode (rule publish-workflow), naming the workflow and station.

EXAMPLE: a docs review in which a writer drafts, a proofreading command checks, and an editor agent of
another family judges.

~~~toml
# .satelle/satelle.toml
name = "handbook"
mode = "observe"

[members.self]
origin = "git@github.com:me/handbook.git"
default_workflow = "docs"

[members.self.commands]
proofread = "vale docs/"
~~~

~~~toml
# .satelle/agents.toml
[agents.writer]
harness = "claude"
family = "anthropic"
launch = ["claude", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]

backup = ["writer-api"]           # stands in while writer cools (satelle help workflows)
probe = ["claude", "-p", "Answer ok."]   # run once its cooling passes; exit 0 returns to writer

[agents.writer.unavailable]       # output that means the service, not the work, failed; cooling after it
output = ["(?i)usage limit reached", "(?i)oauth token has expired|please run /login"]
cooldown = "30m"

[agents.writer-api]               # the same family through an API key
harness = "claude"
family = "anthropic"
spend = "paid"
launch = ["claude-api", "-p", "{prompt}", "--permission-mode", "auto", "--output-format", "stream-json", "--verbose", "--settings", "{settings}"]

[agents.editor]
harness = "agy"
family = "google"
launch = ["agy", "-p", "{prompt}"]
read_only = true

[rosters]
editorial = ["editor"]
~~~

~~~toml
# .satelle/gates.toml
[gates]
scope = { kind = "check", builtin = "scope" }
proofread = { kind = "check", command = "proofread" }
edit-review = { kind = "judge", skill = "edit-review", roster = "editorial", panel = 1, combine = "all" }
~~~

~~~toml
# .satelle/workflows/docs.toml
name = "docs"
kind = "page"
prefix = "pag"
version = 1
start = "draft"

[stations.draft]
category = "code"
role = "writer"
agent = "writer"
skill = "write"
worktree = true
scope.write = ["docs/**"]
commands = ["proofread"]
gates = ["scope", "proofread"]
return = "draft"
rounds = 3
next = "review"

[stations.review]
category = "test"
gates = ["edit-review"]
return = "draft"
rounds = 2
next = "published"

[stations.published]
category = "release"
terminal = true
~~~

GRANTS: the owner gives the writer agent its role before validating against the hub:

    satelle principal add writer --kind agent --roles writer

DRIVER SELF-RELOAD

satelle serve can re-execute itself in place so a rebuilt binary (a release train's post-land command, satelle help
release, POST-LAND COMMANDS) takes effect without a person restarting it. The applied policy's [driver] decides:

    [driver]
    reload = ["binary", "policy"]   # binary: its executable file's content changed; policy: restart changed
    restart = "2026-12-16"          # change it (with "policy" in reload) to ask serve to re-execute
    member = "app"                  # optional: whose main satelle status compares with the running build

Unset reload means reload = ["binary", "policy"] (the default), so a rebuilt or updated satelle takes effect with no
one restarting serve, and serve never runs an older build than the CLI and hooks that share its executable. Set
reload = [] to opt out: serve then never re-executes. An explicit list is taken as written. satelle doctor and satelle
status print the effective reload and whether it is the default or declared (reload: binary, policy (default)); doctor
warns when binary is not in it. The check runs strictly between sweeps, never during a sweep or a
train step. The executable is the file serve was started from, compared by its content digest; nothing names a
repository, member, station or build command. Before re-executing, serve verifies the replacement: a regular,
executable, non-empty file whose "satelle version" answers as Satelle 2. A missing, non-executable, truncated or
failing replacement is logged once, serve keeps running its current build, and that same file content is not tried
again until the file on disk changes. A verified replacement whose content differs from the running build must
also accept the applied policy: serve runs it as "satelle validate --rev APPLIED --json" in the control checkout
(plain validate and its exit status for a build without --json) and compares its errors with its own. One the
running build does not report holds the reload: serve keeps running its current build, logs "reload: held" with
the diagnostic, records the hold in .satelle/runtime/driver.json (reload_hold), and satelle status shows RELOAD
HELD under the driver line with the build, the applied revision and the diagnostic. The same build is not tried
again until the file on disk or the applied policy changes; a policy migrated so the build accepts it, or a build
that accepts it, clears the hold. A verified and accepted replacement: serve stops sweeping, waits for the in-flight train
pass, local reviews and session starts to settle (live performer sessions keep running, none is stopped), renews
the leases of the sessions it supervises, writes them to .satelle/runtime/driver-handover.json, logs the reload and
calls exec with its original argv and environment. The process ID stays the same, so the sessions remain its
children: the new build adopts each handed-over session (renews its lease, supervises and reaps it), records itself
in .satelle/runtime/driver.json and resumes sweeping. If exec fails, serve logs it and keeps supervising them.

A binary reload is an upgrade guarded from outside the binary. Before exec serve writes
.satelle/runtime/driver-upgrade.json (from and to digests, the previous build satelle.prev beside the executable,
the candidate whose install step recorded the to digest, and a deadline: now plus [driver] health, default 2m;
health = "90s" sets it). The new build must complete three sweeps that reach the hub by the deadline: ticks at
which the hub is unreachable do not count and the deadline moves by the outage; then it records driver.upgraded and
removes the file. Otherwise it exits with status 75, and the user unit's watchdog (WatchdogSec, pinged once per
completed sweep) kills a build that stops sweeping; the unit's guard script then restores satelle.prev at the next
service start without running the new build, and the restored serve records driver.rolled-back and does not try
that build again until the executable's content changes. A re-execution due while the hub is unreachable, or while
this build's own window is open, waits. Without the unit (docs/RUN.md) serve warns at reload that rollback is best
effort and satelle doctor reports it. satelle help release (SETTLE ON THE UPGRADE, INSTALL CONTRACT).

RECOVERY

A factory that is stopped (the hub does not answer, or the driver cannot hold its lease: the factory-stopped alarm,
satelle help sync) cannot move the story that would fix it. A recovery workflow is the blocker-breaker: one story
the owner approves runs on this host without the hub, is reviewed by the factory's own gates, lands by a pull
request the owner merges, and is recorded once the hub answers. A workflow declares itself one with
recovery = true; a factory declares at most one, and no story is ever placed on it (it is never a default, a
route or a named workflow of story new). The recovery pack (policy/packs/recovery) is the reference:

    name = "recovery"
    kind = "story"
    prefix = "sto"
    version = 1
    recovery = true
    start = "code"
    [stations]
    verify = { gates = ["unit", "vet"], return = "code", rounds = 2, next = "review" }
    review = { gates = ["cold-review"], return = "code", rounds = 2, next = "present" }
    present = { terminal = true }
    [stations.code]
    role = "developer"
    agent = "claude"
    skill = "coder"
    worktree = true
    scope.write = ["**"]
    commands = ["test", "vet"]
    gates = ["scope"]
    return = "code"
    rounds = 2
    next = "verify"

satelle validate refuses a recovery workflow whose start is not an agent station with a worktree, that has another
agent station, a gate other than a check or a judge, a wait, an action or a post-land command, no judge gate on its
route, or whose next routes never reach a terminal station.

    satelle serve --recovery ITEM     refused unless the factory is stopped (runtime/factory-stopped, which the
                                      running serve publishes), naming the alarm's condition; the first run raises
                                      the recovery request (rcv_<8>) on this host and prints it
    satelle answer RCV approve        the owner (a person with role owner, the OS user's principal, at a terminal)
                                      approves it; nothing else does
    satelle serve --recovery ITEM     runs the story: code (one session of the station's agent in the worktree
                                      <worktrees>/ITEM-recovery on branch recovery/ITEM, from the member's main;
                                      the session commits with git, as satelle commit, push and done need the hub),
                                      then each station's gates on the session's commit (checks, and a judge of a
                                      family other than the session's), back to code with the findings while the
                                      start's rounds allow, then present: push recovery/ITEM and run the member's
                                      pr command (SATELLE_PR_ACTION=open). Then one request asks the owner to merge
                                      the pull request, with the check results and review verdicts as evidence;
                                      no agent merges. serve --recovery waits for the merge on the member's main
                                      (--recovery-poll, default 30s), then for the hub, and sends the recovery:
                                      story.recovered (the approval, sessions, gate results, reviews, pull request,
                                      merge request and merge revision, with their evidence) and story.done at the
                                      merge revision, recorded by the driver principal; the owner types no
                                      satelle story done.

The recovery's journal is .satelle/runtime/recovery/ITEM/ (recovery.json, the sessions' prompts and logs, and the
evidence blobs); one serve --recovery runs per story per host, and a run interrupted resumes from it. The lease of
a recovery session is local: the journal's lock on this host, with no hub claim, so the story's hub lease (if any)
must have ended before the hub records the recovery.

POLICY APPLY AND ITEMS IN FLIGHT

A judge or approval station reviews only a presentation made under the applied policy. A story whose presentation
an earlier check station took (its tree's gates, then unit) and that stands at a judge or approval station when a
new policy is applied is reconciled by satelle serve on its next sweep, automatically, once, with no person
involved and no rework round spent (an in-flight review that the apply made stale commits nothing, and the next
sweep reconciles it the same way). A story waiting at a command station after a judge station (a land station,
command = "land") is reconciled the same way, so satelle land finds a presentation under the applied policy:

- route back: when the applied policy inserted a station (such as update = { action = "rebase" }), moved a station
  the story did not pass onto the route after the presenting station and before the story's station, or changed
  the gates, a gate's definition, the effective mode or the action of a station on that part of the route, the
  story returns to the earliest such station. The ledger records item.return by satelle with cause = "policy",
  round 0, the old and new policy and the stale presentation; its wait is cleared. A rebase station presents anew; a check-only station whose gates pass re-presents the recorded
  tip under the applied policy before the story moves on, so the judge station ahead reviews it.
  A re-presentation keeps the presenting station of the presentation it replaces (presenting = STATION on the
  present event), so a later policy that changes that check station, or one before it, still routes the story back.
- re-present: when nothing on that part of the route changed and the stale presentation is of the story's
  confirmed tip and base at its current epoch, satelle presents that tip and base again under the applied policy,
  at the story's station and epoch (a present event with reconcile = true), and the judge station proceeds.

The route-back is never repeated for the same presentation and policy. A presentation fenced by a later epoch, or
older than the story's confirmed tip, is never reconciled into a reviewable one: the story waits for a new
presentation, or an owner runs satelle return. A reconciliation that loses a race (another apply, or the story
moved) is deferred to the next sweep. An earlier policy that cannot be read from Git leaves the story waiting, the
reason recorded once (driver.wait), until an owner runs satelle return. satelle validate --plan (or --rev REV
--plan) previews both beside the [migrate.from.N] migrations, before policy apply:

    would route back sto_1 delivery/approval -> update: policy 1f7609e5a0b2 inserted station update
    would re-present sto_2 delivery/approval 4c1d2e3f4a5b (presented under e90d1ea0c1d2): no station between ...

An owner can also send an item back by hand: satelle return ITEM --why REASON (a person with role owner; an
active, unleased, unheld item). The kernel computes where it goes, the station's declared return, which must be
earlier on its workflow's route; no command names a station. It clears the item's wait and presentation and records
item.return with from, to, why and round 0. Agents, sessions (SATELLE_ITEM set), a live lease, an empty reason,
--to and a station with no earlier declared return are refused (exit 2).

DIAGNOSTICS (satelle validate)

Errors: an undeclared route, gate, agent or command; a members.<m>.workflows.<category> entry naming an
undeclared workflow, one not of kind story, one needing a command the member lacks, or an undeclared category; a
required station unreachable from start; a terminal with routes; a tree-writing station with no scope builtin
before the next writer or review; a station with gates and a return but no positive rounds (every gated return,
approval included); a workflow whose name, kind, prefix or version is missing; a station command rejected by the
harness-rule generator (shell chaining/substitution or on the never-list); a launch or launcher placeholder that
launcher does not expand; any station type this build cannot perform (below); a [driver] reload trigger other
than binary or policy (or one listed twice), a malformed restart, a member that is not declared, a health that is
not a positive duration; a station settle other than "upgrade", settle on a station that is not a post-land run
station, or settle = "upgrade" while [driver] reload lacks "binary". With hub grants: an agent station
whose agent lacks its role, or an approval gate with no independent reviewer agent in the roster.
Advisories: no-return-path (a gated station that can only hold), no-stop-at-source, no-independent-check,
no-process-route, no-andon, no-constitution, long-constitution and constitution-overlap (satelle help constitution); an unreachable station;
default-category (stations that declare no category, each with the default its action gives);
[driver] restart set while a declared reload lacks "policy".

STATUS IN THIS BUILD (station types not built yet)

- Declared outputs (outputs = [...]) on a station that is not an agent station with worktree = false: only such a
  station attaches records (satelle attach), so validate errors. An agent station with worktree = false is built: it
  reads a detached checkout of the member's main, attaches its outputs as records and presents them with satelle done.
  Its gates take the records: a check gate runs on the recorded base with SATELLE_RECORDS naming a directory of them,
  a review reads them in place of a diff, and a station with no gates moves on once they are presented.
- action = "rebase" with command = "..." (e.g. command = "pr"): opening or updating a pull request
  is not built (validate errors).
- wait = "..." (e.g. approved = { wait = "candidate" }): the item waits at this station until something moves it; a
  release train's select station takes the items waiting at the station it names.

Built: action = "select", "merge", "isolate", "land" and "run" (release-train candidate stations; run is a
post-land command station after land), performed by satelle serve; see satelle help release.

Built: action = "rebase", performed by satelle serve: before review, the driver brings the story branch up to
date with the member's main by merging it (a merge, never a history rewrite):

    update = { action = "rebase", gates = ["unit"], return = "code", rounds = 3, next = "approval" }

At the station the driver reconciles any session still recorded on the story's tree, fetches origin/<main> and,
in the story's worktree, merges it into story/<id> under the driver's Git identity ([driver] git_name and
git_email), then pushes the branch with --force-with-lease on its recorded tip. A branch that already contains
main is not merged again. The ledger records driver.rebase and a presentation of the updated revision with the new
base (the merge-base with main), so the station's own check gates and every later check, judge and approval
(diff base..revision) are bound to it, and a passing approval records it as the approved revision for the
release train. Without gates the story moves on to next at once. A conflict is aborted (git merge --abort; the
tree stays at its tip), its output kept as evidence, and the story returns along return with a finding naming the
conflicting paths, counting a round (past rounds it holds), before any review is spent. A fetch, worktree or push
failure is a driver.wait: no round, no return, no hold, and a later sweep tries again. Validate errors on a rebase
station with return but no positive rounds, with a command, an agent, task or worktree, or a judge or approval
gate, or without next.
