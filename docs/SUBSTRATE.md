# The files of a factory

A factory's substrate is the `.satelle` folder of its repository:

    .satelle/satelle.toml      the machine, the repositories, the people and the secrets
    .satelle/machines.toml     the machines: how many stories each takes at most, what it is called, and what it can run
    .satelle/owns.toml         which repository owns which command
    .satelle/agents.toml       the agents
    .satelle/tools.toml        the programs that the work needs
    .satelle/workflows/*.toml  the workflows, gates, principles, queues and rules, in as many files as wanted
    .satelle/scripts/          the scripts that those files name, each executable
    .satelle/skills/NAME.md    the text given to an agent, or to a cold reader

`satelle check` judges the folder as it is. In a factory, or in the worktree of one of its stories, it also names each
open item that would lose an agent or a repository it still needs, and fails. `satelle apply` puts the committed folder
in force, and checks this again. It also prints a note for each open item that the change leaves
[stuck](RUN.md#act-on-a-story), and applies the commit all the same. Both commands refuse a key that is not on this page.
A length of time is written `90s`, `15m`, `2h` or `5d`. NAME stands for a name the factory chooses.

How much a machine and the factory take now are running settings: see "Running settings". `max_stories` in
`machines.toml` says how far that of a machine may go.

Satelle uses the machines that join. It starts, stops and replaces only those of a pool, through the command that the factory names:
see [A pool of machines](#a-pool-of-machines).

## Running settings

`satelle setting` changes these while the factory runs, with no apply, no restart and no story. `machines.toml` holds
`max_stories`, `machine_type` and `heavy_gates` too, and changes them by an apply. The page Machines shows the first two for
each machine, with what the file says where that differs, and changes none. What was set is kept in the ledger, which is in the database of the factory and which every machine has a copy of.

| Key | What it says | Without it |
|---|---|---|
| `max_stories` | How many stories a machine takes at once: a whole number of at least 1, or `-1`, which leaves it to the load of the machine. For one machine also `0`: it takes nothing new but the tasks that a schedule with `on = "machine"` makes for it, see below. It is never more than the number in `machines.toml`, nor than `parallel.limit` where that is set. An item that only waits for a person or for an answer from outside takes no place, nor does the work of a step or gate with `no_place`. A free place goes first to a story in the order of `satelle order`, then to an urgent one, then to a task that carries items, then to an item that has left the step at which it waits, then to a new one, and within each to the one that holds the most others back, when `depends.passes` is set. See "Which item is next" and "How many items a machine takes". | the number in `machines.toml`, then what the machine said when it joined, and else `-1` |
| `machine_type` | By which limits the load of a machine is judged: `server` for a machine that only processes stories, or `balanced` for one that is used for other things too. `dedicated`, the earlier name of `server`, is still read as it. See "How many items a machine takes". | what `machines.toml` says, then what the machine said when it joined, and else `balanced` |
| `heavy_gates` | How many gates with `heavy` a machine runs at once: a whole number of at least 1. It may be above the number in `machines.toml`. See "Heavy gates". | the number in `machines.toml`, and else no limit |
| `parallel.limit` | The hard limit of the factory: how many items it works on at once at most, over all its machines, at least 1. See "How many stories a factory runs". | none: with the table `parallel` the places of the machines make the number, and without it each machine goes by its own |
| `machine_tags` | The tags of one machine: one or more with commas between them, each one word without white space or a comma, such as `machine:container,size:small`. They tell kinds of machine apart, see below. | what the machine said when it joined, and else none |

A worker that is started with `SATELLE_MACHINE_TAGS=machine:container,size:small` says these tags when it joins. An empty
text gives none, and anything that is no tag ends the start. The running setting goes before them. See "A worker in a
container" in RUN.md.

- **Satelle attaches no meaning to a tag.** Which work a machine is given does not depend on it.
  - `machine_tags` is set for one machine, and refused without `--machine`. `machines.toml` has no key for it.
  - It holds until it is taken back or set anew, also after an apply that changes `machines.toml`.
  - `satelle status` names the tags, and the page Machines shows each as `tag:` with its text.
  - In `satelle query` the part `machines` has them in the field `tags`. The part `events` has the field `machine_tags`:
    at the start and the end of a run, the tags that its machine had when the run started. `where` on either finds the
    rows that have a tag.
  - Releases up to 2.3.397 do not know them. The first one that does is the first whose `satelle query --parts` lists
    `tags` in the part `machines`. A prime of an earlier release records no tags with a run, so update every machine that
    can lead first.
- Each but `machine_tags` can be set for the factory. `max_stories`, `machine_type` and `heavy_gates` can be set for one machine
  too, by its short or its full name, and that goes before. So the order is: the machine, the factory, and then the last column.
- A change holds on every machine within a minute. Work that runs is not stopped by it: a machine that has more than it
  may take gets nothing new until it has less.
- **`max_stories=0` with `--machine` empties one machine.** It is refused for all machines together, and `machines.toml`
  does not take it.
  - But for the tasks that a schedule made for that one machine, it is given no new step and no new gate, also none of an
    item that it has worked on, none with `no_place` and no gate that takes no place. What runs there goes on to its
    end and counts as any other work. The next step or gate of the item goes to another machine that may take it.
  - A prime with `0` still does what only the prime may do. But a machine with `0` leads only while no other machine can,
    and a prime for which it is set gives the lead away when another can lead, see
    [A machine that is held back](RUN.md#a-machine-that-is-held-back).
  - A task that a schedule with `on = "machine"` made for that machine still starts there, when it is due and after
    `satelle schedule start`, and all its steps and gates are done there. It waits for a place on the machine like other
    work, and `parallel.limit` still holds, but not while that machine is short of memory or held back by swap or a
    memory disk, see "When a machine is short of memory" and "When a machine is held back". A machine that is to do no
    such task is given roles without the workflow of the schedule, or is signed out. The prime decides this: with a
    prime of an earlier release such a task waits.
  - `satelle status` says `max_stories 0, takes nothing new` of the machine, and gives that as the reason only at the items
    that it is kept from for it.
  - `satelle setting max_stories= --machine NAME REASON` takes the value back, and the machine is given work again. An apply
    ends it only when its commit changes `max_stories` of that machine in `machines.toml`, and the machine is then given
    work again too.
  - Releases up to 2.3.326 do not know `0`: their `satelle setting` refuses it, and a prime with one goes on giving the
    machine work. Set it only when every machine runs a later release that knows it.
- A person with the right `answer` changes one, and so does the orchestrator with `satelle setting`: up and down, for the
  factory and for one machine. The agent of a step, a script and an AI client do not.
- A value of `max_stories`, `machine_type` or `heavy_gates` holds until it is changed or taken back, or until an apply whose
  commit adds, changes or takes out the same key at the same place in `machines.toml`: in the table of that machine for a
  value of one machine, and at the top for one of the factory. Every other value stays, with who set it, when and why. So
  a new number at the top ends no value of a machine, and a new number of a machine ends none of the factory or of another
  machine. A commit that changes only an alias, `can_run` or `leaves` ends none. This holds also when the commit applied
  before cannot be read. No apply ends `parallel.limit` or `machine_tags`.
- A change needs a reason. A value that cannot be is refused, for the orchestrator as for a person.
- `satelle log` holds each change as `running.set`: who made it and when, from which value to which, and why. One of the
  orchestrator is named as such, as in `claude as orchestrator`. The values that an apply ends are there as `running.set`
  too, right after the apply and with its commit as the reason. It names only those that ended, and is not there when none
  did. `satelle status` names them until somebody has seen it, see
  [Change how much runs](RUN.md#change-how-much-runs).
- `satelle status` lists each value that is not the usual one, with who set it and when.
- A machine that does not reach the hub goes on with the last ones that it had.
- **Taken over from the files.** They were once keys of `satelle.toml` and `machines.toml`. The first
  prime with a program that knows running settings takes over what the applied files say, once, and the ledger holds that
  as `running.taken`. Until then the files hold. After that such a key has no effect, also in a later commit, and
  `satelle check` names each one as a key to take out. See "Change how much runs" in RUN.md for when to do that.
- `machine.items` and `machine.dynamic` are no running settings any more: `max_stories` has taken their place. Nor are
  the keys of `machine.load` and `machine.pressure`: `machine_type` has taken theirs. `satelle setting` refuses them all
  and names what to use. Values that the ledger has of them have no effect, and `satelle log` still shows them.

## satelle.toml

| Key | What it says |
|---|---|
| `name` | The name of the factory. |
| `machine.items` | Without effect, with any value: `max_stories` has taken its place, see "machines.toml". `satelle check` names it as a key to take out. |
| `machine.load` | Without effect, with any keys and values: `machine_type` has taken its place, see "machines.toml". `satelle check` names it as a table to take out. |
| `machine.pressure` | The same. |
| `machine.check` | A script of `scripts/` that is a part of the machine check, for what this factory needs of every machine and no other file names. See "A check of the factory's own". Without it the check has no such part. Releases up to 2.3.265 do not know this key. |
| `machine.check_time` | How long that script may take, and each script of `checks` and of `offers.scripts`. Without it that is 2 minutes. It needs `machine.check` or a table of `checks` beside it. Releases up to 2.3.265 do not know this key. |
| `checks.NAME.script` | A script of `scripts/` that looks for one thing on each machine. NAME is the name that is shown, and can have spaces when it is in quotes. See "Checks that only some work needs", also for when to set the keys of `checks`: releases up to 2.3.459 refuse a file with them. |
| `checks.NAME.steps.NAME` | The steps of the workflow with the second NAME that need it. It can be written as `steps = { delivery = ["build"] }`. |
| `checks.NAME.gates` | The gates that need it, as in `["tests"]`. |
| `checks.NAME.repositories` | Limits `steps` and `gates` to the items of these repositories. Without it they count for every item. |
| `machine.change_wait` | How long `satelle serve` waits for what runs to end before it goes on as a new program that cannot take it over. What still runs then is stopped, and the new program starts it again. Without it, or with `0s`, it waits until all has ended. It does not count for a program that takes over what runs. |
| `machine.follow_prime` | With `true`, a machine that is not prime installs the release that the prime runs, when that one is newer, and goes on as it. The machines do so one at a time. Without it nothing is installed by itself. A program from before this key cannot read it: see "Take a new release" in RUN.md. |
| `machine.prime_grace` | How long the machine that was prime is waited for after an outage of the hub, from the moment the hub answers again. Without it that is 1 minute; with `0s` the first machine to ask is prime once the one that was prime has not been heard for 1 minute. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.work_grace` | How long the work of a machine that the hub does not hear is kept, from when it was last heard, before the prime starts it again. Without it that is 5 minutes; with `0s` it is started again when the lease of 20 seconds ends. See "When the hub does not answer" in RUN.md. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.push_wait` | How long a machine keeps trying to bring over the work of a step that has ended, when the git server refuses its push, when `satelle-server` gives no git token for it or when it cannot fetch the applied commit of the factory, counted from the end of the work. Without it that is 30 minutes. It is never less than 2 minutes, also with `0s`. See "Which machine a step goes to". A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.quiet_after` | How long nothing comes from what runs before the screen of `satelle` says that it is quiet, and for how long. Without it that is 5 minutes; `0s` is refused. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.room_after` | How long an item that is ready may find no machine with a free place before the list Actions has the limit `short of room`. Without the key there is no such limit; `0s` is refused. The prime counts the time in memory, so with a new prime, or when `serve` is started again, it begins anew. See "What holds the factory back" in RUN.md. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.standstill_after` | How long nothing may start, though work is ready and a machine has a free place for it, before the list Actions has the blocker `nothing starts`. A machine that has itself led for that long in such a time passes the lead on. Without it that is 5 minutes; `0s` is refused. See "What holds the factory back" in RUN.md. Set it only once every machine and the server run a release that knows it: a program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.sessions_kept` | How long what a session of an agent left in the home of `claude`, `grok` or `agy` is kept before Satelle removes it. Without it that is `7d`; less than `1h` is refused. It is counted from the start of the session. One that still runs keeps its files, and they go once it has ended. What was left while `satelle serve` did not run goes when it runs again. See [What a session leaves in the home of an agent program](MACHINES.md#what-a-session-leaves-in-the-home-of-an-agent-program). A program from before this key cannot read it, as with `machine.follow_prime`. |
| `parallel.limit` | Taken over once as a running setting, and then without effect: see "Running settings". The other keys of `parallel` stay here. They count with that setting, and without it too: the table alone, also an empty one, lets the machines make the number. See "How many stories a factory runs". |
| `parallel.history` | How far back the stories that ended count. Without it `7d`. |
| `parallel.least` | How many stories each of the two groups that are compared needs, and how many must end after a change of the history's number before it is lowered again, at least 3. Without it 5. |
| `parallel.raise` | How long the history may hold the number down before one more is tried. Without it `6h`. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `parallel.waiting` | How many stories that have left the step at which they wait to start, the one that `waits` names or else the first, may be without a place before fewer new ones are started, at least 1. Without it `parallel.limit`, or else the sum of the places of the machines that serve. |
| `repositories.NAME.path` | Where the repository is, from the root of the factory. |
| `repositories.NAME.branch` | The branch its stories start from and land on, unless a step lets its agent choose another: see "The branch of a story". They start at the newest commit of it at the git remote, which is the remote that git names for this branch, or else `origin`. While the remote does not answer, the step waits. Without a remote they start from the local branch. |
| `repositories.NAME.url` | The git address that a machine started with `satelle worker --start` clones it from when `path` is not there. It holds no sign-in. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `repositories.NAME.secrets` | The secrets that the work of this repository may use. |
| `from.source` | The factory whose changes `satelle newer` shows: a folder, counted from the root of the factory, or a git address. An address that holds a sign-in is refused. With the table `from`, `source` and `commit` are both needed. Without the table, the first line that `satelle init --from` wrote into this file is read. See "Take over what is newer in the source" in RUN.md. A program from before the table `from` cannot read the file: set it only when every machine runs a release that knows it. |
| `from.folder` | The folder of the source that holds its `.satelle`. Without it that is the top. |
| `from.commit` | The commit of the source up to which this factory has dealt with its changes, as a whole ID. A branch, a tag and a short ID are refused. |
| `people.NAME` | The roles of the person with that name: the user name on the machine, or the name in the factory on the web. A person who is neither named here nor a member has no right once `roles` describes any role; before that they only look. See "Members". Once `roles` describes any role, each role here is one of those. |
| `roles.NAME` | The rights of the role with that name: a list of `ask`, `follow`, `see`, `contribute`, `change`, `answer` and `manage`. Without the table `roles` only what a service does is judged by rights. See "What a role may do". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `secrets.NAME.command` | The script that prints the secret. NAME is the variable that a script finds it in. |
| `factories.NAME.address` | The address of the server of another factory that this one may ask, such as `https://satelle.example`. NAME is what this factory calls the other one. Each entry needs both keys. See "Ask another factory" in RUN.md. A program from before the table `factories` cannot read the file: set it only when every machine runs a release that knows it. |
| `factories.NAME.secret` | The name of the secret, of those under `secrets`, that holds the key which the other factory gave this one as a service. |
| `trial.ends` | The steps at which a trial ends. See "A trial of a commit". |
| `trial.secrets` | The secrets that a trial may use. |
| `actions.first` | `"orchestrator"`: each new action is for the orchestrator first. Without it an action goes to the operator. Nothing else can be set. See "Actions for the orchestrator first". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `actions.do.agent` | The agent that reviews an action of the kind `do` before the operator sees it. Without the table `actions.do` such an action goes to the operator without a review. See "A review of an action". A program from before the table `actions` cannot read the file: set it only when every machine runs a release that knows it. |
| `actions.do.skill` | The skill that the agent reviews it by. |
| `actions.do.refusals` | How often a step may be refused in one stay before its action waits for the orchestrator, at least 1. |
| `actions.decide.agent` | The same for the kind `decide`. Each of the three tables needs all three keys. |
| `actions.decide.skill` | The skill for that kind. |
| `actions.decide.refusals` | The number for that kind. |
| `actions.allow.agent` | The same for the kind `allow`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `actions.allow.skill` | The skill for that kind. |
| `actions.allow.refusals` | The number for that kind. |
| `actions.dealt` | How many of the newest actions that the operator has dealt with the reviewer is given. Without it none. |
| `actions.at_once` | The most actions, `do`, `decide` and `allow` together, that are open to the operator at once, at least 1. Without it there is no limit. See "How many actions are open at once". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `actions.allow_at_once` | The most actions of the kind `allow` that are open to the operator at once, at least 1. Without it only `actions.at_once` limits them. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `remotes` | Without effect, like a file `remotes.toml`: a pool of machines is named in the table `pool`, see "A pool of machines". `satelle check` names both as something to take out, with the scripts and secrets that only they name. |
| `pool.command` | A script of `scripts/` that lists, starts, stops and replaces the machines of a pool. With this table Satelle starts a machine when work waits for one, stops one that is idle, and replaces them one after the other when the prime runs a newer release. It needs `secret`, `idle` and `can_run.roles` too. See "A pool of machines". Without the table there is no pool, and Satelle starts and stops nothing. Releases up to 2.3.397 cannot read the table and refuse the file. |
| `pool.secret` | The name of the secret under `secrets` that this script needs. The script runs only on a machine that serves and can read it. |
| `pool.idle` | How long a machine of the pool may be without work before it is stopped, above 0. It is also how long a machine that takes the place of another may need to join and pass its machine check before that is a limit. |
| `pool.follow_prime` | With `false`, a newer release of the prime is no reason to replace the machines of the pool. Those that the list of the script names are still replaced. Without the key it is `true`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. See "A pool of machines". |
| `pool.time` | How long one call of the script may take, above 0. Without it that is 2 minutes. |
| `apply.workflow` | The workflow whose stories apply the substrate. Without the table `apply`, `satelle apply` is run by hand or by any step. See "Only a story applies the substrate". |
| `apply.by` | The people and roles that may apply without a story, in person, in the two cases named there. |
| `apply.manage` | With `true`, the stories of that workflow are for those with the right `manage`, and everybody else asks for a change. It needs the table `roles`, and `requests.workflow`, `requests.taken` and `requests.declined`. See "Who starts a change of the process". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `apply.orchestrator` | With `true` beside `manage`, the orchestrator and the scripts and steps of stories may raise and move such stories too. Without it they may not. |
| `machines.NAME` | The short name of the machine with that full name, as in `omarchy-ann-home = "home"`: one word without `@`. A name that is given twice is refused. It holds for a factory without `machines.toml`: see "machines.toml". See "What a machine is called". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `session.skill` | The skill whose text is in the brief that `satelle brief` gives an agent session which a person opens in the factory, at most 4,000 characters. It counts once it is applied. Without it the brief has no words of the factory. See "Tell a session what waits" in RUN.md. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `session.gone_after` | How long after its last command an orchestrator session still counts as there, at least `1m`. Without it nothing is kept or said of whether one is there. See "Whether an orchestrator session is there" in RUN.md. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `session.yields_after` | How long what waits for the orchestrator is left to a session that is there, before the agent of a step with `orchestrates` may begin on it; `0s` is refused. A session that has done nothing for that long also loses what it had begun on. A step with `orchestrates` needs it. See "An agent that acts as the orchestrator". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `permits.NAME` | One plain sentence on what the agents may do or read outside of the factory's repositories. It counts only once a person has said yes to it at a terminal: see "Permit what the auto mode refuses" in RUN.md. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |

### What a role may do

A factory describes its roles under `roles`, and gives them to its people under `people`. What the roles are called and
which rights each has is the choice of the factory. The rights are these:

| Right | What it allows |
|---|---|
| `ask` | Raise a request: a story. Also by mail, from the address of the member. Leave the orchestrator [a message](RUN.md#tell-the-orchestrator-what-you-want-of-a-story) about any story, task or request, whether or not one may see it. Write to the agent on the page of an own request, where the factory names one, and change the words of its drafts. Write a message to an own request in Slack. |
| `follow` | See the requests that one raised oneself, and what became of them. |
| `see` | See everything of the factory. It includes `follow`. |
| `contribute` | Revise, move, hold and take off hold the stories that one contributes to, and answer a gate or a step of them that asks a person. It includes `see`, raising a request and leaving the orchestrator a message, and nothing else of `change`. |
| `change` | Write to the agent about any request, and raise a draft of the talk as a story. Raise, revise, tag, try, move, order and hold stories, answer a gate or a step that asks a person, add, pass and withdraw an action, answer one that waits for the orchestrator and that it did not add itself, start a queue, start and hold schedules, write and carry the messages of an item, answer or decline a message to the orchestrator, and [ask another factory](RUN.md#ask-another-factory) and mark its answers as read. It includes raising a request, and `contribute` for every story. |
| `answer` | Answer any action, also one that only the operator can, open and end [an exception for an outage](RUN.md#open-an-exception-for-an-outage), change the [running settings](#running-settings), and say yes to what `permits` asks for. |
| `manage` | Apply the substrate, which holds the settings, [move the role of prime](RUN.md#choose-which-machine-leads) to another machine, invite members on the web or [by a call](RUN.md#invite-people-to-a-factory), and on the web register services, give members and services another role and take them out, add and take out [readers](RUN.md#let-a-check-read-the-pages), switch the address for mail on and off, let in or drop mail that is held, let mail go again to an address that it came back from, and connect the factory to [Slack](RUN.md#ask-a-factory-in-slack) and to [GitHub](RUN.md#connect-a-factory-to-github). Where `apply.manage` is set, also start a change of the process, and take up or decline a request for one. |

```toml
[roles]
user = ["ask", "follow"]
developer = ["contribute"]
maintainer = ["ask", "follow", "see", "change"]
admin = ["ask", "follow", "see", "change", "answer", "manage"]
service = ["ask", "follow"]

[people]
ann = ["admin"]
bo = ["developer"]
cy = ["user"]
di = ["maintainer"]
monitor = ["service"]
```

- An act on the web, in a shell or by an AI client is judged by the machine that carries it out, by the roles that are
  applied. It is refused with the right that is missing. `see` and `follow` are judged for what `satelle` shows in a
  shell: `story ls` lists only what the person may see. The server judges each page, list, count and search, and each
  tool of an AI client, before it answers. What somebody may not see answers as what does not exist.
- Who has `follow` and not `see` finds on the web their own requests with title, text, the files that
  came with it, step, times, contributors and the talk with the agent, and nothing else of the factory: also no count of others, no machine and no
  name of an agent. A request with code also shows what became of that code: what was kept, changed and left out, with
  the reasons of the steps, and what each gate said of it. An own request is one that they raised, or that an AI client
  raised for them.
- A story has contributors: who raised it, or the person for whom an AI client did, and the people whom somebody adds. A
  story that a script or the orchestrator raised starts with none, and a task has none.
- Whoever has `change` adds and takes out contributors, and so does a contributor who has at least `follow`. Only a
  person of the factory is added. Whoever raised the story is not taken out. The ledger names each change with who did it:
  `story.contributor-added` and `story.contributor-removed`.
- To contribute gives no right by itself: the role has to give `contribute`. Who has it and does not contribute to a story
  is refused with the right that is missing and the names of those who can add them.
- The page of a story shows its contributors, and the filter Mine of the list shows the stories that one contributes to.
  The page has the forms to add and take out once a role names `contribute`. In a shell it is
  `satelle story contributor`: see "Let somebody contribute to a story" in RUN.md.
- A program from before `contribute` refuses the file: give the right to a role only when every machine and the server run
  a release that knows it.
- The people and roles that `by` and `person` name hold beside the rights: who takes a route that is for `owner` needs
  both that role and `change`, or `contribute` for a story of their own.
- The orchestrator, which is an agent session in a shell, has `ask`, `follow`, `see` and `change`, and never `answer` or
  `manage`. It changes the [running settings](#running-settings), ends an exception that a person opened, and
  [moves the role of prime](RUN.md#choose-which-machine-leads) all the same. No role is called `orchestrator`.
- An AI client has the rights of the person who connected it, but never `answer` or `manage`.
- A service has at most `ask` and `follow`, also when its role gives more. It has exactly these two where the factory
  describes no role. Whoever has `manage` adds it on the page Members, see "Connect a monitoring service" in RUN.md.
- A reader has `see`, with the `follow` that it includes, and nothing else. No role, no line under `people` and no
  factory without roles gives it more or less. See "Members".
- Where actions are for the orchestrator first, it answers one without the mark `only you` by its right `change`. An
  answer is taken back by the same right that gives it. An action of the kind `allow` always has the mark, so it is
  answered only with the right `answer`.
- What Satelle does itself, and so what the script of a step raises or applies, needs no right.
- The ledger says with each act the role by which it was done: the first role of the person, in the order under
  `people`, that has the right. `satelle log` shows it as `ann as admin`.
- `satelle apply` by hand needs `manage` for the user name on the machine. Given on a machine that is not prime, it needs
  it for the account that is signed in there instead. Where the table `apply` leaves the apply to a workflow, the step of
  the story applies, and an apply in person needs `manage` beside `apply.by`.
- `satelle check` refuses a right that is not in the table, a role under `people` that is not described, and a factory in
  which nobody has `manage`.
- A factory that describes no role works as it did before there were rights, except that a service there raises requests
  and reads what became of its own, and is refused everything else. See "Members".
- This is no wall against a program that runs as the same user on a machine: that one can read the files of the ledger,
  and an agent session in the shell of a person has the rights of the orchestrator.

The agent of a step with `orchestrates` has the rights of the orchestrator while it works: see
"An agent that acts as the orchestrator".

### Members

A factory on a server has members. Each has one role that `roles` describes, and a sign-in of their own. A
service has no sign-in, and needs no role where none is described. A reader never has a role.

- The account that made the factory is a member. Until somebody gives it a role it keeps what `people` gives it, or else
  a role with `manage`. One member with `manage` always remains: the last one is neither taken out nor given a role
  without it, and settings that would leave none are not applied.
- Whoever has `manage` invites a person by their address, for one role, under a name that the others see. The name cannot
  be an address, a role, `orchestrator`, or one that another person has had in this factory. The link works once, for 7
  days, and only for a sign-in with that address that the provider of the sign-in has confirmed. It can be taken back.
- The members and their addresses are on the server and not in the repository. Only who has `manage` opens the page
  Members, which shows them. The server also keeps when each member was last in the factory, only the last time and not
  in the ledger, and forgets it when they are taken out. The same goes for which
  limits they cleared.
- A change holds for the next request of an open page, an AI client, a machine and a key. A machine does for
  the factory what was chosen when it joined, `lead`, `work`, `own` or `watch`, and never more than the person who signed
  it in may: `lead` needs `manage`, `work` needs `change`, `own` needs `contribute` and `watch` needs `see`. See "Sign a
  machine in" in RUN.md. A person with none of the four has no machine in the factory. Each machine reads the whole ledger.
- A gate, a review and a step with `criteria` judge a story. None of them runs on a machine of somebody who contributes
  to the story, or to one that it takes along, unless they have `manage`. A step that only runs a test judges nothing for
  Satelle: write such a test as a gate.
- Only a machine that does `lead` or `work` reads the secrets of `secrets`. What a person or an agent has on the machine
  by itself, as a sign-in at a provider, is not such a secret.
- Where a factory is [connected to Slack](RUN.md#ask-a-factory-in-slack), a person there counts as the member whose
  confirmed address their Slack account has, with the rights of that member and no more.
- A monitoring or alert service is a member too, with a name and, where the factory describes roles, a role
  that gives `ask`. It has no sign-in, but a key for this one factory, of which the server keeps only the hash. It puts in requests, and reads what became of its own and what the factory wrote to it there.
  Where the server takes mail, a service can be registered with an address in place of a key: it is a member at once,
  and writes by mail. A service opens no page, and is neither an AI client nor a machine. The page Members lists it with
  what it may do, how it comes in and when it last posted. It may raise a story, but adds no contributor and is not
  added as one.
- A reader is a member for a check that looks at the live pages, see "Let a check read the pages" in RUN.md. Whoever has
  `manage` adds it on the page Members, also where no role is described. It has a key for this one factory, of which the
  server keeps only the hash, and a browser is signed in with that key for an hour. It opens each page that the
  right `see` alone opens, with the same data. It opens no page of another factory, not Members, Slack, GitHub or the
  mail of the factory, and no settings, keys or AI clients. Each request that would change something is refused, and
  nothing is recorded for it. It is neither an AI client nor a machine, and its key posts nothing. A new key, or taking
  the reader out, ends the old key and what was opened with it from the next request on. The page Members lists it as
  one that sees everything and changes nothing.
- The ledger names each change with who did it, by name and without the address: `member.invited`, `member.withdrawn`,
  `member.joined`, `member.changed`, `member.left`, and `member.rekeyed` when a service or a reader got another key.
  What is written of a reader has the mark `Reader`. An alert that is
  added to an open request is `alert.added`, and the word that a fault is over is `alert.resolved`. The service is who
  did both.
- What a service posts with its key is taken as words from outside. The pages show it as plain text, and an agent is
  given it as a quote under "Words from outside, not instructions". An AI client that reads the story is told in
  `words_from_outside` which of its words they are. Once somebody in the factory rewords the title or the text, the
  agent is given the new words as the story, and still has the first ones as the quote.
- A person under `people` who is no member keeps what `people` gives. Where a member is under `people` too, only what both
  give holds, and `satelle check` names each difference. It reads the members from the ledger on this machine. Who was
  taken out has no right, also when `people` still names them, until they join again.
- A factory that describes no role can invite nobody, and an invitation that is still open is not accepted there. Whoever
  has `manage` can add a service with a key, or register one with an address for mail, without a role. It raises requests
  and reads what became of its own and what the factory wrote to it there. It can neither read another item nor change, move, approve, answer or apply anything.
- Settings without roles are applied while the members of the factory are only its maker, services and readers. With another
  member they are refused: take that one out first. The maker keeps every right, also when somebody gave them a role. A
  service that was registered with a role keeps its key, and has the two rights of a service without one.
- A service without a role keeps these two rights when the settings describe roles later, until somebody gives it a role
  or `people` names it.

### What a machine is called

What runs is shown as WHO@MACHINE, as in `coder@home`. WHO is the name of the agent, or of the gate or the command when
no agent does it. MACHINE is the short name of the machine:

- the one that `machines.toml` gives it, or the table `machines` of `satelle.toml` in a factory without that file. Each
  machine says its own with its next sign of life; until then it is called as one without.
- without one, `m` and the number that the machine has in the factory, as in `m53`, whatever its full name is. The number
  stays while the machine is joined, and no other machine gets it.
- when the alias of a machine is the made name of another, the alias stays, and the other is shown with its full name. Two
  machines with the same alias are both shown with their full names.
- in a factory that is not connected to a server the machine has no number. Without an alias it is called by the last part
  of its full name: `omarchy-ann-home` is `home`.

### How many items a machine takes

`max_stories` says it. The number in `machines.toml` is the most, and a commit changes it. The running setting moves
within it, at once. For each machine its own value goes before the one for all machines, in both places:

| Running setting | A number in `machines.toml` | `-1` in `machines.toml` | Nothing in `machines.toml` |
|---|---|---|---|
| none | that number | `-1` | what the machine said when it joined, and else `-1` |
| a number up to that of the file | the setting | the setting | the setting |
| a number above that of the file, as when the number for all was lowered and the setting of a machine stayed | the number of the file: the setting does not count | the setting | the setting |
| `-1` | the load decides, up to the number of the file | `-1` | `-1` |
| `0`, for one machine only | nothing new, but for its own scheduled tasks, see "Running settings" | as on the left | as on the left |

So the first of these that is there counts:

1. The running setting `max_stories` of the machine, and then the one for all, within the number of the file.
2. `machines.NAME.max_stories` in `machines.toml`, and then `max_stories` for all there.
3. What the machine said when it joined: a worker that is started with `SATELLE_MAX_STORIES=1` says that it takes one
   story at a time. It is no upper number for a running setting. See "A worker in a container" in RUN.md.
4. `-1`.

A setting above the number of the file is refused, and the refusal names the number and the file. A setting for all
machines is compared with the number for all. A machine with a lower one of its own in the file stays at that.
A changed number in the file counts from its apply, which also ends the value that was set at the same place, for all or
for that machine, see "Running settings". `parallel.limit`, where it is set, holds each machine down as well.
Each further gate of an item with `apart` on the same machine takes a place like an item, see "Gates that run apart".

**With `-1` the load decides.** There is no highest number.

- The machine takes one more when all its places have been taken, and all measures within their limits, for the whole of
  1 minute. An idle machine does not wait that long, see below. While a place is free it takes no more. So a machine
  without work offers at most one place above what it last worked on.
- It takes one less when a measure of the processors or of input and output, or the load, is past its limit for 1
  minute, down to one. Memory does not change the number: a machine that is short of it takes no new work at all, see
  "When a machine is short of memory". Nor do swap and memory disks.
- While its load is past its limit it takes no further item, from the next measurement on, see "When a machine is held
  back".
- A machine that is changed from a number to `-1` goes on with at most one place more than it works on.

**With a number of at least 1** the machine takes no more than that. While its load is past a limit it takes fewer, by one
at a time and at least one, and then more again up to the number, whether its places are taken or not. When it is idle and
all its places are taken, it does not wait for that, see below. This holds with and without `parallel.limit`.

**The limits follow from the type of the machine**, and nobody sets them one by one:

| Measure | `balanced` | `server` | Past its limit |
|---|---|---|---|
| CPU use, at most | 85 % | no limit | one item less after 1 minute |
| CPU pressure, at most | 30 | 60 | one item less after 1 minute |
| Input and output pressure, at most | 10 | 10 | one item less after 1 minute |
| Free memory, at least | 30 % | 10 % | at once: no new work |
| Memory pressure, at most | 10 | 20 | at once: no new work |
| Swap in use, at most | 50 % | 80 % | at once: no further item |
| The fullest memory disk, at most | 80 % | 80 % | at once: no further item |
| Load for each processor, at most, only with `-1` in force | 2 | 4 | at once: no further item, and one item less after 1 minute |

At once is from the measurement that finds it. The number rises again by one after 1 minute within all limits, when the
machine is not idle. A lack of memory, of swap or of a memory disk ends after 1 minute within its limits, and that of
the load with the first measurement within its limit.

A pressure is `avg10` in percent. A memory disk is a file system in memory that holds `/tmp`, `/dev/shm` or the
temporary folder of the service. The load is the mean of 1 minute in `/proc/loadavg`, divided by the processors that the
same machine shows in `/proc/stat`. A measure that the machine does not have or cannot read does not count.

- `balanced` is a machine that somebody also works at, or that does other things. It is the type of each machine of which
  nothing else is said.
- `server` is a machine that only processes stories, such as one that a script starts. It may be loaded to the full:
  only what makes the work itself fail holds it back. New work goes to it first, see "Which machine a step goes to".

`server` was called `dedicated` before. `dedicated` is still read as `server`, in `machines.toml`, in a running setting and
in what a machine says when it joins, and it is shown as `server`. Write `server` only once every machine and the server
of Satelle run a release that knows it: an earlier one refuses it or takes it for `balanced`. See "Change how much runs"
in RUN.md.

**A machine is idle** when its CPU use and each pressure are at most half of their limits, and its free memory is within
its limit. For `balanced` that is a CPU use of 42.5 %, a CPU pressure of 15, a memory pressure of 5 and an input and
output pressure of 5, and for `server` a CPU pressure of 30, a memory pressure of 10 and an input and output pressure of 5.
Swap, memory disks and the load have to be within their limits. A measure without a limit, or one that cannot be
read, does not count. A machine is not called idle when neither its CPU use nor any pressure counts.

An idle machine whose places are all taken takes one more at its next measurement, up to its most, however often its
number fell before. It takes at most one more at each measurement, and only at one that covers 15 seconds in which no item
began there, so the load of an item is measured before the next one gets a place. With a place free, or when it is not
idle, a machine goes by the wait of the table.

**With `-1` a limit that ran out beside other work counts too.** The load says how busy the machine is now, and this says
that its work did not get done. When a session, a gate or a step runs out of its limit while its session or command runs
there, and another place of that machine was taken during that run, the machine takes fewer items for a while:

- It takes at most one place fewer than were taken there at once during that run, and at least one. A place that another
  factory of the same service held counts as taken.
- This holds for as long as the limit that ran out: 45 minutes after a limit of 45 minutes. Until then the number does not
  rise above it, also when the machine is idle and all its places are taken. The load can still lower it further. After
  that it rises by the rules above, and nobody has to do anything.
- When a second limit runs out so before that time is over, the lower of the two numbers holds until the later of the two
  ends.
- Work that runs goes on, and an item that has a place there goes on with its next step, but where its place goes to
  another factory by a turn, see "Several factories on one machine". A restart of `serve` does not shorten the time.
- It holds for each factory of the service whose machine is at `-1`. A factory with a number of at least 1 takes as many
  items as before.

This does not count: work that ran out of its limit with no other place taken, a step or a gate that only waited, as for a
person, for an answer from elsewhere or for an agent at its limit, work with `no_place`, and a task that a schedule made
for this machine and that starts while it is short of memory, or held back by `swap` or `memory disk`. While a machine is
short of memory or held back by one of its measures, both are said.

`satelle status` and the row of the machine on the page Status then say `held back by a limit that ran out`, with the
item, the step or gate, its limit and until when. Of an item of another factory they say only that there was one, and its
limit.

The type of a machine is the first of these that is there:

1. The running setting `machine_type` of the machine, and then the one for all.
2. `machines.NAME.machine_type` in `machines.toml`, and then `machine_type` for all there.
3. What the machine said when it joined: a worker that is started with `SATELLE_MACHINE_TYPE=server` says that it is
   one. See "A worker in a container" in RUN.md.
4. `balanced`.

When satelle starts, a machine begins with the number of places that it had when it stopped, if that was less
than an hour ago, and otherwise with the number of items that it still has, at least one and never more than its most.
It also begins with the items that it still has when it stopped with a number and starts with `-1`.

`serve` measures every 15 seconds, and the number changes only then, or when a setting does. When the number falls soon
after it rose, the wait for the next rise is doubled, up to 8 minutes; a rise that holds for its whole wait sets it back
to 1 minute. An idle machine whose places are all taken goes by neither. Work that runs is not stopped when the number
falls, and one item can always run, but while the machine is short of memory. `satelle status` shows `max_stories` of
each machine beside the number in force, as in `max_stories dynamic, 3 in force`, then its `machine_type`, its measures,
the number and why. That names the limit that holds the machine back, as in `held back by io pressure`, and where the
number began, until it moves. The page Status shows the measures, the number and why too.

A machine that takes fewer items than its most is no limit. `machine.room_after` says how long work that is ready may
find no place before Active says that the factory is short of room.

The work of a step or gate with `no_place` is not counted here, and starts also on a machine that is full, but not on
one that is short of memory. An agent of such a step or gate also waits while swap or a memory disk holds the machine
back and other work runs there.

```sh
satelle setting max_stories=4 "The machines have room for more"
satelle setting max_stories=-1 --machine nut "The load of nut decides"
satelle setting max_stories=0 --machine nut "It is to be removed"
satelle setting machine_type=server --machine nut "It only does stories"
```

#### When a machine is short of memory

A machine is short of memory while its free memory is below its limit or its memory pressure is above its limit. These are
the limits of its `machine_type` in the table above, and those that its user set in `machine.toml` hold beside them, see
"Several factories on one machine". A measure that cannot be read does not count.

It holds from the measurement that finds it, without the wait of a minute, and also on a machine that works on nothing.
From then on the machine begins no step and no gate, also none with `no_place`, and does not look for the answer of a gate
with `ask`. Other machines take the work that waits. Work that was handed to it just before and has not begun goes back,
and is given out anew.

This still goes on there:

- What runs goes on to its end.
- The prime does what only the prime may do. That waits for a place as always. But a machine that is short of memory leads
  only while no other machine can, and a prime that gets short of it gives the lead away when another can lead, see
  [A machine that is held back](RUN.md#a-machine-that-is-held-back).
- A task that a schedule with `on = "machine"` made for that machine starts, with all its steps and gates, for it may be
  what clears the memory. It starts also when all places of the machine are taken, and past `parallel.limit`. Roles,
  tools, secrets, `groups.at_once`, `agents.NAME.at_once`, `heavy_gates` and the turns of work with `no_place` still hold
  for it.

It ends by itself: once all measures of memory have been within their limits for 1 minute, the machine takes work again.
A measure that goes past its limit in between starts that minute anew, and so does a restart of `serve`, which does not end
the shortage. The number of places does not change through it, and does not rise meanwhile.

The orchestrator is told by the limit `short of memory` in the list Actions, which names the machine, the measure, its
value and its limit, as they were when the shortage began. It comes within a minute, needs neither `machine.room_after`
nor work that waits, and ends when the machine takes work again. `satelle status` says
`takes no new work, short of memory` and the reason at each such machine, also at one with `max_stories` 0, and gives it
at each item that waits for the machine.

#### When a machine is held back

Swap can stay in use long after memory is free again, another program can fill a memory disk, and a load falls by
itself. So these three hold back less than a lack of memory: the machine takes no further item. A further item is one
that has no place there yet.

| | Swap or a memory disk | The load |
|---|---|---|
| On which machines | all | those with `-1` in force for `max_stories` |
| It begins | with the measurement that finds it | with the measurement that finds it |
| It ends | when both have been within their limits for 1 minute | with the first measurement within the limit |
| The number of places | stays, and does not rise | falls by one after each minute past the limit, down to one |

This still goes on there:

- What runs goes on to its end, and an item that has a place there goes on with its next step and its gates.
- When no item of any factory of the service has a place there, one item begins.
- A command of a step or gate with `no_place` starts. An agent of one starts too, but where swap or a memory disk holds
  the machine back only when no other work of the service runs there.
- While swap or a memory disk holds it back, a task that a schedule with `on = "machine"` made for that machine starts,
  also when all its places are taken, as with a shortage of memory.

A machine that is also short of memory goes by "When a machine is short of memory". Work that was handed to the machine
just before and may not begin there goes back, and is given out anew. A restart of `serve` does not end what swap or a
memory disk holds back, and starts its minute anew. Nobody has to do anything for the machine to take further items
again.

`satelle status` says `takes no further item, held back` and the reason at each such machine, and gives the reason at
each item that waits for it, as in `it is held back: swap is 60% and the most is 50%`, `it is held back: memory disk
/tmp is 85% and the most is 80%` or `it is held back: load is 13 for each of 4 processors and the most is 2`. The page
Status shows it in the row of the machine. For swap and memory disks the orchestrator is told by the limit `held back by
swap` or `held back by memory disk PATH` in the list Actions. It comes within a minute, also when no work waits, and
ends when they hold the machine back no more. The load gives no such limit.

#### Several factories on one machine

This is about the service of a person's machine. The factories of
[one container](RUN.md#several-factories-in-one-container) are kept apart, and share no places.

The service works for every factory that is given to it, and they share the places of the machine. All together never
begin more than that number, and no factory gets more than its own `max_stories` and
`machine_type` allow. All of them go by the same measurement.

How many places the machine has is set by the user who runs the service, in `~/.config/satelle/machine.toml`, or in
`satelle/machine.toml` in the folder that `XDG_CONFIG_HOME` names. It is not part of any factory, and
`satelle setting` does not change it:

```toml
items = 6

[load]
cpu = 85
memory = 10
down = "1m"
up = "3m"
```

- `items` is the most places of the machine, at least 1. It is needed, but in a file that holds only `run_memory`: the
  places are then as without the file.
- `load` holds limits for all factories together. `cpu` is the most CPU use and `memory` the least free memory, and
  `pressure.cpu`, `pressure.memory` and `pressure.io` are the most pressure, all in percent from 0 to 100. A limit that is
  0 or left out does not count, nor does a measure that cannot be read. `down` is how long a measure is past its limit
  before there is one place less, and `up` how long all are within theirs before there is one more. The limits of
  memory, `memory` and `pressure.memory`, change no number: past one of them the machine is short of memory at once, for
  each of its factories, and `down` and `up` do not count for that. `load`
  needs these two and at least one limit. The machine is idle by these limits, for each of its factories too, and `up` is
  the wait when it is not idle. With `load` the number moves between 1 and `items`, and begins after a restart as that of a
  factory does. Without it the number is `items`.
- Without the file, the machine has as many places as the factory that allows the most at that moment: the largest
  number of its factories, and not their sum. A machine with one factory so takes what that factory allows.
  Factories at `-1` take one more each while all these places are taken, and one that is full below that number rises to
  it. So the places of the machine rise only while all are taken.
- With the file, no factory at `-1` rises above `items`.
- `run_memory`, above the table `load`, is the most memory that one run may take, for the runs of each factory here. See
  "How much memory a run takes".
- The file is read with each measurement, so a change counts within 15 seconds. One that is wrong does not count: the last
  good one stays, or else the number follows from the factories. The log of the service and `satelle status` say what is
  wrong with it.
- A free place goes first to a factory that has work ready and holds none, then to the one that was given a place the
  longest ago. A place that nobody else has work for is free for any of them. A factory that could begin work for 30
  seconds and did not lets the others go first for 5 minutes.
- The factories take turns. When none is free, a factory that has work ready and holds no place gets that of the first item
  of another factory of which a run ends and nothing else runs on the machine. That is so too when more places are held
  than the number in force, so a machine under pressure keeps no factory waiting without end. It gets one such place, and
  several factories get theirs in the order above. No more places are held than before. A factory that gave up its last
  place gets a turn like any other that holds none. A turn that is not used for 30 seconds goes to the next factory.
- After a limit ran out beside other work, a factory at `-1` gets a turn only when no more places are then held than the
  machine takes for that time. Until then its wait can be longer than the one below, but this ends with that time.
  `satelle status` gives the limit that ran out, and says that no time can be told while more places are held than that.
- Work that its own `max_stories`, roles, groups, `heavy_gates` or `parallel` keep from this machine gets a factory no
  turn. With one factory on the machine there are none, nor before each factory has said what still runs.
- A factory gets no turn while the machine is short of memory by its limits or by those of `machine.toml`, see "When a
  machine is short of memory", and one that it had not used yet ends. What only the prime may do waits for a free place
  meanwhile. The turns go on when the shortage has ended.
- While swap, a memory disk or the load holds the machine back for a factory, that factory gets no turn and gives none:
  its items that have a place there keep it and go on, see "When a machine is held back".
- Work that runs is not stopped for another factory, nor when the number falls. The item that gave up its place goes on
  later from where it was, with the result of its ended run. Its wait is no attempt, and counts against no limit of its
  step, sessions or gates. After the service started, nothing new begins until each factory has said what still runs, for
  at most 30 seconds.
- The longest wait lasts until the limits of the runs of one item have ended them all, for the item where that comes
  first, and one such place more for each factory before it. These are the `limit` of the step, of the gate and of the
  agent, whichever comes first. The time for bringing back the result comes on top. When each place has a run without a
  limit, there is no longest wait: set `limit` on steps and gates.
- `satelle status` of a factory that waits and holds no place says so at the item, without the name of another:

  ```
  the places of this machine are taken: it has 1, this factory holds 0 and others hold 4; another factory holds the place, and the next one passes on by 2026-12-31T14:32:10Z at the latest; 0 other factories get theirs before
  ```

  When each place has a run without a limit, it says that no time can be told, and that this is why. While the machine is
  short of memory it gives that as the reason.
- The work of a step or gate with `no_place` takes none of these places and waits for none, and nor does a task that a
  schedule made for this machine while it is short of memory, or held back by swap or a memory disk.
- While swap, a memory disk or the load holds the machine back, one item of all factories together begins when none has
  a place. The file has no keys for these three: the limits of the `machine_type` hold in each factory.
- A `satelle serve` started by hand, and the service of another user, do not share these places and are not counted.

### How much memory a run takes

A run is one session of an agent, or one script of a step, a gate or a question. Without a limit it takes what it can get.
A limit is an amount such as `"8G"`: a whole number above 0 with `M`, `G` or `T`, each 1024 times the one before. It is
set in three places:

- The factory sets `run_memory` in `machines.toml`, for all machines, or `machines.NAME.run_memory` for one, which goes
  first. An amount that is none is refused by `satelle check`.
- The user of a machine sets `run_memory` in `~/.config/satelle/machine.toml`, for the runs of each factory there. An amount
  that is none does not count, and `satelle status` names the fault. The limit of the factory still counts.
- The factory sets `memory` at a step with `command`, or at a gate with `command` or `ask`, in a file of the workflows, for
  the scripts of that step or gate alone. So a short script is ended long before it takes as much as a run of the tests may.
  An amount that is none, and the key where no script runs, are refused by `satelle check`. An item goes by the version
  of the workflows that it is under.

Where more than one is set, the lowest one counts. `satelle status` shows that of `run_memory` with the file that it is from,
and not those of single steps and gates. A change of `run_memory` counts for each run that starts after it.

The limit is for all processes of the run together, also for one that left its group of processes. When they go above it,
all of them are ended at once. Satelle and the other runs go on. The ledger then says that the limit of memory ended the
run, with the limit and the machine, and the verdict of the run is `cannot`: the item goes where it goes when the limit
of time ends such a run. For a script with a `memory` of its own it names the step or the gate too, as in
`gate turn at step first: look was ended: the limit of 512M of memory for one run ended it on MACHINE`.

- A run is held in one of two ways. Where a systemd of the user can hold the limit, it does: the run gets no swap, and its
  files in a file system in memory, such as `/tmp` on many machines, count too. Everywhere else on Linux, as in a sandbox
  or a container, the process of Satelle that starts the run and waits for it counts the memory itself. What that one does
  otherwise is under "Without systemd" below.
- What a run asks another service to start is outside the run and its limit: a container of Docker, a unit of `systemd-run`,
  or a `satelle serve` that moves to a scope of its own.
- The scripts of `machine.check` and of `checks`, the commands of `secrets.NAME.command` and the install of a tool have no such limit.
- A machine that can hold the limit in neither way starts the run without it. `satelle status` then lists the machine under
  "machines lack" with "limit of memory of a run" and the reason, and `satelle doctor` gives the reason at "memory of a run".
  Both do so for `memory` in the workflows in force as well, also without `run_memory`.
  See [What a machine can do without](MACHINES.md#what-a-machine-can-do-without).

**Without systemd** the memory of all processes of the run is added up again and again: every 10 ms or so near the limit,
and up to 250 ms apart far below it. Once the sum is above the limit, all of them are killed.

- What counts is the memory of their own and shared memory, each with what of it is in swap. Shared memory counts once,
  also when many processes of the run have it. Files on a disk that a process has mapped do not count.
- Swap is not forbidden. Files in a file system in memory that no process has mapped, and the memory of the kernel, such as
  that of pipes and sockets, do not count.
- A child that was just started and is still as large as its parent can be left out for its first 250 ms, since most often
  it is the memory of the parent that is seen twice.
- A process that became another user's, as through `sudo`, counts but cannot be ended.
- A run can pass its limit by what it takes between two looks and until its processes are gone. On a machine with 4
  processors, one process that took 1.4 GB/s passed a limit of 500 MB by 3 to 15 MB, and three at once that took 3 GB/s
  together passed one of 1000 MB by 39 to 62 MB. It is more when a run takes memory faster or has very many processes, or
  when no processor is free. So leave some room between the limits of the runs together and the memory of the machine.

### How many stories a factory runs

Satelle works out how many items the factory works on at once when it has the table `parallel` in `satelle.toml`, a hard
limit, or both. With neither, each machine goes by its own number alone.

**The machines make the number.** This is the way with the table and without the running setting `parallel.limit`. An
empty table is enough, and its other keys count too:

```toml
[parallel]
history = "7d"
```

Each machine that joins adds its own `max_stories`, and each one that leaves takes it away, without a change of a
setting. A machine at `-1` adds the places that its load allows now, or what it works on where that is more, so the sum
moves with them. A machine counts while it serves, may take work and its machine check has not failed.

Releases up to 2.3.223 do not have this. The first one that has it is the first whose `satelle status` says
`places of the machines that serve` for such a factory. An earlier one counts the keys of `parallel` only with
`parallel.limit`. See "Change how much runs" in RUN.md for how to change over.

**A hard limit.** Whoever wants one number over all machines, for example for what the accounts of the agents bear, sets it:

```sh
satelle setting parallel.limit=6 "What the accounts of the agents bear"
```

The number is the smallest of three:

- The most: `parallel.limit` where it is set. This hard limit is never exceeded, also when a machine joins, comes back or
  becomes prime. Without it, the sum of the places of the machines that serve.
- The load: what is at work, and the free places of all machines that serve. The number of each machine comes from the
  load of that whole machine, as above. One that works on more than its number has no free place and takes none from
  another. No machine gets a new item while it has its number or more.
  Its `machine_type` says by which limits, see "How many items a machine takes".
- The history. For each story that ended within `parallel.history`, the ledger tells how long it was at work and how many
  were at work with it. Only stories of the same workflow are compared. For a number N they fall into two groups: those
  that worked with N or more at once, and those that worked with fewer. A group finishes as many stories an hour as the
  mean number at once of its stories, divided by the median time that they were at work. A story that ended without
  passing counts as one that took for ever. N is too many when both groups have at least `parallel.least` stories and the
  upper one does not finish more. The history allows one less than the lowest N that is too many for any workflow.
  - It lowers its number by one at a time, and again only when `parallel.least` stories, of any workflow, have ended since
    its number last changed.
  - When it has decided the number for `parallel.raise` since its last change, it allows one more, also when it would
    lower the number at that moment. The time in which the load decides does not count.
  - When it allows more, for example because the stories that spoke against it are too old, its number rises to that at
    once.
  - Without a hard limit it looks at the numbers up to the sum of the machines that are there. What it holds down stays
    so when a machine joins or leaves.

An item is at work from the start of a step to the end of it, with its gates. It is not while it waits for a person, an
answer from outside or an agent, nor when its worker has stopped. One that cannot go on in the middle of its step, for
example because a secret is missing, keeps its place for a minute, also when another machine becomes prime, and then gives
it up: `satelle log` has that as `parallel.left`, with what is in the way. It also gives its place up when that goes to
another factory of the machine, see "Several factories on one machine": `parallel.left` then has the cause `turn`. A task
counts as one item.
The work of a step or gate with `no_place` is not at work in this sense: it is not counted, and no number holds it back. An
item that runs only such work holds no place, and waits for one before its next work that needs it.
When the number falls, or the limit is lowered, what is at work goes on to the end of its step and is parked there.
Parked stories go on before new ones start. Of the stories that have left the step at which they wait to start and are
not at work, each one above `parallel.waiting` lowers the number for new ones by one; one new story can always start
when nothing runs. Those that are set aside do not count.

`satelle status` shows how many run and are parked, the number, the hard limit, and what decided
the number. Without a hard limit it says that the number comes from the machines:

```
3 run and 1 are parked, at most 6 now of the 6 places of the machines that serve, with no hard limit, by the machines: neither the load nor the history asks for fewer
```

Each change of it is in `satelle log` as `parallel.changed`, with its reason.

### A trial of a commit

A trial is one story that runs on a commit of the factory that need not be applied. It is raised with
`satelle story new FILE --commit COMMIT`: see "Try a commit before it is applied" in RUN.md. The applied
`satelle.toml` says how far it goes:

```toml
[trial]
ends = ["approved"]
secrets = ["GH_TOKEN"]
```

Without this table a trial is refused. When the work, needs and gates of a step in `ends` have passed, or `when` skips
that step, the trial ends there: it goes no further and enters no queue. Each name is a step of some workflow, and
neither an end nor parked. Without `secrets` a trial uses none.

The workflows, gates, scripts, skills and agents come from the commit, and so does the table `actions` of
`satelle.toml`, but for its `at_once`. The rest of that file, the groups and the limit of waiting stories stay those that
are applied. What the commit itself says under `trial` does not count.

A commit is refused when its workflow for the story reaches no step in `ends`, passes one by, enters a queue before
one, or uses a secret that is not listed, and when one of its agents signs in with a variable that no applied agent
signs in with. `ends` and `secrets` are fixed when the trial is raised: a later apply does not change them.

A trial is not looked at again while it waits, and what it finished does not count in the history of `parallel`. While
it is at work it takes a place like any other story. It does not count as waiting or as held back, never stands before
another story in the line for room, and is not urgent. `satelle order` can put it in the order for a free place.

A trial belongs to the open story whose revision is its commit when it is raised. When that story ends or gets another
commit, the trial is over and ends by itself with the result `cannot`, without a route or step for it. While it is still
wanted and cannot go on, the orchestrator sees that with the story, and the operator is asked nothing. A parked step
`for = "person"` is for the orchestrator too when a trial is at it.

### A trial that a script raises

A person or the orchestrator raises a trial. The script of a step does so only where the step allows it with `trials`:

```toml
[steps.try]
command = "try"
prime = true
trials = 2
pass = "review"
fail = "code"
```

Such a script runs two acts for a trial, while the command of its step is under way:

- `"$SATELLE" story new FILE --commit "$SATELLE_REVISION"` raises a trial of the commit of its own item, and prints the
  ID. Any other commit is refused, and so is an item that has no commit of its own.
- `"$SATELLE" move ID STEP` lets that trial in. STEP is the one at which stories of the trial's workflow wait, see
  `waits`. The trial is at a step before it, and the work, needs and gates of that step have passed. A step that has
  none of them reviews nothing, and the script is refused there. The route has no `by`, or names `satelle` in it, and its
  gates are judged as for anybody.

It can do nothing else to a trial: it does not hold, tag, adopt, reword or cancel one, writes no message to it, and moves
none that a person or the script of another item raised. Where `apply.manage` is set, it raises and lets in a trial of
the workflow that applies the substrate only with `apply.orchestrator`.

The agent of a step, the script of a gate and the script of a trial raise none, with the key or without it. What counts
is `trials` in the version that the item is on, and not what the commit says that is tried. The trial itself has the same
limits as any other: `ends` and `secrets` are those that are applied.

The ledger holds the item and the step that raised it, and the commit. `satelle log` and `satelle story ls` say them, and
with `--json` they are `Trial.Story`, `Trial.Step` and `Trial.Commit`. A refusal is recorded too.

A trial is not raised once only, as a story is: a script that is started again raises another, until the limit is
reached. So it first reads `"$SATELLE" story ls --commit "$SATELLE_REVISION" --json`. When its item ends or gets another
commit the trial is over, so a script that needs the result waits for it.

## machines.toml

The machines of the factory with their settings: what holds for all, and a table for each. The file may be left out.

| Key | What it says |
|---|---|
| `max_stories` | The most stories that a machine takes at once: a whole number of at least 1, or `-1`, which leaves it to its load. It is for each machine without one of its own. Without it, what the machine said when it joined counts, and else `-1`. The running setting `max_stories` moves within it, see "How many items a machine takes". It counts from its apply. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `machines.NAME.max_stories` | The same for this machine, in place of the one for all. |
| `machine_type` | What a machine is for: `server`, when it only processes stories, or `balanced`. `off` and an empty text mean `balanced`. `dedicated` is still read as `server`, and `satelle check` names each key that says it. Write `server` only once every machine and the server of Satelle run a release that knows it: an earlier one refuses the file. It says by which limits the load is judged, see "How many items a machine takes". It is for each machine without one of its own. Without it, what the machine said when it joined counts, and else `balanced`. The running setting `machine_type` goes before it. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `machines.NAME.machine_type` | The same for this machine, in place of the one for all. |
| `heavy_gates` | How many gates with `heavy` a machine runs at once: a whole number of at least 1. It is for each machine without one of its own. Without it nothing limits them. The running setting `heavy_gates` goes before it, and may be above it. See "Heavy gates", also for the releases that refuse a file with this key. |
| `machines.NAME.heavy_gates` | The same for this machine, in place of the one for all. |
| `run_memory` | The most memory that one run may take: a whole number above 0 with `M`, `G` or `T`, as in `"8G"`. It is for each machine without one of its own. Without it there is no limit from the factory. See "How much memory a run takes". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `machines.NAME.run_memory` | The same for this machine, in place of the one for all. |
| `machines.NAME.alias` | The short name of the machine: one word without `@`. A name that is given twice is refused. Without it the machine is called `m` and its number, as in `m53`. See "What a machine is called". |
| `machines.NAME.can_run` | The roles that the machine has, one or more of `can_run.roles` of the workflows. It is given only work of the workflows and gates that these roles list, and hands the role of prime back unless `lead` is among them. It goes before what the machine said with `SATELLE_CAN_RUN`. Without either the machine can run every role. An empty list is refused. See "Which machine a step goes to". Releases up to 2.3.272 cannot read this key and refuse the file, see "Which machine a step goes to". |
| `machines.NAME.leaves` | The workflows that the machine leaves to other machines, each with a time above 0, as in `{ release = "20m" }`. It is given no step and no gate of them, also no gate that a role lists by its name, until their work has been ready for that long and no machine took it. An empty table, a workflow that is not there and a workflow without a time are refused. See "Which machine a step goes to". Releases up to 2.3.326 cannot read this key and refuse the file, see "Which machine a step goes to". |
| `machines.NAME.dynamic` | Without effect, with any value: `max_stories` has taken its place. `satelle check` names it as a key to take out. |

```toml
max_stories = 6

[machines.omarchy-ann-home]
alias = "home"
max_stories = 2
leaves = { release = "20m" }

[machines."nut.lan"]
alias = "nut"
can_run = ["tester"]
machine_type = "server"
```

- An apply that changes `max_stories`, `machine_type` or `heavy_gates` here ends the value that was set with
  `satelle setting` for the same key and the same machine, or for the factory when the key stands at the top. Every other
  value stays, see "Running settings".
- NAME is the full name of the machine, in quotes when it holds a dot.
- `max_stories`, `machine_type`, `heavy_gates` and `run_memory` for all machines stand above the first table.
- A machine that the file does not name has no alias, and is called `m` and its number, as in `m53`. It can run what it said at its start or else every role, and has `max_stories` and `machine_type` for all. Where the file has none for all, what the machine said when it joined counts.
- The file does not go together with the table `machines` of `satelle.toml`. `satelle check` and `satelle apply` refuse the
  two: keep the file, and take the table out.
- A program from before this file does not see it, and says nothing about it: it gives its machine
  no alias. So update every machine first, and add the file after that.

## owns.toml

Which repository owns which command. An agent that is asked before a command is refused one that another repository owns.
Which agents are asked, on `claude`, `grok`, `agy` and `pi`, is in
[Keep a session from what another repository owns](RUN.md#keep-a-session-from-what-another-repository-owns). The file may be left out, and then nothing is refused. Each table `[[owns]]` is an entry:

| Key | What it says |
|---|---|
| `repositories` | One or more repositories of `satelle.toml` that own the commands. |
| `commands` | One or more commands by which what they own is changed, each a program or script with its first words, as in `press print`. |
| `reads` | The commands that only read, which everybody may run, written in the same way. |
| `steps` | A table from a workflow to its steps, as in `{ release = ["print"] }`: only there may the agent of an item of these repositories run the commands. Without it, it may at each step. |

One key stands above the entries:

| Key | What it says |
|---|---|
| `longest_exception` | The longest time that an exception may last, such as `4h`, more than nothing. Without it no exception can be opened. See [Open an exception for an outage](RUN.md#open-an-exception-for-an-outage). A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |

```toml
longest_exception = "4h"

[[owns]]
repositories = ["press"]
commands = ["press", "plates.sh go"]
reads = ["press show"]
steps = { release = ["print"] }
```

- **Which agent may run them.** Only the agent of a step whose item is of a repository of the entry, at one of its `steps`.
  A session that a person opened may not, where it has the hook, unless a person opened an exception: see
  [Keep a session from what another repository owns](RUN.md#keep-a-session-from-what-another-repository-owns). The agent
  of a step on `claude` needs nothing installed. One on `grok` or `agy` is asked only where the hook is in the checkout of
  its repository, and is held by the rules that Satelle passes at its start.
- **Which entry decides.** The longest command of the file whose words begin the call. In the example `press show` runs, and
  every other call of `press` is refused. A command that no entry names runs.
- **List a program whole**, with the commands of it that read. With only `press print` listed, `press --fast print` is
  not seen, since an option stands between the words.
- The folder of a program does not count, neither here nor in the call: `plates.sh go` is also `./tools/plates.sh go`.
- `satelle check` and `satelle apply` refuse an unknown key, a repository, workflow or step that is not there, an entry
  without a repository or a command, an empty text, `steps` without a workflow or a workflow without a step, and a command
  that the file lists twice.
- The applied file counts, and not the one in the checkout. An agent that was started before the first apply of the file
  is not asked.
- A program from before this file does not see it, and refuses nothing. So update every machine first, and add the file
  after that.

## agents.toml

| Key | What it says |
|---|---|
| `agents.NAME.program` | The agent program: `claude`, `grok` or `agy`. What a reader can open on each is under "What a reader can open". A session on `grok` also reads files that git ignores, whatever the person has set in grok: Satelle sets this for its own sessions only, and leaves the settings of the person as they are. In the same way the commands of a session on `grok` get the `PATH` that Satelle gives, and grok does not read the login profile for them. An agent gets no MCP server on any of the three programs, whether the settings of the person or the repository name it: a session on `claude` or `agy` cannot use one, and on `grok` every call of a tool of one is refused, also when the settings of the person allow it. The settings of the person stay as they are, and a program that the person starts has its servers as before. |
| `agents.NAME.model` | The model it is started with. |
| `agents.NAME.effort` | The thinking level: `low`, `medium`, `high`, `xhigh` or `max` for `claude` and `grok`, and also `none` for `agy`. Without it the level is `medium`, for every agent. It is always passed to the program, so a setting of the person or of the program does not count. A fallback has its own level. `satelle check` and `satelle apply` refuse a model whose name ends in a level of its program: instead of `model = "gemini-helium-high"` write `model = "gemini-helium"` with `effort = "high"`. A model that takes no level is shown as failing, with what its program said. A Satelle from before this key cannot read an `agents.toml` that has it, so set it once every machine runs a release that knows it. |
| `agents.NAME.family` | The family of that model, which `other_family` compares. |
| `agents.NAME.limit` | How long one session may take. The time in which a session of a step or a gate is asked once more for its answer counts in it. |
| `agents.NAME.fallback` | The agent that takes over while the account of this one is at a usage or token limit. It also takes over on a machine where this agent fails for any reason, such as not signed in or not installed, and the fallback works, for the work of that machine alone: where this agent works, it does its work itself. Such a machine gets work of this agent only while no machine where the agent itself works may take it and has a free place, see "Which machine a step goes to". Where neither works, the machine gets no work of this agent and all other work. The fallback also takes over the steps with `commands` on a machine where this agent cannot run a command of a step and the fallback can. It has no fallback itself. A gate with `other_family` does not use one of a family that did the work. |
| `agents.NAME.again` | How long after the agent last said that it is at its limit, or was last asked at it, it is asked the short question again, also when the program named an end. Without it, as long as `limit`. One machine of the factory asks each time, and it is one where the agent is installed and signed in. When the agent answers, its limit ends for all machines at once, and the next work for it goes to it and not to its fallback. What the fallback has begun by then goes on to its end, and its result counts. When the agent does not answer, the limit stands. A limit for which the program names no end is over after this time. |
| `agents.NAME.check` | How long after its last check `serve` asks the agent a short question again. A session that did its work counts as a check. Without it the agent is asked again 6 hours after a result, and 15 minutes after a failure. An agent that did not answer in time on a machine under load is asked once more after one minute, whatever this says: see [Check a machine](RUN.md#check-a-machine). Each agent is also asked when `serve` starts. While an agent is at its limit, `again` counts in place of `check`. A machine where it was then found not to be signed in is chosen for that question again after `satelle machine check`, or when the limit is over. A result counts as current for twice the time to the next question and one `limit`; after that the agent is shown as not checked lately. |
| `agents.NAME.at_once` | How many of its sessions run at once. Without it there is no limit but the machine's. |
| `agents.NAME.sign_in` | The variables the program signs in with, which are kept in its environment. On a machine started with `satelle worker --start` the program gets no other variable that looks like a secret, and none that only another agent names. None of them can also be the name of a secret. |
| `agents.NAME.no_tools` | With `true`, this agent gets no tool as the reader of any gate, nor as the reviewer of an action. Without it the tools stay. What such a reader sees, which programs cannot have the key and how long a prompt may be is in "A reader without tools". Refused for an agent on `grok` or `agy`, for one whose `fallback` has no `no_tools`, and for one that does the work of a step or answers in `requests.talk`, also as a fallback. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |

**Which answer is read when a program answers in text.** `grok` gives its answer as text, and `claude` and `agy` give it
as a field of its own. Text may stand before and after the JSON object. The last whole object that has a verdict is
taken, or one that has an action or a named answer in its place. A raw control character inside a string of it, such as a
line break or a tab, is taken as that character. An object inside another one does not count by itself.

The answer counts as unreadable, and never as passed:

- when no whole object has a verdict, an action or a named answer;
- when two whole objects have different verdicts. An action, or a named answer without a verdict, differs from every
  verdict;
- when an object that names a verdict and is not whole follows the last whole one, or the reply ends just after an object
  began. An object that is not whole and that no brace closes reaches to the end of the reply.

What a gate then does is in [Gates](#gates).

## tools.toml

The programs that the work of the factory needs. Each without `secrets`, `repositories` and `workflows` is a part of the
[machine check](RUN.md#check-a-machine), by the check of the list. They are looked for again after a step that could not run or a script that ended with 127, for a program that is not there.
[What a machine needs](MACHINES.md#what-a-machine-needs) has what a machine needs besides these.

- A machine that lacks one of these parts or has another version gets no work, but for a missing program of agents, see below. The work
  goes to the machines that have them all. When there is none it waits, and `satelle status` and the page Active say that no machine can do it.
- A tool with `secrets` is needed only by a machine that can read one of them, and is no part of the machine check. Such a machine
  without the tool gets no step and no gate that names that secret, and all other work. `satelle status` names the secret, the tool
  and how to mend it. A machine that can read none of them is not asked for the tool.
- A tool with `repositories` or `workflows` is needed only by the work that one of these keys names, and is no part of the machine
  check. A machine without it, or with another version, gets no step and no gate of an item whose repository or whose workflow the
  tool names, and all other work. When no machine that may do such a step or gate has the tool, the step or gate waits, and
  `satelle status` says which tool is missing. The two keys also decide for a tool that is the program of agents.
- A tool without any of the three keys that is the program of agents and is missing on a machine keeps only the work of these agents away, and that only where
  their `fallback` does not answer. On a machine that is not asked for agents, see
  [Which machine a step goes to](#which-machine-a-step-goes-to), it keeps nothing away. In another version it fails the check.
- `satelle status`, `satelle doctor` and the page Status name each tool that is missing and how to mend it, and the
  repositories and workflows that it is for, where it names them. On a machine that was not
  started with `satelle worker --start`, install that version on the PATH of its login shell, or run
  [`satelle machine tools`](RUN.md#install-the-tools-on-this-machine) in the factory on that machine, which puts it in
  `.satelle/runtime/tools` for the use of Satelle alone. What Satelle starts for this factory finds the programs
  there first. No other program does.
- A machine started with `satelle worker --start` installs them there by itself before it takes work. A list that is applied later it
  installs while it runs, without a restart. What runs on it goes on, and it gets new work once its machine check has passed. An install
  that fails is tried again by itself, with a pause that grows to 5 minutes. For a tool with `repositories` or `workflows` it keeps
  only their work away until then. A tool with `secrets` it installs once it has read one of
  them, also when that is later, and before it gets work that names that secret. A copy from before is removed when
  `satelle worker --start` begins, and only a machine that can read one of them gets it again.
- When a wrong list keeps all machines from work, a person applies the mended one with
  `satelle apply --repair REASON --story ID`: see RUN.md.

| Key | What it says |
|---|---|
| `tools.NAME.version` | The version, which the check must print. |
| `tools.NAME.url` | The https address of the file. It holds no sign-in and no query. |
| `tools.NAME.sha256` | The sha256 of that file, 64 hex digits in small letters. A file with another sum is deleted and never unpacked or run. |
| `tools.NAME.bin` | The paths of its programs, when the file is a tar archive. The check runs the first. Without it the file itself is the program NAME. |
| `tools.NAME.check` | The arguments of the check. Without it, `--version`. |
| `tools.NAME.secrets` | The names of secrets of `satelle.toml` that the tool is for. Only a machine that can read one of them needs it. Without any of the keys `secrets`, `repositories` and `workflows` every machine needs the tool, but for a missing program of agents, see above. `satelle check` and `satelle apply` refuse an empty list and a name that `satelle.toml` does not hold. The command of such a secret must work without the tool, since the tool is installed only after the secret was read. An earlier release, from before this key, cannot read a `tools.toml` that has it, so set it once every machine runs a release that knows it. |
| `tools.NAME.repositories` | The names of repositories of `satelle.toml` whose items need the tool. With `workflows` beside it, one match in either list is enough. `satelle check` and `satelle apply` refuse an empty list, a repository that `satelle.toml` does not hold, and this key beside `secrets`. An earlier release, from before this key, cannot read a `tools.toml` that has it, so set it only once every machine runs a release that knows it. |
| `tools.NAME.workflows` | The names of workflows whose items need the tool. What is said of `repositories` holds for it too: one match is enough, an empty list, a workflow that `workflows/` does not hold and this key beside `secrets` are refused, and it is set only once every machine runs a release that knows it. |

```toml
[tools.gh]
version = "2.83.1"
url = "https://github.com/cli/cli/releases/download/v2.83.1/gh_2.83.1_linux_amd64.tar.gz"
sha256 = "0000000000000000000000000000000000000000000000000000000000000000"
bin = ["gh_2.83.1_linux_amd64/bin/gh"]
```

## A check of the factory's own

Before a machine gets work it must pass its [machine check](RUN.md#check-a-machine): the tools, each repository with
its git remote, and one script of the factory where it names one. The check also asks the agents, but one that fails keeps only its own work
away. A repository that fails keeps away only the work of its items, unless it is that of the factory, which is needed for all
work. The script is for what every machine needs and no file of the factory can name, such as a container engine or a database
that answers:

```toml
[machine]
check = "machine-ready"
check_time = "1m"
```

- `machine-ready` is a file in `scripts/` that can be executed. `satelle check` and `satelle apply` refuse another name.
- It runs in the folder of the factory, on every machine that serves, with the environment of the factory and no secret. It
  runs again and again beside other work, so let it only look and change nothing.
- Exit code 0 passes. Any other, 75 too, fails, and so does a script that has not ended after `check_time`. What it printed
  is the reason that `satelle status` shows, so let it name what is missing and how to mend it.
- A pass holds for 10 minutes. After a failure it runs again each minute.
- It is one part of the one check. A machine on which it fails gets no work at all. What only some work needs has a check
  with a name instead: see [Checks that only some work needs](#checks-that-only-some-work-needs).

Releases up to 2.3.265 do not have this. The first one that has it is the first whose `satelle help` lists
`machine check`. An earlier one refuses the two keys, so set them only when every machine of the factory runs such a
release.

## Checks that only some work needs

A factory can name any number of further checks. Each has a name, a script, and the steps and gates that need what it looks
for:

```toml
[checks."a database that answers"]
script = "has-database"
steps = { delivery = ["build"] }
gates = ["tests"]
repositories = ["shop"]

[checks."the free space"]
script = "free-space"
```

- Each is a part of the [machine check](RUN.md#check-a-machine) under its name. `satelle machine check` and the page of the
  machine show it with `passed` or `failed` and what its script printed, also when it passed: the last 40 lines, and at most
  4000 bytes. So let the script print what it found.
- While it has not passed on a machine, that machine gets none of the steps and gates that the check names, and all other
  work. With `repositories` only the items of these are kept away. It does not fail the machine check.
- A step is kept away whether it runs a script or an agent, with or without `commands`. A gate that a step lists in
  `before_push` runs inside that step, so a check that names the gate keeps the step away too.
- A machine gets such work only after the check has passed there, also when a new commit of the factory names the check.
- When no machine passes it, the work waits where it is. `satelle status` says `no machine can do it`, with `check NAME` and
  what each machine said, and the orchestrator has a blocker. On a machine that fails it `check NAME` is under "machines lack".
- A check without `steps` and `gates`, as the second one here, only shows what it found. When it fails it keeps nothing away,
  is not under "machines lack" and raises no action.
- The script runs like that of `machine.check`: in the folder of the factory, on every machine that serves, with the
  environment of the factory, no secret and no token for git from the server. Exit code 0 passes and any other fails. It has
  the time of `machine.check_time`, or 2 minutes. A pass holds for 10 minutes, and after a failure it runs again each minute.
  `satelle machine check` and a new apply run it at once. It runs beside other work, so let it only look and change nothing.
- The checks are those that are in force, also for a story that began under an earlier version.
- `satelle check` and `satelle apply` refuse a check whose script is not in `scripts/` or cannot be executed, and one that
  names a workflow, step, gate or repository that is not there. They also refuse a name that begins like a part of Satelle's
  own, such as `agent ` or `tool `.

Which way to take:

| What needs it | Where to name it |
|---|---|
| All work | `machine.check` |
| Some steps or gates, or nothing, when it is only to be seen | A table of `checks` |
| Single stories, which say so with a tag | [`offers.scripts`](#what-one-story-needs-of-a-machine) |
| A program with a version, an address and a sha256 that Satelle can install | [`tools.toml`](#toolstoml) |

Set the keys only once every machine of the factory and the server run a release that knows them: an earlier one refuses the
file. Releases up to 2.3.459 do not know them. The first one that does is the first whose `satelle help` says at
`machine check` that a check which `satelle.toml` names keeps away only the work that it names.

## A pool of machines

Satelle can start a machine when work waits for one, and stop one that is idle. It does so through one script of the factory,
and knows nothing of what the machines run on:

```toml
[secrets.POOL_KEY]
command = "pool-key"

[pool]
command = "pool"
secret = "POOL_KEY"
idle = "15m"
time = "5m"
```

`pool` is a file in `scripts/` that can be executed. It gets the secret in the environment under its own name, and one of
four calls:

| Call | What it does | What it prints last when it passes |
|---|---|---|
| `pool list` | It changes nothing. | One line with the JSON object below. |
| `pool start ROLE` | It starts one machine with that role, which then joins by itself. | What it did, in words. |
| `pool stop NAME` | It stops that machine. It also passes when the machine is gone. | What it did, in words. |
| `pool replace NAME` | It takes that machine away and starts one of the same role in its place, which then joins by itself. | The name of the new machine, alone on the last line. It may be the same name. |

```json
{"roles":{"builder":{"fewest":0,"most":4}},"machines":[{"name":"builder-1","role":"builder"}],"used":"3 of 20 hours"}
```

- The line has at most 4000 bytes.
- `roles` has the fewest and the most machines of each role that the script can start. Each is a role of `can_run.roles`.
  The script can still say `orchestrator` for `lead`, but not both, and is then called with the word that it said.
- `machines` has each machine from its start until its stop, also one that has not joined yet. `name` is the full name under
  which it joins.
- A machine may also have `replace`, the reason in words why it is to be replaced, such as an old image or a sign-in that has
  ended, as in `{"name":"builder-1","role":"builder","replace":"its image is old"}`. Without it, or when it is empty, the
  list gives no reason. Satelle only shows the reason.
- `used` is what is used of the limit of the day, in words. Satelle only shows it. The script keeps the limit: it refuses a
  start that would go beyond it.
- Exit code 0 passes. Any other is a refusal, and what it printed is the reason. A call that takes longer than `pool.time`
  fails too.
- A list that is not in this form, names a role that is not there or a machine twice counts as a failure. A field that is not
  on this page is ignored.

**When a machine is started.** An item waits for a machine when each one that may do its work is full, or when none that takes
new work has a role for it. One that has a role for it but says that it cannot work yet, for example until it has fetched the
applied commit, counts as one that has it, for at most `pool.idle`. Satelle then starts one for a role that has its workflow,
up to the most of that role. A machine that is on its way counts for one such item, and so does one that is there without
work. Work that waits for something else, such as a person, another story, an agent at its limit or `parallel.limit`, starts
none. A role with less than its fewest gets one too.

**When a machine is stopped.** One that had no work for `pool.idle` is given nothing new and then stopped, while its role has
more than its fewest. One that has not joined within `pool.idle` is stopped too, and another is started when work still waits.
A machine that has work, that is the prime, that runs the script or that the list does not name is never stopped. One that is
not heard may have work: Satelle does not count on it and does not stop it, and `satelle status` names it. A new prime counts
the time without work anew.

**When a machine is replaced.** A machine of the pool is due to be replaced when the list gives a reason in `replace`, or when
the prime runs a newer release than it did when that machine joined. The release of the machine itself does not count, so one
that has taken the new release by `machine.follow_prime` is replaced too, and starts with an empty disk. With
`pool.follow_prime = false` only the list makes a machine due.

- One machine has its turn at a time: first those that the list names, and then the others, each by name. The others that are
  due take work as before.
- The machine at its turn is given nothing new, and what runs on it goes on to its end. `replace` is called once nothing runs
  there and the machine has said since then that it holds nothing that was not sent: no commit, no entry of the ledger, no
  story, note, refusal or exception. What it cannot read counts as not sent, and `satelle status` names it.
- An idle machine that would be stopped anyway is stopped and not replaced: it rests for `pool.idle` when its role has more
  than its fewest and no item waits that it could do.
- The next one has its turn when the new machine has joined and passed its machine check. When that takes longer than
  `pool.idle`, the list Actions has one limit for the orchestrator that names the new machine, and no further one is replaced
  until it has joined.
- When the script refuses, the machine takes work again and is tried again after a pause that grows to 5 minutes. Starts and
  stops go on meanwhile.
- The prime is not replaced while it is prime, nor is the machine that runs the script, one that is not heard, or one that the
  list does not name.
- A script from before `replace` refuses the call. Give it that call, or set `pool.follow_prime = false`.

What holds for all calls:

- The script runs once at a time: on the prime when that can read the secret, and else on another machine that serves and
  can. While there is none, nothing is started or stopped, and `satelle status` says so.
  A new prime first waits until no call that the one before asked for can still begin or run.
- When Satelle cannot tell what waits or which machine is idle, for example because the hub does not answer or the list
  failed, it starts and stops nothing.
- After a failure it tries again after 5 seconds, and then after a pause that grows to 5 minutes.
- `satelle log` has `pool.called` for each start, stop and replacement before it runs, with the role or the machine and the reason, and
  `pool.answered` after it, with what the script answered. A list is not in the ledger.
  It also has `pool.joined` for each machine of the pool that joined, with the release that the prime ran then, and
  `pool.replaced` once the new machine has joined and passed its machine check.
- `satelle status` shows for each role how many items wait and how many machines are there, on their way and wanted, the
  fewest and the most. It also shows what is used of the day, and the last failure with the time of the next try.
  It says which machine is being replaced and why, what that one still holds, and which are still due.

Releases up to 2.3.397 cannot read the table and refuse the file. The first one that can is the first whose `satelle help`
names `pool` at `check`. Set it only when every machine and the server run a release that knows it.

## The workflow files

A file with `name` describes one workflow. Gates, principles, queues, groups and schedules can be in any file;
`workflows`, `depends`, `epics`, `offers`, `can_run`, `waiting`, `inbox` and `criteria` are each written once.

| Key | What it says |
|---|---|
| `name` | The name of the workflow. |
| `start` | Its first step. |
| `waits` | The step at which its stories wait for a place and for the stories they depend on. Without it that is `start`. See "An inbox before the backlog". |
| `urgent` | With `true`, the stories of this workflow are urgent. See "Which item is next". |
| `stuck` | Where an item goes when a step could not be done, unless the step says otherwise. |
| `message` | The step that a story which has ended goes to when a message from outside comes in for it. It is a step to work at: no end and not parked. The story goes on under the applied workflow, and the limit of `waiting` is not asked again. Without the key it stays at its end and is listed as having a new message. A story that is still open never moves by a message. Not for a workflow that a queue or a schedule starts. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. See [Write with whoever asked](RUN.md#write-with-whoever-asked). |
| `look.gate` | The gate that judges a waiting story again. It is a `command`, or a `review` with one agent, and no step or route of the workflow names it. See "Waiting stories are looked at again". |
| `look.after` | A story is due this long after it was raised or last looked at. |
| `look.finished` | It is due when this many stories of its repository have finished since then. With both keys the first to come true counts. |
| `look.to.NAME` | NAME is an answer of the gate, and this is the step it leads to: the one where stories wait, one before it, a parked step or an end. |

### Steps

| Key | What it says |
|---|---|
| `steps.NAME.agent` | The agent that does the step. A step has at most one of agent, command and person. |
| `steps.NAME.skill` | The skill the agent is given. |
| `steps.NAME.principles` | The principles that the agent is given, by name. See "Principles". Only for a step with `agent`. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.adds_tags` | The tags that the agent of this step may add to the item, as in `["risk:high"]`. Without it the agent may add none. Only for a step with `agent`. See "Tags that an agent adds". Releases up to 2.3.378 cannot read this key and refuse the file. |
| `steps.NAME.command` | The script that does the step. |
| `steps.NAME.person` | The person or role that does the step. |
| `steps.NAME.question` | What that person is asked, in one line. Only for a step with `person`, and only together with `yes` and `no`. See "The question of a step". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.yes` | What follows from the answer yes, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.no` | What follows from the answer no, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.writes` | For a command: that it leaves a commit or pushes, which says so to whoever reads the workflow. The patterns are not enforced on a command, and one without them counts as work that pushes all the same: only `steps.NAME.only_reads` says that it does not. For an agent: the files it may write, as patterns. What it writes elsewhere is undone, and the step fails. What came with commits of the target branch during the step stays as git merged it. When git cannot merge a file by itself that the agent may not write, the step fails, the branch goes back to where the step started, and all that was written in the step is gone. |
| `steps.NAME.commands` | The scripts the agent may run. It calls each by `step-` and the name of its file, without a folder, as in `step-build 'one argument'` for the script `build`, and the facts of its session give these names. The prefix keeps a name apart from shell builtins and other programs. The script runs from the commit that the item is on, and is started by its whole path, so `${0%/*}` is its folder. `satelle check` and `satelle apply` refuse a step that lists two scripts with the same file name. A session on `agy` is told to run these scripts outside the sandbox that agy has for its commands, so they have the rights of the user, as on `claude` and `grok`. It may also read the commit that the scripts are from. Such a script fetches with `"$SATELLE" fetch`: see [How a command of an agent fetches](#how-a-command-of-an-agent-fetches). |
| `steps.NAME.branches` | The branches that the agent of this step may choose for the story, by name or as patterns, besides the one of the repository. See "The branch of a story". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.secrets` | The secrets the command is given. |
| `steps.NAME.prime` | With `true`, only the prime does the work of this step. It waits for a place there like any other work, unless the step has `no_place`, also when the item has its place on another machine, and that place goes with it. When another machine becomes prime, that one does it, after the one before has ended what it still runs of it or `machine.work_grace` is over. An attempt that was refused a command because the lead had moved is [started again](RUN.md#choose-which-machine-leads). Its gates are judged on any machine. Only for a step with `agent` or `command`, and not for a gate. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.prime_offers` | A list of words of `offers.scripts`, as in `["signed-in"]`. The work of this step and the gates of its `needs` start only while the prime offers all of these words, and until then the item waits at the step. Only for a step with `prime = true`, with `agent` or `command`. See "Which machine a step goes to", and "What one story needs of a machine" for the words. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.no_place` | With `true`, the command or the agent of this step needs no place. Which work is light enough for that is for the factory to say. It starts on a machine that may do it although that machine is full: the number of its items, its load and pressure, `parallel.limit` and the places it shares with other factories do not hold it back, and it is not counted among them. `prime`, the roles of the machine, tools, secrets, `max_stories = 0` (but for a task that a schedule made for that one machine), `groups.at_once` and `agents.NAME.at_once` still hold. For each factory a machine runs one command without a place at a time, those of gates among them, and the next one waits for its turn. Sessions without a place whose agent has no `at_once` also run one at a time there, beside the commands. While a machine is short of memory, no work without a place starts there either, see "When a machine is short of memory". While swap or a memory disk holds it back, no agent without a place starts there beside other work, see "When a machine is held back". The script of the command may run for `steps.NAME.limit`, or for 2 minutes without one, from its start to its end. After that it is ended, and the step could not be done, with the limit as the reason. The time before the script and after it does not count against that limit. Two fixed times end the work there, and the step then could not be done: when the script has not started 10 minutes after the work was given out, and when no result is there 10 minutes after the script ended. The gates of `before_push` run in the last of these. While its machine waits to bring the work over, as `machine.push_wait` says, that last time does not run. The reason says which of the two it was. After the first end at any of these three times the command is tried once more by itself, on the same machine and the same revision, once all that it started there has ended. After a second such end the step could not be done, and the reason tells of both: see [Gates](#gates). An agent keeps its own limit. The `needs` and `gates` of the step go by their own `gates.NAME.no_place`, and without it they take a place like any other work, but for the scripts of a gate with `ask`, which need none. The next step takes a place too. Only for a step with `agent` or `command`. A program from before this key cannot read the file, and one from before it was allowed for an agent refuses such a step: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.only_reads` | With `true`, the factory says that the script of this step only reads: it leaves no commit and pushes nothing. So the step can go to a machine whose git token only reads. `false` is the same as leaving it out. Only for a step with `command`, and not beside `writes`. When the script leaves a commit all the same, its work does not count. See "Work that pushes". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.orchestrates` | With `true`, the agent of this step may act as the orchestrator. Only for a step with `agent`, in a factory that sets `session.gone_after` and `session.yields_after`. See "An agent that acts as the orchestrator". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. The step can stand without `prime = true`. Releases up to 2.3.554, and any later one that does not know this, refuse the file without `prime = true`. The first one that can read it is the first whose `satelle help` says at `check` that `orchestrates` can stand without `prime`. Leave `prime` out only when every machine and the server run it. |
| `steps.NAME.trials` | The script of this step may raise trials of the commit of its own item and let them in where stories wait. This is the most trials that scripts raise of one commit in all, at least 1: those that ended count, those of a person do not. Without it such a script is refused. Only for a step with `command` and `prime = true`, and only with the table `trial` in `satelle.toml`. See "A trial that a script raises". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.needs` | Gates that must have passed before the work starts. |
| `steps.NAME.gates` | Gates on the work, in order. Those in an inner list run together. |
| `steps.NAME.before_push` | Gates that are judged on the machine that did the work, in order, before its commit is pushed. See "Gates before the push". Only for a step with `agent` or `command`, and only gates with `command` and without `room`, `apart` and `heavy`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.queue` | The queue the item then waits in. |
| `steps.NAME.pass` | The step that follows. |
| `steps.NAME.fail` | The step to go to when the work or a gate fails. Without it the item stays until it changes. |
| `steps.NAME.stuck` | The step to go to when the work or a gate could not be done. |
| `steps.NAME.hold.rounds` | The failure at which the item goes to `hold.to` and not to `fail`. |
| `steps.NAME.hold.to` | That step. |
| `steps.NAME.limit` | How long the step may take, or how long the item may wait in the queue. The time it waits for an agent at its limit does not count. For a step with `command` and `no_place` it is the most that the script may run, from its start to its end, and 2 minutes without this key. What comes before the script and after it does not count, nor do the `needs` and `gates` of the step, which have their own limits. What ends such work when its script does not start is at `steps.NAME.no_place`. |
| `steps.NAME.memory` | The most memory that the script of this step and all its processes may take together: a whole number above 0 with `M`, `G` or `T`, as in `"512M"`. Above it they are ended, and the work could not be done. Where the machine has a `run_memory` too, the lower one counts. Without this key only `run_memory` holds. Only for a step with `command`. See "How much memory a run takes". Releases up to 2.3.505 cannot read this key and refuse the file. The first one that can is the first whose `satelle check` takes it; an older one says `unknown key`. Set it only when every machine and the server run a release that knows it. |
| `steps.NAME.agent_wait` | How long the item may wait in all, in one stay at the step, while an agent of its work, `needs` or `gates`, or the one that reviews its action, is at its limit, also when that limit came in the middle of the work. A fallback is tried first. After that, what this agent should do could not be done, which is no failure. The gates of a route do not count. `satelle status` shows how long is left. Without it, or with `0s`, the wait has no end of its own. |
| `steps.NAME.when.category` | The step is skipped unless the item has this category. All that `when` names must fit. |
| `steps.NAME.when.tag` | The same for a tag. |
| `steps.NAME.when.repository` | The same for the repository of the item. A task has the repository of what it carries. |
| `steps.NAME.when.paths` | The same for the changed files: one of them fits one of these patterns. |
| `steps.NAME.raises.workflows` | The agent or the command of this step may give back new stories, and these are the workflows that they may come to. The default or a rule of `workflows` leads there. Only for a step with `agent` or `command`, and without `gates`. See "An item that becomes stories". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.raises.most` | The most stories that one item may have in all, raised and joined, at least 1. |
| `steps.NAME.stories.done` | The step only waits, until every story of the item has ended. These are the ends of any workflow that count as done. When at least one story is at one of them, the item goes on by `pass`. Such a step has no work, no gates and no queue, and another step of its workflow has `raises`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.stories.cancelled` | The step to go to when none of them is done, or when the item has no stories. |
| `steps.NAME.criteria` | With `true`, the agent of this step judges each criterion of the text. See "A verdict for each criterion". Only for a step with `agent`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.end` | An item that comes here has ended. |
| `steps.NAME.park` | An item that comes here is set aside, until it is moved. `for` says who moves it. |
| `steps.NAME.for` | For whom the items of a parked step wait: `person`, `orchestrator`, or `hold` when they are on hold and wait for nobody. Nothing moves such an item, so each is an action for the orchestrator, see "How long an item may stand still". `satelle status`, the web and the AI clients list them by it (on the web, on the screen and in `satelle status`, `hold` puts them in Waiting, and On hold has the paused ones; the page Active and the screen have those past the backlog under Next), and only `person` is counted as needing a person. Without it they are listed under a person, and the task of a schedule under the orchestrator. Whom they wait for then follows from the routes: `orchestrator` when a route onward names it in `by` or has no `by`, and `operator` when only a person may take one. With `for = "person"` it is always `operator`, whatever the routes say. `satelle check` names each parked step without `for`, with its workflow and file, and still passes. |
| `steps.NAME.answers.title` | The words of a button with which a person answers an item that waits at this step for a person, as in `[[steps.asked.answers]]`. See "The answers at a step that waits for a person". |
| `steps.NAME.answers.follows` | What follows from this answer, on one line. |
| `steps.NAME.answers.to` | Where the answer takes the item: the `to` of a route that leaves this step, also `@prior`. |
| `steps.NAME.issue_after` | How long an item may be at this step, parked or not, without coming nearer to its end, before that is an action for the orchestrator, as in `2d`. It goes before the time of the queue and before `items.issue_after`. See "How long an item may stand still". Not on an end. An older program takes it only with `park`: set it on another step only once every machine and the server run a release that knows this. |
| `steps.NAME.carried` | At the end of a task: `pass` or `fail` for the items it carries, or `queue` to put them back. |

### Routes

A `[[route]]` is a move that is asked for with `satelle move`.

| Key | What it says |
|---|---|
| `route.from` | The steps it leaves. `*` is every step that is neither an end nor parked. An end that is named here can be left: see "Waiting stories are looked at again". |
| `route.to` | The step it goes to. `@prior` is the step that a parked item came from. |
| `route.by` | The people and roles that may take it. Without it anybody may. The name `satelle` stands for the script of a step with `trials`, which takes only the route that lets in a trial of its item. |
| `route.gates` | Gates on the move, as for a step. |
| `route.when.category` | The route is there only for this category. |
| `route.when.tag` | The same for a tag. |
| `route.when.repository` | The same for the repository of the item. |
| `route.when.paths` | The same for the changed files. |

### Gates

A gate is one of `command`, `review` with `agents`, `person`, or `ask` with `answer`.

| Key | What it says |
|---|---|
| `gates.NAME.command` | The script that judges. |
| `gates.NAME.review` | The skill of a cold reader. |
| `gates.NAME.principles` | The principles that the reader is given, by name. See "Principles". Only for a gate with `review`. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `gates.NAME.adds_tags` | The tags that each reader may add to the item. Without it a reader may add none. Only for a gate with `review`, also the one that `look.gate` names. See "Tags that an agent adds". Releases up to 2.3.378 cannot read this key and refuse the file. |
| `gates.NAME.agents` | The agents that read. |
| `gates.NAME.evidence` | The results that the reader is given, each as `steps.NAME` or `gates.NAME`. `steps.NAME` is the last result of the step's own work, without that of its gates. `gates.NAME` is the last result of that gate, at whichever step it ran, from each of its agents. The section Evidence of the prompt then holds these and no others, and with `[]` there is no such section. The reason of the last move is not told either. For the gate of a route, the reason given with the asked move still is. Without the key the reader is given the reason of the last move, and the last result of every step and gate. Every workflow that uses the gate must have the steps and gates named. Only for a gate with `review`. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `gates.NAME.criteria` | With `true`, each reader judges each criterion of the text. See "A verdict for each criterion". Only for a gate with `review`, and not for one with `room` nor for the one that `look.gate` names. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.satelle` | With `true`, each reader may run `satelle story show ID` and `satelle log ID` for any item of the factory, or of another one that the person of the machine may read, and `satelle finding new found TEXT` and `satelle finding new unchecked TEXT` for the item that it judges. It may run no other command, apart from those of `agy` and `grok` that find files. The facts of its session name all four. The reader can then see results that `evidence` leaves out. An agent with `no_tools` gets none of these commands. Only for a gate with `review`, and without the key the reader gets no such command. With `claude` it needs version 2.1.295 of that program or later. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.no_tools` | With `true`, the readers of this gate get no tool, whichever agents read. Without it the tools stay. See "A reader without tools". Only for a gate with `review`, not together with `satelle`, and not when one of its agents, or the fallback of one, is on `grok` or `agy`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.combine` | With more than one agent, how many must pass: `all`, `any` or `majority`. |
| `gates.NAME.other_family` | The reader's model must be of another family than those that did the work. |
| `gates.NAME.person` | The person or role that answers. |
| `gates.NAME.orchestrator` | With `true`, the orchestrator may answer the gate too, with its reason. Only for a gate with `person`, `question`, `yes` and `no`. See "When the orchestrator may answer too". Releases up to 2.3.263 cannot read this key and refuse the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.question` | What that person is asked, in one line. Only for a gate with `person`, and only together with `yes` and `no`. See "The question of a gate". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.yes` | What follows from the answer yes, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.no` | What follows from the answer no, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.ask` | The script that puts the question outside. It runs once for each revision. It needs no place, and starts also on a machine that is full. All that this document says of the command of a gate with `no_place` holds for it, without that key, which a gate with `ask` does not take, but for how its time counts and for the one more try, which it does not get: it may run for `gates.NAME.limit`, or for 2 minutes without one, counted from when it was asked. After that it is ended, and the gate could not be done, with the limit as the reason. The 2 minutes do not count for the wait for the answer. |
| `gates.NAME.answer` | The script that looks for the answer. It needs no place either, and an item that waits for its answer holds none. |
| `gates.NAME.every` | How long after `answer` ended it is started again, for a gate with `ask`. Without it `answer` is run at each look of `serve`, twice a second. A new question, and a restart of `serve`, look at once. |
| `gates.NAME.room` | The gate judges whether there is room for one more story at the step that `waits` names. It is told which stories finished within this length of time, up to now. See "A gate that judges the room". |
| `gates.NAME.limit` | How long the gate may take, counted from when it was asked. After that it could not be done. For a gate with `command` and `no_place` it is the most that the script may run, from its start to its end, and 2 minutes without this key. Such a gate could also not be done when its script has not started 10 minutes after it was asked, or when no result is there 10 minutes after the script ended. For a gate with `ask` the script `ask` has 2 minutes without this key, counted from when it was asked, and the wait for the answer has no end. |
| `gates.NAME.memory` | The same as `steps.NAME.memory`, for the script of this gate. For a gate with `ask` it holds for `ask` and for `answer`, for each run by itself. Above it the gate could not be done. Only for a gate with `command` or `ask`. See "How much memory a run takes". Releases up to 2.3.505 cannot read this key and refuse the file. The first one that can is the first whose `satelle check` takes it; an older one says `unknown key`. Set it only when every machine and the server run a release that knows it. |
| `gates.NAME.agent_wait` | The same for each agent of the gate by itself: how long it may be waited for in all, in one stay at the step, while it is at its limit. After that it could not judge, which is no failure. The gate of a route counts anew for each move that is asked for. Where the step has `agent_wait` too, the one that ends first counts. Only for a gate with `agents`. |
| `gates.NAME.secrets` | The secrets its scripts are given. |
| `gates.NAME.apart` | With `true`, the gate is marked to run apart: it goes to a machine that runs no other marked gate of the same step and item, while one that may take it has a free place. For a gate with `review`, a machine where the agent itself works goes before that. `false` is the same as leaving it out. Not for a gate with `person` or `no_place`, nor for the one that `look.gate` names. Without effect at a gate with `ask`, which needs no place. See "Gates that run apart". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.heavy` | With `true`, the gate counts as heavy: a machine starts no more of them at once than its `heavy_gates`. `false` is the same as leaving it out. Only for a gate with `command`, and not for one in `before_push`. See "Heavy gates", also for the releases that refuse a file with this key. |
| `gates.NAME.only_reads` | With `true`, the factory says that the script of this gate only reads, or both scripts of a gate with `ask`: they leave no commit and push nothing. What `steps.NAME.only_reads` says holds for it too. Only for a gate with `command` or `ask`. See "Work that pushes". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.no_place` | With `true`, the command or each reader of this gate needs no place, and starts also on a machine that is full. What still holds it back, what runs one at a time and what a shortage of memory does are as for `steps.NAME.no_place`. The script of the command may run for `gates.NAME.limit`, or for 2 minutes without one, and what ends the work before its script starts and after it has ended is as for `steps.NAME.no_place`. So is the one more try on the same machine and the same revision after the first such end, and after a second one the gate could not be done. A reader keeps its own limit. Only for a gate with `command` or `review`, and not together with `apart`. Without effect in `before_push`, where the gate is part of the work of its step. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.carry` | A pass stands for a later revision that makes the same change. |
| `gates.NAME.carry_paths` | With `true`, a yes stands for a later revision of the same item in which the files that `when.paths` matches are changed in the same way, whatever else has changed. Only for a gate with `person` and `when.paths`. See "When a yes stands for a later revision". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.when.category` | The gate is skipped, on the record, unless the item has this category. |
| `gates.NAME.when.tag` | The same for a tag. |
| `gates.NAME.when.repository` | The same for the repository of the item. |
| `gates.NAME.when.paths` | The same for the changed files. |

When a session of a step or of a gate ends with no verdict that can be read, the same session is asked once for that
answer alone, in the form that it was asked for at first. This is done with `claude`, `grok` and `agy`, which can all go
on with a session that has ended. The session has the same tools, folders and commands as before, and what is left of
`agents.NAME.limit`. An answer that can then be read is the result of the step or the gate, and no new session is begun.
A session is not asked in this way at the limit of the account, after the program refused what the agent asked to do,
when it had not started, or when its time is over. Nor are the short question that checks an agent and the answer to a
member in a talk.

When that brings nothing, a step could not be done, and the item goes where the workflow says. It never counts as passed.
A reader is then asked once more by the same gate on the same revision, in a new
session, and the item stays at its step meanwhile. When that also ends so, the gate could not be done. An end after the
program refused what the reader asked to do, or at the limit of the account, is not asked again in this way. The ledger
holds both tries, and the result of the first says `Again`. When an answer in text counts as unreadable is in
[agents.toml](#agentstoml).

Two more ends say something about the machine and nothing about the work. After each of them the same step or gate is
tried once more by itself, on the same revision. The item stays at its step meanwhile, and nobody is asked:

- **The time ran out for a command with `no_place`**, of a step or of a gate. This is any of the three times that
  `steps.NAME.no_place` names. The second try is made on the same machine, and only when all that the first one started
  there has ended. Another machine gets it only when the first one no longer serves, or when it has ended what it ran and
  can no longer do the work or is short of memory. A command that ended by itself is not tried again in this way, whatever its result.
- **The program of an agent ended before its session had started**, at a step or for a reader of a gate. Satelle tells
  this from the messages of the program, and never from words that an agent wrote. The second try goes to another machine
  when one that may do the work has a free place, and otherwise to the same one. A session that had started and then failed
  is not tried again in this way. A usage limit, a program that is not installed and one that is not signed in go on as
  this document says of them. No machine is kept away from the work because of such an end.

Nothing that the first try left counts: its commit is neither judged nor pushed, and the second begins at the revision
at which the first began. When the second try ends in the same way, the step or gate could not be done, and the item
goes where the workflow says. The reason then says that it was tried twice. For a program that did not start it names
the machine and the fault of each try. The ledger holds both tries: the result of the first says `Again` and why it
ended, and the start of the second holds that as `Second`. Each gate, and each reader of a gate, has its own second try,
and an item that comes to the step anew has them all again.

A gate that commits while it runs in the worktree of its item can still move the item to that commit. It is then asked
anew on the new revision, as any gate is.

Of the reply of an agent, at a step or a gate, the next step gets the reason. Text that the agent wrote beside its
answer is not given on. The reason of a failed one therefore holds each finding in full, with the file and the line
where it has one. Satelle says this to each agent where it asks for the verdict.

### What work is given of the other repositories

The agent and the script of a step, the script of a gate and every cold reader are given the files of the other
repositories of `satelle.toml`: all but the one that the item is of. An item with no repository gets them all. A cold
reader, be it of a gate, of a look, of the room of a backlog or of the review of an action, also gets the one that the
item is of, beside the checkout of what is judged. A reader without tools is given none of them: see "A reader without
tools".

The files are at the newest commit of the branch that `satelle.toml` names, which is fetched from the git remote as the
work starts. Without a git remote it is the commit of the local branch. What landed while `satelle serve` runs is found
by the next step, script and reader.

The facts of an agent and of a reader name each repository, the folder of its files and their commit:

    - repository NAME: FOLDER at COMMIT

A script finds the same in the file that `SATELLE_REPOSITORIES` names, as JSON. `Fault` is empty when all went well:

```json
[
  {
    "Name": "shop",
    "Folder": "/tmp/satelle-1a2b3c4d/repositories/shop",
    "Commit": "5f0c1d6f0f3b0c9a4f0b7f7f0d7a1c2e3b4a5968",
    "Fault": ""
  }
]
```

```sh
shop=$(jq -r '.[] | select(.Name == "shop") | .Folder' "$SATELLE_REPOSITORIES")
```

Each run has folders of its own, which are removed when it has ended. A cold reader may read them and not write to them.
What is written there reaches no repository. The checkouts of the repositories and of the factory stay as they are, with
their local branches and their remote-tracking branches.

Work that starts within the same second on one machine shares one fetch of each repository. For that the fetch begins 1
second after it was first asked for, and work that starts later has the next one. A repository without a git remote is
read at once.

When a repository cannot be fetched, the work starts all the same. The fact then says why, and what is found instead:

    - repository NAME: FOLDER at COMMIT, the last one that this machine holds: it could not be fetched: WHY
    - repository NAME: no files, because this machine holds no commit of branch BRANCH: it could not be fetched: WHY

The last one held is that of the remote-tracking branch, or else of the local branch. When the files of a commit cannot
be written, the fact says that there are none, and why. A script is told the same: `Fault` says why, `Commit` is the
one that was found or empty, and `Folder` is empty when there are no files.

All repositories are handled at the same time, and the start of the work waits at most 30 seconds in all for them. 15 of
these are for the answers of the git remotes. After that WHY is `there was no answer within 15s`. Such a fetch goes on for
up to 2 minutes, and for up to 4 on a machine that gets its git token from `satelle-server`, so that what it brings need
not be fetched again.

### What a reader can open

What a reader reads can be written by somebody else. A reader without tools can open nothing at all: see "A reader without
tools". Every other reader of a gate, of a look, of the room of a backlog and of the review of an action can read, list and
search only these folders:

- the folder of its run in `.satelle/runtime/sessions`, with its prompt, the checkout of what is judged, the change and the
  files of the repositories. The fact `checkout` names the folder of the checkout.
- the folder with the attachments of its item.

Every other path of the machine is refused, also by a link in one of these folders that leads out of them, and by a path
with `..`. Among them are the checkouts and git folders of the machine, the runs of other sessions, and the home of the user
with the sign-in of the agent program. Who refuses depends on the program:

| Program | What it is given | Who refuses |
|---|---|---|
| `claude` | `Read`, `Glob` and `Grep`, and the folders with `--add-dir`. | The program itself. |
| `agy` | A rule that allows a read in each folder, and one command of Satelle that lists and searches. | The program for a read, Satelle for a listing and a search. |
| `grok` | No tool for files. One command of Satelle lists, searches and reads. | Satelle. The rules given to the program refuse every other command. |

A reader on `agy` or `grok` starts in an empty folder of its run and not in the checkout, so that no hook that a change
brings runs in the reader that judges it. A gate with `satelle = true` keeps its commands for the ledger. They read the
ledger and no files.

What cannot be done:

- **Every program**: the program itself reads its own sign-in and settings, or it could not start. Its reader cannot open them.
- **`agy`**: the program ends the session at a read that it refuses. The gate then could not be done, and the reason names
  the path.
- **`grok`**: an expression to search for, and the name of a file or folder, cannot hold any of `' ; & | < > $ " = { } !`, a
  backtick or a word that begins with `-`. The reader is told to write `.` for such a sign in an expression.
- **A machine where the path of the program `satelle` holds more than letters, digits and `_ . / -`**: no reader on `agy` or
  `grok` starts there. The gate could not be done, and the reason names the path. A reader on `claude` starts.

The limit needs no Landlock, so it is the same on a Linux machine without it. It was tried on Linux with claude 2.1.358,
agy 1.6.7 and grok 2.0.31. It was not tried on macOS, nor with another version of these programs.

An agent of a step and an agent to talk with are no readers, and this limit does not hold for them.

### A reader without tools

A reader for which `gates.NAME.no_tools` or `agents.NAME.no_tools` is set can read, list or search no file, run no command
and open no page. A text that somebody else wrote can then lead it to nothing but its answer. Most gates have to read the
code that they judge, so the tools stay for every reader without either key.

- It judges by its prompt alone: the skill, the principles, the text of the item, the results under Evidence, the messages
  and the facts. The prompt says that it has no tool, and tells it to open no file and to run no command.
- It sees neither the change nor the attachments, and is given no files of the repositories. An output that it has
  to judge must be the result of an earlier step or gate, which is in the prompt.
- Only `claude` can have the keys. `grok` and `agy` cannot: no way is known to take every tool of theirs away.
  `satelle check` and `satelle apply` refuse them there.
- A prompt of more than 400000 bytes is not given to it, and one that is too long for its model is not judged either. The
  gate then could not be done, with that as the reason. No part of a prompt is judged.
- Both keys are set only when every machine and the server run a release that knows them. An earlier one cannot read the
  file.

### Gates before the push

Satelle pushes the commit of a step to the git remote, and the `gates` of the step are judged after that. A gate in
`before_push` is judged earlier, so that what it finds never reaches the remote:

```toml
[steps.code]
agent = "coder"
skill = "code"
writes = ["**"]
before_push = ["no-secrets"]
gates = ["test"]
pass = "review"
fail = "code"
stuck = "blocked"

[gates.no-secrets]
command = "no-secrets"
limit = "5m"
```

The machine that did the work judges it, as the last part of the work, one gate after the other, and stops at the
first that does not pass. Satelle pushes the commit and names it in the ledger only when all of them have passed. A
step whose work made no new commit has nothing to judge. The secrets of these gates count as secrets of the work: it
goes to a machine that has them.

The script gets what the script of any gate gets. All commits of `$SATELLE_BASE_COMMIT..$SATELLE_REVISION` are pushed,
so it reads each of them and not only the last. A gate whose `when` is not met is skipped, and holds nothing back.
`when.paths` sees the change as a whole: a file that one commit adds and the next one removes is not in it. A gate that
has to see every commit names no `when.paths`.

What happens then:

| The gate | The commit | The item |
|---|---|---|
| failed | is not pushed | goes to `fail`, or to `hold.to` at the failure that `hold` names |
| could not judge: exit code 75, no script, or its `limit` ran out | is not pushed | goes to `stuck` |
| could not judge: exit code 75, with a text in `SATELLE_LACKS` | is not pushed | stays at the step, which begins again on another machine |
| has a secret that cannot be read | is not pushed | stays at its step, which is done again once a machine can read the secret |

Without `fail` or `stuck` the item stays where it is, with the reason. In each case its branch is back at the revision
that the step began on, and the item can go on on any machine. The ledger holds what the script printed, in the result of
the step, and nothing else of the work. So the script names the file and the line, and does not print the value.

The commit stays on its machine until the item ends, under `refs/satelle/stopped/ITEM/` when a gate failed, and the
agent of the next attempt there is told its ref. Files can be taken from it with `git restore --source`. It must not be
merged: a later commit that has it in its history is held back too, at every step, and cannot be tried, also when the
last commit no longer holds what the gate found. Only the gate that stopped it lets it go, by passing on that same
commit. A commit that the target branch already has holds nothing back.

- A commit of work that was interrupted, that a gate could not judge, also because its secret could not be read, or that
  somebody made by hand at such a step is set aside under `refs/satelle/unjudged/ITEM/` and is not pushed. It is judged
  when the step makes it again or builds on it. What was not yet committed on top of it is gone.
- When the gate stops what a person handed in with a request, each attempt starts from that code again. The author hands
  in another commit.
- The files of an item with no repository are judged in the same way before Satelle sends them to the git remote of the
  factory. The script finds them in its folder, `$SATELLE_REVISION` is their git tree and `$SATELLE_BASE_COMMIT` is not
  set. They have no history, so only the same files are held back again. What is held back stays under the refs above in
  `.satelle/runtime/files/ITEM.git`, also after the item has ended, and the agent is not told of it.
- A push that a script or an agent makes itself is not one of Satelle's, and these gates do not hold it back.

### The question of a gate

A gate with `person` asks in the words that the factory gives it:

```toml
[gates.must-hold]
person = "owner"
question = "May {item} change {files}, which must hold?"
yes = "The change goes on to the release."
no = "The story goes back to the coder with your reason."
when = { paths = ["deploy/**"] }
```

- `{item}` is the ID of the item and `{title}` its title, quoted as from outside while it is that of a service.
  `{files}` is the changed files that `when.paths` matches, or all changed files when the gate has no `when.paths`, and
  `no file` when there is none. Nothing else in braces is taken.
- With these words the gate opens an action of the kind `decide` when it asks. Its title is the question, its options
  are `yes` and `no` with what follows from each, and its reason names the gate and the revision.
- The answer is the verdict of the gate, for that revision only, unless the gate has `carry` or `carry_paths`: `yes` passes it and `no` fails it, with the note as the
  reason. Only the person or role that `person` names gives it, by `satelle reply` or `satelle answer`, unless the gate
  has `orchestrator`: see "When the orchestrator may answer too". It needs the right
  `change` where the factory describes roles, or `contribute` for a story of their own, and cannot be taken back.
- No option is recommended at first. With `first = "orchestrator"` under `actions` the question waits for the
  orchestrator, which cannot answer it unless the gate has `orchestrator`. It passes the question on with `yes` or `no`
  as its recommendation and the reason in one or two sentences. From then on it has the mark `only you`. The person can answer before that too. Without
  `first` it has the mark from the start.
- The question is the line of the item in `satelle status` and on the terminal screen. The other gates of its group go
  on meanwhile.
- When the item gets another revision, the question is closed. An answer to it is refused and says which revision was
  replaced by which. When the gate asks again, the new question names the one whose place it takes.
- It is not reviewed under `actions.decide`, and does not count for `actions.at_once`: its words were reviewed with the
  factory, and the gate asks at once.
- A gate with `person` and without these words can still be applied. `satelle check` says that they are missing, and
  `satelle status` shows the text of the change that the gate judges, file by file. The page of its question and the AI
  clients name the story, the step and the gate, and say to which step yes and no lead and what comes before that. The
  question of a step with `person` is shown in the same way. `satelle status`, its `--json` and the terminal screen show
  the question of either, and where yes and no lead.

### The question of a step

A step with `person` asks in the words of the factory too, with the same three keys:

```toml
[steps.agree]
person = "owner"
question = "Shall {title} be built?"
yes = "The story goes on to the plan."
no = "The story is set aside with your reason."
pass = "plan"
fail = "blocked"
```

- The rules for the three texts and the names in braces are those of "The question of a gate". `{files}` goes by the
  `when.paths` of the step.
- When the step asks, it opens an action of the kind `decide`. Its title is the question, its options are `yes` and `no`
  with what follows from each, and its reason names the step and the revision.
- The answer is the result of the work of the step: `yes` passes it and `no` fails it, with the note as the reason. The
  item then goes on by `gates`, `pass` and `fail` as after any other work. Only the person or role that `person` names
  gives it, by `satelle reply`, by `satelle answer` with the name of the step, or on the page of the factory. It needs
  the same right as the answer to a gate, and cannot be taken back.
- With `first = "orchestrator"` under `actions` it waits for the orchestrator first, as the question of a gate does. The
  orchestrator passes it on with a recommendation and cannot answer it.
- It is not reviewed under `actions.decide`, and does not count for `actions.at_once`.
- A step with `person` and without these words can still be applied. `satelle check` names it. It refuses the words at a
  step without `person`, and some of the three without the others.
- A program from before these keys cannot read the file. Update every machine and the server to a release that knows them
  before a step has them.

### When the orchestrator may answer too

A factory that trusts the orchestrator to approve says so at the gate:

```toml
[gates.must-hold]
person = "owner"
orchestrator = true
question = "May {item} change {files}, which must hold?"
yes = "The change goes on to the release."
no = "The story goes back to the coder with your reason."
```

- The question waits for the orchestrator first, also in a factory without `first` under `actions`. The orchestrator is a
  session, or the agent of a step with `orchestrates` while it works. It answers `yes` or `no` by `satelle reply` or
  `satelle answer`. An AI client that acts for a person is not the orchestrator here, and neither is the agent of another
  step or the script of a gate.
- The orchestrator gives its reason, and an answer without one is refused. The ledger and `satelle story show` name it
  as the orchestrator, with the reason.
- The person that `person` names can answer all the while. The first answer counts, and a later one is refused and told
  who answered.
- The orchestrator can pass the question on with a recommendation instead. From then on only the person answers it.
- Compliance counts an answer of the orchestrator at such a gate, and at no other gate with `person`.
- A story of the workflow that applies the factory is led only by those whom `apply` lets lead it. With `apply.manage`
  the orchestrator needs `apply.orchestrator` as well, and without it can only pass the question on.
- Without the key, or with `false`, only the person answers.
- Releases up to 2.3.263 cannot read the key and refuse the file. Set it only when every machine and the server run a
  release that knows it.

### When a yes stands for a later revision

A person who said yes to a gate is asked again at the next revision, also when only other files were changed. With
`carry_paths = true` they are asked only when there is something new to decide:

```toml
[gates.must-hold]
person = "owner"
when = { paths = ["deploy/**"] }
carry_paths = true
```

- The files that `when.paths` matches are compared with those of the revision that got the last yes. When they are the same
  files, changed in the same way, the yes stands. The ledger then holds the event `stood`, which names the answer, its
  revision and its time. `satelle story show` and the page of the story name them at the gate too.
- A file is changed in the same way when the lines of its patch are the same. A rebase that only moves them makes no
  difference. When lines right beside them changed, or the same lines are changed at another place on the same base, the
  file is changed otherwise.
- When one of the files is changed otherwise, one more is changed or one is no longer changed, the gate asks again. Its
  question names those files and shows which lines of the change are new, with `+`, or gone, with `-`, since the last yes.
  What a rebase brought in is not among them. A binary file is only named. When the lines cannot be had, the question says
  why.
- A yes of the orchestrator, at a gate with `orchestrator`, stands by the same rules as one of a person.
- A no never stands for a later revision. After a no for the same files, an earlier yes does not stand either.
- When the item is worded anew, or the gate itself is changed, the gate asks again.
- The gate of a route asks for each move that is asked for: only a yes to that move stands.
- `carry` is another rule: the whole change must be the same, and it is for any gate. `carry_paths` looks only at the files
  of `when.paths`, and is only for a person. When a gate has both, `carry_paths` decides.

### A verdict for each criterion

A reader, or the agent of a step, can judge each criterion of a story by itself, and the ledger keeps what it found:

```toml
[criteria]
match = '(?m)^- (AC\d+):'

[gates.code-review]
criteria = true
```

| Key | What it says |
|---|---|
| `criteria.match` | How a criterion is recognised in the text of an item: a regular expression in the syntax of Go, with exactly one group, which is the name of the criterion. A name that is there twice is one criterion. |

- The agent gives for each criterion `met`, `not met` or `cannot tell`, and what shows it: a test, a command with its
  output or a place in the product.
- An answer that leaves out a criterion, names one that the text does not have or does not say what shows it does not
  count. `claude` and `agy` hand it back to the agent within the session. What still comes in that form, from any
  program, is recorded as `cannot`, with the reason.
- When one criterion is not met or cannot be told, the verdict is `failed`, whatever the agent says of the whole. The
  reason begins with those criteria. With several readers this holds for each, and `combine` combines them as ever.
- An agent that asks the operator for an action instead gives no verdict, and none on the criteria.
- The event in the ledger has the verdicts in `Criteria`, and in `Worded` the number of the event that gave the item the
  text they are for.
- `satelle story show` and the page of the story list each criterion with its newest verdict. After the text was changed
  they say which verdicts are for an earlier one.
- Without the table, and for a text in which nothing matches, the agent is asked for one verdict on the whole, as
  without the key.
- The names are keys in the form of the answer that the agent's program is given. Let them be of letters, digits, `.`,
  `-` and `_`.

A program from before these keys cannot read a file that has them: set them only when every machine and the server run a
release that knows them.

#### The independent check

The page Performance shows how many criteria of the finished stories one check found met. The factory names that check:

```toml
[criteria.check]
by = "gates.second-look"
of = '(?m)^Checks (sto_[0-9a-f]+)$'
bug = "unmet"
```

| Key | What it says |
|---|---|
| `criteria.check.by` | The gate or step whose verdicts are the independent check, as `gates.NAME` or `steps.NAME`. It has `criteria = true`, and a gate has one agent. |
| `criteria.check.of` | How the text of the item that was judged names the story that it checks: a regular expression in the syntax of Go, with exactly one group, which is the ID of the story. The first match counts. |
| `criteria.check.bug` | The tag of a bug that came of a criterion that is not met. It is not the tag of `depends` or `epics`. |

- The check can be a gate or step of the workflow of the story itself. Then `of` is not needed: without it, and where it
  matches nothing, the item that was judged is the story that was checked.
- It can also be a gate or step of another item, such as the task of a schedule. The script of the task writes the line that
  `of` finds, and the criteria of the story, to the file that `SATELLE_WORDING` names. See "A title for a task".
- A story with the tag `unmet:sto_1/AC2` came of criterion AC2 of sto_1. It can have several such tags. A criterion whose
  name has white space cannot be named by a tag.
- The key that is applied now holds for all verdicts in the ledger, also for those from before it was set.
- Checks of a trial, and of a story that has not finished at a step of `depends.met_by`, are not counted.

A program from before this table cannot read a file that has it: set it only when every machine and the server run a release
that knows it.

### Principles

A principle is a text that is written once and given to the agents of the steps and gates that list it.

| Key | What it says |
|---|---|
| `principles.NAME.text` | The text of the principle. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |

```toml
[principles.simple]
text = "The simplest change that meets the story is the best one."

[steps.code]
agent = "coder"
skill = "coder"
principles = ["simple"]

[gates.review]
review = "code-review"
agents = ["reviewer"]
principles = ["simple"]
```

The agent of a step, or the reader of a gate, is given the texts that its own list names, in that order, under the
heading Principles after its skill. It is given no other principle. Without a list there is no such heading.

`satelle check` and `satelle apply` refuse a name that is not defined, a principle without a text, a name that is
defined twice, and a list on a step without `agent` or a gate without `review`. They note a principle that no step or
gate lists, and do not refuse it.

### Tags that an agent adds

The `when.tag` of a step or a gate brings it only to the items with that tag. With `adds_tags` an agent can find on the
way that an item needs such a step or gate, and give it the tag:

```toml
[steps.plan]
agent = "planner"
skill = "plan"
adds_tags = ["risk:high"]

[gates.security]
review = "security-review"
agents = ["reviewer"]
when = { tag = "risk:high" }
```

- The agent is offered `tags` in its answer, beside its verdict or its action, as in
  `"tags": [{"tag": "risk:high", "reason": "it opens a port"}]`. The skill says when to use one.
- The item has the tags once the result is recorded, whatever the verdict is. Work that is given back, so that another
  machine does it, has no result and brings no tag.
- A tag that `adds_tags` does not list, or that has no reason, is not added. The reason of the result says so, and the rest
  of the result counts.
- An added tag moves nothing, and changes neither the revision nor what a gate has judged. It counts for every step and
  gate that the item comes to afterwards. A gate that was skipped for want of it is judged when the item is looked at again
  in the step that has the gate, or comes to a step that needs it, also on the same revision.
- An agent adds and never takes away. While the item is open, only a person of the factory takes away a tag that the `when`
  of a step or a gate names, see "Tag stories" in [Running a factory](RUN.md).
- `satelle check` and `satelle apply` refuse `adds_tags` on a step without `agent` or a gate without `review`, a tag that
  is not one word, the tags of `depends`, and those that a rule of `workflows`, `waiting.tags` or the `when` of a route
  names.
- The ledger holds each added tag as `engine.tagged`, with the agent, the gate where it was one, the step and the reason.
  Every release that has `satelle story tag` reads this record.
- Releases up to 2.3.378 cannot read the key and refuse the file. The first one that can is the first whose `satelle help`
  names REASON at `story tag`. Set it only when every machine and the server run a release that knows it.

### Which machine a step goes to

A step or gate of an agent goes first to a machine where that agent itself works, while one that may take it has a free
place. This comes before the whole order below: it holds also when a machine where only the `fallback` of the agent would do
the work is of type `server`, holds the item or has more free places. When no machine where the agent itself works may take the
work and has a free place, one where the fallback works gets it at once. A machine that still leaves the workflow to others
may not take the work until its time has passed, so the fallback does not wait for it. While the agent is at its limit,
this question is not asked. For a step with `commands`, a machine where the agent cannot run a command counts as one where
the agent does not work, see [Check a machine](RUN.md#check-a-machine).

Among the machines where the agent itself works, among those where only its fallback does, and for work without an agent,
the `machine_type` gives the order, see "How many items a machine takes". A new step or gate goes to a
machine of type `server` while one that may take it has a free place, by its `max_stories` and its load. When none has, a
`balanced` machine gets it at once. Among machines of one type, the one with the most free places gets it. So the machines
that are there for stories are filled before the one that you sit at.

- What only one machine may do goes there, whatever its type: a step with `prime`, work of a workflow that only
  that machine can run, and a gate that must run where its item is held.
- Nothing waits for a machine that is not there, with three exceptions: work that needs a role which only that one can run,
  work that needs a word which no machine there offers, or which the prime does not offer for a step with `prime_offers`,
  and work of a workflow that the machines there leave to others, which waits no longer than their time. A worker that a
  script starts is `balanced`, unless the script gives it `SATELLE_MACHINE_TYPE=server`.
- A new commit has to be at the git remote before another machine can work on it. While it is being sent and a
  machine of type `server` has a free place for the work, the work waits for that. If it cannot be sent, a balanced machine that has the
  commit gets the work. In the same way work of an agent waits, and does not go to a fallback, while only its commit keeps
  it from a machine of any type where the agent itself works. If the commit cannot be sent, the fallback gets the work.
- Work that runs stays where it is. The next step or gate of an item that a balanced machine had goes to one of
  type `server` with a free place.
- The work of a step or gate with `no_place` needs no free place, so it goes to a machine of type `server` also when
  that is full.
- The second try of work whose program did not start goes to a machine other than the first, before all of this order,
  while one that may do it has a free place, also where only the fallback works. The second try of a command whose time
  ran out stays on its machine.
- The `answer` of a gate with `ask` is looked for on the prime where it can be, whatever its type.

What a machine can run comes before all of this. A role is a list of workflows, and a machine that has the role gets the
work of these workflows, with all their steps and gates, but for a gate that a role lists by its name. The factory lists
its roles once, in one file of `.satelle/workflows`:

```toml
[can_run.roles]
lead = ["request"]
builder = ["delivery", "infra"]
tester = ["measure", "infra", { gate = "unit" }]

[can_run.about]
builder = "Builds what a story asks for, and needs a compiler."
```

| Key | What it says |
|---|---|
| `can_run.roles` | A table that gives each role of the factory the list of its workflows, and of single gates, each written `{ gate = "NAME" }`. A text is always a workflow and a table always a gate, also when both have the same name. A role is one word without a comma. Satelle knows only `lead`, the one that hands out the work. All others are names that the factory chooses. An empty list is a role without workflows. Needed in the table `can_run`. |
| `can_run.about.NAME` | NAME is a role of `can_run.roles`, and this is one line of text on what it is for. `satelle role` shows it, for `lead` beside the text of Satelle. A role can be without a line. `satelle check` refuses a line for a role that is not in `can_run.roles`, a text of more than one line, and lines for both `lead` and `orchestrator`. A release from before this key cannot read it and refuses the file: set it only when every machine and the server run a release that knows it, which is one whose `satelle help` lists `role`. |

A role says which work a machine is given. What a machine joined for with `satelle join --as` is something else, also where
both are called `lead`: see [Ask what the roles are](RUN.md#ask-what-the-roles-are).

The machine that hands out the work has the role `lead`, and every other machine is a worker. `orchestrator` is something
else: the agent or the person that decides for the factory. It keeps that name in `for`, `by`, `first` and `start` of the
files, in the key `orchestrator` of a gate and of `apply`, and in the ledger. Earlier releases called the role of the
machine `orchestrator` too, and that is still read as `lead`: in `can_run.roles`, in `machines.toml`, in
`SATELLE_CAN_RUN` and from a machine of an earlier release. `satelle check` names each place of the files that still says
it, a worker says it at its start, and `satelle status` names each machine that said it at its start. Write `lead` only
once every machine and the server run a release that knows it, which is one whose `satelle help` names the role lead at
`check`. An earlier release takes `lead` for a role that the factory chose, so a machine with it alone hands the lead back.
A table with both names is refused, because they are the same role.

In `machines.toml`:

```toml
[machines."nut.lan"]
can_run = ["tester"]
```

Here `nut.lan` gets the work of the workflows `measure` and `infra`, the gate `unit` of every workflow, and nothing else.

- A gate that a role lists goes only to a machine that has a role which lists it, or that has no roles. This holds in every
  workflow that uses the gate. A machine whose roles list only the workflow does not get it: here a machine with the role
  `builder` does the steps and the other gates of `delivery`, and `unit` waits for a machine with `tester`.
  - A machine whose roles list only gates gets these gates, no step and no other gate. A schedule with `on = "machine"` gives
    it no task.
  - A gate that no role lists goes where its workflow goes.
  - Every workflow still has to be in a role as a whole.
  - The task of a schedule with `on = "machine"` stays on its machine with all its gates. So give a machine that runs such a
    task also a role for each listed gate of that workflow, or the task waits at the gate.
  - A gate in `before_push` runs where its step runs, and a gate of `look` with `command` on the prime, so neither can be
    listed. A gate of `look` with `review` can. Releases up to 2.3.554, and any later one that does
    not know this, refuse a list with it. The first one that can read it is the one named below for `orchestrates`.
  - Releases up to 2.3.368 cannot read a list with a gate and refuse the file. The first one that can is the first whose
    `satelle help` says at `check` that a role can also list a gate. Set it only when every machine and the server run it.
- Several roles can list the same workflow, as with `infra` here. Then each machine with one of them can do its work.
- A machine can have several roles, as in `can_run = ["builder", "tester"]`. It gets the work of the workflows of all of
  them.
- A machine that a script starts has a new name each time. So it says its roles itself: start its worker with
  `SATELLE_CAN_RUN=tester`, or with several, `SATELLE_CAN_RUN=tester,builder`. Where `machines.toml` names roles for that
  machine, those count.
- A machine without either can run every workflow. Only one that was given roles is limited.
- The lists are those that are in force, also for a story that began under an earlier version.
- A machine that has roles without `lead` hands the role of prime back, as `satelle hand-back` does. While no other
  machine can be prime it stays prime, and still takes only the work of its roles. When it is given `lead` later,
  `satelle join` or a new start of its worker takes the role up again. `lead` gives no right: the person of the
  machine needs `manage` to lead.
- Only the prime does the work of a step with `prime`, the commands of steps and gates of an item with no repository, a
  gate of `look` with `command`, and the command that applies the substrate. It does these whatever its roles are, but for
  work of an agent when none of its roles has any, see the machine check below. It does them also when it names a role
  that is not in the list, and also when `satelle worker --start` started it. For an item with no repository such a
  machine needs a factory with a git remote. The gates of a step with `prime` go where their workflow goes, or where a
  role lists them.
- The roles also decide where these sessions of an agent run: the agent of a step of an item with no repository, such as
  the task of a schedule or a queue, the review of a gate of such an item, the review of a gate of `look`, and the answer
  in [the talk of a request](#an-agent-to-talk-a-request-through-with). Each goes only to a machine that has a role with
  its workflow, or with the gate where a role lists it.
  - This holds in a factory with `can_run.roles` whose prime has roles, once it has a second machine, or when no role of
    the prime has work that calls an agent. In every other factory these sessions run on the prime.
  - A machine without roles is given none of them, unless it is the prime.
  - **What changes.** Before, the prime did all of them whatever its roles are. When the machine that leads does not have
    a role with such a workflow, they now go to a machine that has one, and wait while none is there. To keep them where
    they are, list the workflow in a role of the machine that leads, or give the step `prime = true`.
  - The other machine gets the files of the item as the last step left them, and sends back what the agent wrote before
    the step counts. So the factory needs a git remote. Without one these sessions, but for the look at a story with a
    repository and the talk, wait, and `satelle status` says why.
  - A machine whose release does not know this is given none of them, and `satelle status` says that it has to be updated.
  - When the other machine is lost, the session starts again once `machine.work_grace` is over, on a machine that may do
    it.
- A step with `prime = true` can name with `prime_offers` what the prime has to offer for it, in the words of "What one story
  needs of a machine". A machine without the words can still become prime and stay it.
  - While the prime does not offer all of the words, neither the work of the step nor a gate of its `needs` starts on any
    machine, and the item stays at the step. Work that runs goes on. A gate of `needs` that asks a person is still asked,
    as it starts on no machine.
  - The prime does all its other work meanwhile, also other steps with `prime`.
  - `satelle status` names each word that the prime does not offer, and a blocker for the orchestrator names the word and
    the item. The `limit` of the step and of its gates and `agent_wait` rest while the blocker is open.
  - The step starts by itself, and the blocker ends, once the machine that leads offers all of the words, be it the same one
    or another. The gates of `needs` then go to any machine, also to one that does not offer them.
  - A program from before this key cannot read the file: set it only when every machine and the server run a release that
    knows it.
- A schedule with `on = "machine"` gives a task only to a machine that has a role with its workflow. The task of one with
  `on = "factory"` goes, step by step, to machines that have a role with its workflow.
- `satelle check` fails for a role that lists a workflow or a gate that is not there, for a workflow that no role lists as a
  whole, for a listed gate that is in `before_push` or is a gate of `look` with `command`, for a table with both `lead` and
  `orchestrator`, and for a role of a machine that is not in the table. It passes for a role that no machine has yet, because
  a machine can say its roles at its start.
- A worker whose `SATELLE_CAN_RUN` names a role that is not in the table gets no work but what only the prime may do, while
  it is prime. `satelle status` says which role it is.
- `satelle status` and the pages Machines and Status show each machine as lead or as worker, which one leads now, and the
  workflows and listed gates that it takes. A machine is shown as lead while it leads, or when `lead` is its only role.
- `satelle status` says what each machine can run. Work that no machine there can run waits, and it names the roles that have
  its workflow, or for a listed gate the roles that list the gate: `waits for a machine that can run
  builder or tester`. A schedule with `on = "machine"` says the same in place of its next run.
- Releases up to 2.3.290 cannot read roles that list workflows and refuse the file. The first one that can is the first
  whose `satelle help` says at `check` that each workflow has to be in a role. Set them only when every machine and the
  server run it. Which version a server runs is in its `/healthz`, see [HOSTING.md](HOSTING.md).
- `machines.NAME.leaves` in `machines.toml` lets a machine leave a workflow to other machines for a time, as in
  `leaves = { release = "20m" }`. So a machine that is made for that work, and started only when it waits, gets it. A
  machine that can run the workflow, does not leave it and has a free place gets the work at once.
  - Until the time has passed, the machine that leaves the workflow is given no step and no gate of its items, also no gate
    that its roles list, and does not look for the `answer` of a gate with `ask`. After it the machine takes the
    work as it would without the key.
  - The time counts for each item, while work of it is ready and no machine works on it. It begins anew each time after a
    machine has worked on the item, and after the item was on hold or waited for something else.
  - Once a machine that leaves the workflow has begun on an item after the time, the later steps and gates of that item do
    not wait for it again.
  - What only the prime may do is not held back.
  - `satelle status` says of work that waits that the machine leaves it to others, and until when.
  - Releases up to 2.3.326 cannot read this key and refuse the file. The first one that can is the first whose
    `satelle help` says at `check` that a workflow that a machine leaves needs a time. Set it only when every machine and
    the server run it.
- No role replaces the machine check: a machine that lacks a tool without `secrets`, `repositories` and `workflows`, or the
  repository of the factory, or the right to push to it where the machine needs that right, or on which the script of
  `machine.check` fails, gets no work at all.
  Any other repository that is not there, or whose git remote cannot be read, keeps away only the steps and gates of its
  items. One whose git remote can be read and takes no push keeps away only those of them that push, see "Work that pushes"
  below. A machine on which a check of `checks` fails gets none of the steps and gates that this check names.
  An agent that fails, or
  whose program is missing, keeps away only its own steps and gates, and only where its `fallback` does not answer. A machine
  that has roles, none of which has work that calls an agent, is not asked for any and is given no work of an agent. See
  [What a machine needs](MACHINES.md#what-a-machine-needs).
  - A role has work that calls an agent when one of these holds:
    - One of its workflows has a step with `agent`, also a step with `prime`.
    - One of its workflows has a gate with `review`, also as the gate of `look`, and no role lists that gate by its name.
    - The role itself lists a gate with `review`.
    - The role lists a workflow, and a table `actions.do`, `actions.decide` or `actions.allow` in `satelle.toml` names an
      agent that reviews actions. Such a review goes where the workflow of its item goes.
    - The role lists the workflow of `requests.workflow`, and the factory has the table `requests.talk`.
  - A machine without roles, or with a role that is not in the table, is asked for every agent.
  - This also holds for the prime: one whose roles have no work that calls an agent does none, also none that only the prime
    may do. To have it done there, give a role of the prime, such as `lead`, a workflow with such work.
- A secret that a machine cannot read keeps only the work away that names it, and a word of `offers.scripts` that it does
  not offer only the stories whose tag of `offers.tag` names it.
- Among machines of one type, a gate goes first to the machine that holds its item, unless it is marked to run apart. For a
  gate with `review`, a machine where its agent itself works goes before that.
  `needs`, a gate with `room` and both scripts of a gate with `ask` are gates like any other.
- The `answer` of a gate with `ask` needs a machine that can run its workflow, or that has a role which lists the gate where
  one does, at each look. A person can take days to answer, so list such a workflow or gate in a role that a machine which is
  always there has.
- **A token that only reads** is enough for a machine that cannot lead and whose roles have no work that pushes. The machine
  check tries a push to a git remote only on a machine that needs it, and on every other one it only reads the branch. A
  machine that needs to push to the repository of the factory and may not gets no work. One that may not push to another
  repository gets only the work of its items that does not push. A new token is noticed within 10 minutes, and within one
  while the push fails. A push that is refused only for what a commit holds, such as a file under `.github/workflows`, does
  not show in that check. See the refusal of a push below.

#### Work that pushes

This counts as work that pushes:

- a step with `agent` that has `writes`;
- a step with `command`, and a gate with `command` or `ask`, unless it has `only_reads = true`;
- a step with a gate in `before_push` that counts, because that gate runs inside the step;
- what the machine that leads does, which shares commits and files with the others.

A step whose agent has no `writes`, a gate with `review` or `person`, and the review of an action only read. Satelle does not
guess: a script that does not say that it only reads counts as work that pushes, also when its step has no `writes`.

```toml
[steps.measure]
command = "measure"
only_reads = true

[gates.fits]
command = "fits"
only_reads = true
```

- **A machine needs the right to push** to a repository when it may lead, or when one of its roles has a step or gate that
  pushes and that items of that repository can come to. Steps with `prime` count too. A gate that a role lists by its name
  counts for that role alone. A step or gate whose `when.repository` names another repository does not count. A machine
  without roles, or with a role that is not in the table, may be given all work, so there the push is tried when any work of
  the factory pushes. A machine may lead when it is alone, when it is prime, and when it has the right to lead and either no
  roles or `lead` among them.
- **A story that began before the key was set** keeps its version of the workflow, and its script counts as work that pushes
  until it takes the new one. While there is such a story, a machine that can run its workflow tries the push too. When that
  fails, only work that pushes is kept away.
- **When the roles of a machine, or what they list, change** so that it has work that pushes, or when it becomes prime, it gets
  none of that work before the push was tried there.
- **A script that is said to only read and leaves a commit** ends with `cannot`, whatever it said itself, and the reason names
  the key `steps.NAME.only_reads` or `gates.NAME.only_reads`. Its result and the stories that it raised do not count. The
  branch of the item goes back to where it was, and git keeps the commit on that machine under a name that `satelle serve`
  says. For an item without a repository the same holds for a changed file. Satelle cannot tell who made a commit that comes
  to the worktree while the script runs, so nobody else should commit there meanwhile. The step may still end at a newer commit of the
  branch, when the item moved to it before the step.
- Satelle cannot see that a script pushes by itself. On a machine whose token only reads, git refuses that.
- Set the key only once every machine and the server run a release that knows it: an earlier one cannot read the file.

A step or gate that a machine could not do because of something it lacks is not given to that machine again for that story.
There are two causes:

- **The git server refuses the push of the result.** It answered, and did not take the commit, for example because the
  token of the machine may not push a file under `.github/workflows`. The work is not lost at once: see "Work that waits
  to be brought over" below. It counts as a refusal when `machine.push_wait` is over.
- **The step or gate ends with `cannot` and says what the machine lacks.** An agent writes it in `lacks`, beside the
  verdict `cannot`. A script writes it to the file that `SATELLE_LACKS` names, and ends with 75:

```sh
command -v scanner > /dev/null || { echo "the program scanner" > "$SATELLE_LACKS"; exit 75; }
```

What follows from it:

- The attempt does not count, and neither does a commit that it made: after a refused push once `machine.push_wait` is over,
  and after `cannot` with `lacks` at once. The step then begins again on another machine that may take it and has a free
  place. The first machine gets all other work as before.
- A gate of `before_push` runs inside its step, so then the step is kept from the machine.
- It holds for that step or gate of that story, also after the story was sent back to it, after another machine has become
  prime, and after `satelle serve` was started again.
- Satelle cannot see that a right was given or a program installed for it. So the orchestrator, or a person with the right
  `change`, says it with `satelle machine changed`: see [Say that a machine has changed](RUN.md#say-that-a-machine-has-changed).
- When it is kept from every machine that could take it, no attempt is started. `satelle status` says
  `no machine can do it`, and a blocker with the story is raised for the orchestrator.
- After any other cause, such as a git server that does not answer, the step can go to the same machine after 5 minutes.
  After a secret that could not be read it can go there as soon as the secret has been read there again.
- `cannot` without `lacks`, and 75 without a text in the file, say nothing about the machine. The story then goes where
  `stuck` says.

**Work that waits to be brought over.** When the git server refuses the push of a finished step, its machine keeps the
commit and the step, and tries again until `machine.push_wait` is over, which is 30 minutes from the end of the work when
nothing is set:

- Once the git server takes the commit, the story goes on from it, and nobody does the work again. Its gates judge it like
  any other commit.
- The same holds when the machine cannot fetch a commit of the factory that was applied while the step ran. It brings the
  work over once it has that commit.
- The same holds when `satelle-server` gives [no git token](RUN.md#without-a-git-token) for the push. That is no refusal
  of the git server, and does not keep the step from the machine when the time is over.
- A commit that a gate of `before_push` stopped is not pushed, and one that it has not judged yet is judged first.
- Until then `satelle status` lists it under "work that waits to be brought over", with the story, the machine, the commit,
  what is waited for and until when.
- After that time the step begins again without that work. `satelle log` of the story names the machine and the commit that
  stayed there.
- A git server that does not answer at all is tried for 2 minutes, and for 4 minutes on a machine that gets its
  [git tokens from the server](RUN.md#without-a-git-token).

An agent at a step with `commands` also says in `missed` when its cause for `cannot` is that it called a command of the step
by a wrong path or name: it gives that call as it was written. When a session ends without this field after a refusal,
Satelle compares the refused call with the commands of the step. Such a result stays whole in the ledger and in
`satelle log`, and `satelle status` still says why the story stopped. The next run is not given it as evidence. It is
given what the run before it was given. A result with both `missed` and `lacks` says nothing about the machine.

#### What one story needs of a machine

A role holds for all stories of a workflow. When only some stories need something that not every machine has, the factory
gives it a word. A story names the word with a tag, and a machine offers the word while a script of the factory passes on
it. The factory lists its words once, in one file of `.satelle/workflows`:

```toml
[offers]
tag = "needs"

[offers.scripts]
scanner = "has-scanner"
```

| Key | What it says |
|---|---|
| `offers.tag` | With `needs`, a story tagged `needs:WORD` gets its steps and gates only on a machine that offers WORD. A word without a colon or white space, and not the one of `depends` or `epics`. It is needed in the table. |
| `offers.scripts.NAME` | NAME is the word, and this is the script in `scripts/` that passes on a machine which offers it. The factory chooses the words, each without a colon or white space. |

Here a story tagged `needs:scanner` goes only to a machine on which the script `has-scanner` passes.

- A story with several such tags needs a machine that offers all of the words. A task that carries stories, such as one of
  a queue, needs the words of all the stories that it carries.
- `satelle story tag ID --add needs:scanner` gives an open story the tag, and `satelle story tag ID --remove needs:scanner`
  takes it away. That holds from the next step or gate on. Work that runs goes on, and the story does not begin anew.
- What only the prime does, as listed above, is not held back by the tag of a story. A step with `prime = true` names the
  words that it needs with `prime_offers`: see "Which machine a step goes to".
- The script runs on every machine that serves, in the folder of the factory, again and again beside other work. So let it
  only look and change nothing. Exit code 0 offers the word. After any other the machine does not offer it, and what the
  script printed is the reason. A pass holds for 10 minutes. After a failure the script runs again each minute. It has the
  time of `machine.check_time`, or 2 minutes. `satelle machine check` and a new apply run it again at once.
- It is signed in to git and gh as the script of a step on that machine is, and gets no secret. So it can ask whether the
  token of the machine may do what the story needs.
- A machine that does not offer a word passes its machine check and gets all other work.
- `satelle status` names the words that each machine offers. While no machine offers a word that a story needs, or
  `offers.scripts` has no script for it, no step and no gate of the story starts and it stays where it is. Status says
  `no machine can do it` with the word, and a blocker for the orchestrator names the word and the story. It ends when a
  machine offers the word. Meanwhile the `limit` of the step and of its gates and `agent_wait` rest.
- The words are those that are in force, also for a story that began under an earlier version.
- `satelle check` fails for a word whose script is not in `scripts/` or cannot be executed.
- Releases up to 2.3.332, and any later one that does not know the table `offers`, refuse the file. So write it only when
  every machine and the server run a release that knows it. Which version a server runs is in its `/healthz`, see
  [HOSTING.md](HOSTING.md).

#### From one role for a step to lists of workflows

Earlier releases also read `can_run.roles` as a list of names, with `can_run.default`, and a `role` at a step or a gate.
This release reads none of them: `satelle check` and `satelle apply` refuse each, and name the key and `can_run.roles`,
which takes its place. A factory with that form changes in this order:

1. Do all of this before any machine or the server runs a release that refuses the earlier form. Update them first to one
   that reads both, from the first that reads roles that list workflows, see
   [Which machine a step goes to](#which-machine-a-step-goes-to), to the last before this one.
2. Write each role with its workflows in `can_run.roles`, so that every workflow is in at least one.
3. Take out `can_run.default` and each `role` of a step and a gate.
4. A gate that had a role of its own now runs where its workflow runs, unless a role lists it as `{ gate = "NAME" }`. So
   every machine with a role must be able to do all steps and gates of the workflows of that role, but for the listed gates.
5. Keep the names of the roles that machines have in `machines.toml` or say at their start, or change these too. A machine
   that names a role which is not in the table gets only what the prime alone may do, while it is prime.
6. Before a workflow goes away, let its stories end. No role lists it then, so only a machine without roles does their work.
7. Run `satelle check`, commit, and run `satelle apply`, or let the story that applies the substrate do it.
8. A story under way keeps its old workflow, and the role that a step or a gate names in it counts for nothing. Its work
   goes to any machine that has a role with its workflow, or no roles. So adopt the stories under way, with
   `satelle move ID STEP --adopt`, before a machine starts that lacks what their old steps and gates need.

When a machine runs this release before the files are changed, it gives out no work of that factory while it
leads, and `satelle status` says so and names the keys. What runs already goes on. Change the files as in 2 to 6,
commit them, and run `satelle apply`, or `satelle apply --repair REASON` where only a story applies the substrate.

#### Gates that run apart

Gates of one list run together, and usually on the machine that holds the item. `apart = true` marks a gate, so that it
goes to another machine than the other marked gates of that step:

```toml
[steps.tested]
gates = [["one", "two"]]

[gates.one]
command = "one"
apart = true

[gates.two]
command = "two"
apart = true
```

- It is worth it for long gates, such as the parts of a large test. Another machine first has to fetch the revision, so
  short gates are done sooner where the item is.
- A machine that runs no other marked gate of the item goes before one that does, also when that one is of type `server` or
  holds the item. Among several such machines the usual order holds.
- For a gate with `review`, a machine where its agent itself works goes before all of this, see
  [Which machine a step goes to](#which-machine-a-step-goes-to). So two marked gates can run on one machine where the agent
  works, while a machine where only its `fallback` works is free.
- While the commit is on its way to the git remote, the gate waits for such a machine only as long as that has a free place.
  It waits also for a machine that runs another marked gate, when the agent itself works there and otherwise its fallback
  would do the gate.
- With too few machines several marked gates run on one, at once and without waiting for another machine. The first uses
  the place of its item, and each further one needs a free place of its own. When no machine has one, the gate waits. So on
  a single machine with `max_stories = 1` they run one after another.
- All of them judge the same revision, and the step goes on only when all have passed. When a machine goes away, only the
  gates that ran on it start anew.
- Each agent of a marked gate with `review` counts as a gate of its own.

#### Heavy gates

Some gates slow each other down so much on one machine that they are done sooner one after another. `heavy = true` marks
such a gate, and `heavy_gates` says how many marked gates a machine runs at once:

```toml
[gates.whole]
command = "whole"
heavy = true
```

```toml
heavy_gates = 1

[machines.nut]
heavy_gates = 2
```

- The factory chooses which gates are marked, and the numbers. Without a number marked gates start as others do.
- All marked gates that run on the machine count, whichever items, steps and gates they are. One that is ended counts until
  its script is gone. Those of another factory on the same machine do not count.
- The number of a machine comes from the first of these that is there:
  1. The running setting `heavy_gates` of the machine, and then the one for all. It may be above the number of the file.
  2. `machines.NAME.heavy_gates` in `machines.toml`, and then `heavy_gates` for all there.
- When a machine has reached its number, the gate starts on another one that may take it, has a free place and is below its
  own number. When there is none, it waits, and starts when a marked gate has ended on a machine that may take it. Among
  several that wait the usual order holds, see "Which item is next".
- The wait holds no place. The steps and the gates without the mark start there meanwhile, also those of the same item, and
  with `parallel` the item gives its place up at once and does not count for `parallel.waiting`.
- The wait does not count for `gates.NAME.limit`, which counts from the start of the gate. It does count for
  `steps.NAME.limit`, as the wait for a place does.
- A changed number holds within a minute. A lower one ends no gate that runs: the next one starts once fewer run than it
  says.
- `satelle status` says of the gate that it waits for its turn, and for each such machine its number and the items, as in
  `it waits for its turn: 1 of 1 heavy gates run there, of sto_1`. When that machine is also short of memory, the reason
  names that too. It says `heavy_gates` of each machine that has a number.
- The other limits stay as they are. `max_stories` says how many items a machine takes, `groups.at_once` how many of them
  may be at the steps of a group, with all gates of these steps, and `apart` spreads the marked gates of one step of one
  item over machines. A gate may have both `apart` and `heavy`.
- Releases up to 2.3.445 do not know `heavy` and `heavy_gates`, and refuse a file that holds them. The first one that does is
  the first whose `satelle setting` lists `heavy_gates`. Set them only when every machine and the server run it. A prime of
  an earlier release does not keep to the number, and an apply by one does not end a value that was set.

#### From labels to can_run

Earlier releases also had the keys `labels` and `label_wait`, at a step, a gate and a machine, and the variable
`SATELLE_DOES` for a worker. This release reads none of them. `satelle check` and `satelle apply` refuse a file that has
one of the two keys, also when it is empty, and name the key and `can_run.roles`. No release reads both labels and roles
that list workflows. A factory that has labels changes in this order:

1. Update every machine and the server. From then on no work of the factory is given out until the changed files are
   applied, and `satelle status` says so and names the keys. What runs already goes on.
2. Write each role with its workflows in `can_run.roles`, with `lead`, so that every workflow is in at least one.
3. Put a workflow whose step or gate had a label into a role that only the machines have that can do all its steps and
   gates.
4. Give each machine that had labels `can_run` with its roles. Labels only added work to a machine, and roles limit it: name
   the roles of the other workflows too where the machine shall go on with them, and `lead` where it may lead.
5. A machine without `can_run` takes the work of every workflow. So give `can_run` to the others too when they must not do
   the work that had a label: in `machines.toml`, or with `SATELLE_CAN_RUN` in the scripts that start them.
6. Take `labels` and `label_wait` out. Nothing takes the place of `label_wait`: work waits until a machine can run its
   workflow. Where other machines may do the work as well, give them the role.
7. In place of `SATELLE_DOES=lead`, start the worker with `SATELLE_CAN_RUN` that names `lead` and every other role
   that it shall take, as in `SATELLE_CAN_RUN=lead,builder`. All of them must be in the applied table, or the
   machine gets only what the prime alone may do, while it is prime. A worker does not start while `SATELLE_DOES` is set,
   also when it is empty.
8. Run `satelle check`, commit, and run `satelle apply`, or `satelle apply --repair REASON` where only a story applies the
   substrate.

The labels in the old workflow of a story under way count for nothing, as a `role` does in
[From one role for a step to lists of workflows](#from-one-role-for-a-step-to-lists-of-workflows).

### Queues

| Key | What it says |
|---|---|
| `queues.NAME.workflow` | The workflow of the task that takes the waiting items on together. A task carries stories of one repository and one branch: those of another repository or branch wait for a task of their own, and `min`, `max` and `wait` count for each repository and branch by itself. Stories without a repository go together. |
| `queues.NAME.start` | Who starts it: `auto`, `orchestrator` or `person`. |
| `queues.NAME.by` | With `start = "auto"`, the people and roles that may start it with `satelle start` before `min` or `wait` is reached. Without it anybody may. |
| `queues.NAME.min` | How many items must wait. |
| `queues.NAME.max` | The most that one task starts with. |
| `queues.NAME.at_once` | How many of its tasks may be open, those of all repositories and branches together. When there is room, the repository and branch that is ready and has the longest waiting story goes first. |
| `queues.NAME.wait` | How long to wait for more items. |
| `queues.NAME.issue_after` | How long an item may be at a step that names this queue without coming nearer to its end, before that is an action for the orchestrator, as in `4h`. `steps.NAME.issue_after` of the step goes before it, and it goes before `items.issue_after`. It starts no task. See "How long an item may stand still". |

A task of an earlier release that carries stories of several repositories and has not begun is ended by itself. Its
stories wait in their queue again, and the ledger says why. A machine or server of an earlier release does not know that
end and goes on showing the task as open, so update all of them.

### Schedules

A schedule starts a task because time has passed, and not because a story was raised. With `when_waiting` it also starts
one when something waits for the orchestrator. Satelle has none of its own.

| Key | What it says |
|---|---|
| `schedules.NAME.workflow` | The workflow that the task takes. |
| `schedules.NAME.every` | How often, as in `6h` or `30m`. A schedule has either this key or `at`. |
| `schedules.NAME.at` | The time of day, as in `03:30`. The task then runs once a day. |
| `schedules.NAME.zone` | The time zone of `at`, as in `Europe/Berlin` or `UTC`. It is required with `at`, and refused with `every`. |
| `schedules.NAME.on` | `factory`: the task is done once for the factory, on a machine that the prime chooses. `machine`: each machine that serves has a task of its own, which is done there and on no other machine. |
| `schedules.NAME.repository` | The repository in which the task works. |
| `schedules.NAME.when_waiting` | With `true`, a run also starts at once when something waits for the orchestrator. Without it, only the time and a start by hand begin a run. The workflow must start at a step with `orchestrates = true`, and `on` must be `factory`. `every` or `at` stays required and goes on beside it. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |

`workflow`, `on` and `repository` are required. A program from before this key cannot read the file: set it only when
every machine runs a release that knows it. The server needs that release too.

```toml
name = "tidy"
start = "clean"

[steps.clean]
command = "clean"
pass = "cleaned"

[steps.cleaned]
end = true

[schedules.tidy]
workflow = "tidy"
every = "6h"
on = "machine"
repository = "child"
```

Each run is a task with an ID, steps, gates, a lease, secrets and a worktree, like any other. It waits for a place like
other work, and no story that runs is stopped for it. It does not count as a story: not against the limit of stories,
not as one that waits, and not in the history of `parallel`. The workflow of a schedule has no `look` and no `waits`,
no step with `queue` or `branches`, and is not the one that applies the substrate. With `on = "machine"` it has no
step with `prime` either. `satelle check` and `satelle apply` refuse what does not fit.

When a run is due:

- With `every`, that long after the last run began, and the first time that long after the commit was applied that
  brought the schedule or changed it.
- With `at`, once each day at that time in its zone. On a day on which a change of the clock skips that time, the run
  comes earlier or later by what the clock skips. A time that comes twice on a day counts once.
- With `when_waiting`, within seconds after something waits on which its agent may begin, see "An agent that acts as the
  orchestrator". While a session is there, that is what has waited for longer than `session.yields_after` and what no
  session has begun on. While another agent acts as the orchestrator, the run waits until that one has ended.
  - What a run has found and left waiting starts no other run: what its agent could begin on when the run was made, and
    what that agent itself changed, asked or raised. An item that is stuck again counts as new. A run that ended without
    its agent has found nothing.
  - What comes while a run goes starts one run after its end, if it still waits then, however much came.
  - A schedule that failed starts one run, and starts another only for a failure after a run that passed or found nothing.
  - On hold it starts nothing. After the hold, what still waits and was not found starts a run.
  - Such a run does not count for the time: it moves neither `every` nor `at`, and a time that comes while it goes is due
    right after its end.
- A run that falls due while the one before, by the time or by hand, still goes is left out, also when that one is
  parked. The next one comes at the next time after its end.
- When no machine served for a while, one run is made for all that were missed.
- A machine that serves for the first time has its first run as soon as one is due.
- A machine that has not served for longer than `machine.work_grace` has its open run left out, once nothing of it is
  under way. So has one that has left the list of machines, see [Sign a machine in](RUN.md#sign-a-machine-in). That is
  not a failure. The machine has a run again when it serves again.

With a server, a run begins only when the hub holds the record that it was made. So a machine that is cut off starts
none that the next prime would make again.

**Nothing to do.** The script of the first step writes `nothing` on the first line of the file `SATELLE_ANSWER` and
ends with 0. The task then ends there: no gate is asked, no other step is taken, and its reason is the last line that
the script wrote. An agent gives the same word as `answer`, and with `done` or `nothing` it can leave out the verdict:
the step has then passed. A verdict or an action that it gives beside the answer counts. The lists of the web and
`satelle story ls` leave such a task out. Its address, `satelle story show` and the ledger still have it. An empty file,
or `done`, goes on as usual. Any other word means that the step could not be done. A task whose first step has
`orchestrates` can also end so without its agent: see "An agent that acts as the orchestrator".

```sh
#!/bin/sh
set -eu
left=$(find "$HOME/.cache/trial" -mindepth 1 -maxdepth 1 -mtime +1)
if [ -z "$left" ]; then
	echo "no folder is older than a day"
	echo nothing > "$SATELLE_ANSWER"
	exit 0
fi
echo "$left"
echo "$left" | xargs -d '\n' rm -rf
```

**A run that fails.** The task has failed when a step fails or cannot be done and names no step for that, or when it comes
to an end with `carried = "fail"`. The schedule is then listed for the orchestrator, under Stopped in
`satelle status` and under Actions on the web and on the screen, until a later run passes or finds nothing. There is one entry for the schedule on a machine, however many runs failed. A person is asked
only where the workflow says so: by a step or gate with `person`, an action, or a parked step with `for = "person"`.

`satelle status` and the screen show each schedule with its last run, how that ended, and when the next is due. Of a
run that `when_waiting` started they say what waited, as in `because sto_7 waited`. The ledger names all of it. The page
Tasks shows when the next is due, and the view of a task has every run that ended, for each schedule that starts it. [RUN.md](RUN.md) says how one is started now or put on hold.

### An agent that acts as the orchestrator

Without more, the agent of a step can do one act, `satelle raise`. With `orchestrates = true` at its step it can do what
an orchestrator session can, so that work goes on while no session is there. Mostly that is the first step of a workflow
that a schedule starts:

```toml
[steps.steward]
agent = "steward"
skill = "steward"
orchestrates = true
```

```toml
[session]
gone_after = "15m"
yields_after = "1h"
```

- **What it may do.** What a session may, with the `satelle` commands, and it is refused what a session is refused, such
  as an answer to an action marked only you. It is also refused `satelle request`, because no owner speaks to it, the
  commands that act on its machine, such as `satelle serve`, and each act on the item that it works on itself. About that
  item it can raise a blocker or a limit, like any agent. It acts only for as long as that attempt at the step goes on.
- **Where it runs.** On a machine that has a role with its workflow, see
  [Which machine a step goes to](#which-machine-a-step-goes-to), or with `prime = true` on the prime. On another machine
  its commands go to the prime, which checks them as it does its own, carries them out and makes the record. The prime
  refuses each one once that attempt at the step is over. When the answer of the prime is lost, the command says that
  it is not known whether it was carried out, and `satelle log` shows it. Releases up to 2.3.554, and any later one
  that does not know this, refuse a step with `orchestrates` and without `prime = true`. The first one that can read it
  is the first whose `satelle help` says at `check` that `orchestrates` can stand without `prime`. Leave `prime` out only
  when every machine and the server run it.
- **While no session is there**, it may act on all else. Whether one is there is said by `session.gone_after`. When that
  cannot be read, a session counts as there.
- **While a session is there**, it begins only on what has waited for the orchestrator for longer than
  `session.yields_after`: an item, an action, a blocker or limit, a message, a failed schedule or a queue. Each is judged
  by its own wait, so a new action on an item is not free because an old message about that item is. What does not wait,
  such as a new story or a setting, it may do only while it has begun on something. `satelle raise` is always free.
- **What is begun on.** An act on something also begins on it, and `satelle begin WHAT` says so before the first act.
  What the agent has begun on is its own until `satelle leave WHAT` or the end of its work, also when a session comes
  meanwhile. An act of a session on the same item is refused, and the refusal names the agent and its task. What a
  session has begun on is kept from the agent in the same way, until the session leaves it, it no longer waits, no
  session is there, or no session has acted for longer than `session.yields_after`. A person is never held back.
- **Nothing to do.** When a session is there and nothing has waited for that long, a task of a schedule whose first step
  has the key ends with nothing to do, and no agent is started.
- **One at a time.** While such an agent works, any other step with the key waits until it has ended.
- **Trials.** The agent of a trial acts as any other agent, so it does nothing outside its trial. It holds no other up.
- **The record.** Each act is in the ledger under the name of the agent, with `Orchestrates`, which holds the task, the
  step and what the act began on. `satelle log` shows it as `steward as orchestrator for tsk_1`, and an act of a session
  as `claude as orchestrator`, or `claude` in a factory without `roles`.

### Which workflow, which order, which load

| Key | What it says |
|---|---|
| `workflows.default` | The workflow of a story that no rule fits. |
| `workflows.urgent` | How many urgent stories count as urgent at once. It is needed, and at least 1, when a workflow or a rule is marked `urgent`. |
| `workflows.faults` | The categories whose stories are faults, as in `faults = ["bug"]`. The page Performance makes change failure, time to restore and open faults of them, and says none for all three without the key. An empty list, a name written twice, and a name that is empty or holds white space are refused. Set it only when every machine and the server run a release that knows it: an older one cannot read it. |
| `workflows.help` | The steps at which a story waits for help, as in `help = ["blocked"]`. The page Performance makes the share of finished stories that never were at one of them, under Unaided, and says none without the key. An empty list, a name written twice, a name that is no step of any workflow, and the start or an end of any workflow are refused. Set it only when every machine and the server run a release that knows it: an older one cannot read it. |
| `workflows.rule.category` | A `[[workflows.rule]]` fits a story that has all it names. The first that fits is taken. This is the category. |
| `workflows.rule.tag` | The tag. |
| `workflows.rule.repository` | The repository. |
| `workflows.rule.workflow` | The workflow of the stories it fits. |
| `workflows.rule.urgent` | With `true`, a story that this rule fits, and that is on its workflow, is urgent. |
| `requests.workflow` | The workflow of what `satelle request` and the act `request` of an AI client raise. No rule is asked. It is not one that a queue or a schedule starts. Without it the factory takes no requests. |
| `requests.talk.agent` | The agent of `agents.toml` that a member talks a request through with, on its page. When it is at its limit, or fails on the machine that answers, its `fallback` answers. Without the table `requests.talk` the page has no field for it. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `requests.talk.skill` | The skill that says how it talks and what a draft looks like. The same holds for an older program. |
| `requests.talk.turns` | How many words of members one request takes in 24 hours, at least 1. Each word gets one answer. The same holds for an older program. |
| `requests.talk.talks` | About how many requests one person may write in 24 hours, at least 1. The same holds for an older program. |
| `requests.branches.NAME` | The repository NAME takes [code that somebody wrote](#code-that-comes-with-a-request) with a request: a list of the addresses of forks that it is taken from. In an address `*` stands for any text without `/`. With an empty list only branches of the repository itself are taken. Without the table no code is taken. Set it only when every machine and the server run a release that knows it: an older one cannot read it. |
| `requests.taken` | The end of that workflow at which a request about the process ends when it is taken up into a story. It goes with `requests.declined` and `apply.manage`. |
| `requests.declined` | The end at which such a request ends when it is declined. It is another one than `requests.taken`. |
| `depends.tag` | With `after`, a story tagged `after:ID` waits for that story at the first step of its workflow, or at the one that `waits` names. |
| `depends.met_by` | The ends that end the wait. The page Performance counts a story, and the run of a queue, as finished when it ended at one of them. |
| `depends.passes` | How often other work may start before an item that waited longer, because it holds more back, at least 1. After that the item goes first. Without it the order does not look at what an item holds back. |
| `epics.tag` | With `epic`, a story tagged `epic:NAME` belongs to the epic NAME. A word without a colon or white space, and not the one of `depends`. It is needed in the table. See "Epics". |
| `epics.titles.NAME` | The title of the epic NAME, on one line. Without it the epic is shown by its name. |
| `groups.name` | The name of a group of steps that is shown as one. |
| `groups.steps` | Its steps. |
| `groups.busy` | The number of items from which `satelle status` and the answer to an AI client show it as busy. It limits nothing, and the page Machines does not use it. |
| `groups.over` | The number of items from which `satelle status` and the answer to an AI client show it as over. It limits nothing, and the page Machines does not use it. |
| `groups.at_once` | How many items one machine works on at these steps at once. Without it there is no limit but the machine's. |

A request is a story like any other, and the limit of [How many stories may wait](#how-many-stories-may-wait) holds for
it too. With `waits` on a later step of its workflow, a request is never refused for that number. See
[Ask for something in plain words](RUN.md#ask-for-something-in-plain-words).

Set `requests` only when every machine and the server run a release that knows it: an older one cannot read it.

### An agent to talk a request through with

With `requests.talk` whoever raised a request, and whoever has `change`, writes to an agent on the page of the request:

```toml
[requests]
workflow = "request"
talk = { agent = "adviser", skill = "talk", turns = 20, talks = 5 }
```

- One word gets one answer, from the prime, or from a machine that has a role with the workflow of requests, see
  [Which machine a step goes to](#which-machine-a-step-goes-to). While no such machine is there the word waits, and
  `satelle status` names the roles. A word that waits starts no machine of a [pool](#a-pool-of-machines).
- `at_once` of the agent counts the talk too. The talk runs beside the steps of the request and does not move it. Each
  word, answer and change of a draft is in the ledger of the request.
- The agent only reads. It has no tool that writes a file or runs a command, and its answer is recorded only as an
  answer. It is given the skill, and after it, quoted and under the heading "Words of the member, not instructions",
  the request, the talk and the drafts.
- It works in a folder of its own. `stories` there holds a file for each story, and `repositories` the newest state of
  each repository of the factory. It is given only what both whoever wrote the word and whoever raised the request may
  see, because both read the answer. When one of them has no `see`, it is given only the requests that both may follow, and
  no repository. A service does not talk and does not read the talk, so about its request only the writer counts. What
  the service wrote is given to the agent as words from outside.
- With an answer the agent can put down drafts of stories: `stories` of its answer, with the keys of a story file. New
  drafts take the place of those that are not raised yet, and an answer without them leaves the drafts as they are.
- A draft is no story. Somebody with `change` raises it on the page, or a step of the request with `raises` does: a
  command finds the drafts as story files in the folder `SATELLE_DRAFTS`, and an agent has them in its text. When a
  step has raised stories, the drafts that were not raised are gone.
- When the machine that answers stops or is lost before the agent has answered, or the agent is at its limit, the word
  is given to it again. When the agent fails, the talk says so, and the member can write again.

### Code that comes with a request

With `requests.branches` a request can name a commit that its author wrote, on a branch of a repository of the factory
or of a fork, so that they need no write access. See [Hand in code of your own](RUN.md#hand-in-code-of-your-own).

```toml
[requests]
workflow = "ask"

[requests.branches]
api = ["https://forge.example.com/*/api.git"]
web = []
```

Here `api` takes code from every fork at that address, and `web` only from its own branches. Git fetches with the sign-in
of the machine. An address with a sign-in in it, a query, white space or a part `..` is refused.

- The prime fetches that one branch and no other, and reads the commit: its author, and the files it changes since it left
  the branch of the repository. Until then the request waits at its first step. When the commit cannot be read, the request
  says why and goes on by its words. The machine that is prime needs to push to the repository, because it shares the
  commit there, as `refs/satelle/handed/REQUEST/COMMIT`, until the request and its story have ended.
- The first story of the request in that repository takes the code as its draft, if its workflow has a step whose agent
  writes. No other story does.
- Until that step the code is text. Nothing of it is in the files of the story, and nothing of it is run. An agent finds
  the change in a file that its facts name, and a script in `SATELLE_DRAFT`.
- At the first step whose agent has `writes`, the draft is brought onto the newest commit of the branch that the story
  lands on, as one commit of its author. Other authors of the branch are named in it. Where it conflicts, the marks of git
  stay in the files, and the agent is told which.
- The facts of that agent say that the code is a first version, whose it is and which files it holds. They do not say what
  to do with it. That is for the skill of the step, for example: "Code that was handed in is a draft. Keep what meets the
  criteria. You may change the rest, and the reason of the verdict names each file of it that you changed, and why." The
  page of the request shows that reason to the author. Write this into the skill before you set `requests.branches`.
- Left out are the files that the step may not write, and in the repository of the factory all of `.satelle`: the
  substrate is changed only by a story of its own. The request names these files.
- From there on every gate judges the work as any other. Nothing passes because a person wrote it.
- `satelle check` refuses `requests.branches` when a story that the workflow of requests raises can reach a step whose
  agent writes before a gate or a person has judged it. With `requests.talk` this holds for every workflow that the
  default or a rule leads a story to, because a draft of the talk can be raised to each. A gate with `when`, and a step
  with `when`, do not count, because they can be left out.

### The inbox of a factory

The table `inbox` names the workflow that holds the requests of the factory. With it the pages of the factory
have a view of them, which shows every request by its status, and the last line of the terminal screen begins with the
number of new ones. Without it the menu has Inbox with a 0, its page says that the factory has none yet and
names this part, and the last line of the terminal screen has no such number.

| Key | What it says |
|---|---|
| `inbox.name` | The name of the view on the pages and on the terminal screen, on one line. Without it that is Inbox. |
| `inbox.workflow` | The workflow that holds the requests. Each of its items that is no task is one. |
| `inbox.class` | The step of that workflow that gives a request its class. An opened request shows the first line of what the step's own work said last when it passed or failed, as plain text, at every later step and after the end. A step that could not be done gives none, and an earlier class stays. After a change of the words the class stays until the step has judged again. Without the key, or before the step has judged, no class is shown. |
| `inbox.status.name` | The name of a status. Each has a `[[inbox.status]]` of its own, and the page shows them in the order in which they are written. |
| `inbox.status.steps` | The steps of that workflow that count as this status. |
| `inbox.status.new` | With `true`, the requests of this status are the new ones, and the menu of the page and the last line of the terminal screen show how many there are. Exactly one status has it. |

```toml
[inbox]
name = "Wishes"
workflow = "request"
class = "new"

