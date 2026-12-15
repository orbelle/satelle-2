Trains: approved items held, merged as one candidate, tested after the merge, landed locally on main.

MECHANISM

A train is not a special feature: it is one run of a contained, repeatable workflow (a task, in Satelle 1 terms) whose
stations perform declared actions instead of agent work. Nothing in the kernel or the driver names a release, a batch, a
station or a branch; any workflow may compose the same actions. satelle serve drives them beside the agent stations:

    select   the start station gathers items waiting at another workflow's station (select = { kind, station, min, max,
             max_wait }), oldest arrival first. A candidate opens when min are waiting, when the oldest has waited
             max_wait, or at once to replace a held candidate. One unfinished candidate exists per member main: the
             ledger (the hub, when the factory is joined) refuses a second, so one machine holds the train at a time.
    merge    in a candidate worktree of its own (members.local.toml worktrees/ITEM), from the freshly fetched member main,
             merges each item's approved revision in arrival order (merge --no-ff), pushes the candidate branch
             KIND/ITEM to origin so any machine can resume, and records the base, the revision and the members. An item
             that conflicts, or whose revision cannot be fetched, is extracted at once (no round counted).
    gates    the station's check gates run on the candidate revision exactly as on a story; the evidence names the
             candidate revision, its base and each member's revision. A gate that should extract must be enforce:
             an observe rejection records would_refuse and the candidate moves on.
    isolate  an enforced failure on a candidate of one item returns that item; on more, the driver rebuilds the
             candidate without one item at a time and reruns the gates. Exactly one passing rebuild names the culprit:
             it returns to the declared extract station with the failing output as its finding (satelle show ITEM)
             and the rest are rebuilt, retested and continue. No single culprit (an interaction) holds the candidate
             with the probe evidence. rounds bounds the extractions before the candidate holds.
    land     refused unless every gated station passed on this exact revision and origin main is still the candidate's
             base. The member's declared land command (satelle.toml [members.X.commands] land) pushes the revision as a
             plain fast-forward: git push origin SHA:refs/heads/MAIN, refused by Git if main moved, never forced. Main
             moved: the candidate is rebuilt on the new main and retested. Then every item is recorded done with the
             landed revision and its story branch, worktree and the candidate branch are removed.

Every step is a fenced ledger record under the candidate's lease, so a driver killed anywhere resumes from the ledger:
mid-merge or mid-test the work is redone; between push and record the next driver sees origin main already holding the
candidate revision and records the landing as repaired, without pushing again. No pull request is required, no GitHub
check is waited for and nothing is merged on the forge; a pull request a pack opens is a record only.

FORMAT (the release-train pack's workflow; the items it selects come from a workflow with a wait station)

    # .satelle/workflows/delivery.toml (excerpt): stories wait here for a candidate
    approved = { wait = "candidate", next = "done" }

    # .satelle/workflows/release.toml
    name = "release"
    kind = "candidate"
    prefix = "cnd"
    start = "approved-prs"
    [stations]
    approved-prs      = { action = "select", select = { kind = "story", station = "approved", min = 1, max = 5, max_wait = "2h" }, lock = "member", next = "merge-candidate" }
    merge-candidate   = { action = "merge", extract = "code", next = "integration-tests" }
    integration-tests = { gates = ["integration"], action = "isolate", extract = "code", return = "merge-candidate", rounds = 3, next = "release" }
    release           = { action = "land", command = "land", return = "merge-candidate", rounds = 2, next = "done" }
    done              = { terminal = true }

    # .satelle/satelle.toml
    [members.self.commands]
    integration = "go test ./..."
    land = "sh .satelle/scripts/land.sh {sha} {main} {remote}"

The land command receives {sha} {main} {remote} {base} {item} {branch} (shell-quoted) and SATELLE_SHA, SATELLE_MAIN,
SATELLE_REMOTE, SATELLE_BASE, SATELLE_ITEM in its environment, and runs in the member checkout. A host whose branch
protection forbids a direct push may replace it with a forge merge of the candidate branch (see the comments in
scripts/land.sh); land still refuses to record unless origin main then holds the tested revision.

EXAMPLE

    satelle pack add release-train          # the workflow, gates and scripts/land.sh above
    satelle serve                           # drives the agent stations and the train
    satelle show cnd_1a2b3c4d               # the candidate: members, revisions, gate evidence, extractions

Across machines: join each machine to the hub (satelle hub join URL --token-file FILE) as a principal with role
driver and run
satelle serve there; a joined serve drives only trains, as that principal, and the hub's lock gives each member's
candidate to one machine while its lease is renewed. A machine that stops renewing loses it to another.

DIAGNOSTICS

A candidate that cannot go on holds with a cause: not-built (a station action this build cannot perform, or a judge
or approval gate on a train station), interaction or ambiguous (isolation found no single culprit), rounds (the
declared rounds are spent), land (the land command failed: its output is the evidence). satelle show ITEM gives the
evidence; satelle unpark ITEM (a person) resumes it from the merge station with its rounds reset, once no other
candidate runs for that member; satelle park ITEM takes any item out of serve's hands. Extracted items
return to the extract station with a returned event whose evidence holds the cause, the candidate, the output and
the findings. A workflow on a joined machine needs the hub principal to hold role driver; persons never drive a train.

STATUS IN THIS BUILD: a workflow whose first station has no select rule cannot yet be started as a run by a person or a
schedule ("satelle run WORKFLOW"); only select starts runs.
