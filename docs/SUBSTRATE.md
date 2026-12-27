# The files of a factory

A factory's substrate is the `.satelle` folder of its repository:

    .satelle/satelle.toml      the machine, the repositories, the people and the secrets
    .satelle/machines.toml     the machines: how many stories each takes at most, what it is called, and what it can run
    .satelle/remotes.toml      the remotes: the machines that Satelle starts and stops, and how
    .satelle/agents.toml       the agents
    .satelle/tools.toml        the tools that every machine needs
    .satelle/workflows/*.toml  the workflows, gates, principles, queues and rules, in as many files as wanted
    .satelle/scripts/          the scripts that those files name, each executable
    .satelle/skills/NAME.md    the text given to an agent, or to a cold reader

`satelle check` judges the folder as it is. In a factory, or in the worktree of one of its stories, it also names each
open item that would lose an agent or a repository it still needs, and fails. `satelle apply` puts the committed folder
in force, and checks this again. Both refuse a key that is not on this page. A length of time is written `90s`, `15m`,
`2h` or `5d`. NAME stands for a name the factory chooses.

How much a machine and the factory take now, and whether a remote is on, are running settings: see "Running settings".
Two numbers in the files say how far those may go: `max_stories` in `machines.toml` and `limit` in `remotes.toml`.

## Running settings

These are changed while the factory runs, with `satelle setting` or on the page Machines, and need no apply, no
restart and no story. They are kept in the ledger, which is in the database of the factory and which every machine has a copy of.

| Key | What it says | Without it |
|---|---|---|
| `max_stories` | How many stories a machine takes at once: a whole number of at least 1, or `-1`, which leaves it to the load of the machine. It is never more than the number in `machines.toml`, nor than `parallel.limit` where that is set. An item that only waits for a person or for an answer from outside takes no place, nor does the command of a step with `no_place`. A free place goes first to a task that carries items, then to an item that has left the step at which it waits, then to a new one, and within each to the one that holds the most others back, when `depends.passes` is set. See "Which item is next" and "How many items a machine takes". | the number in `machines.toml`, and `-1` when that has none |
| `machine_type` | By which limits the load of a machine is judged: `dedicated` for a machine that only processes stories, or `balanced` for one that is used for other things too. See "How many items a machine takes". | what `machines.toml` says, then what the machine said when it joined, and else `balanced` |
| `parallel.limit` | The hard limit of the factory: how many items it works on at once at most, over all its machines, at least 1. See "How many stories a factory runs". | none: with the table `parallel` the places of the machines make the number, and without it each machine goes by its own |
| `remotes.NAME.on` | Whether machines are started from the remote. With `false` none is started, neither by itself nor by a person, and each that is there is stopped once it has no work. | `true` |
| `remotes.NAME.limit` | How many machines of the remote may be there at once, at least 1. It is for having fewer than `limit` in `remotes.toml` says, and never more. | the number in `remotes.toml`; when that has none, no machine is started |

- Each can be set for the factory. `max_stories` and `machine_type` can be set for one machine
  too, by its short or its full name, and that goes before. So the order is: the machine, the factory, and then the last column.
- A change holds on every machine within a minute. Work that runs is not stopped by it: a machine that has more than it
  may take gets nothing new until it has less.
- A person with the right `answer` changes one, and so does the orchestrator with `satelle setting`: up and down, for the
  factory and for one machine. The agent of a step, a script and an AI client do not.
- A change needs a reason. A value that cannot be is refused, for the orchestrator as for a person.
- `satelle log` holds each change as `running.set`: who made it and when, from which value to which, and why. One of the
  orchestrator is named as such, as in `claude as orchestrator`.
- `satelle status` lists each value that is not the usual one, with who set it and when.
- A machine that does not reach the server goes on with the last ones that it had.
- **Taken over from the files.** They were once keys of `satelle.toml`, `machines.toml` and `remotes.toml`. The first
  prime with a program that knows running settings takes over what the applied files say, once, and the ledger holds that
  as `running.taken`. Until then the files hold. After that such a key has no effect, also in a later commit, and
  `satelle check` names each one as a key to take out. See "Change how much runs" in RUN.md for when to do that.
  `limit` in `remotes.toml` is the exception: it is not taken over, and each apply puts it in force. See "remotes.toml".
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
| `machine.change_wait` | How long `satelle serve` waits for what runs to end before it goes on as a new program that cannot take it over. What still runs then is stopped, and the new program starts it again. Without it, or with `0s`, it waits until all has ended. It does not count for a program that takes over what runs. |
| `machine.follow_prime` | With `true`, a machine that is not prime installs the release that the prime runs, when that one is newer, and goes on as it. Without it nothing is installed by itself. A program from before this key cannot read it: see "Take a new release" in RUN.md. |
| `machine.prime_grace` | How long the machine that was prime is waited for after an outage of the server, from the moment the server answers again. Without it that is 1 minute; with `0s` the first machine to ask is prime. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.work_grace` | How long the work of a machine that the server does not hear is kept, from when it was last heard, before the prime starts it again. Without it that is 5 minutes; with `0s` it is started again when the lease of 20 seconds ends. See "When the server does not answer" in RUN.md. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.quiet_after` | How long nothing comes from what runs before the screen of `satelle` says that it is quiet, and for how long. Without it that is 5 minutes; `0s` is refused. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `machine.room_after` | How long an item that is ready may find no machine with a free place before the list Actions has the limit `short of room`. Without the key there is no such limit; `0s` is refused. The prime counts the time in memory, so with a new prime, or when `serve` is started again, it begins anew. See "What holds the factory back" in RUN.md. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `parallel.limit` | Taken over once as a running setting, and then without effect: see "Running settings". The other keys of `parallel` stay here. They count with that setting, and without it too: the table alone, also an empty one, lets the machines make the number. See "How many stories a factory runs". |
| `parallel.history` | How far back the stories that ended count. Without it `7d`. |
| `parallel.least` | How many stories each of the two groups that are compared needs, and how many must end after a change of the history's number before it is lowered again, at least 3. Without it 5. |
| `parallel.raise` | How long the history may hold the number down before one more is tried. Without it `6h`. A program from before this key cannot read it, as with `machine.follow_prime`. |
| `parallel.waiting` | How many stories that have left the step at which they wait to start, the one that `waits` names or else the first, may be without a place before fewer new ones are started, at least 1. Without it `parallel.limit`, or else the sum of the places of the machines that serve. |
| `repositories.NAME.path` | Where the repository is, from the root of the factory. |
| `repositories.NAME.branch` | The branch its stories start from and land on, unless a step lets its agent choose another: see "The branch of a story". They start at the newest commit of it at the git remote, which is the remote that git names for this branch, or else `origin`. While the remote does not answer, the step waits. Without a remote they start from the local branch. |
| `repositories.NAME.url` | The git address that a machine started with `satelle worker --start` clones it from when `path` is not there. It holds no sign-in. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `repositories.NAME.secrets` | The secrets that the work of this repository may use. |
| `people.NAME` | The roles of the person with that name: the user name on the machine, or the name in the factory on the web. A person who is neither named here nor a member has no right once `roles` describes any role; before that they only look. See "Members". Once `roles` describes any role, each role here is one of those. |
| `roles.NAME` | The rights of the role with that name: a list of `ask`, `follow`, `see`, `contribute`, `change`, `answer` and `manage`. Without the table `roles` only what a service does is judged by rights. See "What a role may do". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `secrets.NAME.command` | The script that prints the secret. NAME is the variable that a script finds it in. |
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
| `remotes.NAME.check` | The script that tells whether the machine is there, and keeps it awake while it works. The keys `remotes.NAME` hold for a factory without `remotes.toml`: see "remotes.toml". See "Remotes". |
| `remotes.NAME.start` | The script that starts the machine. |
| `remotes.NAME.stop` | The script that ends it. |
| `remotes.NAME.key` | The secret that holds the private half of a key for work. Only `start` is given it. May be left out: then each machine gets a pass of its own, see "Remotes". A program from before that cannot read the file without it: leave it out only when every machine of the factory, the image of the remote, the server and the hub run a release that knows passes. |
| `remotes.NAME.secrets` | The secrets that all three scripts are given. May be left out. |
| `remotes.NAME.most` | Taken over once as the running setting `remotes.NAME.limit`, and then without effect: see "Running settings". |
| `remotes.NAME.items` | How many items a machine may take before it is ended, at least 1. May be left out: then their number has no limit. See "Remotes". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `remotes.NAME.after` | How long an item has waited for a machine before one is started for it. With `items` it does not always count, see "Remotes". |
| `remotes.NAME.idle` | How long one may have no work before it is stopped. One that has done its `items` is stopped at once, see "Remotes". |
| `remotes.NAME.life` | The longest that one may be there. Longer than `limit`, because `stop` is started that much earlier. |
| `remotes.NAME.silent` | How long one may take until it can take work, and how long it may not answer after that. |
| `remotes.NAME.every` | How often `check` runs, and how often a `stop` that failed is tried again. |
| `remotes.NAME.limit` | How long one of these scripts may take. |
| `remotes.NAME.tries` | After how many failed ones in a row Satelle starts no more by itself, at least 1. |
| `remotes.NAME.by` | The people and roles that may start, stop and switch it. Without it, anybody whom `people` names. |
| `remotes.NAME.labels` | The labels that each machine started from it carries. They only add work: it is given the work that names one of them, and still takes work that names none. May be left out. See "Which machine a step goes to". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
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
| `change` | Write to the agent about any request, and raise a draft of the talk as a story. Raise, revise, tag, try, move, order and hold stories, answer a gate or a step that asks a person, add, pass and withdraw an action, answer one that waits for the orchestrator and that it did not add itself, start a queue, start, stop and hold remotes and schedules, write and carry the messages of an item, and answer or decline a message to the orchestrator. It includes raising a request, and `contribute` for every story. |
| `answer` | Answer any action, also one that only the operator can, change the [running settings](#running-settings), and say yes to what `permits` asks for. |
| `manage` | Apply the substrate, which holds the settings, and on the web invite members, register services, give them another role and take them out, switch the address for mail on and off, let in or drop mail that is held, let mail go again to an address that it came back from, and connect the factory to [Slack](RUN.md#ask-a-factory-in-slack) and to [GitHub](RUN.md#connect-a-factory-to-github). Where `apply.manage` is set, also start a change of the process, and take up or decline a request for one. |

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
  `manage`. It changes the [running settings](#running-settings) all the same. No role is called `orchestrator`.
- An AI client has the rights of the person who connected it, but never `answer` or `manage`.
- A service has at most `ask` and `follow`, also when its role gives more. It has exactly these two where the factory
  describes no role. Whoever has `manage` adds it on the page Members, see "Connect a monitoring service" in RUN.md.
- Where actions are for the orchestrator first, it answers one without the mark `only you` by its right `change`. An
  answer is taken back by the same right that gives it. An action of the kind `allow` always has the mark, so it is
  answered only with the right `answer`.
- What Satelle does itself, and so what the script of a step raises or applies, needs no right.
- The ledger says with each act the role by which it was done: the first role of the person, in the order under
  `people`, that has the right. `satelle log` shows it as `ann as admin`.
- `satelle apply` by hand needs `manage` for the user name on the machine. Where the table `apply` leaves the apply to a
  workflow, the step of the story applies, and an apply in person needs `manage` beside `apply.by`.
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
service has no sign-in, and needs no role where none is described.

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
  that gives `ask`. It has no sign-in, but a key for this one factory, of which the server keeps only the hash. It puts in requests and reads what became of its own.
  Where the server takes mail, a service can be registered with an address in place of a key: it is a member at once,
  and writes by mail. A service opens no page, and is neither an AI client nor a machine. The page Members lists it with
  what it may do, how it comes in and when it last posted. It may raise a story, but adds no contributor and is not
  added as one.
- The ledger names each change with who did it, by name and without the address: `member.invited`, `member.withdrawn`,
  `member.joined`, `member.changed`, `member.left`, and `member.rekeyed` when a service got another key. An alert that is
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
  and reads what became of its own. It can neither read another item nor change, move, approve, answer or apply anything.
- Settings without roles are applied while the members of the factory are only its maker and services. With another
  member they are refused: take that one out first. The maker keeps every right, also when somebody gave them a role. A
  service that was registered with a role keeps its key, and has the two rights of a service without one.
- A service without a role keeps these two rights when the settings describe roles later, until somebody gives it a role
  or `people` names it.

### What a machine is called

What runs is shown as WHO@MACHINE, as in `coder@home`. WHO is the name of the agent, or of the gate or the command when
no agent does it. MACHINE is the short name of the machine:

- the one that `machines.toml` gives it, or the table `machines` of `satelle.toml` in a factory without that file. Each
  machine says its own with its next sign of life; until then it has none.
- without one, its full name without the parts between hyphens at the start that all machines of the factory share:
  `omarchy-ann-home` and `omarchy-ann-agents` are `home` and `agents`. A factory with one machine shows its last part.
- when two machines would have the same short name, both are shown with their full names.

### Remotes

A remote is a machine that Satelle starts when work waits, and stops when there is none. It works as any other
machine that has joined; what kind of machine it is, only the three scripts know. A factory without
`remotes.toml`, and without the table `remotes` in `satelle.toml`, starts none. "remotes.toml" has all the keys. In
`satelle.toml` the number is `most`, the time of a script is `limit`, and there is no `on`.

In `remotes.toml`:

```toml
[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
key = "WORKER_KEY"
secrets = ["BOX_TOKEN"]
limit = 2
after = "2m"
idle = "10m"
life = "8h"
silent = "15m"
every = "1m"
script_time = "5m"
tries = 3
```

In `satelle.toml`:

```toml
[secrets.WORKER_KEY]
command = "read-worker-key"

[secrets.BOX_TOKEN]
command = "read-box-token"
```

Only the machine that is prime runs the scripts, and only when the factory has joined a server. They run in the root of
the factory and are given, besides their secrets:

| Variable | What it holds |
|---|---|
| `SATELLE_REMOTE` | The ID of this one machine. The machine must have it in the environment of `satelle serve`, or it is never known as the one that was started. |
| `SATELLE_REMOTE_NAME` | The NAME of the remote. |
| `SATELLE_SERVER` | The address of the server. |
| `SATELLE_FACTORY_URL` | The git address of the factory, empty when it has none. |
| `SATELLE_REMOTE_LIFE` | `life` in seconds, so that the provider can also set an end of its own. |
| `SATELLE_REMOTE_ITEMS` | The items that it works on now, with a space between them. Empty when it has none. |
| `SATELLE_AGENT_SIGNIN_KEY` | For `start` alone: the value of `key`. |
| `SATELLE_AGENT_SIGNIN_PASS` | For `start` alone, when there is no `key`: a pass that signs in this one machine. It is good once, and for ten minutes. |

| Exit code | `check` | `start` | `stop` |
|---|---|---|---|
| 0 | The machine is there. | It was started. | It is not there any more. |
| 75 | It cannot be told: it looks again. | It was not started. | It is not stopped: it tries again. |
| any other | It is not there. | It was not started. | It is not stopped: it tries again. |

- `start` runs again with the same `SATELLE_REMOTE` when a new prime cannot know whether it was carried out. It must
  not make a second machine. `stop` passes also when nothing is there.
- **A pass.** Hand it as one line to the standard input of `satelle worker --start` on the new machine, never as an
  argument and never in the environment of that machine. The machine names its `SATELLE_REMOTE` with it, and the server
  refuses it from any other remote. The sign-in that it gives can do what one with a key for work can. It ends when
  `life` is over, also when no machine is prime, and as soon as the prime has recorded that this remote is being stopped,
  was lost or is given up. The other remotes keep theirs. While the server cannot be told, `stop` runs all the same, the
  remote does not count as ended, and both are tried again.
- **The keys are tried.** A remote has joined only when each key that it was given was tried and accepted. Until then it
  gets no step and no gate. A refused key ends it at once as failed, without waiting for `silent`, and counts for
  `tries`. `satelle status` and the ledger name the key and who refused it, and never its value. Which work needs which key
  is under [What only some work needs](MACHINES.md#what-only-some-work-needs).

  | Key | Who tries it | It is refused when |
  |---|---|---|
  | `remotes.NAME.key` | The prime, before `start` runs. | The server does not sign in with it, or it is for another factory. The machine is not started. A server that does not answer fails the start too. |
  | The pass | The server, when the machine hands it in. The prime asks for the outcome before each `check`. | It is not in use, was used, is too old, or came from another remote. |
  | `SATELLE_GIT_TOKEN` | The machine, when it clones the factory and with each repository at the same address. | Git says that the authentication failed, or a fetch is answered with 403. |
  | The variables of `agents.NAME.sign_in` | The machine, with a short question to each agent. | The program says that it is not signed in, or that the key is wrong. |

  - A remote needs no git token of its own when the factory is connected to GitHub, and the factory and its
    repositories are ticked on that page and have https addresses. Do not hand `SATELLE_GIT_TOKEN` on then: the
    machine gets its tokens from the server, and a new one when one ends. See
    [Without a git token](RUN.md#without-a-git-token).
  - A token from the server is not a key that was given, so it is not refused in the sense of this table. When the
    server gives none, the machine says why, and a remote that cannot clone the factory ends when `silent` is over.
  - A key that was not given is not refused: the machine joins, and does not get the steps that need it. The same holds
    for a git token that only reads. An agent at its limit has not refused its key.
  - The `fallback` of an agent whose key was not given does its steps there, when it works. A refused key ends the remote
    also when the agent has a fallback.
  - An agent that fails in another way has neither accepted nor refused its key. The machine tries it again each minute,
    and when `silent` is over the remote has failed, with what the agent said. A git address that is "not found" does not
    say whether the token is wrong: that remote also ends when `silent` is over, if it cannot clone the factory.
  - A key that is refused after the machine has joined takes only the steps away that need it.
- Hand the other secrets on in the environment, as `docker run --env NAME` does, and never as an argument: other programs on the
  machine can read those. What a script prints is recorded, with the values of the secrets taken out.
- A variable of `agents.NAME.sign_in` cannot also be the name of a secret. Give the secret another name, and let
  `start` hand it on under the right one.
- **A token that only reads.** The git token of a remote may be one that can fetch a repository and not push to it. Then
  nothing that runs there can push, as a tag that starts a deploy. What the right to push is needed for on any machine is
  under [What only some work needs](MACHINES.md#what-only-some-work-needs). In that repository such a machine:
  - is given every gate, and every step with a `command` and no `writes`. It is given no step of an agent, and no command
    with `writes`. Give `writes` to each command that leaves a commit or pushes by itself.
  - works only on commits that are at the git remote. Until the machine that has a commit has pushed it, the work waits.
  - gives a step or gate that left a commit all the same back as one that could not be done. The ledger holds the reason,
    and the machine keeps the commit as `refs/satelle/left/ITEM/COMMIT` until the item has ended. A machine that can push
    does the work again, and no machine that only reads is given it again for that item.
  - is shown by `satelle status` and the page Status as one that only reads, with the work that it does not get. What
    waits for another machine says the same.

  A machine started with `satelle worker --start` tries by itself whether it can push, and notices a new token within
  10 minutes. A machine whose token can neither fetch nor push gets nothing in that repository, and a remote
  that has not joined yet is ended for it.
- **Awake.** Some providers pause a machine that is quiet, and a step can be quiet for an hour. While
  `SATELLE_REMOTE_ITEMS` is not empty, `check` must do what this provider counts as activity, such as a call into
  the machine, and wake it when it is paused. Set `every` shorter than the time after which the provider pauses it. A
  machine that was paused all the same loses its step to another one.
- A remote that has a step open is at work, however quiet it is. `idle` counts from when its last one ended. One that has
  just joined has 10 seconds to get its first work, also when `idle` is shorter.
- **A number of items.** With `items` a machine is ended when it has done that many, without waiting for `idle`. With
  `items = 1` each step and each gate gets a fresh machine.
  - One item is one attempt at the work of a step or at a gate. A gate with `ask` is one item, together with its looks for
    the answer. It counts from when the machine is given it, so a machine with several places never holds more than `items`.
  - A machine that was given its number gets no more, also when it holds the same story. While a gate that it took is asked
    and not answered it stays for the looks, and `idle` counts. When it has ended by then, the next look goes to another
    machine and counts there.
  - When the machine that was started last from this remote was given its number, work that waits does not wait for `after`.
  - A machine counts for the number in force, that of `limit` in `remotes.toml` or of the running setting
    `remotes.NAME.limit`, until its `stop` has passed. With 1 the next one starts only then.
  - Such an end is not a failed one, unless the machine gave work back and finished none.
  - The ledger holds the count, and the next prime goes on with it. A machine keeps the number that its remote had when it
    was started.
- One failed when it was not started, had a key refused before it joined, did not join, no longer answered or was gone,
  or when it ended without having done a step while work waited. After `tries` in a row no more are started, and `satelle status` says why. A person who
  starts one, or switches remotes on, begins the count again.
- One is started only for work that it may take: work that names no label, work that names one of the labels of the
  remote, or work whose `label_wait` is over. Satelle does not know before a start what the new machine will lack, such as
  an agent or a tool. Work that a remote can never do names a label that the remote does not carry.
- What waits for a repository without a commit at its git remote, or for the `limit` of an agent, starts none.
- With `parallel.limit` one is started only while more machines let the factory work on more items. While the hard
  limit or the history holds the number down, none is.
- With the table `parallel` and without `parallel.limit` one is started for work that waits when no machine has a free
  place for it, up to `remotes.NAME.limit`. While the history holds the number down, none is.

### How many items a machine takes

`max_stories` says it, in two places. The number in `machines.toml` is the most, and a commit changes it. The running
setting moves within it, at once. For each machine its own value goes before the one for all machines, in both places:

| Running setting | A number in `machines.toml` | `-1` or nothing in `machines.toml` |
|---|---|---|
| none | that number | `-1` |
| a number up to that of the file | the setting | the setting |
| a number above that of the file, from before | the number of the file: the setting does not count | the setting |
| `-1` | the load decides, up to the number of the file | `-1` |

A setting above the number of the file is refused, and the refusal names the number and the file. A setting for all
machines is compared with the number for all. A machine with a lower one of its own in the file stays at that.
A changed number in the file counts from its apply. `parallel.limit`, where it is set, holds each machine down as well.

**With `-1` the load decides.** There is no highest number.

- The machine takes one more when all its places have been taken, and all measures within their limits, for the whole of
  1 minute. While a place is free it takes no more. So an idle machine offers at most one place above what it
  last worked on.
- It takes one less when a measure is past its limit for 1 minute, down to one.
- A machine that is changed from a number to `-1` goes on with at most one place more than it works on.

**With a number of at least 1** the machine takes no more than that. While its load is past a limit it takes fewer, by one
at a time and at least one, and then more again up to the number, whether its places are taken or not. This holds with and
without `parallel.limit`.

**The limits follow from the type of the machine**, and nobody sets them one by one:

| Measure | `balanced` | `dedicated` |
|---|---|---|
| CPU use, at most | 85 % | no limit |
| Free memory, at least | 10 % | 10 % |
| CPU pressure, at most | 30 | 60 |
| Memory pressure | no limit | no limit |
| Input and output pressure, at most | 10 | 10 |
| One item less, after it was past a limit for | 1 minute | 1 minute |
| One item more, after it was within all for | 1 minute | 1 minute |

A pressure is `avg10` in percent. A measure that the machine cannot read does not count.

- `balanced` is a machine that somebody also works at, or that does other things. It is the type of each machine of which
  nothing else is said.
- `dedicated` is a machine that only processes stories, such as one that a script starts. It may be loaded to the full:
  only what makes the work itself fail holds it back. New work goes to it first, see "Which machine a step goes to".

The type of a machine is the first of these that is there:

1. The running setting `machine_type` of the machine, and then the one for all.
2. `machines.NAME.machine_type` in `machines.toml`, and then `machine_type` for all there.
3. What the machine said when it joined: a worker that is started with `SATELLE_MACHINE_TYPE=dedicated` says that it is
   dedicated. See "A worker in a container" in RUN.md.
4. `balanced`.

When satelle starts, a machine begins with the number of places that it had when it stopped, if that was less
than an hour ago, and otherwise with the number of items that it still has, at least one and never more than its most.
It also begins with the items that it still has when it stopped with a number and starts with `-1`.

`serve` measures every 15 seconds, and the number changes only then, or when a setting does. When the
number falls soon after it rose, the wait for the next rise is doubled, up to 8 minutes; a rise that holds for its whole
wait sets it back to 1 minute. Work that runs is not stopped when the number falls, and one item can
always run. `satelle status` shows `max_stories` of each machine beside the number in force, as in
`max_stories dynamic, 3 in force`, then its `machine_type`, its measures, the number and why. That names the limit that
holds the machine back, as in `held back by io pressure`, and where the number began, until it moves. The page Status
shows the measures, the number and why too.

A machine that takes fewer items than its most is no limit. `machine.room_after` says how long work that is ready may
find no place before Active says that the factory is short of room.

The command of a step with `no_place` is not counted here, and starts also on a machine that is full.

```sh
satelle setting max_stories=4 "The machines have room for more"
satelle setting max_stories=-1 --machine nuc "The load of nuc decides"
satelle setting machine_type=dedicated --machine nuc "It only does stories"
```

#### Several factories on one machine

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

- `items` is the most places of the machine, at least 1. It is needed.
- `load` holds limits for all factories together. `cpu` is the most CPU use and `memory` the least free memory, and
  `pressure.cpu`, `pressure.memory` and `pressure.io` are the most pressure, all in percent from 0 to 100. A limit that is
  0 or left out does not count, nor does a measure that cannot be read. `down` is how long a measure is past its limit
  before there is one place less, and `up` how long all are within theirs before there is one more. It needs these two
  and at least one limit. With `load` the number moves between 1 and `items`, and begins after a restart as that of a
  factory does. Without it the number is `items`.
- Without the file, the machine has as many places as the factory that allows the most at that moment: the largest
  number of its factories, and not their sum. A machine with one factory so takes what that factory allows.
  Factories at `-1` take one more each while all these places are taken, and one that is full below that number rises to
  it. So the places of the machine rise only while all are taken.
- With the file, no factory at `-1` rises above `items`.
- The file is read with each measurement, so a change counts within 15 seconds. One that is wrong does not count: the last
  good one stays, or else the number follows from the factories. The log of the service and `satelle status` say what is
  wrong with it.
- A free place goes first to a factory that has work ready and holds none, then to the one that was given a place the
  longest ago. A place that nobody else has work for is free for any of them. A factory that could begin work for 30
  seconds and did not lets the others go first for 5 minutes.
- Work that runs is not stopped for another factory, nor when the number falls. Its place goes to another when it is
  free. After the service started, nothing new begins until each factory has said what still runs, for at most 30
  seconds.
- The command of a step with `no_place` takes none of these places and waits for none.
- A `satelle serve` started by hand, and the service of another user, do not share these places and are not counted.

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
moves with them. For a remote that has not come yet such a machine counts as one place. The machines of remotes count
like all others. A machine counts while it serves, may take work and lacks nothing that all work needs.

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
  - Without a hard limit it looks further than the machines that are there: up to their sum and what the remotes that are
    on could still add. So it also says whether one more machine may be started. What it holds down stays so when a
    machine joins or leaves.

An item is at work from the start of a step to the end of it, with its gates. It is not while it waits for a person, an
answer from outside or an agent, nor when its worker has stopped. One that cannot go on in the middle of its step, for
example because a secret is missing, keeps its place for a minute, also when another machine becomes prime, and then gives
it up: `satelle log` has that as `parallel.left`, with what is in the way. A task counts as one item.
The command of a step with `no_place` is not at work in this sense: it is not counted, and no number holds it back.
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
another story in the line for room, and is not urgent.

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
| `max_stories` | The most stories that a machine takes at once: a whole number of at least 1, or `-1`, which leaves it to its load. It is for each machine without one of its own. Without it `-1`. The running setting `max_stories` moves within it, see "How many items a machine takes". It counts from its apply. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `machines.NAME.max_stories` | The same for this machine, in place of the one for all. |
| `machine_type` | What a machine is for: `dedicated`, when it only processes stories, or `balanced`. `off` and an empty text mean `balanced`. It says by which limits the load is judged, see "How many items a machine takes". It is for each machine without one of its own. Without it, what the machine said when it joined counts, and else `balanced`. The running setting `machine_type` goes before it. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `machines.NAME.machine_type` | The same for this machine, in place of the one for all. |
| `machines.NAME.alias` | The short name of the machine: one word without `@`. A name that is given twice is refused. Without it the machine has none. See "What a machine is called". |
| `machines.NAME.can_run` | The roles that the machine can run, one or more of the list `can_run.roles` of the workflows. It is given only steps and gates of these roles, and hands the role of prime back unless `orchestrator` is among them. It goes before what the machine said with `SATELLE_CAN_RUN`. Without either the machine can run every role. An empty list is refused. See "Which machine a step goes to". Releases up to 2.3.270 cannot read this key and refuse the file, see "Which machine a step goes to". |
| `machines.NAME.labels` | `can_run` takes their place, and they are still read. The labels that the machine carries. They only add work: it is given the work that names one of them, and still takes work that names none. May be left out: then the machine has none. See "Which machine a step goes to". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `machines.NAME.dynamic` | Without effect, with any value: `max_stories` has taken its place. `satelle check` names it as a key to take out. |

```toml
max_stories = 6

[machines.omarchy-ann-home]
alias = "home"
max_stories = 2

[machines."nuc.lan"]
alias = "nuc"
can_run = ["tester"]
machine_type = "dedicated"
```

- NAME is the full name of the machine, in quotes when it holds a dot.
- `max_stories` and `machine_type` for all machines stand above the first table.
- A machine that the file does not name has no alias and no labels, can run what it said at its start or else every role, and has `max_stories` and `machine_type` for all.
- The file does not go together with the table `machines` of `satelle.toml`. `satelle check` and `satelle apply` refuse the
  two: keep the file, and take the table out.
- A program from before this file does not see it, and says nothing about it: it gives its machine
  no alias. So update every machine first, and add the file after that.

## remotes.toml

The remotes of the factory, a table for each: the machines that it starts and stops by itself, see "Remotes". The file
may be left out.

| Key | What it says |
|---|---|
| `remotes.NAME.check` | The script that tells whether the machine is there, and keeps it awake while it works. |
| `remotes.NAME.start` | The script that starts the machine. |
| `remotes.NAME.stop` | The script that ends it. |
| `remotes.NAME.key` | The secret that holds the private half of a key for work. Only `start` is given it. May be left out: then each machine gets a pass of its own. |
| `remotes.NAME.secrets` | The secrets that all three scripts are given. May be left out. |
| `remotes.NAME.on` | Taken over once as a running setting, and then without effect: see "Running settings". |
| `remotes.NAME.limit` | The most machines of the remote that may be there at once. May be left out: then the running setting `remotes.NAME.limit` alone says how many. |
| `remotes.NAME.items` | How many items a machine may take before it is ended, at least 1. May be left out: then their number has no limit. See "Remotes". |
| `remotes.NAME.after` | How long an item has waited for a machine before one is started for it. With `items` it does not always count, see "Remotes". |
| `remotes.NAME.idle` | How long one may have no work before it is stopped. One that has done its `items` is stopped at once, see "Remotes". |
| `remotes.NAME.life` | The longest that one may be there. Longer than `script_time`, because `stop` is started that much earlier. |
| `remotes.NAME.silent` | How long one may take until it can take work, and how long it may not answer after that. |
| `remotes.NAME.every` | How often `check` runs, and how often a `stop` that failed is tried again. |
| `remotes.NAME.script_time` | How long one of these scripts may take. |
| `remotes.NAME.tries` | After how many failed ones in a row Satelle starts no more by itself, at least 1. |
| `remotes.NAME.by` | The people and roles that may start, stop and switch it. Without it, anybody whom `people` names. |
| `remotes.NAME.labels` | The labels that each machine started from it carries. They only add work: it is given the work that names one of them, and still takes work that names none. May be left out. `SATELLE_CAN_RUN` at the start of its worker takes their place, and they are still read. See "Which machine a step goes to". |

```toml
[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
key = "WORKER_KEY"
secrets = ["BOX_TOKEN"]
limit = 2
after = "2m"
idle = "10m"
life = "8h"
silent = "15m"
every = "1m"
script_time = "5m"
tries = 3
```

- All keys but `on`, `limit`, `key`, `secrets`, `items`, `by` and `labels` are needed.
- **How many there may be.** `limit` is the most, and a commit that changes it counts from its apply. Satelle and
  whoever may start and stop machines stay within it.
  - The running setting `remotes.NAME.limit` is for having fewer for a while: `satelle setting remotes.box.limit=1 REASON`.
    One above `limit` is refused. `satelle setting remotes.box.limit= REASON` takes it back, and `limit` holds again.
  - A running setting from before that is above `limit` does not count. One that is not above it holds until it is taken
    back, also when a later commit raises `limit`.
  - Without `limit` the running setting alone says how many, and none is started until it is set.
  - A lower number stops no machine that is there. No more are started until fewer are there than it says.
  - `satelle status` and `satelle setting` say whether the number in force comes from `remotes.toml` or from a running setting.
  - A program from before this release goes by the running setting alone, so update every machine and the server first.
    A `limit` that such a program applied counts from the next apply.
- `satelle remote off` is the quick stop. It switches off every remote, and `satelle remote on` ends that. One whose
  running setting `remotes.NAME.on` is `false` stays off until that setting is changed.
- `satelle status` says for each remote whether it is on. When it is not, it says whether its setting or
  `satelle remote off` switched it off, who and when.
- The file does not go together with the table `remotes` of `satelle.toml`. `satelle check` and `satelle apply` refuse the
  two: keep the file, and take the table out.
- To move over, take the tables `remotes.NAME` out of `satelle.toml` and write them here in the same commit. `most`
  becomes `limit`, and what was `limit` becomes `script_time`. The secrets stay in `satelle.toml`.
- A program from before this file does not see it, and says nothing about it. When it applies the substrate, the factory
  has no remotes. When a newer one has applied it, an older prime starts them all the same, also those that are off,
  because it does not know running settings. So update every machine and the server first, and add the file after that.

## agents.toml

| Key | What it says |
|---|---|
| `agents.NAME.program` | The agent program: `claude`, `grok` or `agy`. A session on `grok` also reads files that git ignores, whatever the person has set in grok: Satelle sets this for its own sessions only, and leaves the settings of the person as they are. |
| `agents.NAME.model` | The model it is started with. |
| `agents.NAME.effort` | The thinking level: `low`, `medium`, `high`, `xhigh` or `max` for `claude` and `grok`, and also `none` for `agy`. Without it the level is `medium`, for every agent. It is always passed to the program, so a setting of the person or of the program does not count. A fallback has its own level. `satelle check` and `satelle apply` refuse a model whose name ends in a level of its program: instead of `model = "gemini-helium-high"` write `model = "gemini-helium"` with `effort = "high"`. A model that takes no level is shown as failing, with what its program said. A Satelle from before this key cannot read an `agents.toml` that has it, so set it once every machine runs a release that knows it. |
| `agents.NAME.family` | The family of that model, which `other_family` compares. |
| `agents.NAME.limit` | How long one session may take. |
| `agents.NAME.fallback` | The agent that takes over while the account of this one is at a usage or token limit. It also takes over on a machine where this agent is not signed in and the fallback works, for the work of that machine alone: where this agent is signed in, it does its work itself. It has no fallback itself. A gate with `other_family` does not use one of a family that did the work. |
| `agents.NAME.again` | How long after a limit for which the program names no time the agent is asked again. Without it, as long as `limit`. |
| `agents.NAME.check` | How long after its last check `serve` asks the agent a short question again. A session that did its work counts as a check. Without it the agent is asked again 6 hours after a result, and 15 minutes after a failure. Each agent is also asked when `serve` starts. An agent at its limit is not asked before the limit ends. A result counts as current for twice the time to the next question and one `limit`; after that the agent is shown as not checked lately. |
| `agents.NAME.at_once` | How many of its sessions run at once. Without it there is no limit but the machine's. |
| `agents.NAME.sign_in` | The variables the program signs in with, which are kept in its environment. On a machine started with `satelle worker --start` the program gets no other variable that looks like a secret, and none that only another agent names. |

## tools.toml

The programs that the work of the factory needs. Every machine that serves the factory looks for them by the check of the list when it
starts, when a list is applied, and after a step that could not run or a script that ended with 127, for a program that is not there.
[What a machine needs](MACHINES.md#what-a-machine-needs) has what a machine needs besides these.

- A script, or an agent that may run scripts, is not given to a machine that lacks one of them or has another version. It goes to a
  machine that has them all. When there is none it waits, and `satelle status` and the page Active say that no machine can do it.
- For a tool with the name of an agent program that `agents.toml` uses, no script is kept away. The check of the agent says whether its
  work can be done.
- `satelle status`, `satelle doctor` and the page Status name each tool that is missing and how to mend it: install that version on the
  PATH of the login shell of the machine, or run `satelle worker MACHINE --tools`, which installs it for the use of Satelle alone, in
  `.satelle/runtime/tools`. What Satelle starts for this factory finds the programs there first. No other program does.
- A machine started with `satelle worker --start` installs them by itself before it takes work. A list that is applied later it installs
  at its next start, and it gets no script until then.
- When a wrong list keeps away the script that applies commits, a person applies the mended one with
  `satelle apply --repair REASON --story ID`: see RUN.md.

| Key | What it says |
|---|---|
| `tools.NAME.version` | The version, which the check must print. |
| `tools.NAME.url` | The https address of the file. It holds no sign-in and no query. |
| `tools.NAME.sha256` | The sha256 of that file, 64 hex digits in small letters. A file with another sum is deleted and never unpacked or run. |
| `tools.NAME.bin` | The paths of its programs, when the file is a tar archive. The check runs the first. Without it the file itself is the program NAME. |
| `tools.NAME.check` | The arguments of the check. Without it, `--version`. |

```toml
[tools.gh]
version = "2.83.1"
url = "https://github.com/cli/cli/releases/download/v2.83.1/gh_2.83.1_linux_amd64.tar.gz"
sha256 = "0000000000000000000000000000000000000000000000000000000000000000"
bin = ["gh_2.83.1_linux_amd64/bin/gh"]
```

## The workflow files

A file with `name` describes one workflow. Gates, principles, queues, groups and schedules can be in any file;
`workflows`, `depends`, `epics`, `can_run`, `waiting`, `inbox` and `criteria` are each written once.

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
| `steps.NAME.command` | The script that does the step. |
| `steps.NAME.person` | The person or role that does the step. |
| `steps.NAME.question` | What that person is asked, in one line. Only for a step with `person`, and only together with `yes` and `no`. See "The question of a step". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.yes` | What follows from the answer yes, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.no` | What follows from the answer no, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.writes` | For a command: that it leaves a commit or pushes, so the step goes only to a machine that can push, see "Remotes". The patterns are not enforced on a command. For an agent: the files it may write, as patterns. What it writes elsewhere is undone, and the step fails. What came with commits of the target branch during the step stays as git merged it. When git cannot merge a file by itself that the agent may not write, the step fails, the branch goes back to where the step started, and all that was written in the step is gone. |
| `steps.NAME.commands` | The scripts the agent may run. |
| `steps.NAME.branches` | The branches that the agent of this step may choose for the story, by name or as patterns, besides the one of the repository. See "The branch of a story". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.secrets` | The secrets the command is given. |
| `steps.NAME.prime` | With `true`, only the prime does the work of this step. It waits for a place there like any other work, unless the step has `no_place`, also when the item has its place on another machine, and that place goes with it. When another machine becomes prime, that one does it, after the one before has ended what it still runs of it or `machine.work_grace` is over. Its gates are judged on any machine. Only for a step with `agent` or `command`, and not for a gate. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.no_place` | With `true`, the command of this step needs no place, for one that takes seconds. It starts on a machine that may do it although that machine is full: the number of its items, its load and pressure, `parallel.limit` and the places it shares with other factories do not hold it back, and it is not counted among them. `prime`, `labels`, tools, secrets and `groups.at_once` still hold. A machine runs one such command at a time for each factory, and the next one waits for its turn. The command may run for `steps.NAME.limit`, or for 2 minutes without one. After that it is ended, and the step could not be done, with the limit as the reason. The `needs` and `gates` of the step take a place like any other work, and so does the next step. Only for a step with `command`: the work of an agent is long and loads the machine. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.orchestrates` | With `true`, the agent of this step may act as the orchestrator. Only for a step with `agent` and `prime = true`, in a factory that sets `session.gone_after` and `session.yields_after`. See "An agent that acts as the orchestrator". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.trials` | The script of this step may raise trials of the commit of its own item and let them in where stories wait. This is the most trials that scripts raise of one commit in all, at least 1: those that ended count, those of a person do not. Without it such a script is refused. Only for a step with `command` and `prime = true`, and only with the table `trial` in `satelle.toml`. See "A trial that a script raises". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `steps.NAME.role` | The role that the step needs, from the list `can_run.roles`. The step is given only to a machine that can run it. Its gates need it too, unless they name one of their own. Without it the step belongs to `can_run.default`. See "Which machine a step goes to". Releases up to 2.3.270 cannot read this key and refuse the file, see "Which machine a step goes to". |
| `steps.NAME.labels` | `steps.NAME.role` takes their place, and they are still read. The step is given only to a machine that carries one of these labels, or to any other once its `label_wait` is over. Without it every machine may take the step. A label is one that a remote or a machine of `machines.toml` has. Its gates follow it, unless they name labels of their own. Not together with `prime`. See "Which machine a step goes to". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.label_wait` | How long the work waits for such a machine before it may also go to any other machine. Without it, or with `0s`, it waits for as long as it takes. Only with `labels`. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `steps.NAME.needs` | Gates that must have passed before the work starts. |
| `steps.NAME.gates` | Gates on the work, in order. Those in an inner list run together. |
| `steps.NAME.queue` | The queue the item then waits in. |
| `steps.NAME.pass` | The step that follows. |
| `steps.NAME.fail` | The step to go to when the work or a gate fails. Without it the item stays until it changes. |
| `steps.NAME.stuck` | The step to go to when the work or a gate could not be done. |
| `steps.NAME.hold.rounds` | The failure at which the item goes to `hold.to` and not to `fail`. |
| `steps.NAME.hold.to` | That step. |
| `steps.NAME.limit` | How long the step may take, or how long the item may wait in the queue. The time it waits for an agent at its limit does not count. For a step with `no_place` it is also the most that its command may run, counted from the start of the command, and that is 2 minutes without this key. |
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
| `steps.NAME.for` | For whom the items of a parked step wait: `person`, `orchestrator`, or `hold` when they are on hold and wait for nobody. `satelle status`, the web and the AI clients list them by it (on the web, on the screen and in `satelle status`, `hold` puts them in Waiting, and On hold has the paused ones; the page Active and the screen have those past the backlog under Next), and only `person` is counted as needing a person. Without it they are listed under a person, and the task of a schedule under the orchestrator. Whom they wait for then follows from the routes: `orchestrator` when a route onward names it in `by` or has no `by`, and `operator` when only a person may take one. With `for = "person"` it is always `operator`, whatever the routes say. `satelle check` names each parked step without `for`, with its workflow and file, and still passes. |
| `steps.NAME.answers.title` | The words of a button with which a person answers an item that waits at this step for a person, as in `[[steps.asked.answers]]`. See "The answers at a step that waits for a person". |
| `steps.NAME.answers.follows` | What follows from this answer, on one line. |
| `steps.NAME.answers.to` | Where the answer takes the item: the `to` of a route that leaves this step, also `@prior`. |
| `steps.NAME.issue_after` | How long nothing may leave this parked step, while items wait there, before that is a limit under Actions, as in `2d`. It counts from the later of two times: when an item last left the step, by any move, and when the longest waiting of those there came. A newcomer does not start the time anew. Items on hold and trials do not count. It is read from the applied version, also for items that wait already, and it moves nothing. Without it, or with `0s`, nothing is listed. Only with `park`. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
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
| `gates.NAME.agents` | The agents that read. |
| `gates.NAME.evidence` | The results that the reader is given, each as `steps.NAME` or `gates.NAME`. `steps.NAME` is the last result of the step's own work, without that of its gates. `gates.NAME` is the last result of that gate, at whichever step it ran, from each of its agents. The section Evidence of the prompt then holds these and no others, and with `[]` there is no such section. The reason of the last move is not told either. For the gate of a route, the reason given with the asked move still is. Without the key the reader is given the reason of the last move, and the last result of every step and gate. Every workflow that uses the gate must have the steps and gates named. Only for a gate with `review`. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `gates.NAME.criteria` | With `true`, each reader judges each criterion of the text. See "A verdict for each criterion". Only for a gate with `review`, and not for one with `room` nor for the one that `look.gate` names. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.combine` | With more than one agent, how many must pass: `all`, `any` or `majority`. |
| `gates.NAME.other_family` | The reader's model must be of another family than those that did the work. |
| `gates.NAME.person` | The person or role that answers. |
| `gates.NAME.orchestrator` | With `true`, the orchestrator may answer the gate too, with its reason. Only for a gate with `person`, `question`, `yes` and `no`. See "When the orchestrator may answer too". Releases up to 2.3.263 cannot read this key and refuse the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.question` | What that person is asked, in one line. Only for a gate with `person`, and only together with `yes` and `no`. See "The question of a gate". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.yes` | What follows from the answer yes, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.no` | What follows from the answer no, in one line. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.ask` | The script that puts the question outside. It runs once for each revision. |
| `gates.NAME.answer` | The script that looks for the answer. |
| `gates.NAME.every` | How long after `answer` ended it is started again, for a gate with `ask`. Without it `answer` is run at each look of `serve`, twice a second. A new question, and a restart of `serve`, look at once. |
| `gates.NAME.room` | The gate judges whether there is room for one more story at the step that `waits` names. It is told which stories finished within this length of time, up to now. See "A gate that judges the room". |
| `gates.NAME.limit` | How long the gate may take, counted from when it was asked. After that it could not be done. |
| `gates.NAME.agent_wait` | The same for each agent of the gate by itself: how long it may be waited for in all, in one stay at the step, while it is at its limit. After that it could not judge, which is no failure. The gate of a route counts anew for each move that is asked for. Where the step has `agent_wait` too, the one that ends first counts. Only for a gate with `agents`. |
| `gates.NAME.secrets` | The secrets its scripts are given. |
| `gates.NAME.role` | The role that the gate needs, from the list `can_run.roles`. Without it the gate needs that of its step. See "Which machine a step goes to". Releases up to 2.3.270 cannot read this key and refuse the file, see "Which machine a step goes to". |
| `gates.NAME.labels` | `gates.NAME.role` takes their place, and they are still read. The gate is given only to a machine that carries one of these labels, or to any other once its `label_wait` is over. Without it the gate follows its step. Not for a gate with `person`, nor for the one that `look.gate` names. See "Which machine a step goes to". A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `gates.NAME.label_wait` | The same as `steps.NAME.label_wait`, for the `labels` of the gate itself. Only with `labels`. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `gates.NAME.carry` | A pass stands for a later revision that makes the same change. |
| `gates.NAME.carry_paths` | With `true`, a yes stands for a later revision of the same item in which the files that `when.paths` matches are changed in the same way, whatever else has changed. Only for a gate with `person` and `when.paths`. See "When a yes stands for a later revision". A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
| `gates.NAME.when.category` | The gate is skipped, on the record, unless the item has this category. |
| `gates.NAME.when.tag` | The same for a tag. |
| `gates.NAME.when.repository` | The same for the repository of the item. |
| `gates.NAME.when.paths` | The same for the changed files. |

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
  question of a step with `person` is shown in the same way.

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

### Which machine a step goes to

The `machine_type` of the machines gives the order, see "How many items a machine takes". A new step or gate goes to a
`dedicated` machine while one that may take it has a free place, by its `max_stories` and its load. When none has, a
`balanced` machine gets it at once. Among machines of one type, the one with the most free places gets it. So the machines
that are there for stories are filled before the one that you sit at.

- What only one machine may do goes there, whatever its type: a step with `prime`, work whose label only that machine
  carries or whose role only that machine can run, and a gate that must run where its item is held.
- Nothing waits for a machine that is not there. A remote is started only when no machine that is there has room, and
  its machine then counts by its own type like any other. Let its script start the worker with
  `SATELLE_MACHINE_TYPE=dedicated`, or it is `balanced`.
- A new commit has to be at the git remote before another machine can work on it. While it is being sent and a dedicated
  machine has a free place for the work, the work waits for that. If it cannot be sent, a balanced machine that has the
  commit gets the work.
- Work that runs stays where it is. The next step or gate of an item that a balanced machine had goes to a dedicated one
  with a free place.
- The command of a step with `no_place` needs no free place, so it goes to a dedicated machine also when that is full.
- The `answer` of a gate with `ask` is looked for on the prime where it can be, whatever its type.

What a machine can run comes before all of this. The factory lists its roles once, in one file of `.satelle/workflows`. A
step or a gate names the role that it needs, and a machine can run some of them:

```toml
[can_run]
roles = ["orchestrator", "worker", "tester"]
default = "worker"

[gates.tests]
command = "tests"
role = "tester"
```

| Key | What it says |
|---|---|
| `can_run.roles` | The roles of the factory, each one word without a comma. Satelle knows only `orchestrator`, the one that hands out the work. All others are names that the factory chooses. Needed in the table. |
| `can_run.default` | The role of this list that work belongs to when neither its gate nor its step names one. Needed in the table. |

In `machines.toml`:

```toml
[machines."nuc.lan"]
can_run = ["tester"]
```

Here `nuc.lan` gets the gate `tests` and nothing else. It is kept free for tests.

- A machine that a script starts has a new name each time. So it says its roles itself: start its worker with
  `SATELLE_CAN_RUN=tester`, or with several, `SATELLE_CAN_RUN=tester,worker`. Where `machines.toml` names roles for that
  machine, those count. A remote has no such key, and its script sets the variable.
- A machine without either can run every role, and gets all work as before. Only one that was given roles is limited.
- A gate that names no role needs that of its step, and one of a route that of the step that the item is at. A look for the
  answer of a gate with `ask` needs the role of that gate.
- The list and its default are those that are in force, also for a story that began under an earlier version. Work whose role
  the list no longer has belongs to the default.
- A machine that has roles without `orchestrator` hands the role of prime back, as `satelle hand-back` does. While no other
  machine can be prime it stays prime, and still takes only the work of its roles. When it is given `orchestrator` later,
  `satelle join` or a new start of its worker takes the role up again. `orchestrator` gives no right: the person of the
  machine needs `manage` to lead.
- Only the prime does the work of a step with `prime`, the gate of `look`, the work of an item with no repository, and the
  command that applies the substrate. So where the prime has `can_run` without the default role, let these name a role that
  it has, such as `orchestrator`. Otherwise they wait.
- A schedule with `on = "machine"` gives a task only to a machine that has the roles of all the work of its workflow, with
  the gates of its routes.
- `satelle check` fails for a role of a machine, a step or a gate that is not in the list. It passes for a role that no
  machine has yet, because a machine can say its roles at its start.
- A worker whose `SATELLE_CAN_RUN` names a role that is not in the list gets no work, and `satelle status` says which role
  it is.
- `satelle status` says what each machine can run. Work that no machine there can run waits, and it says for which role:
  `waits for a machine that can run tester`.
- Releases up to 2.3.270 cannot read `can_run` and `role` and refuse the file, and do not know `SATELLE_CAN_RUN`. The first
  one that has them is the first whose `satelle status` calls the machine that hands out the work orchestrator. Set the keys
  only when every machine and the server run it.

`can_run` and `role` take the place of labels, which can only add work and keep no machine for one kind of it. The keys
`labels` and `label_wait` are still read, and what follows still holds for them. `satelle check` names `can_run` where a
file has them. Work that names both a role and labels goes only to a machine that suits both.

A label is what a step requires of a machine. Of machines that can run its role, each may take every step that names
none. A step that needs something special, such as a sign-in of a person, names a label for it, and goes only to a
machine that carries that label: a remote, or a machine of `machines.toml`. So a heavy step runs in a sandbox, and what
needs the sign-ins of a person stays on that person's machines. In `remotes.toml`:

```toml
[remotes.box]
labels = ["heavy"]
```

In `machines.toml`:

```toml
[machines."nuc.lan"]
labels = ["signer"]
```

In a workflow:

```toml
[steps.build]
command = "build"
gates = ["test", "signed"]
labels = ["heavy"]
label_wait = "30m"

[gates.signed]
command = "signed"
labels = ["signer"]
```

Here `build` and its gate `test` go to a machine from `box`, and after half an hour to any other machine too. The
gate `signed` waits for a machine with the label `signer`, which is `nuc.lan`. Both machines also take all work that names
no label.

- A machine that was started from a remote carries the labels that its remote had then, and no others. Applying other
  labels does not change a machine that is there.
- Any other machine carries the labels that `machines.toml` gives to its full name, and none without them. Applying other
  labels changes them at once.
- The labels of a machine only add work, whether it was started from a remote or not, also when it is prime. It takes work
  that names one of them, work that names none, and work whose `label_wait` is over.
- What a machine lacks still keeps work from it: an agent, a tool, a secret, a repository or the right to push. See
  [What a machine needs](MACHINES.md#what-a-machine-needs).
- A gate that names no labels has the labels and the `label_wait` of its step. It need not go to the same machine. The
  gates of a route follow the step that the item is at. `needs`, a gate with `room` and both scripts of a gate with `ask`
  are gates like any other.
- `label_wait` counts from when the prime first looks for a machine for this one attempt and no machine with the label
  takes it. Time in which `parallel` holds the item back before that does not count. The prime keeps it in memory: with a
  new prime, or when `serve` is started again, it begins anew.
- The work of a step with `prime`, the gate of `look`, and the command that applies the substrate never leave the prime, and
  so take no labels. A gate of a step with `prime` may name them.
- In the task that a schedule with `on = "machine"` gives each machine, a step or gate that has labels needs a
  `label_wait` too. See "Schedules".
- `satelle status` names the labels of each machine, and says for work that waits which label it waits for.
  `satelle check` fails for a label that no machine and no remote has.
- The `answer` of a gate with `ask` needs such a machine at each look. While a person takes days to answer, a remote can be
  started for it again and again. Put such a gate at a step of its own, without labels.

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
| `queues.NAME.issue_after` | How long nothing may leave the queue, while items wait in it, before that is a limit under Actions, as in `4h`. It counts from the later of two times: when a task last took items from the queue, and when the longest waiting of those there came. A newcomer does not start the time anew. It starts no task. Without it, or with `0s`, nothing is listed. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |

A task of an earlier release that carries stories of several repositories and has not begun is ended by itself. Its
stories wait in their queue again, and the ledger says why. A machine or server of an earlier release does not know that
end and goes on showing the task as open, so update all of them.

### Schedules

A schedule starts a task because time has passed, and not because a story was raised. Satelle has none of its own.

| Key | What it says |
|---|---|
| `schedules.NAME.workflow` | The workflow that the task takes. |
| `schedules.NAME.every` | How often, as in `6h` or `30m`. A schedule has either this key or `at`. |
| `schedules.NAME.at` | The time of day, as in `03:30`. The task then runs once a day. |
| `schedules.NAME.zone` | The time zone of `at`, as in `Europe/Berlin` or `UTC`. It is required with `at`, and refused with `every`. |
| `schedules.NAME.on` | `factory`: the task is done once for the factory, on a machine that the prime chooses. `machine`: each machine that serves has a task of its own, which is done there and on no other machine. |
| `schedules.NAME.repository` | The repository in which the task works. |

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
step with `prime` either. Its steps and gates need no label. Labels hold for such a task too, and no
other machine can do it: a step or gate that names labels has a `label_wait`, after which a machine that carries none of
them does its own. `satelle check` and `satelle apply` refuse what does not fit.

When a run is due:

- With `every`, that long after the last run began, and the first time that long after the commit was applied that
  brought the schedule or changed it.
- With `at`, once each day at that time in its zone. On a day on which a change of the clock skips that time, the run
  comes earlier or later by what the clock skips. A time that comes twice on a day counts once.
- A run that falls due while the one before still goes is left out, also when that one is parked. The next one comes at
  the next time after its end.
- When no machine served for a while, one run is made for all that were missed.
- A machine that serves for the first time has its first run as soon as one is due.
- A machine that has not served for longer than `machine.work_grace` has its open run left out, once nothing of it is
  under way. So has one that has left the list of machines, see [Sign a machine in](RUN.md#sign-a-machine-in). That is
  not a failure. The machine has a run again when it serves again.

With a server, a run begins only when the server holds the record that it was made. So a machine that is cut off starts
none that the next prime would make again.

**Nothing to do.** The script of the first step writes `nothing` on the first line of the file `SATELLE_ANSWER` and
ends with 0. The task then ends there: no gate is asked, no other step is taken, and its reason is the last line that
the script wrote. An agent gives the same word as `answer` in its verdict. The lists of the web and `satelle story ls`
leave such a task out. Its address, `satelle story show` and the ledger still have it. An empty file, or `done`, goes on
as usual. Any other word means that the step could not be done. A task whose first step has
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

`satelle status` and the screen show each schedule with its last run, how that ended, and when the next is due. The page
Schedules shows each with when the next is due, and its view has every run that ended. [RUN.md](RUN.md) says how one is started now or put on hold.

### An agent that acts as the orchestrator

Without more, the agent of a step can do one act, `satelle raise`. With `orchestrates = true` at its step it can do what
an orchestrator session can, so that work goes on while no session is there. Mostly that is the first step of a workflow
that a schedule starts:

```toml
[steps.steward]
agent = "steward"
skill = "steward"
prime = true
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
| `requests.talk.agent` | The agent of `agents.toml` that a member talks a request through with, on its page. When it is at its limit, or is not signed in on the machine that answers, its `fallback` answers. Without the table `requests.talk` the page has no field for it. A program from before this key cannot read the file: set it only when every machine and the server run a release that knows it. |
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

- One word gets one answer, from the prime. `at_once` of the agent counts the talk too. The talk runs beside the steps of
  the request and does not move it. Each word, answer and change of a draft is in the ledger of the request.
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
- When the prime stops before the agent has answered, or the agent is at its limit, the word is given to it again. When
  the agent fails, the talk says so, and the member can write again.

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

1. An urgent story, or a task that carries one.
2. A task that carries items.
3. An item that has left the step at which it waits.
4. A new one.

Within each, with `depends.passes`, the item goes first that holds the most others back. It holds back every story that
waits for it by the tag of `depends`, and every story that waits for one of those, through the whole chain. A task holds
back what waits for the stories it carries. Of those that hold back as many, the one that has waited longest is first.
An item that was passed over `depends.passes` times goes before those that hold more back, so none waits without end.
The number is the factory's: without it, within each the item that has waited longest is first.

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
A story that was let in is not judged again. An answer that was given in an outage of the server counts only when the
facts are still the same.

One story is judged at a time, in the order of `satelle order ID...`, and then the oldest first. A story is in that line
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

The gate judges against the branch of the repository as it is then, and not against the story's own branch. It is told
which stories finished since the last look, which wait beside this one, and which wait for it. It gives one of the
answers in `look.to`, a reason, and the IDs of the stories that made it so. An answer that keeps the story where it is
changes nothing else. A look that could not be done, or that gave another answer, keeps the story too, and says why.
`satelle status` shows the age and the last look of each waiting story, and the page of a story shows the whole of it.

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
| `tags` | A list of words, for the same use. The one of `depends` names a story to wait for. Others can be changed later, see "Tag stories" in [Running a factory](RUN.md). |
| `repository` | The NAME under `repositories` that the work is done in. Without it the item has a folder of files. |
| `source` | Where the story came from, in free words, such as `slack`. No rule reads it. Without `source` and `source_name` the lists show the way in which it was raised, and by whom. A revision without the two keys keeps what was said. |
| `source_name` | The name there, such as the channel, the ticket or the person. With both `source` and `source_name` the item [can be answered](RUN.md#write-with-whoever-asked) before any message came in: `source` is then the way, and `source_name` whom it goes to. |
| `link` | The address there. A revision without it keeps the one that was given. Two stories of a file can have the same one: only [a request](RUN.md#ask-for-something-in-plain-words) is compared by it. |

## What a script is given

A script runs in the worktree of the item, at the revision it is for. An item with no repository has a folder of
files. These variables are set, and those that do not apply are empty or missing:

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
| `SATELLE_GATE` | The gate, when the script is one of a gate. |
| `SATELLE_ATTEMPT` | The number of the attempt. |
| `SATELLE_REVISION` | The revision that is judged or worked on: a commit, or the hash of the files. |
| `SATELLE_REPOSITORY` | The path of the repository, not its name. |
| `SATELLE_BASE` | The name of the branch that the story started from: the one of the repository, or the one that was chosen for the story. Land on it, publish it, and open a pull request against it. The local branch of that name may be behind the remote. |
| `SATELLE_BASE_COMMIT` | The commit to compare with, as in `git diff "$SATELLE_BASE_COMMIT...HEAD"`. For a gate it is the base of the story. For the work of a step it is the newest commit of the branch, which is also the one to take in. Without a remote it is a commit of the local branch. |
| `SATELLE_BRANCH` | The branch of the story. |
| `SATELLE_CARRIES` | The items that a task carries, with a space between them. |
| `SATELLE_CARRIED_REVISIONS` | Their revisions, in the same order. |
| `SATELLE_SEND_BACK` | A file for a task's step: each line, `ID REASON`, sends that item back as failed. It counts only when the script passes. |
| `SATELLE_TAKE_ALONG` | A file for a task's step: each line, `ID REASON`, names an item to take along. It counts only when the script ends with 0. An item that waits in a queue, and that no task carries, then leaves its queue and is carried by this task. An item that a task carries, that waits in no queue, or that is of another repository or branch than the task is not taken along. The step passes all the same, and its result in the ledger holds each item with its reason, and why one was not taken along. An item that was taken along is in `SATELLE_CARRIES` from the next script on, and at the end of the task `steps.NAME.carried` holds for it as for the others. When the task of a schedule ends at a step that is no end, or at an end without `carried`, what it took along goes back to its queue. Use it only when every machine and the server run a release that knows it: an older one does not see that the item was taken. |
| `SATELLE_ANSWER` | For the gate of `look`: a file for the answer on its first line, and after it the IDs of the stories that made it so. For a gate with `room`: a file for `room` or `above`, which can be left empty. For the command of the first step of a task that a schedule started: a file for `nothing` or `done`, which can be left empty. See "Schedules". It counts only when the script passes. |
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
| `SATELLE_GIT_SIGNIN` | On a machine that was started with `satelle worker --start` and `SATELLE_GIT_TOKEN`: a folder, removed when the command ends, from which Satelle signs git in for the command. It is for Satelle itself: a script calls git as usual, and neither reads nor prints what is in it. |

Each secret that the step or gate lists is a variable of its own name. When the factory names any secret, a variable
whose name looks like one (token, secret, key, password, credential) is taken out of the environment.
`GIT_CONFIG_KEY_` with a number stays, because it names a setting of git.

The script of a secret runs in the root of the factory with `SATELLE_SECRET`, the name of the secret, and prints the
value. The commands an agent runs also find `SATELLE_SESSION`, the session they are in.

An agent of a step or a gate may run `"$SATELLE" raise`, which tells the orchestrator of a blocker or a limit and prints the
ID of the action. The work of the agent goes on:

```sh
"$SATELLE" raise limit --mends "a faster disk" "The tests take an hour"
```

It is about the item that the agent works on. See [What holds the factory back](RUN.md#what-holds-the-factory-back). An
agent that may run only listed scripts needs one in `steps.NAME.commands` that calls it. A script of a step or gate that
Satelle runs itself may not raise one.

The script of a step may run `"$SATELLE" story new FILE`, which prints the ID, and `"$SATELLE" story revise ID FILE`.
With `"$SATELLE" request` it [asks in plain words](RUN.md#ask-for-something-in-plain-words). All of them work in
the same way on every machine: the prime makes the record, and the command waits for its answer. When no prime answers
within two minutes, or the machine cannot fetch the applied commit, the command ends with 75, and the script passes
that on, so that the step is tried again. With `set -e`, `id=$("$SATELLE" story new FILE)` does so.
On the machine that was prime when the server went away the act is kept until it is prime again: the command prints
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
machine first and the server after that: an older machine gives its work no attachments and sets no such variable.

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
  agent is given what it said.
- The settings of the review, the agent and the skill are those of the commit that the item is on.
- `passed` hands the action to the operator, when there is room under `actions.at_once`. Until then `satelle status`
  and the pages do not count it.
- `failed` ends the action of a step, and the step runs again with the action and the reason: a script in
  `SATELLE_REFUSED` and `SATELLE_REFUSED_REASON`, an agent among its facts. When the step has been refused as often as
  `refusals` says in one stay, its action waits for the orchestrator instead. A move begins a new stay, and an answer of
  the operator does not. Refusals of all kinds count together.
- `failed` for an action that `satelle ask` made, and `cannot` for any, let it wait for the orchestrator at once. What
  the orchestrator does then is in "Actions for the operator" in [Running a factory](RUN.md).
- When the agent is at its limit, or is not signed in on the machine that does the review, its `fallback` reviews. At a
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
| any other | It failed: `fail` | It failed: `fail` | The answer is no: `fail` |

What the script prints is the reason: the last line when it passed, and the last 40 lines otherwise. A script of a
secret that ends with anything but 0, or prints nothing, could not read it.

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
is then the one that is checked out, and it must be on that branch too. An agent's session is refused. This keeps apart what
satelle can tell apart, and is no wall against a program of the same user that hides what it is.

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