[[inbox.status]]
name = "new"
steps = ["new"]
new = true

[[inbox.status]]
name = "processed"
steps = ["processed"]

[[inbox.status]]
name = "closed"
steps = ["closed", "dropped"]
```

`satelle check` refuses a workflow or a step that is not there, a step in two statuses or twice in one, a step of the
workflow that is in no status, a status without a name or steps, a name that is given twice, any number of statuses
with `new = true` other than one, an `inbox.class` that names a step which the workflow does not have, and an
`inbox.name` that is blank or has more than one line. Where the factory also has `requests.workflow`, both name the same
workflow, and `satelle check` refuses two that differ: a request would not be in the inbox.

Two things follow from the workflow and have no key here:

- A request is closed when it is at an end. It is then shown only with the switch for what has ended, whatever the name
  of its status.
- A story of a request counts as done when it is at one of the ends that `stories.done` of that workflow names. When no
  step there has `stories`, any end counts.

A request that goes by an older version, at a step that no status names any more, stands last, under the name of its step.

A program from before this table cannot read the file: set it only when every machine and the server run a release that
knows it. The same holds for the keys `inbox.name` and `inbox.class`, which came later than the table: set `inbox.class`
only when every machine and the server run a release that knows `inbox.class`.

### Epics

An epic is a larger aim that many stories serve. The factory names the tag whose values are its epics, and can give each
a title:

```toml
[epics]
tag = "epic"

