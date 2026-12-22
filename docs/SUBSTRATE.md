# The files of a factory

A factory's substrate is the `.satelle` folder of its repository:

    .satelle/satelle.toml      the machine, the repositories, the people and the secrets
    .satelle/agents.toml       the agents
    .satelle/tools.toml        the tools that a started machine installs
    .satelle/workflows/*.toml  the workflows, gates, queues and rules, in as many files as wanted
    .satelle/scripts/          the scripts that those files name, each executable
    .satelle/skills/NAME.md    the text given to an agent, or to a cold reader

`satelle check` judges the folder as it is. In a factory, or in the worktree of one of its stories, it also names each
open item that would lose an agent or a repository it still needs, and fails. `satelle apply` puts the committed folder
in force, and checks this again. Both refuse a key that is not on this page. A length of time is written `90s`, `15m`,
`2h` or `5d`. NAME stands for a name the factory chooses.

## satelle.toml

| Key | What it says |
|---|---|
| `name` | The name of the factory. |
| `machine.items` | How many items this machine works on at once, at least 1. An item that only waits for a person or for an answer from outside takes no place. A free place goes first to a task that carries items, then to an item that has left the step at which it waits, then to a new one, and within each to the one that has waited longest. |
| `machine.pressure.cpu` | No new item is taken while the CPU pressure of the machine, `avg10` in percent, is above this. |
| `machine.pressure.memory` | The same for memory. |
| `machine.pressure.io` | The same for input and output. |
| `machine.load.cpu` | The most CPU use of the machine, in percent. See "How many items a machine takes". |
| `machine.load.memory` | The least free memory, in percent. |
| `machine.load.pressure.cpu` | The most CPU pressure, `avg10` in percent. |
| `machine.load.pressure.memory` | The same for memory. |
| `machine.load.pressure.io` | The same for input and output. |
| `machine.load.down` | How long a measure stays past its limit before the machine takes one item less. |
| `machine.load.up` | How long all stay within their limits before it takes one item more. |
| `machine.change_wait` | How long `satelle serve` waits for what runs to end before it goes on as a new program that cannot take it over. What still runs then is stopped, and the new program starts it again. Without it, or with `0s`, it waits until all has ended. It does not count for a program that takes over what runs. |
| `machine.follow_prime` | With `true`, a machine that is not prime installs the release that the prime runs, when that one is newer, and goes on as it. Without it nothing is installed by itself. A program from before this key cannot read it: see "Take a new release" in RUN.md. |
| `repositories.NAME.path` | Where the repository is, from the root of the factory. |
| `repositories.NAME.branch` | The branch its stories start from. |
| `repositories.NAME.url` | The git address that a machine started with `satelle worker --start` clones it from when `path` is not there. It holds no sign-in. A program from before this key cannot read the file: set it only when every machine runs a release that knows it. |
| `repositories.NAME.secrets` | The secrets that the work of this repository may use. |
| `people.NAME` | The roles of the person with that name: the user name on the machine, or the name of the sign-in on the web. A person who is not named here only looks on the web. |
| `secrets.NAME.command` | The script that prints the secret. NAME is the variable that a script finds it in. |

| `remotes.NAME.check` | The script that tells whether the machine is there, and keeps it awake while it works. See "Remotes". |
| `remotes.NAME.start` | The script that starts the machine. |
| `remotes.NAME.stop` | The script that ends it. |
| `remotes.NAME.key` | The secret that holds the private half of a key for work. Only `start` is given it. |
| `remotes.NAME.secrets` | The secrets that all three scripts are given. May be left out. |
| `remotes.NAME.most` | How many of these machines may be there at once, at least 1. |
| `remotes.NAME.after` | How long an item has waited for a machine before one is started for it. |
| `remotes.NAME.idle` | How long one may have no work before it is stopped. |
| `remotes.NAME.life` | The longest that one may be there. Longer than `limit`, because `stop` is started that much earlier. |
| `remotes.NAME.silent` | How long one may take until it can take work, and how long it may not answer after that. |
| `remotes.NAME.every` | How often `check` runs, and how often a `stop` that failed is tried again. |
| `remotes.NAME.limit` | How long one of these scripts may take. |
| `remotes.NAME.tries` | After how many failed ones in a row Satelle starts no more by itself, at least 1. |
| `remotes.NAME.by` | The people and roles that may start, stop and switch it. Without it, anybody whom `people` names. |

### Remotes

A remote is a machine that Satelle starts when work waits, and stops when there is none. It works as any other
machine that has joined; what kind of machine it is, only the three scripts know. A factory without the table
`remotes` starts none. A program from before these keys cannot read the file: set them only when every machine of the
factory runs a release that knows them. All keys but `secrets` and `by` are needed.

```toml
[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
key = "WORKER_KEY"
secrets = ["BOX_TOKEN"]
most = 2
after = "2m"
idle = "10m"
life = "8h"
silent = "15m"
every = "1m"
limit = "5m"
tries = 3

[secrets.WORKER_KEY]
command = "read-worker-key"

[secrets.BOX_TOKEN]
command = "read-box-token"
```

Only the host that is prime runs the scripts, and only when the factory has joined a server. They run in the root of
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

| Exit code | `check` | `start` | `stop` |
|---|---|---|---|
| 0 | The machine is there. | It was started. | It is not there any more. |
| 75 | It cannot be told: it looks again. | It was not started. | It is not stopped: it tries again. |
| any other | It is not there. | It was not started. | It is not stopped: it tries again. |

- `start` runs again with the same `SATELLE_REMOTE` when a new prime cannot know whether it was carried out. It must
  not make a second machine. `stop` passes also when nothing is there.
- Hand secrets on in the environment, as `docker run --env NAME` does, and never as an argument: other programs on the
  machine can read those. What a script prints is recorded, with the values of the secrets taken out.
- A variable of `agents.NAME.sign_in` cannot also be the name of a secret. Give the secret another name, and let
  `start` hand it on under the right one.
- **Awake.** Some providers pause a machine that is quiet, and a step can be quiet for an hour. While
  `SATELLE_REMOTE_ITEMS` is not empty, `check` must do what this provider counts as activity, such as a call into
  the machine, and wake it when it is paused. Set `every` shorter than the time after which the provider pauses it. A
  machine that was paused all the same loses its step to another one.
- A remote that has a step open is at work, however quiet it is. `idle` counts from when its last one ended.
- One failed when it was not started, did not join, no longer answered or was gone, or when it ended without having done a
  step while work waited. After `tries` in a row no more are started, and the page and `satelle status` say why. A person who
  starts one, or switches remotes on, begins the count again.
- What waits for a repository without a commit at its git remote, or for the `limit` of an agent, starts none.

### How many items a machine takes

Without the table `machine.load` a machine takes `machine.items`. With it, the number moves by one at a time between
1 and `machine.items`, where it starts. The table needs `down`, `up` and at least one limit, from 0 to 100; a limit
that is 0 or left out does not count. It does not go together with `machine.pressure`, which can refuse even the first item.

`serve` measures every 15 seconds, and the number changes only then. A measure that has a limit and cannot be read
counts as past it. When the number falls soon after it rose, the wait for the next rise is doubled, up to 8 times `up`; a rise that
holds for its whole wait sets it back to `up`. Work that runs is not stopped when the number falls, and one item can
always run. `satelle status` and the page of the factory show the measures, the number and why.

```toml
[machine]
items = 4

[machine.load]
cpu = 85
memory = 10
pressure = { cpu = 40, io = 20 }
down = "1m"
up = "3m"
```

## agents.toml

| Key | What it says |
|---|---|
| `agents.NAME.program` | The agent program: `claude`, `grok` or `agy`. |
| `agents.NAME.model` | The model it is started with. |
| `agents.NAME.family` | The family of that model, which `other_family` compares. |
| `agents.NAME.limit` | How long one session may take. |
| `agents.NAME.fallback` | The agent that stands in while the account of this one is at a usage or token limit. It has no fallback itself. A gate with `other_family` does not use one of a family that did the work. |
| `agents.NAME.again` | How long after a limit for which the program names no time the agent is asked again. Without it, as long as `limit`. |
| `agents.NAME.check` | How long after its last check `serve` asks the agent a short question again. A session that did its work counts as a check. Without it the agent is asked again 6 hours after a result, and 15 minutes after a failure. Each agent is also asked when `serve` starts. An agent at its limit is not asked before the limit ends. A result counts as current for twice the time to the next question and one `limit`; after that the agent is shown as not checked lately. |
| `agents.NAME.at_once` | How many of its sessions run at once. Without it there is no limit but the machine's. |
| `agents.NAME.sign_in` | The variables the program signs in with, which are kept in its environment. On a machine started with `satelle worker --start` the program gets no other variable that looks like a secret, and none that only another agent names. |

## tools.toml

A machine started with `satelle worker --start` installs these programs, the agent programs among them, before it takes work,
and finds them first on its PATH. On other machines the owner installs them. A list that is applied later comes with the next start.
A script, or an agent that may run scripts, is not given to a machine that could not install one of them. For a tool with the name of an
agent program that `agents.toml` uses, only the work of those agents is kept away.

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

A file with `name` describes one workflow. Gates, queues and groups can be in any file; `workflows`, `depends`
and `waiting` are each written once.

| Key | What it says |
|---|---|
| `name` | The name of the workflow. |
| `start` | Its first step. |
| `waits` | The step at which its stories wait for a place and for the stories they depend on. Without it that is `start`. See "An inbox before the backlog". |
| `stuck` | Where an item goes when a step could not be done, unless the step says otherwise. |

### Steps

| Key | What it says |
|---|---|
| `steps.NAME.agent` | The agent that does the step. A step has at most one of agent, command and person. |
| `steps.NAME.skill` | The skill the agent is given. |
| `steps.NAME.command` | The script that does the step. |
| `steps.NAME.person` | The person or role that does the step. |
| `steps.NAME.writes` | The files the agent may write, as patterns. |
| `steps.NAME.commands` | The scripts the agent may run. |
| `steps.NAME.secrets` | The secrets the command is given. |
| `steps.NAME.needs` | Gates that must have passed before the work starts. |
| `steps.NAME.gates` | Gates on the work, in order. Those in an inner list run together. |
| `steps.NAME.queue` | The queue the item then waits in. |
| `steps.NAME.pass` | The step that follows. |
| `steps.NAME.fail` | The step to go to when the work or a gate fails. Without it the item stays until it changes. |
| `steps.NAME.stuck` | The step to go to when the work or a gate could not be done. |
| `steps.NAME.hold.rounds` | The failure at which the item goes to `hold.to` and not to `fail`. |
| `steps.NAME.hold.to` | That step. |
| `steps.NAME.limit` | How long the step may take, or how long the item may wait in the queue. The time it waits for an agent at its limit does not count. |
| `steps.NAME.when.category` | The step is skipped unless the item has this category. All that `when` names must fit. |
| `steps.NAME.when.tag` | The same for a tag. |
| `steps.NAME.when.repository` | The same for the repository of the item. A task has the repository of what it carries. |
| `steps.NAME.when.paths` | The same for the changed files: one of them fits one of these patterns. |
| `steps.NAME.end` | An item that comes here has ended. |
| `steps.NAME.park` | An item that comes here is set aside, until it is moved. |
| `steps.NAME.carried` | At the end of a task: `pass` or `fail` for the items it carries, or `queue` to put them back. |

### Routes

A `[[route]]` is a move that is asked for with `satelle move`.

| Key | What it says |
|---|---|
| `route.from` | The steps it leaves. `*` is every step that is neither an end nor parked. |
| `route.to` | The step it goes to. `@prior` is the step that a parked item came from. |
| `route.by` | The people and roles that may take it. Without it anybody may. |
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
| `gates.NAME.agents` | The agents that read. |
| `gates.NAME.combine` | With more than one agent, how many must pass: `all`, `any` or `majority`. |
| `gates.NAME.other_family` | The reader's model must be of another family than those that did the work. |
| `gates.NAME.person` | The person or role that answers. |
| `gates.NAME.ask` | The script that puts the question outside. It runs once for each revision. |
| `gates.NAME.answer` | The script that looks for the answer. |
| `gates.NAME.every` | How long after `answer` ended it is started again, for a gate with `ask`. Without it `answer` is run at each look of `serve`, twice a second. A new question, and a restart of `serve`, look at once. |
| `gates.NAME.limit` | How long the gate may take, counted from when it was asked. After that it could not be done. |
| `gates.NAME.secrets` | The secrets its scripts are given. |
| `gates.NAME.carry` | A pass stands for a later revision that makes the same change. |
| `gates.NAME.when.category` | The gate is skipped, on the record, unless the item has this category. |
| `gates.NAME.when.tag` | The same for a tag. |
| `gates.NAME.when.repository` | The same for the repository of the item. |
| `gates.NAME.when.paths` | The same for the changed files. |

### Queues

| Key | What it says |
|---|---|
| `queues.NAME.workflow` | The workflow of the task that takes the waiting items on together. |
| `queues.NAME.start` | Who starts it: `auto`, `orchestrator` or `person`. |
| `queues.NAME.by` | With `start = "auto"`, the people and roles that may start it with `satelle start` before `min` or `wait` is reached. Without it anybody may. |
| `queues.NAME.min` | How many items must wait. |
| `queues.NAME.max` | The most that one task carries. |
| `queues.NAME.at_once` | How many of its tasks may be open. |
| `queues.NAME.wait` | How long to wait for more items. |

### Which workflow, which order, which load

| Key | What it says |
|---|---|
| `workflows.default` | The workflow of a story that no rule fits. |
| `workflows.rule.category` | A `[[workflows.rule]]` fits a story that has all it names. The first that fits is taken. This is the category. |
| `workflows.rule.tag` | The tag. |
| `workflows.rule.repository` | The repository. |
| `workflows.rule.workflow` | The workflow of the stories it fits. |
| `depends.tag` | With `after`, a story tagged `after:ID` waits for that story at the first step of its workflow, or at the one that `waits` names. |
| `depends.met_by` | The ends that end the wait. |
| `groups.name` | The name of a group of steps that is shown as one. |
| `groups.steps` | Its steps. |
| `groups.busy` | The number of items from which it is shown as busy. |
| `groups.over` | The number of items from which it is shown as over. |
| `groups.at_once` | How many items one machine works on at these steps at once. Without it there is no limit but the machine's. |

### How many stories may wait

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

### Another repository for a story

`satelle story revise` can give a story another repository while the story is still at its first step, or, with
`waits`, until it leaves the step named there. The story then starts afresh there, in the workflow that fits by the
applied rules. Its branch in the earlier repository is kept. A held story that would come straight to the step where
stories wait needs a place there.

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

[steps.returned]
park = true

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
so a story that is not sound cannot be let in. `satelle status` and Needs You list the held stories: who raised each,
by what, how long ago, what its gates said, and what it waits for.

Until a story leaves `backlog` it can be revised. One that is revised after it was let in goes back to `start`, to be
judged and let in again. A story that later work sent back to `backlog` has left it, and stays there when it is revised.

`satelle check` refuses a workflow in which a step can be reached both around the step that `waits` names and from it.
So held stories need a parked step of their own when another one has a route straight into later work, and with several
steps before the backlog a story is sent back from there to the first of them.

## What a script is given

A script runs in the worktree of the item, at the revision it is for. An item with no repository has a folder of
files. These variables are set, and those that do not apply are empty or missing:

| Variable | What it holds |
|---|---|
| `SATELLE` | The program itself. |
| `SATELLE_FACTORY` | The root of the factory. |
| `SATELLE_ITEM` | The ID of the story or task. |
| `SATELLE_TITLE` | Its title. |
| `SATELLE_STORY` | A file with its text. |
| `SATELLE_CATEGORY` | Its category. |
| `SATELLE_TAGS` | Its tags, with a space between them. |
| `SATELLE_WORKFLOW` | Its workflow. |
| `SATELLE_VERSION` | The version of the applied workflows it is on. |
| `SATELLE_STEP` | The step it is at. |
| `SATELLE_GATE` | The gate, when the script is one of a gate. |
| `SATELLE_ATTEMPT` | The number of the attempt. |
| `SATELLE_REVISION` | The revision that is judged or worked on: a commit, or the hash of the files. |
| `SATELLE_REPOSITORY` | The path of the repository, not its name. |
| `SATELLE_BASE` | The branch of the repository that the story started from. |
| `SATELLE_BRANCH` | The branch of the story. |
| `SATELLE_CARRIES` | The items that a task carries, with a space between them. |
| `SATELLE_CARRIED_REVISIONS` | Their revisions, in the same order. |
| `SATELLE_SEND_BACK` | A file for a task's step: each line, `ID REASON`, sends that item back as failed. It counts only when the script passes. |
| `SATELLE_MOVE_BY` | For a gate on a route: who asked for the move. |
| `SATELLE_MOVE_TO` | The step the move goes to. |
| `SATELLE_MOVE_REASON` | The reason given for it. |

Each secret that the step or gate lists is a variable of its own name. When the factory names any secret, a variable
whose name looks like one (token, secret, key, password, credential) is taken out of the environment.

The script of a secret runs in the root of the factory with `SATELLE_SECRET`, the name of the secret, and prints the
value. The commands an agent runs also find `SATELLE_SESSION`, the session they are in.

## What an exit code means

| Exit code | A step's command, or a gate's `command` | `ask` | `answer` |
|---|---|---|---|
| 0 | It passed. | The question is asked. | The answer is yes. |
| 75 | It could not be done: `stuck` | It could not be asked: `stuck` | There is no answer yet. It looks again. |
| any other | It failed: `fail` | It failed: `fail` | The answer is no: `fail` |

What the script prints is the reason: the last line when it passed, and the last 40 lines otherwise. A script of a
secret that ends with anything but 0, or prints nothing, could not read it.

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