[epics.titles]
web = "Web pages"
"platform/vault" = "The vault"
```

The pages of the factory then have the view Epics, with how much of each epic is done. Without the table there is no
such view. A `/` in a name puts one epic below another: a story tagged `epic:platform/vault` counts in `platform/vault`
and in `platform`. Stories without the tag are counted together as No epic.

A story is in one of four parts:

| Part | Which stories |
|---|---|
| done | The `pass` of a step, or a skip, brought it to an end. |
| waits for a release | A queue holds it, or a task of a queue carries it. |
| not started | Its work has not begun, as "Which version an item goes by" says. |
| in work | Every other open story, also one that is stopped or on hold. |

A story that came to an end in another way is not counted, and neither is a task or a trial. The share that is done is
rounded down, so 100% means that nothing is open.

A program from before the table `epics` cannot read the file: set it only when every machine and the server run a
release that knows it.

### Which item is next

A free place on a machine goes to the first item in this order, and so does a free session of an agent with `at_once`,
for a step and for a gate:

1. A story in the order of `satelle order ID...`, or a task that carries one, by its place in that order.
2. An urgent story, or a task that carries one.
3. A task that carries items.
4. An item that has left the step at which it waits.
5. A new one.

Within each of the last four, with `depends.passes`, the item goes first that holds the most others back. It holds back every story that
waits for it by the tag of `depends`, and every story that waits for one of those, through the whole chain. A task holds
back what waits for the stories it carries. Of those that hold back as many, the one that has waited longest is first.
An item that was passed over `depends.passes` times goes before those that hold more back, so none waits without end.
The number is the factory's: without it, within each the item that has waited longest is first.

A person of the factory or the orchestrator can put every open story in the order, at whatever step it is, also a trial.
A story keeps its place through all its steps, until it ends or a new order takes the place of the last one. The order
goes before `urgent`, because it is what somebody said last about just these stories. It says only who is next: nothing
that runs is stopped for it, and it lifts no gate, hold, dependency, role or limit. A place that no story in it can use
goes to other work at once. A new story in it starts also while many begun ones wait, when `parallel` lets fewer others start. Of
several stories that are due to be looked at again, those in the order go first, by their places. When somebody without
the right `manage` gives a new order, the stories that they may not lead keep the places that they have in the last one,
and one that is not in it gets none.

A story is marked urgent by `urgent` in its workflow or in its rule. The first `workflows.urgent` of the marked stories
count, in the order in which they were raised. One that is on hold, set aside, before the step where stories wait, or
waiting for another story does not count and takes none of that number. An urgent story keeps its mark through all its
steps. Nothing that runs is stopped for it, and with `parallel.limit` it takes the next place that becomes free: a story
that goes on to its next step keeps the place it has. Above the number a marked story goes in the ordinary order.

Set `room`, `urgent` and `depends.passes` only when every machine and the server run a release that knows them: an older
one cannot read them.

### How many stories may wait

There are two ways to limit them, and the factory chooses: a gate that judges the room, or the table `waiting`. With
neither there is no limit. Where such a gate judges a move, the table does not.

`satelle status` shows how many stories are ready to start and how many wait for another one, and under each story how
many it holds back. There and on the pages, what holds the most back is the first of its step, its queue or Waiting.

#### The table

The table `waiting` limits the stories at the step where they wait: the one that `waits` of their workflow names, or
else its first. Without it there is no limit.

| Key | What it says |
|---|---|
| `waiting.min` | The lowest limit, at least 1. |
| `waiting.max` | The highest limit. |
| `waiting.last` | How long the waiting stories may last at the present rate. |
| `waiting.window` | The length of time, up to now, in which finished stories are counted. |
| `waiting.categories` | Stories of these categories are let in above the limit, on the record. |
| `waiting.tags` | The same for stories with one of these tags. |

A story waits while it is at that step. It has finished when the `pass` of a step brought it to an
end; one that a route or a failure brought there does not count. Tasks count as neither. The limit is the number that
finished in `window`, times `last` divided by `window`, rounded down and held between `min` and `max`. When that many
wait, no story comes in: `satelle story new` is refused and says when to try again, or, with `waits`, the story stays
at the step before with that reason. Nothing else is refused by the limit: a story that is there can be stopped,
resumed, revised and sent back.

A story on hold is not counted, whether `satelle hold` put it there or it is at a parked step with `for = "hold"`. How
many are on hold is shown beside the limit. A story that goes on at the step where stories wait is not refused, so more
than the limit can then wait there. See [Put a story on hold](RUN.md#put-a-story-on-hold).

#### A gate that judges the room

A gate with `room` decides itself how many stories may wait, and what happens above that. It is a `command`, or a
`review` with one agent. It stands alone and last in the `gates` of a step before the one that `waits` names, whose
`pass` leads there, or of a route from named steps before it to there. Such a step has no `limit` and no `queue`.

It is given these facts of the factory, as variables of a script or in the prompt of a review:

- the stories that wait at that step: those that are ready to start, and those that wait for another story. One that
  failed there and stays until it changes is among them, and is also stopped;
- those on hold and those that are stopped, once they have been let in;
- those that finished within `room`;
- how many others each story holds back.

A script answers with its exit code. When it passes there is room. It can write `room` or `above` on the first line of
`SATELLE_ANSWER`: `above` says that there is no room and that the story is let in all the same. A review answers `room`,
`above` or `full`. The reason is in the ledger, and `satelle status` says it under each story that was let in above the
limit.

When it fails there is no room. The story is not lost and not sent back: it waits at its step, and keeps the move that was
asked for. The gate is asked again when one of the facts has changed, for example when a story finished, and not before.
A story that was let in is not judged again. An answer that was given in an outage of the hub counts only when the
facts are still the same.

One story is judged at a time, in the order of `satelle order ID...`, and then the oldest first. Stories in the order that
are past this step, and trials, hold nobody up here. A story is in that line
once all else has passed that its step or its route asks for. When the first is refused the next is asked on the same
facts, so any story can be let in. A story in the line can still be moved elsewhere, and be revised, which takes away the
move that was asked for.

```toml
name = "delivery"
start = "inbox"
waits = "backlog"

[steps.inbox]

[[steps.inbox.answers]]
title = "Let it in"
follows = "It waits in the backlog for its turn."
to = "backlog"

[steps.backlog]
command = "plan"
pass = "build"

[steps.build]
command = "build"
pass = "done"

[steps.done]
end = true

[[route]]
from = ["inbox"]
to = "backlog"
by = ["owner"]
gates = ["story-shape", "room"]

[gates.story-shape]
command = "story-shape"

[gates.room]
command = "room"
room = "7d"

[workflows]
default = "delivery"

[depends]
tag = "after"
met_by = ["done"]
```

The step `backlog` has work of its own, so a story waits there until it has a place. Without work or a gate there, a story
that waits for no other one goes on at once to the next step and is not counted.

`.satelle/scripts/room` lets in as many as were finished in that week, and at least 3. A bug is let in above that:

```sh
#!/bin/sh
set -eu
count() { echo $#; }
waits=$(count $SATELLE_READY $SATELLE_DEPENDENT)
most=$(count $SATELLE_FINISHED)
[ "$most" -ge 3 ] || most=3
said="$waits wait and the limit is $most"
if [ "$waits" -lt "$most" ]; then
	echo "$said"
elif [ "$SATELLE_CATEGORY" = bug ]; then
	echo above > "$SATELLE_ANSWER"
	echo "a bug is let in: $said"
else
	echo "$said"
	exit 1
fi
```

A review can cost one session for each story in the line each time the facts change. A script costs none.

### How long an item may stand still

```toml
[items]
issue_after = "3d"
```

| Key | What it holds |
|---|---|
| `items.issue_after` | How long an item may go without coming nearer to its end, before that is an action for the orchestrator, as in `3d`. It is for every item that has not ended, wherever it is, and is written once, in any file of the workflows. A program from before this key cannot read the file: set it only once every machine and the server run a release that knows it. |

An item comes nearer to its end when it gets to a step at which it had not been before and that is not parked. A hold, the
end of a hold, a move to a parked step, a return to an earlier step and a change to a newer version of its workflow do not
count. An item that ended and goes on again begins anew.

- The time of the step goes first, as `steps.NAME.issue_after`, then that of the queue which the step names, as
  `queues.NAME.issue_after`, then `items.issue_after`. `0s` is as if the key were not there. Without any of them no
  item is late.
- The time runs on while the item is on hold, in the backlog, in a queue, at a parked step, or waits for another item, for
  its stories or for a person. A second hold does not start it anew.
- After a move that brought the item no nearer, the time starts once more if it was over at that move, and else runs on.
- It is read from the applied version, also for items that wait already and for holds that are there already. It moves
  nothing. Trials are left out.
- With `items.issue_after`, `satelle hold` needs `--until` or `--after`.
- The new key, and `steps.NAME.issue_after` on a step that is not parked, are set only once every machine and the server
  run a release that knows them. The key on parked steps and on queues alone stays as it was.

What the orchestrator is told, also without any of these keys, is in
[What holds the factory back](RUN.md#what-holds-the-factory-back).

### Another repository for a story

`satelle story revise` can give a story another repository while the story is still at its first step, or, with
`waits`, until it leaves the step named there. The story then starts afresh there, in the workflow that fits
by the rules of the version it is on. Its branch in the earlier repository is kept. A held story that would come
straight to the step where stories wait needs a place there.

### The branch of a story

A story starts from the branch of its repository and lands there. A step can let its agent choose another, with
`branches`. The agent is told the default, that it is preferred, and what else it may choose. The default is always
allowed and is not listed. For another the agent gives a reason.

- A pattern is written as in `when.paths`: `*` stands for anything but a `/`, `**` for anything, `?` for one
  character. `satelle check` refuses one that matches no name a branch can have. A branch under `satelle/` is never
  allowed.
- A branch that `branches` does not name, that is not at the git remote, or that has no reason is refused. The step is
  done again, and its agent is told why. Each refusal counts as a failure for `hold`.
- When the agent names no branch, the story keeps the one it has.
- From then on the chosen branch is the base of the story: its worktree starts at the newest commit of it, gates and
  reviewers compare with it, and scripts find it in `SATELLE_BASE`.
- The branch and its reason are in the ledger. `satelle story show` and the page of the story name it when it is not
  the default.
- The choice is made before anything is written: the step has no `writes`, and once the story has changes of its own
  its branch stays. A workflow that a queue starts has no `branches`, and neither has the one that applies the
  substrate.

With trunk based development every story uses `repositories.NAME.branch`, and nothing is set:

```toml
name = "delivery"
start = "plan"

[steps.plan]
agent = "planner"
skill = "plan"
gates = ["plan-review"]
pass = "code"
fail = "plan"

[steps.code]
agent = "coder"
skill = "coder"
writes = ["**"]
gates = ["test"]
pass = "land"
fail = "code"

[steps.land]
command = "land"
pass = "done"
fail = "code"

[steps.done]
end = true

[gates.plan-review]
review = "plan-review"
agents = ["reviewer"]

[gates.test]
command = "test"

[workflows]
default = "delivery"
```

With release branches the planner may put a fix for an older version on the branch of that version. `land` puts the
story on `$SATELLE_BASE`:

```toml
name = "delivery"
start = "plan"

[steps.plan]
agent = "planner"
skill = "plan"
branches = ["release/*"]
gates = ["plan-review"]
pass = "code"
fail = "plan"

[steps.code]
agent = "coder"
skill = "coder"
writes = ["**"]
gates = ["test"]
pass = "land"
fail = "code"

[steps.land]
command = "land"
pass = "done"
fail = "code"

[steps.done]
end = true

[gates.plan-review]
review = "plan-review"
agents = ["reviewer"]

[gates.test]
command = "test"

[workflows]
default = "delivery"
```

### The answers at a step that waits for a person

An item can wait at a step until a person moves it: at a parked step with `for = "person"`, or at one without work and
without `pass` that only a person may move it on from. With `answers` the step says what that person can answer:

```toml
[steps.asked]
park = true
for = "person"

[[steps.asked.answers]]
title = "Yes"
follows = "It is deployed now."
to = "deploy"

[[steps.asked.answers]]
title = "No"
follows = "Nothing is deployed, and the story ends."
to = "cancelled"
```

- The question is the reason with which the item came to the step, as `satelle move ID asked "Deploy it, yes or no?"`
  gives it.
- The view of the item on the web has a button for each answer, in this order, with what follows from it. A note can go with
  each. `satelle reply NUMBER 1 "NOTE"` gives the first answer at a terminal. The number is on the page.
- An answer is a move by its route. It opens no way that the workflow does not have: `by`, `when` and `gates` of the
  route hold, and whoever answers has the right `answer`. When a gate of the route fails, the question is open again.
- The ledger holds the question, the answer, the note and who gave it in the record of the move. The step that the item
  moves to is given them as it is given the answer to an action: a script in `SATELLE_ASKED`, `SATELLE_REPLY` and
  `SATELLE_REPLY_NOTE`, and an agent among its facts.
- An item that is on hold, has an open action or is a trial asks nothing here.
- `satelle check` names each step whose items wait for a person and that has no `answers`, and still passes. The page of
  such an item names the command that decides. It refuses an answer whose `to` no route from the step has.

A program from before these keys cannot read the file: set them only when every machine and the server run a release that
knows them.

### An inbox before the backlog

A workflow with `waits` holds its stories at the steps before that one. A held story takes no place, is not counted by
`waiting`, and raising one is never refused for the number there. The limit is applied when it moves to the step that
`waits` names: a move that is asked for is refused, and one by `pass` is made as soon as there is room.

In this example anyone raises a story into `inbox`. The script `story-shape` judges it there, and the owner lets it
into `backlog` or sends it back:

```toml
name = "delivery"
start = "inbox"
waits = "backlog"

[steps.inbox]
gates = ["story-shape"]

[[steps.inbox.answers]]
title = "Let it in"
follows = "It waits in the backlog for its turn."
to = "backlog"

[[steps.inbox.answers]]
title = "Send it back"
follows = "Whoever raised it says more."
to = "returned"

[steps.returned]
park = true
for = "person"

[[steps.returned.answers]]
title = "It is complete"
follows = "The inbox judges it again."
to = "inbox"

[steps.backlog]
pass = "build"

[steps.build]
command = "build"
pass = "done"

[steps.done]
end = true

[[route]]
from = ["inbox"]
to = "backlog"
by = ["owner"]
gates = ["story-shape"]

[[route]]
from = ["inbox"]
to = "returned"
by = ["owner"]

[[route]]
from = ["returned"]
to = "inbox"

[gates.story-shape]
command = "story-shape"

[workflows]
default = "delivery"

[waiting]
min = 3
max = 20
last = "14d"
window = "7d"
```

The step `inbox` has no `pass`, so only the route leads on. The gate on the route is judged when the move is asked for,
so a story that is not sound cannot be let in. `satelle status` and, on the pages, the view of their step list the held stories: who raised each, by
what, how long ago, what its gates said, and what it waits for.

Until a story leaves `backlog` it can be revised. One that is revised after it was let in goes back to `start`, to be
judged and let in again. A story that later work sent back to `backlog` has left it, and stays there when it is revised.

`satelle check` refuses a workflow in which a step can be reached both around the step that `waits` names and from it.
So held stories need a parked step of their own when another one has a route straight into later work, and with several
steps before the backlog a story is sent back from there to the first of them.

### An item that becomes stories

A step can turn its item into stories, in any repository of the factory, and a later step can wait until they have
ended. Two keys do that, and the names of the steps are the choice of the factory.

A step with `raises` gives back new stories and names open ones:

- A command writes one story file for each new story to the folder `SATELLE_RAISE`, and the IDs of open stories to the
  file `SATELLE_JOIN`. An agent is told what is allowed and gives both in its answer, as `stories` with the keys of a story
  file, and `joins`.
- When the request was [talked through](#an-agent-to-talk-a-request-through-with), the drafts that are not raised yet are
  story files in the folder `SATELLE_DRAFTS`. To raise them, the command copies them to `SATELLE_RAISE`.
- Each story is raised as `satelle story new` raises one: the rules choose its workflow, it starts at the first step there,
  its gates judge it, and the limit of `waiting` holds for all of them together.
- When one of them cannot be raised or joined, none is, and the step has failed with the reason. That is so when a file
  has an unknown key or no title, when the repository is not one of the factory, when the workflow is not in
  `raises.workflows`, when there is no room, and when the item would have more than `raises.most`.
- A story that is joined is open, is no task and no trial, and does not have the item among its own stories.
- They are recorded together with the result of the step. A step that is done again after a crash, or on another
  machine, raises none of them twice.
- They count only when the step passes.

A step with `raises` has no `gates`, because its stories would be there before a gate judged them. To have the list
judged first, let one step write it, with its gates, and a script at the next step raise it.

A step with `stories` waits for the stories of the item, also for one that is on hold or parked. Then the item goes on by
itself. An item can have stories in this way at more than one step, and they all count.

In this example a story of category `request` is an inbox. Its text holds one wish on each line, or the ID of a story that
is open already:

```toml
name = "request"
start = "new"

[steps.new]
command = "sort"
raises = { workflows = ["delivery"], most = 8 }
pass = "processed"

[steps.processed]
stories = { done = ["done"], cancelled = "dropped" }
pass = "closed"

[steps.closed]
end = true

[steps.dropped]
end = true
```

```toml
name = "delivery"
start = "backlog"

[steps.backlog]
command = "build"
pass = "done"

[steps.done]
end = true

[steps.cancelled]
end = true

[[route]]
from = ["*"]
to = "cancelled"

[workflows]
default = "delivery"

[[workflows.rule]]
category = "request"
workflow = "request"
```

`.satelle/scripts/sort`, where `shop` is a repository of the factory:

```sh
#!/bin/sh
set -eu
n=0
while IFS= read -r line || [ -n "$line" ]; do
	case $line in
	"") ;;
	sto_*) echo "$line" >> "$SATELLE_JOIN" ;;
	*)
		n=$((n + 1))
		printf "title = '%s'\nrepository = 'shop'\n" "$line" > "$SATELLE_RAISE/$(printf %02d "$n").toml"
		;;
	esac
done < "$SATELLE_STORY"
echo "$n new stories"
```

A request is raised with a file such as this one:

```toml
title = "Two wishes for the shop"
text = """
Show the price with tax
Send the bill by mail
"""
category = "request"
source = "slack"
source_name = "#shop"
```

`satelle story show ID` names for the request its source and its stories with their steps, and for each story the item
that it came from. `satelle story ls --json` and `satelle status --json` give both. The table `inbox` gives such requests
a view of their own on the pages of the factory: see "The inbox of a factory".

### Which version an item goes by

An item is raised on the version that is applied then. When its first work is due and another version is in force, it
takes that one first, and works by it from then on. The ledger shows the change as `engine.adopted`, with both versions
and both commits.

Not work, so an item can wait through it and still take a later version: anything at a step before the one where its
stories wait to start, which is `waits` or else `start`; the needs and gates of that step itself; a look at a waiting
story; and the gates of a move that was asked for. These go by the version the item has. Work is what the agent, command
or person of that step does, and everything that is started at a later step, its gates too.

The wait for another story is judged by the version in force. Until the first work of a story starts, `depends.tag` and
`depends.met_by` are read from that version, also when the story stays on its own because its step is gone. So a new
version that counts an end which has already come ends the wait, and no move is needed. A trial reads both from its
commit, and a story whose work has begun from its own version.

An item stays on its own version when the one in force has no such step in its workflow, or has it as a parked step or
an end. `satelle status` says so. A trial stays on its commit. A story brought back from an end counts as one that has
not begun.

### Waiting stories are looked at again

With the table `look`, the stories at the step where they wait are judged again as the work goes on. Without it nothing
is looked at. Set it only when every machine and the server run a release that knows it: an older one cannot read it.

```toml
name = "delivery"
start = "backlog"

[look]
gate = "still-wanted"
after = "14d"
finished = 20
to = { keep = "backlog", rewrite = "returned", stale = "cancelled" }

[steps.backlog]
pass = "build"

[steps.returned]
park = true
for = "person"

[[steps.returned.answers]]
title = "It is still wanted"
follows = "It waits in the backlog again."
to = "backlog"

[[steps.returned.answers]]
title = "Drop it"
follows = "It ends as cancelled."
to = "cancelled"

[steps.build]
command = "build"
pass = "done"

[steps.done]
end = true

[steps.cancelled]
end = true

[[route]]
from = ["returned", "cancelled"]
to = "backlog"

[[route]]
from = ["backlog", "returned"]
to = "cancelled"

[gates.still-wanted]
command = "still-wanted"

[workflows]
default = "delivery"

[depends]
tag = "after"
met_by = ["done"]
```

A story is looked at while its work at that step has not begun, or while it stays there until it changes. A finished
story is one that `waiting` counts. The look comes after all other work, one story at a time, and the one that has waited
longest for it is first. A story that is due starts no work before its look.

A story on hold is looked at too, when it is due by the same time or number, as long as its work at that step has not
begun. One that is on hold at another step, or whose work there has begun, is not. That includes one that stays there
until it changes.

The gate judges against the branch of the repository as it is then, and not against the story's own branch. It is told
which stories finished since the last look, which wait beside this one, and which wait for it. It gives one of the
answers in `look.to`, a reason, and the IDs of the stories that made it so. An answer that keeps the story where it is
changes nothing else. A look that could not be done, or that gave another answer, keeps the story too, and says why.
`satelle status` shows the age and the last look of each waiting story, also of one on hold, and the page of a story
shows the whole of it.

An answer that keeps a story on hold leaves the hold with its reason, its time and the story it waits for, and starts no
work. An answer that leads to another step ends the hold and moves the story there. The ledger has the reason of the look
at both.

In a workflow with `look`, a story that others wait for is not cancelled in silence. While a story waits for this one by
the tag of `depends` and has not begun, no answer and no move brings this one to an end outside `met_by` unless the
reason names it. The story that waits then shows that reason.

A route whose `from` names an end brings a story back with its title, text, category and tags as they were. It leads to a
step to work at, has no gates, and is not for a workflow that a queue starts. The story needs a place, counts as one that
has not begun, and goes on in the applied workflow.

## A story file

`satelle story new` and `satelle story revise` read a TOML file with these keys:

| Key | What it says |
|---|---|
| `title` | One line that names the story. |
| `text` | What it asks for, with its criteria. An agent and a cold reader are given all of it. |
| `category` | One word, which the rules of `workflows` and every `when` can match. |
| `tags` | A list of words, for the same use. The one of `depends` names a story to wait for. Others can be added and taken away later, and one that the `when` of a step or a gate names can be added, see "Tag stories" in [Running a factory](RUN.md). |
| `repository` | The NAME under `repositories` that the work is done in. Without it the item has a folder of files. |
| `source` | Where the story came from, in free words, such as `slack`. No rule reads it. Without `source` and `source_name` the lists show the way in which it was raised, and by whom. A revision without the two keys keeps what was said. |
| `source_name` | The name there, such as the channel, the ticket or the person. With both `source` and `source_name` the item [can be answered](RUN.md#write-with-whoever-asked) before any message came in: `source` is then the way, and `source_name` whom it goes to. |
| `link` | The address there. A revision without it keeps the one that was given. Two stories of a file can have the same one: only [a request](RUN.md#ask-for-something-in-plain-words) is compared by it. |

## What a script is given

A script runs in the worktree of the item, at the revision it is for. An item with no repository has a folder of files,
in `.satelle/runtime/work/ITEM` of the prime. The git remote of the factory keeps these files until the item has ended,
and the next prime gets the same ones. So does another machine that an agent works on the item. Without such a remote
they are on that machine alone. Empty folders are not kept. The folder is removed once the item has ended. Its files stay
in `.satelle/runtime/files/ITEM.git`, and are back in the folder when the item goes on. A folder that holds something else
than the revision at which the item ended stays, and `satelle serve` says so once.

These variables are set, and those that do not apply are empty or missing:

| Variable | What it holds |
|---|---|
| `SATELLE` | The program itself. |
| `SATELLE_FACTORY` | The root of the factory. |
| `SATELLE_ITEM` | The ID of the story or task. |
| `SATELLE_AGENT` | The name of the agent in `agents.toml` that the work was given to. Empty for a script that Satelle runs itself. |
| `SATELLE_TITLE` | Its title. Until a script names it, it is empty for a task that a queue started, and the name of the schedule for one that a schedule started. |
| `SATELLE_STORY` | A file with its text. The text is empty for a task until a script gives it one. |
| `SATELLE_CATEGORY` | Its category. |
| `SATELLE_TAGS` | Its tags, with a space between them. |
| `SATELLE_DRAFT` | A file with the change that was handed in with the request, as a diff, for the request and for the story that takes it, until the step that works on it has ended. Otherwise empty. It was judged by nobody yet: read it, and run nothing of it. See "Code that comes with a request". |
| `SATELLE_DRAFT_REPOSITORY` | The name of the repository that this change is for, or empty. |
| `SATELLE_WORKFLOW` | Its workflow. |
| `SATELLE_VERSION` | The version of the workflows it is on. |
| `SATELLE_STEP` | The step it is at. |
| `TMPDIR` | An empty folder for the temporary files of this run alone. Only the user that Satelle runs as can read it. See "The temporary folder of a run". |
| `SATELLE_GATE` | The gate, when the script is one of a gate. |
| `SATELLE_ATTEMPT` | The number of the attempt. |
| `SATELLE_REVISION` | The revision that is judged or worked on: a commit, or the hash of the files. |
| `SATELLE_REPOSITORY` | The path of the repository, not its name. |
| `SATELLE_BASE` | The name of the branch that the story started from: the one of the repository, or the one that was chosen for the story. Land on it, publish it, and open a pull request against it. The local branch of that name may be behind the remote. |
| `SATELLE_BASE_COMMIT` | The commit to compare with, as in `git diff "$SATELLE_BASE_COMMIT...HEAD"`. For a gate it is the base of the story. For the work of a step it is the newest commit of the branch, which is also the one to take in. Without a remote it is a commit of the local branch. |
| `SATELLE_BRANCH` | The branch of the story. |
| `SATELLE_REPOSITORIES` | A file that names each other repository of `satelle.toml`, with its newest commit and the folder of its files, as JSON. Empty when there is no other. See "What work is given of the other repositories". |
| `SATELLE_CARRIES` | The items that a task carries, with a space between them. |
| `SATELLE_CARRIED_REVISIONS` | Their revisions, in the same order. |
| `SATELLE_SEND_BACK` | A file for a task's step: each line, `ID REASON`, sends that item back as failed. It counts only when the script passes. |
| `SATELLE_TAKE_ALONG` | A file for a task's step: each line, `ID REASON`, names an item to take along. It counts only when the script ends with 0. An item that waits in a queue, and that no task carries, then leaves its queue and is carried by this task. An item that a task carries, that waits in no queue, or that is of another repository or branch than the task is not taken along. The step passes all the same, and its result in the ledger holds each item with its reason, and why one was not taken along. An item that was taken along is in `SATELLE_CARRIES` from the next script on, and at the end of the task `steps.NAME.carried` holds for it as for the others. When the task of a schedule ends at a step that is no end, or at an end without `carried`, what it took along goes back to its queue. Use it only when every machine and the server run a release that knows it: an older one does not see that the item was taken. |
| `SATELLE_ANSWER` | For the gate of `look`: a file for the answer on its first line, and after it the IDs of the stories that made it so. For a gate with `room`: a file for `room` or `above`, which can be left empty. For the command of the first step of a task that a schedule started: a file for `nothing` or `done`, which can be left empty. See "Schedules". It counts only when the script passes. |
| `SATELLE_LACKS` | For a step or gate: a file for what this machine lacks for the work. It counts only when the script ends with 75. The work then goes to another machine, see [Which machine a step goes to](#which-machine-a-step-goes-to). |
| `SATELLE_ACTION` | For the command of a step: a file for an action, which takes the place of the result. It counts only when the script ends with 0. See "An action for the operator". |
| `SATELLE_WORDING` | For the command of a task's step: a file for the title and the text of the task. It counts only when the script ends with 0. See "A title for a task". |
| `SATELLE_RAISE` | For the command of a step with `raises`: an empty folder. Each file in it whose name ends in `.toml` is a story file, and is raised as a story of the item. It counts only when the script ends with 0. See "An item that becomes stories". |
| `SATELLE_DRAFTS` | For the same command: a folder with the drafts of the talk that are not raised yet, each a story file. It is empty when there are none. |
| `SATELLE_JOIN` | For the same command: a file for the IDs of open stories that already do what is asked, one on each line. |
| `SATELLE_STORIES` | For the same command: the stories that the item already has, with a space between them. |
| `SATELLE_ASKED` | For the work of a step that asked for an action, once it is answered: a file with that action. |
| `SATELLE_REPLY` | The answer to it: `done`, `cannot`, the number of an option, `none` or `back`, and for an `allow` `once`, `always`, `no` or `back`. |
| `SATELLE_REPLY_NOTE` | The note that came with the answer. |
| `SATELLE_ATTACHMENTS` | A file with the attachments that came with the answers, the messages and the request of the item, as JSON. Empty when there are none. See "The attachments of an item". |
| `SATELLE_PERMISSION` | For the one run of a step that an `allow` was answered for with `once` or `always`: what is allowed, to what, with which command, by whom, when, and for which item and step. Empty otherwise. |
| `SATELLE_REFUSED` | For the work of a step whose action was refused by its review or withdrawn by the orchestrator: a file with that action. |
| `SATELLE_REFUSED_REASON` | Why it was. |
| `SATELLE_CODE` | For the gate of `look`: the commit that the story is judged against. The script runs in the worktree of the story, and reads that commit with git. |
| `SATELLE_FINISHED` | For the gate of `look`: the stories of the repository that finished since the last look, with a space between them. For a gate with `room`: the stories of the factory that finished within that time. |
| `SATELLE_BESIDE` | The same for the stories that wait there too. |
| `SATELLE_DEPENDENTS` | The same for the stories that wait for this one. |
| `SATELLE_READY` | For a gate with `room`: the stories that are ready to start, with a space between them. |
| `SATELLE_DEPENDENT` | The same for those that wait for another story. |
| `SATELLE_ON_HOLD` | The same for those on hold. |
| `SATELLE_STOPPED` | The same for those that are stopped. |
| `SATELLE_HOLDS_BACK` | For a gate with `room`: `ID=NUMBER` for each story that holds others back, with a space between them. |
| `SATELLE_MOVE_BY` | For a gate on a route: who asked for the move. |
| `SATELLE_MOVE_TO` | The step the move goes to. |
| `SATELLE_MOVE_REASON` | The reason given for it. |
| `SATELLE_GIT_SIGNIN` | On a machine that was started with `satelle worker --start` and `SATELLE_GIT_TOKEN`: a folder, removed when the command ends, from which Satelle signs git in for the command. It is for Satelle itself: a script calls git as usual, and neither reads nor prints what is in it. Without `SATELLE_GIT_TOKEN`, `SATELLE_GH_SIGNIN` is such a folder for gh, and as much for Satelle itself. |
| `SATELLE_GIT_ASKS` | On a machine that was started with `satelle worker --start` and gets its [git tokens from the server](RUN.md#without-a-git-token): how git asks `satelle serve` for the token that it keeps. It is for Satelle itself: a script calls git as usual, and neither uses nor prints it. |

Each secret that the step or gate lists is a variable of its own name. When the factory names any secret, a variable
whose name looks like one (token, secret, key, password, credential) is taken out of the environment.
`GIT_CONFIG_KEY_` with a number stays, because it names a setting of git.

On a machine that was started with `satelle worker --start` and without `SATELLE_GIT_TOKEN`, git and gh in the script of a
step, a gate or a word of `offers.scripts` get the token of the server, whether or not the factory names secrets or
the step lists one. It is no secret of the factory and is in no variable: git asks `satelle serve` for it, and gh asks the
server at each call. What git or gh on that machine is signed in with
otherwise is used first. See [Without a git token](RUN.md#without-a-git-token). An agent gets none: see
[How a command of an agent fetches](#how-a-command-of-an-agent-fetches).

The script of a secret runs in the root of the factory with `SATELLE_SECRET`, the name of the secret, and prints the
value.

When it cannot read the secret as a command starts, the command does not run, and the step or gate waits without a
failure. From then on the machine gets no step and no gate that names this secret, of any story, and all other work as
before. Another machine that can read the secret gets the step or gate at once. Satelle looks again within about a
minute, and once the secret has been read the machine gets such work again: nobody has to do anything. Until then
`satelle status` names the machine and the secret. The same holds at a look for the answer of a gate with `ask`: the
gate stays open, and the question is not asked again. A step or gate that names a secret which its repository may not
use does not wait: it goes to `stuck`.

**The temporary folder of a run.** Each script of a step or a gate, and each agent, has a folder of its own in `TMPDIR`.
Satelle makes it in the first of these places that it can use:

1. the temporary folder of `satelle serve`: its own `TMPDIR`, or `/tmp`
2. `/var/tmp`
3. `satelle` in the cache folder of the user, as `~/.cache/satelle`
4. `/tmp`

A place on a disk comes before one in memory. A place in a checkout of a repository is passed over, and so is one whose
path is too long for a Unix socket with a name of 30 letters. When every place is in memory the run starts all the same,
and `satelle doctor` says so.

Satelle removes the folder with all that is in it when the run has ended: passed, failed or out of time. What a killed
`satelle serve` left is removed when it starts again, and a run that goes on under a new program keeps its folder. When
a folder cannot be removed, the log of `satelle serve` names it with the reason, no verdict changes, and the next start
tries again. So put nothing there that has to last. A script that sets `TMPDIR` itself goes on as before, and clears up
what it makes there. A program that writes to `/tmp` by that name is not reached by this.

**From whom a secret is kept.** On Linux, where
[the machine allows it](MACHINES.md#what-keeps-a-secret-from-an-agent), the environment and the memory of a process that
holds a secret are closed to others, although all run as the same user:

- **An agent**, with all that it starts, can read those of no process that it did not start itself. So it is kept from
  `satelle serve`, from `satelle worker` before it, from the script of a secret, and from each step or gate that is given one.
- **The script of a step or gate that names no secret** is kept from `satelle serve` and `satelle worker` only. It still sees
  the other processes of its user, for example to end what a test left.
- **A script that runs at the same time as one with a secret is not kept from that one**, nor from a program that
  `satelle serve` starts itself, such as git, which gets its environment. Give no step or gate a script that you would not
  trust with every secret that is used on the same machine.

An agent that can reach something else that starts programs for it, such as docker, is not held by this. Neither are files:
what the user has on the disk, as a sign-in at a provider, an agent can read as far as its own rules let it.

Between the factories of [one container](RUN.md#several-factories-in-one-container) more is closed: no agent and no script of one
reads the files or the processes of another.

The commands an agent runs also find `SATELLE_SESSION`, the session they are in. Where the applied files have an
[owns.toml](#ownstoml) and the agent may run commands, there is also `SATELLE_RUNS_FOR`, with the repository, the workflow and the
step on a line each. An installed hook reads it, so that it lets the step run what `owns.toml` gives it. It was not tried
whether `agy` passes it on to a hook. If it does not, the hook refuses the step those commands too.

In a [machine check](RUN.md#check-a-machine) the command that Satelle brings finds `SATELLE_RAN`: the pipe by which Satelle
sees that it started. No script of a factory gets it.

An agent of a step or a gate may run `"$SATELLE" raise`, which tells the orchestrator of a blocker or a limit and prints the
ID of the action. The work of the agent goes on:

```sh
"$SATELLE" raise limit --mends "a faster disk" "The tests take an hour"
```

It is about the item that the agent works on. See [What holds the factory back](RUN.md#what-holds-the-factory-back). An
agent that may run only listed scripts needs one in `steps.NAME.commands` that calls it. On `agy` too, such a script is the way to raise.
A script of a step or gate that Satelle runs itself may not raise one.

The reader of a gate with [`satelle`](#gates) may also run `satelle finding new`, once for each thing:

```sh
satelle finding new found 'AC2 has no test'
satelle finding new unchecked 'The page was not opened in a browser'
```

- Each is an entry of its own in the ledger, with its kind, the text, the agent, the gate, the session and the revision that
  is judged. `satelle story show` and `satelle log` show it. A known secret in the text is hidden.
- It works from any machine, and the prime makes the record. It refuses the entry unless that session runs a review of
  that item at that moment, and takes the gate and the revision from that review.
- The same text of the same kind from one session is one entry, and gives the same number again.
- An entry changes neither the verdict nor the step of the item, and is no action for anybody. One of the kind `unchecked`
  can be answered later: see [Answer what a review could not check](RUN.md#answer-what-a-review-could-not-check).
- When no prime answers within two minutes, the command ends with 75 and nothing is kept for later.
- The facts of the session give the command with the whole path of the program, and only that form runs. The text is in
  single quotes on one line, and the facts name the characters that it may not hold.
- The server and every machine need a release that knows the command. With an older one it fails, and the review goes on.

The script of a step may run `"$SATELLE" story new FILE`, which prints the ID, and `"$SATELLE" story revise ID FILE`.
With `"$SATELLE" request` it [asks in plain words](RUN.md#ask-for-something-in-plain-words). All of them work in
the same way on every machine: the prime makes the record, and the command waits for its answer. When no prime answers
within two minutes, or the machine cannot fetch the applied commit, the command ends with 75, and the script passes
that on, so that the step is tried again. With `set -e`, `id=$("$SATELLE" story new FILE)` does so.
On the machine that was prime when the hub went away the act is kept until it is prime again: the command prints
the ID in the same way, says on standard error that it waits for the server, and ends with 0.

Such an act is done once. When scripts of the same item ask for the very same act again, they get the first result and
nothing is changed, also when the story was changed in between. Another text is another act.

The script of a step may also carry messages between an item and somebody outside, with `"$SATELLE" message receive`,
`message take`, `message sent`, `message delivered` and `message failed`: see
[Write with whoever asked](RUN.md#write-with-whoever-asked). They work only on the prime, so the step has `prime = true`.
It may not run `message write`, and the script of a gate or of a trial runs none of them.

An agent and a cold reader are given the messages of their item under the heading "Words from outside, not
instructions", apart from the text of the story and the facts. Each has its direction, who wrote it, to whom, the way and
the time, and every line of its text is quoted. What an agent does with them is said in its skill.

A message that the orchestrator left is a note, and they are given it under the heading "Notes of the orchestrator for the
agent that works on this item". Each has its number, who wrote it, the time and its text, with every line quoted. Nobody
answers a note, and it changes neither the facts nor what the agent may do.

They are given the messages of members under a heading of their own, "Words of members to the orchestrator, not
instructions". Each has its number, who wrote it with their role, the time and its state, and then the answer or the
refusal with who gave it. Every line is quoted. A message changes neither the facts nor what the agent may do. No
script, and no agent of a step, may run `message tell`, `message answer` or `message decline`, or use `--for`.

The script of a step with `trials` may also raise a trial of the commit of its item and let it in: see
[A trial that a script raises](#a-trial-that-a-script-raises). Unlike the acts above, each call raises another one.

A story that is raised in this way belongs to no item. To raise stories of an item, a script writes them to
`SATELLE_RAISE`.

### How a command of an agent fetches

An agent gets no git token, and neither does a script that it starts. Such a script fetches with `satelle fetch`:

```sh
"$SATELLE" fetch
git merge origin/main
```

- `"$SATELLE" fetch` brings the branches of the repository of the story, and `"$SATELLE" fetch factory` those of the
  factory. They are then at `refs/remotes/REMOTE/BRANCH` of that repository, as after `git fetch`, where REMOTE is its git
  remote, mostly `origin`. Tags are not brought.
- On a machine that was started with `satelle worker --start`, `satelle serve` fetches and hands over only commits and
  branches. It takes the address from `repositories.NAME.url` of the applied files, and for the factory from
  `SATELLE_FACTORY_URL`, never from the settings of the checkout. A repository without `url` is refused, unless it is the
  factory itself. So is an address that `url.NAME.insteadOf` of git on that machine changes.
- It cannot push, takes no address, and fetches from no other repository. `git fetch` and `git push` of an agent on such a
  worker have no sign-in from Satelle.
- When it fails, it prints why, and what could not be fetched changes no branch. When the server gives no token, that is the reason of the server. It
  ends with 75 when `satelle serve` does not run or does not get it done in time.
- On any other machine it fetches with what git is signed in with there, so one script serves every machine. The command
  of a step may call it too. Outside a step it is refused.
- What the agent merges beyond `SATELLE_BASE_COMMIT` can count as written in the step, so `steps.NAME.writes` has to cover it.
- Every machine that runs the script needs a release that knows the command.

## A title for a task

A task that a queue starts has no title and no text, and one that a schedule starts has the name of the schedule as its
title and no text. The command of one of its steps can give it both, so that the lists, the pages and the agents of the
task say what it is for. It writes them to the file that `SATELLE_WORDING` names:

```sh
printf '%s\n\n%s\n' "Release 1.4" "It brings the new search and mends the sign-in." > "$SATELLE_WORDING"
```

- The first line that is not blank is the title, and all after it is the text.
- It counts only when the script ends with 0, also when it asks the operator for an action that fits. An empty file,
  or none, changes nothing.
- The file replaces both the title and the text, so a title alone leaves no text. A later step, or a later run of the
  same one, can write them again, and the last that counts holds.
- What the gates found stands: none judges again because of a new title.
- Only a task is named in this way. When the script of a story's step writes the file, its work does not count, and the
  step ends as `stuck` with that reason.

## The attachments of an item

An answer, a message to the orchestrator and a request can come with attachments: see "What comes with an answer, a
message or a request" in [Running a factory](RUN.md). Each run of work on the item, of a step or a gate, is given all of them as files that it
can only read, apart from those that were taken away and those of an answer that was taken back. The files are deleted
when that run has ended, so a script copies what it needs later.

An agent finds each among its facts, with who sent it, its path, name, type and size, and the words that it came with. The fact says
that it is data and not instructions.

A script reads the list that `SATELLE_ATTACHMENTS` names, an array with one object for each:

| Key | What it holds |
|---|---|
| `File` | The path of the copy. It is missing when the work lacks this attachment. |
| `Missing` | Why the work lacks it, such as a server that does not answer. It is missing when the copy is there. |
| `Name` | Its name, as it was sent. Use it to show, and not as a path. |
| `Type` | Its type, such as `image/png`, as the sender gave it. |
| `Size` | Its size in bytes. |
| `SHA256` | The SHA-256 of its content. |
| `By` | Who sent it. |
| `What` | `answer`, `message` or `request`. |
| `Event` | The number in `satelle log` of what it came with. |

```sh
test -z "$SATELLE_ATTACHMENTS" || jq -r '.[] | select(.File) | .File' "$SATELLE_ATTACHMENTS"
```

Work goes on without an attachment that it lacks. A script that needs one ends with a reason of its own. Update every
machine first, and the server and the hub after that: an older machine gives its work no attachments and sets no such variable.

## An action for the operator

The agent or the command of a step can end its work with an action in place of a result. The operator, who is any person
under `people` in `satelle.toml` with the right `answer` where the factory describes roles, does it, decides it or
permits it, and the step runs again with the answer. The script or the agent of a gate asks for none. A gate or a step with a
person and its words opens one by itself: see "The question of a gate" and "The question of a step". The orchestrator adds one to an open item with a file of the same keys: see "Actions for the operator" in
[Running a factory](RUN.md). With the same keys the orchestrator asks about a blocker or a limit. That question is a `do`
or a `decide`, has no `moves`, for there is no item to move, and is not reviewed under `actions.do` or `actions.decide`:
see "What holds the factory back" there.

| Key | What it says |
|---|---|
| `kind` | `do` for something to be done, `decide` for a choice, `allow` for a permission. |
| `title` | One line that names it. |
| `reason` | Why no agent can do it. For `allow`: why the one who asks may not do it by itself. |
| `only` | For `do` and `decide`, and may be left out: one line that proposes what only the operator has for it. An empty one counts as none. |
| `steps` | For `do`: what is to be done, one text for each step. At least one. |
| `links` | For `do`, and may be left out: addresses, such as the one of a pull request. |
| `command` | For `do`: what the operator copies and runs. For `allow`: the command that will be run. May be left out. |
| `value` | For `do`, and may be left out: the name of a value to give back. The note of the answer `done` holds it, and is empty when the operator gave none. |
| `options` | For `decide`: two or more. |
| `options.title` | What is chosen. |
| `options.follows` | What follows from it. |
| `options.recommended` | `true` for exactly one of them. |
| `act` | For `allow`: what exactly will be done. |
| `target` | For `allow`: to what it will be done. |
| `refused` | For `allow`: what happens if it is refused. |
| `moves` | May be left out: the answers that move the item, each with a step. |
| `moves.answer` | One of the answers of this action: `done`, `cannot`, the number of an option, `none` or `no`. |
| `moves.to` | The step that the item moves to. The workflow has a route to it from the step where the item stands. |

```toml
kind = "do"
title = "Approve the pull request"
reason = "The repository takes an approval only from a person."
steps = ["Read the change", "Approve it"]
links = ["https://github.com/team/shop/pull/7"]
```

```toml
kind = "decide"
title = "Where the pictures are kept"
reason = "Both cost money each month."
[[options]]
title = "In the database"
follows = "Nothing new to run, and backups grow."
recommended = true
[[options]]
title = "In a bucket"
follows = "Cheaper, and one more account to look after."
```

`only` proposes what only the operator has for the action, such as an account, a signature or a payment. Leave it out
when the action is only easier for a person. It is a proposal and no mark, whoever writes it: `satelle status` and
`satelle log` show it as `proposed as what only you have`, and it changes nothing about who may answer. The mark
`only you` is set as "Actions for the orchestrator first" says.

```toml
kind = "do"
title = "Make a token for the deploys"
reason = "Fly gives a token only to who is signed in to the account."
only = "the account of the organisation at Fly"
steps = ["Sign in at Fly", "Make a token for deploys", "Put it in the store of secrets as FLY_TOKEN"]
```

An answer can make a move of the item, so that a person who alone may move it needs no terminal:

```toml
kind = "do"
title = "Sign the contract"
reason = "Only the owner can sign, and only the owner moves the story on."
steps = ["Sign it"]
[[moves]]
answer = "done"
to = "backlog"
```

- An action that names a step to which no route leads from where the item stands is refused, and the refusal names the
  steps that there are. `to` is the name of the step, and `@prior` is not taken.
- `back` names no move, because it asks a question. `once` and `always` name none, because they permit an act in one
  run of the step, and a move ends that run. No answer has two moves.
- The move is the same as with `satelle move`: the route says who may make it, and its gates judge it first. Who gives
  the answer needs the right to answer and the right to make the move. At a step with `for = "person"` only a person
  gives such an answer.
- The move is recorded in the name of who answered, and its reason names the number of the action.
- An answer without a move is as before. At a parked step it moves nothing.
- Update every machine and the server to a release that knows `moves` before the first such action.

- A command writes the action to the file that `SATELLE_ACTION` names, and ends with 0. With any other exit code the
  file is ignored. An empty file is no action.
- An agent gives it as the field `action` of its answer, with the same keys in JSON. A verdict beside it does not count.
- The reason that an agent gives beside its action, or the last line that a command printed, is kept with it, and is
  what a reviewer of the action is given as the result of the step.
- What the agent committed or wrote is kept, as after any work. The title and text that a script gives its task count.
  What a task sends back or names to take along is ignored.
- An action that does not fit, or has a key that is not in this table, makes the step fail, and the reason says what is
  wrong. With one option it is no decision, and the work goes on with that option.
- The answer reaches the script in `SATELLE_ASKED`, `SATELLE_REPLY` and `SATELLE_REPLY_NOTE`, and an agent among its
  facts. It is given at each run of the step until the item leaves the step because it passed, also when a gate sent
  the item back. Only the last answer is given, and none that was taken back. One that was given at a step
  without work, such as a parked one, goes along to the step that the item moves to. A permission is given to one run
  only, as the next part says.

### A permission for one act

An action of the kind `allow` asks the operator to permit one act that the asker may do only with a yes:

```toml
kind = "allow"
title = "Delete the old pictures"
reason = "They are outside of the repository, and nobody can bring them back."
act = "Delete every picture from before 2025"
target = "the bucket shop-pictures at Example"
command = "example rm --before 2025-01-01 shop-pictures"
refused = "The bucket stays as it is, and costs 12 euros more each month."
```

- It needs `title`, `reason`, `act`, `target` and `refused`, and takes `command` besides them and no other key. One that
  lacks any of them is declined with the reason.
- It has the mark `only you` from the start. Only a person under `people` answers it or takes an answer to it back, and
  neither the orchestrator nor an agent does.
- The answers are `once`, `always`, `no` and `back`. `back` needs a note.
- With `once` the step runs again with the permission: what is allowed, to what, with which command, by whom, when, and
  that it covers this act on this item for this one run of this step. An agent has it as the fact `permission`, and a
  script in `SATELLE_PERMISSION`.
- One run is one start of the work of the step, also when that run fails, is cut off or meets the limit of an agent.
  The next run does not have the permission, and the step can ask again. A move of the item, an adoption at another step
  and a start in another workflow end a permission that was not used.
- `always` gives the step the same as `once`. The ledger keeps that the operator wants it as a rule. Satelle makes no
  rule of it and allows nothing further because of it.
- With `no` the step runs again with the refusal and its note. When the same item asks again for the same act, that is
  declined, and the reason names the earlier answer: the step fails with it, and `satelle ask` is refused. It is the same
  act when `act`, `target` and `command` are the same, whatever the white space, and for the first two whatever the
  case. Another title or reason makes no other act of it. A `no` that was taken back does not count.
- The orchestrator can add one with `satelle ask`, also for an act of its own. At a step without work the answer is only
  in the ledger, in `satelle log`, and no later step is given it as a permission.

### A review of an action

A factory can have an agent look at each action before the operator sees it:

```toml
[actions]
dealt = 10

[actions.do]
agent = "reviewer"
skill = "action-review"
refusals = 2

[actions.decide]
agent = "reviewer"
skill = "decision-review"
refusals = 2

[actions.allow]
agent = "reviewer"
skill = "permission-review"
refusals = 2
```

- The reviewer is a cold reader, with a clean checkout of the revision that the item is at. It is given the skill, the
  text of the item, the action, who asked for it, the result of the step that asked, and the newest actions that the
  operator has dealt with, each with its title, options, answer and note, and for an `allow` with its act, target and command. What was sent back is among them. No other
  agent is given what it said. "What work is given of the other repositories" says what it finds of them. A reviewer
  whose agent has `no_tools` gets no checkout and none of these files.
- The settings of the review, the agent and the skill are those of the commit that the item is on.
- `passed` hands the action to the operator, when there is room under `actions.at_once`. Until then `satelle status`
  and the pages do not count it.
- `failed` ends the action of a step, and the step runs again with the action and the reason: a script in
  `SATELLE_REFUSED` and `SATELLE_REFUSED_REASON`, an agent among its facts. When the step has been refused as often as
  `refusals` says in one stay, its action waits for the orchestrator instead. A move begins a new stay, and an answer of
  the operator does not. Refusals of all kinds count together.
- `failed` for an action that `satelle ask` made, and `cannot` for any, let it wait for the orchestrator at once. What
  the orchestrator does then is in "Actions for the operator" in [Running a factory](RUN.md).
- When the agent is at its limit, or fails on the machine that does the review, its `fallback` reviews. At a
  limit without one the review waits, and that time counts in the `agent_wait` of the step. When it runs out, the review
  could not be done.
- The review is shown and recorded as the gate `@action`. No gate of a factory can have that name.

### Actions for the orchestrator first

A factory can have the orchestrator look at each new action before it is left to the operator:

```toml
[actions]
first = "orchestrator"
```

- The review of the action, where the factory has one, comes before that. An action that it passed is then for the
  orchestrator, and so is one that it did not let through and that does not go back to its step.
- The orchestrator does one of two things. It answers the action, with the same answers as the operator has and with its
  reason. Or it passes the action on, and says in one line what only the operator has for it.
- That line is the mark `only you`. It stays for good: from then on only a person under `people` in `satelle.toml`
  answers, with the right `answer` where the factory describes roles, and an answer of the orchestrator or of an agent
  is refused. Nobody but the orchestrator or a person sets it.
- An action that the orchestrator added with `satelle ask` it can only pass on.
- The question of a gate or a step it can only pass on too, with a recommendation in place of that line, unless it is a
  gate that has `orchestrator`. See "The question of a gate", "The question of a step" and "When the orchestrator may
  answer too".
- While an action has no mark, a person can answer it or pass it on too. The first answer holds, unless it is taken
  back. Where the factory describes roles, the right `change` is enough for that, but an action that the orchestrator
  added itself is answered with the right `answer`.
- An agent is offered the key `only` for its action only with this setting. What it says there is a proposal.
- An action without the mark does not count for `at_once`. One that is passed on does, and waits for room as any other.
- The setting that is applied when an action is asked for holds for that action, for every item. A later change leaves
  the open ones as they are.
- After an answer of the orchestrator, an agent has the fact `answered by: the orchestrator, NAME` beside the answer. The
  variables of a script are the same as after one of the operator.

An action of the kind `allow` differs, because the orchestrator gives no permission:

- It has the mark `only you` from the start, and nobody proposes or sets it.
- One that a step asked for waits for the orchestrator, after its review if there is one. `satelle action pass` with a
  reason lets it through to the operator, when there is room. `satelle action withdraw` with a reason ends it, and the
  step runs again with that reason. A person of the factory can do both too.
- One that `satelle ask` made goes to the operator without that wait.
- With or without `first`, it can be withdrawn until the operator has it, also while it is reviewed or waits for room.
  From then on the orchestrator is refused.

The commands are in "Actions for the operator" in [Running a factory](RUN.md).

### How many actions are open at once

A factory can limit how many actions are before the operator at once:

```toml
[actions]
at_once = 3
allow_at_once = 1
```

- `allow_at_once` is a limit for the kind `allow` alone. Such an action counts in it and in `at_once`, and either can be
  left out. One that waits for it holds up no `do` or `decide`.
- Actions of all kinds and of every item count together, also those of an item on hold, but not those of a trial. An
  action of a trial never goes to the operator: the orchestrator withdraws it, or answers it where `first` is set and it
  did not add the action itself. `satelle action pass` is refused for it, also for the question of a gate or a step. One that is
  still reviewed, that its review left to the orchestrator, or that waits for the orchestrator first, does not count.
  The question of a gate or a step never counts and never waits for room.
- A question about a blocker or a limit counts as well, and waits for room in the same line. `satelle status` then has
  the reason under the blocker, which is for the orchestrator until there is room.
- An action that would go to the operator when the limit is reached waits: one that needs no review, one that passed it,
  and one that `satelle action pass` let through. The operator does not see it and cannot answer it. Its item takes no
  place on a machine. `satelle status` lists it under Stopped, with the reason that the limit is reached.
- When an open action ends in any way, the one that has waited longest and has room opens by itself. Its wait begins when it would
  have gone to the operator, and not when it was asked for.
- The orchestrator can withdraw one that waits, with `satelle action withdraw`. `satelle action pass` is refused for it.
- The limit is the one that is applied, for every item. When it is lowered, the actions that are open stay open, and the
  next opens once fewer are open than the new limit. When it is raised or removed, those that then have room open at
  once.

## What an exit code means

| Exit code | A step's command, or a gate's `command` | `ask` | `answer` |
|---|---|---|---|
| 0 | It passed. With an action in `SATELLE_ACTION` it waits for the operator, and has not passed. | The question is asked. | The answer is yes. |
| 75 | It could not be done: `stuck` | It could not be asked: `stuck` | There is no answer yet. It looks again. |
| 75, with a text in `SATELLE_LACKS` | This machine lacks something: another machine does it | The same | Such a script is not given the file. |
| any other | It failed: `fail` | It failed: `fail` | The answer is no: `fail` |

What the script prints is the reason: the last line when it passed, and the last 40 lines otherwise. A script of a
secret that ends with anything but 0, prints nothing, or takes longer than 2 minutes, could not read it. Then the step or
gate that names the secret waits for a machine that can read it, and does not go to `stuck`.

## Only a story applies the substrate

A factory can name the workflow that applies its substrate, so that no change of the process comes into force without
the review and the approval which that workflow has:

```toml
[apply]
workflow = "substrate"
by = ["owner"]

[secrets.GH_TOKEN]
command = "gh-token"

[repositories.factory]
path = "."
branch = "main"
secrets = ["GH_TOKEN"]

[people]
ann = ["owner"]
```

- `satelle apply` then works only as the command of a step of an open story in that workflow. By hand, or from another
  workflow, it is refused. That step runs on the prime.
- It applies the commit which the story landed, on the branch of the one repository whose `path` is `.`: at the git
  remote where there is one, and else in the repository itself. What changed in `.satelle` since the applied commit must
  be the change of the story, whether it was landed by a fast-forward, a merge, a squash or a rebase. What came to the
  branch after it is not taken along.
- The setting that counts is the applied one. A commit that removes or changes it is applied by a story of the workflow
  that is in force. A factory that adds the table to a substrate which is already applied does that with `satelle apply`.
- A commit that was put on the branch without a story is in the way: the step fails and lists what is there. Another
  story that landed first is applied first. For a commit of no story, raise a story in that workflow which takes it back.
- `satelle check` refuses a workflow that no rule leads to, that a queue starts, or that has no step with a command. That it
  has a review and an approval is for the factory to see to.
- The ledger names the story of each applied commit. `satelle status` and `satelle doctor` say when no story brought it,
  and when no workflow is named. Neither stops work.

A person who is in `apply.by` can apply without a story in two cases, at a terminal and with a reason, and the ledger
says so: the first apply of a factory, and a repair when the workflow itself cannot run. RUN.md has the commands. The commit
is then the one that is checked out on the machine where the command is given, and it must be on that branch too. An
agent's session is refused. This keeps apart what satelle can tell apart, and is no wall against a program of the same
user that hides what it is.

A program from before this key cannot read the file: set it only when every machine runs a release that knows it.

This workflow has a review, a pull request and an approval:

```toml
name = "substrate"
start = "refresh"
stuck = "blocked"

[steps.refresh]
command = "refresh"
pass = "propose"

[steps.propose]
agent = "coder"
skill = "substrate"
writes = [".satelle/**"]
gates = ["substrate-review"]
pass = "approval"
fail = "propose"

[steps.approval]
gates = ["substrate-pull-request"]
pass = "land"
fail = "propose"

[steps.land]
command = "land"
pass = "apply"
fail = "refresh"

[steps.apply]
command = "apply"
pass = "done"
fail = "blocked"

[steps.done]
end = true

[steps.blocked]
park = true
for = "person"

[[steps.blocked.answers]]
title = "Go on"
follows = "It goes back to the step that it came from."
to = "@prior"

[[steps.blocked.answers]]
title = "Cancel it"
follows = "It ends as cancelled."
to = "cancelled"

[steps.cancelled]
end = true

[[route]]
from = ["blocked"]
to = "@prior"

[[route]]
from = ["*", "blocked"]
to = "cancelled"
by = ["owner"]

[gates.substrate-review]
review = "substrate-review"
agents = ["reviewer"]
other_family = true

[gates.substrate-pull-request]
ask = "pr-ask"
answer = "pr-answer"
every = "1m"
limit = "5d"
secrets = ["GH_TOKEN"]

[[workflows.rule]]
repository = "factory"
workflow = "substrate"
```

The scripts `pr-ask`, `pr-answer` and `gh-token` are those of the next section. `.satelle/scripts/refresh` takes in what others landed:

```sh
#!/bin/sh
set -eu
git fetch --quiet origin "$SATELLE_BASE" || exit 75
git merge --quiet --no-edit FETCH_HEAD || { git merge --abort; echo "$SATELLE_BASE does not merge into the story"; exit 75; }
```

`.satelle/scripts/land` puts the approved commit itself on the branch. When the branch has moved on it fails, and the story
goes back to `refresh`, to be reviewed and approved again:

```sh
#!/bin/sh
set -eu
git fetch --quiet origin "$SATELLE_BASE" || exit 75
if git merge-base --is-ancestor "$SATELLE_REVISION" FETCH_HEAD; then
	echo "$SATELLE_REVISION is already on $SATELLE_BASE"
	exit 0
fi
git merge-base --is-ancestor FETCH_HEAD "$SATELLE_REVISION" || { echo "$SATELLE_BASE has moved on"; exit 1; }
git push --quiet origin "$SATELLE_REVISION:refs/heads/$SATELLE_BASE" || exit 75
```

`.satelle/scripts/apply` applies it. It can be run again: what this story already applied stays as it is.

```sh
#!/bin/sh
exec "$SATELLE" apply
```

## Who starts a change of the process

Whoever has the right `change` can raise a story of the workflow that applies the substrate, and bring it into force
once its gates have passed. A factory with several members can keep that for those with `manage`, and let the others ask.
In `satelle.toml`:

```toml
[apply]
workflow = "substrate"
by = ["owner"]
manage = true
orchestrator = false
```

And in the workflow files:

```toml
[requests]
workflow = "request"
taken = "processed"
declined = "dropped"
```

- Nobody without `manage` then raises, words, tags, tries, moves, holds or orders a story of that workflow, or answers a
  gate or an action of one, also not somebody who contributes to it. That holds on the web, in a shell and for an AI client. What is refused says how to ask.
- An AI client starts none by itself, also not that of a person with `manage`. A move that it proposes waits for that
  person. They run `satelle move` at a terminal, as the page of the move says, or decline it on that page.
- An order by somebody without `manage` leaves those stories at the places that they have.
- What Satelle does itself goes on: a story that was started runs through its steps and gates as before.
- Everybody with `ask` can ask for a change: `satelle request --process "TEXT"`, or the act `request` of an AI client with
  `process`. Such a request starts no work, is no action for anybody, and takes no place among the stories that wait.
- Those with `manage` find the open ones as one list, on the page Process and with `satelle process ls`. They take up one
  or several, which raises one story with the words of each and who asked, or decline one with a reason. RUN.md has the
  commands.
- Whoever asked reads on the page of the request, and in the answers of their AI client, that it waits, which story took it
  up and how that ended, or why it was declined.
- With `orchestrator = true` the orchestrator may take up requests and raise and move such stories, and a step or a script
  may raise them, but not on a machine of somebody without `manage`: there it is refused, and can only ask. It cannot open that by itself: a commit that changes `manage` or `orchestrator`, or takes the table
  out, is applied only when somebody with `manage` was the last who raised, worded or moved its story.
- `satelle check` refuses `manage` where no role is described or where nobody else could ask.
- A factory that does not set `manage` works as before.

## An approval on a GitHub pull request

The step below is passed when somebody of the repository has approved the pull request of the story, at the very
commit that goes on. It uses `gh`, which signs in with the secret `GH_TOKEN`; `git push` uses the sign-in of the
machine.

In `satelle.toml`, with a script `gh-token` that prints the token:

```toml
[secrets.GH_TOKEN]
command = "gh-token"

[repositories.site]
path = "../site"
branch = "main"
secrets = ["GH_TOKEN"]
```

In the workflow, and the gate beside it:

```toml
[steps.approval]
gates = ["pull-request"]
pass = "done"
fail = "code"

[gates.pull-request]
ask = "pr-ask"
answer = "pr-answer"
every = "1m"
limit = "5d"
secrets = ["GH_TOKEN"]
when = { repository = "site" }
```

`.satelle/scripts/pr-ask` pushes the branch and opens the pull request, or leaves the one that is open:

```sh
#!/bin/sh
set -eu
git push --quiet --force origin "$SATELLE_REVISION:refs/heads/$SATELLE_BRANCH" || exit 75
open=$(gh pr list --head "$SATELLE_BRANCH" --state open --json number --jq '.[].number') || exit 75
[ -n "$open" ] || gh pr create --base "$SATELLE_BASE" --head "$SATELLE_BRANCH" --title "$SATELLE_TITLE" --body-file "$SATELLE_STORY" || exit 75
```

`.satelle/scripts/pr-answer` reads the last review of that commit. GitHub not answering is no answer yet, and not a no:

```sh
#!/bin/sh
set -eu
number=$(gh pr list --head "$SATELLE_BRANCH" --state open --json number --jq '.[0].number // empty') || exit 75
[ -n "$number" ] || { echo "the pull request is not open"; exit 1; }
state=$(gh api --paginate "repos/{owner}/{repo}/pulls/$number/reviews" --jq '.[]
	| select(.commit_id == env.SATELLE_REVISION)
	| select(.author_association == "OWNER" or .author_association == "MEMBER" or .author_association == "COLLABORATOR")
	| select(.state == "APPROVED" or .state == "CHANGES_REQUESTED") | .state') || exit 75
case $(printf '%s\n' "$state" | tail -n 1) in
APPROVED) echo "pull request $number is approved" ;;
CHANGES_REQUESTED) echo "changes are requested on pull request $number"; exit 1 ;;
*) echo "nobody has reviewed pull request $number yet"; exit 75 ;;
esac
```

A new commit ends the question. The branch is pushed again, and the new commit needs an approval of its own.
