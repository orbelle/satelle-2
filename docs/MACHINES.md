# Factories on machines of your own

Satelle works on the machines that you give it. It judges their load and starts less when they are busy. It does not
own, rent or repair them. This page says what a factory costs a machine, what to set, and how to tell a busy machine
from a broken one. [What a machine needs](#what-a-machine-needs) is the one list to set a machine up by.
[Running a factory](RUN.md) has the commands, and [The files of a factory](SUBSTRATE.md) has every key.

## From one machine to several

**One machine.** Start here: see [One machine](RUN.md#one-machine) and [The service](RUN.md#the-service). It is enough
for as long as work that is ready finds a place.

**Several machines.** A second one is worth it when `satelle status` often shows work that is ready and has no place,
and gives the load as the reason, or when somebody works at the first one and it is slow for them. It does not help while
stories wait for an agent at its limit, for a person or for another story. See
[Sign a machine in](RUN.md#sign-a-machine-in) and [Make another machine a worker](RUN.md#make-another-machine-a-worker).

**Machines that are started when needed.** They are worth it when places are short only now and then, or when heavy steps
should stay off the machines of people. Each start costs the time to clone the repositories and to install the tools, so
they do not pay for a few short steps. Satelle starts, stops and replaces them when the factory names a command for that: see
[A pool of machines](SUBSTRATE.md#a-pool-of-machines). Without one, whoever runs the factory does it. Either way the machine
is given a key for work, with which it joins. See
[A worker in a container](RUN.md#a-worker-in-a-container).

## What a machine needs

This is what a machine must have before it joins a factory and is given work. It is the same for a machine of a person, a
container and a machine that a script started. Only who provides it differs: the
[worker image](RUN.md#a-worker-in-a-container), for one, brings the programs of the first table. A factory that stays on
one machine and joins no server needs neither the sign-in nor a git remote.

### What every machine needs

| Need | What it has to be |
|---|---|
| System | Linux or macOS, on amd64 or arm64. The worker image is there for `linux/amd64` alone. |
| `satelle` | A [release](RUN.md#install-a-release), where the user finds programs. The install script needs curl or wget, and sha256sum or shasum. |
| git | 2.39 or later. |
| `/bin/sh` and `ps` | `ps` must know `-o lstart=`, which some small systems leave out. Linux must have `/proc`. Without these no step and no gate can be started. |
| Certificates | The usual certificate authorities, for https to the server, to git and for downloads. |
| A user | One with a home folder that it can write, and a temporary folder on a disk, see "Memory and disk" below. Satelle keeps what belongs to the user in `~/.config/satelle`, or under `XDG_CONFIG_HOME`, and refuses a place inside a factory. |
| A disk | A local one that takes file locks, and no network drive. It holds the factory, its repositories and a worktree for each item. The temporary folders of the runs need room on a disk too, see "Memory and disk" below. |
| Sign-in to the server | One of these: a person confirms it in the browser, for `satelle login URL` or `satelle login --device URL`; or a key. With a key the clock must be within one minute of the server's. See [Sign a machine in](RUN.md#sign-a-machine-in). |
| Access to git | It clones and fetches the factory and each repository without a question. The address holds no sign-in: git asks its own credential helper, or uses an ssh key. A machine started with `satelle worker --start` needs neither for the git server of its factory when it is given `SATELLE_GIT_TOKEN`, or when the server gives it its git tokens, see [Without a git token](RUN.md#without-a-git-token). An address for ssh needs the ssh client, which the worker image does not have, and the server of git must be known to it. A repository without a git remote is worked on by the prime only. |
| Addresses that it reaches | The server, over https unless it is on the machine itself; the hub, whose address the server names; and the git addresses of the factory and its repositories. Nothing has to come in. |

On each machine that was started with `satelle worker --start`, Satelle gives `SATELLE_GIT_TOKEN` to git. It goes over
https and only to the host of `SATELLE_FACTORY_URL`, and no credential helper is needed for it. A repository at another
server needs an access of its own. While the variable is set, the server is not asked for a token. On a machine that was
not started so, the variable does nothing for git: give git its access yourself.

**Memory and disk.** Measured are the figures under [What loads a machine](#what-loads-a-machine), and the size of the
worker image, see [In a container service](RUN.md#in-a-container-service). The least memory and the least disk that a
machine needs were not measured. The clones, the tools, a worktree for each item at once, and what the agents and the
commands use come on top of the image.

Each run of a step or a gate has a [temporary folder](SUBSTRATE.md#what-a-script-is-given) of its own, which is removed
when it ends. It is on the disk of the temporary folder of `satelle serve`. When that one is in memory, it is on that of
`/var/tmp`, or else on that of the cache folder of the user. That disk needs room for the most that one run writes
there, times the runs at once. As one sample, with an empty build cache and 4 processors: building `satelle` took up to
227 MB there, and building and running one of its Go tests up to 262 MB. The build cache is not in these
figures. Programs must be allowed to start from that disk, because build tools run what they built there. When no such
disk is found, the folders are in memory and take from that of the machine: `satelle doctor` says so.

### What the machine check asks for

Every machine that takes work needs all of this, but for the agents, which only some machines need. It is checked on each
machine in the same way, whoever started it, before it gets its first step or gate and again while it works: see
[Check a machine](RUN.md#check-a-machine). A machine that lacks a part of its check gets no step and no gate at all, also
none that could do without it, until a later check passes. Three kinds of parts are different:

- An agent that fails, or whose program is missing, keeps away the steps and gates of that agent, where its `fallback` does
  not answer either, and nothing else.
- A repository other than that of the factory that is not there, or whose git remote cannot be read or takes no push, keeps
  away the steps and gates of its items, and nothing else. The repository of the factory, the one whose path is the root of
  the factory, is needed for all work.
- A check that the factory names in `checks` keeps away only the steps and gates that it names.

A tool that is only for some work is no part of the check: see [What a machine can do without](#what-a-machine-can-do-without).

The agents are a part of the check on a machine without roles, and on one with a role that has a step or gate which calls an
agent. A machine that has roles, none of which has such work, is asked for no agent: none has to be installed or signed in
there, and it is given no work of an agent. [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to) says
what counts as such work. All other parts are the same for it.

| Part of the check | What it has to be |
|---|---|
| Each program of [tools.toml](SUBSTRATE.md#toolstoml) without `secrets`, `repositories` and `workflows` | In the version that is named there, on every machine, also when it is the program of an agent. When such a program is missing, only the work of its agents is kept away. |
| Each agent of [agents.toml](SUBSTRATE.md#agentstoml), where a role of the machine has work of any agent, or the machine has no roles | Its program is installed and signed in, by a person or with the variables of `agents.NAME.sign_in`, reaches the addresses that it calls, and answers a short question. An agent at its usage limit passes. One that fails for any reason keeps only its own work away: where its `agents.NAME.fallback` answers, the fallback does that work, and where it does not, the machine gets none of it. One that cannot run a command of a step passes too, and only steps with `commands` are kept from it there: see [Check a machine](RUN.md#check-a-machine). |
| Each repository of the factory | It is there, and its git remote takes a push. That is tried with `git push --dry-run`, which changes nothing. A token that only reads is not enough. A repository without a git remote has no push to try, but on a machine that `satelle worker --start` started it fails. The repository of the factory is needed for all work. Any other one that fails keeps away only the steps and gates of its items. |
| The script of `machine.check` | It exits with 0, where the factory names one. It is the place for what no file of the factory names, such as docker, a browser or a database: see [A check of the factory's own](SUBSTRATE.md#a-check-of-the-factorys-own). |
| Each check of `checks` in `satelle.toml` | Its script exits with 0. Where it does not, only the steps and gates that the check names are kept away, and nothing when it names none: see [Checks that only some work needs](SUBSTRATE.md#checks-that-only-some-work-needs). |

### What a machine can do without

These are no part of the check. The table says what follows when one is missing.

| Need | What a machine without it does not get |
|---|---|
| The right of its person in the factory: `manage` to `lead`, `change` to `work`, `contribute` to `own` | Without `manage` it is never prime. With `contribute` alone it gets only the work of stories that its person contributes to, and no secret. With less it gets no work. See [Sign a machine in](RUN.md#sign-a-machine-in). |
| A program of [tools.toml](SUBSTRATE.md#toolstoml) with `secrets` | Only a machine that can read one of these secrets needs it. Without it that machine gets no step and no gate that names that secret, and all other work. `satelle status` names the program and how to mend it. |
| A program of [tools.toml](SUBSTRATE.md#toolstoml) with `repositories` or `workflows` | A step or gate of an item whose repository or whose workflow the program names. It gets all other work. `satelle status` and `satelle doctor` name the program, how to mend it and what it is for. The two keys are set only once every machine runs a release that knows them, since an earlier one cannot read them. |
| `user.name` and `user.email` of git | No work is kept away, but a script that commits or merges fails. `satelle doctor` names what is not set. The worker image has both. |
| `tar`, and `xz` for an archive that is packed with it | Satelle cannot install a tool that comes as such an archive. Until the tool is there in another way the machine check fails. |
| For [the service](RUN.md#the-service): systemd of the user or launchd, a login shell that says its PATH, and leave to start at boot | Without systemd or launchd the service cannot be set up, and `satelle serve` does all the work. Until the login shell says its PATH, the service works for no factory. Without the leave it starts only when the user signs in, and may end with the session. |
| For [a limit of memory for one run](SUBSTRATE.md#how-much-memory-a-run-takes): one of two ways. Either Linux 5.7 or later with cgroup v2 and the accounting of swap, a systemd of the user that is given the memory controller, and `busctl` and `systemctl` on `PATH`. Or Linux 5.3 or later whose `/proc/PID/smaps_rollup` has `Pss_Anon`, `Pss_Shmem` and `SwapPss` | Without both, a run starts without the limit that is set, be it `run_memory` or the `memory` of a step or a gate. `satelle status` and `satelle doctor` say so with the reason. It is looked at again within a minute. A container or a sandbox has most often no systemd of the user: there Satelle counts the memory of the run itself, and [a run can pass its limit by a little](SUBSTRATE.md#how-much-memory-a-run-takes) before it is ended. |
| ssh to the machine without a password | Nothing. Only `satelle worker MACHINE` needs it, to set the machine up. |
| The address of the releases: GitHub, or the one in `SATELLE_RELEASE_BASE` | Nothing, as long as its release can read the applied commit. Only the install, `satelle update` and `machine.follow_prime` need it. A machine whose release is too old for that commit gets no work until it has a newer one. |
| A folder of the program `satelle` that the user can write, on a file system that takes hard links | The same as in the row above: `satelle update` and `machine.follow_prime` change nothing and say why. The install script needs no hard link. |
| A port that can be reached from outside | Nothing. It is there only for whoever asks [whether a worker is well](RUN.md#whether-a-worker-is-well), where `SATELLE_HEALTH_PORT` is set. |

### What keeps a secret from an agent

On Linux Satelle keeps what `satelle serve` and the scripts with a secret hold from the agents: see
[From whom a secret is kept](SUBSTRATE.md#what-a-script-is-given). A machine has to allow three things for it:

| What it has to allow | What follows without it |
|---|---|
| Landlock: Linux 5.19 or later with Landlock switched on, and, in a container, a profile that lets a program call `landlock_create_ruleset`, `landlock_add_rule` and `landlock_restrict_self` | An agent can read the environment of a script, a step or a gate with a secret that runs beside it. |
| The call `prctl(PR_SET_DUMPABLE)` | A script can read `satelle serve`. |
| A program file `satelle` that belongs to the user of `satelle serve`, on a file system that lets its mode be changed, and a lock file in `~/.config/satelle/program`, or under `XDG_CONFIG_HOME`. Programs of one user that share the file `satelle` need the same such folder. | A script can read `satelle serve` in the moment in which it hands over to a new program. |

Where Landlock and one of the other two are missing, an agent can read `satelle serve` like a script. Work goes on in any case. `satelle status` then lists
the machine under "machines lack" with "agents kept from secrets" and the call or the file that was refused. It is looked at
again within a minute.

An action `agents kept from secrets: missing` says that no work stops, and what can be read on which machine:

- When only Landlock is refused, it is raised only where the work of the machine names a secret that the machine can read. It
  then says that an agent there can read the environment of a script, a step or a gate with a secret that runs beside it. In
  a factory with one machine, a secret that was not tried yet counts as one that can be read.
- When one of the other two is refused, it is raised whatever the work of the machine is. It says that a script there can read
  `satelle serve`, or that an agent can where Landlock is refused too.

An action `secret NAME: missing` is raised for a machine whose work names a secret that it cannot read. See
[What holds the factory back](RUN.md#what-holds-the-factory-back) for both.

Two more things are not looked at, and open `satelle serve` to a script, but not to an agent: that `satelle serve` runs as
root, and that `/proc/sys/fs/suid_dumpable` is 1.

On a machine with Landlock an agent, and all that it starts, cannot gain rights through `sudo` or another program that runs
as its owner, cannot mount, and cannot look into a process that it did not start itself, such as with a debugger. A script
of a step or gate still can.

### A container with several factories

A container that is given [several factories](RUN.md#several-factories-in-one-container) keeps them apart with the same means,
and starts only where all of this is allowed. Otherwise it ends, and names the call that was refused:

- **Landlock**: Linux 5.19 or later with Landlock switched on, and a profile that lets a program call `landlock_create_ruleset`,
  `landlock_add_rule` and `landlock_restrict_self`.
- **The calls `prctl(PR_SET_NO_NEW_PRIVS)` and `prctl(PR_SET_DUMPABLE)`.**
- **A home folder that the user can write**, in which the folder `factories` is made.

It needs no root and no added rights. Do not start it as root or as a privileged container: that is not looked at, and such
a container has other ways to its disk and its processes.

From Linux 6.2 on, a factory also cannot empty a file of another. Before that it can do so by the path of the file, but it cannot
read it. No script in such a container, also none of a step or gate, can mount, or gain rights through `sudo`.

### What the factory itself names

What one factory needs beyond this stays in that factory, and is not listed here:

- **The programs of [tools.toml](SUBSTRATE.md#toolstoml)**, and the addresses that they come from. They are parts of the
  machine check, but for those with `secrets`, which only a machine that can read one of these secrets needs, and those with
  `repositories` or `workflows`, which only the work of these needs.
- **The programs of `secrets.NAME.command`**, with a sign-in of their own where they need one. A machine on which one gives
  nothing gets no step and no gate that names this secret. That also holds when it gives nothing only as the command of a
  step or gate starts, and until the secret has been read there again. `satelle status` names the machine and the secret.
- **What the scripts call and no file of the factory names**, such as docker, a browser, a database or an address. Where
  every machine must have it, the script of `machine.check` looks for it. Where only some steps or
  gates need it, a check of `checks` names them and looks for it on each machine. A workflow that only some machines are to
  do stands only in a role that these have. Where only some stories need it, a tag of `offers.tag` names it at the story,
  and a script of `offers.scripts` looks for it on each machine. See
  [Checks that only some work needs](SUBSTRATE.md#checks-that-only-some-work-needs) and
  [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).
- **A load that can be read.** Satelle reads it in `/proc`, so on Linux alone. A measure that cannot be read does not
  count, so where none can, no limit holds the machine back. Give such a machine a number with `max_stories`, or it takes
  one more each time that all its places have been taken for a while. See
  [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes).

### What Satelle does by itself

`satelle worker --start` is given `SATELLE_SERVER`, `SATELLE_FACTORY_URL`, `SATELLE_FACTORY`, which the worker image sets,
and a key in `SATELLE_AGENT_SIGNIN_KEY`. The table under
[A worker in a container](RUN.md#a-worker-in-a-container) says what each is. From there on it does this, and nobody sets it
up beforehand:

1. It signs in, clones the factory and joins it. It hands the role of prime back, unless `lead` is among the roles
   that it was given with `SATELLE_CAN_RUN` or in `machines.toml`: then it can lead while whoever made its key has the
   right `manage`. Each of these is tried again until it works. Without `SATELLE_GIT_TOKEN`, and where git is not signed in
   otherwise, it asks the server for a token each time that git needs one, from this first clone on. See
   [Without a git token](RUN.md#without-a-git-token).
2. It clones each repository that has `repositories.NAME.url`, and installs the programs of `tools.toml`, in up to three
   attempts. What is still missing then fails the machine check, or keeps only the work of its agents away when it is the program of
   agents, or only the work of its `repositories` and `workflows` when it names some. A repository other than that of the
   factory that is still missing keeps only the work of its items away, and is cloned at the next start.
   `satelle serve` goes on trying to install the programs.
   What Satelle installed there before is removed first. A program with `secrets` is not installed in this step.
3. It goes on as `satelle serve`, so it needs no service. It records for the agent programs that they may trust the folders
   in which they work.
4. It runs the machine check, and takes work only once that has passed. An agent that fails keeps only its own work
   away, and so does a repository other than that of the factory.
5. It installs a list of `tools.toml` that is applied later while it runs, without a restart. It stays joined, and what
   runs on it goes on. It takes new work once the machine check has passed, which a missing program
   of agents, or one with `repositories` or `workflows`, does not hinder.
   A program with `secrets` it installs once it has read one of them, also when that is later,
   and before it takes work that names that secret.

It does not install `satelle` or git, and signs no agent program in. It gives git no access but the tokens of the server.
It installs an agent program only when `tools.toml` lists it.

## What a session leaves in the home of an agent program

An agent program writes files of each session below the home of its user. Satelle removes those of its own sessions 7 days
after the session started, or after the time in [`machine.sessions_kept`](SUBSTRATE.md#satelletoml): of steps, gates and
talks, and of the questions that check an agent. A session that still runs keeps its files until it has ended. `satelle serve`
looks for them every minute, and so finds also what a session left that was cut off, or that ended while it did not run.

**How a session of Satelle is told from one of a person.** Not by its folder, its title or its age. Before Satelle starts a
session, it writes a record of it in `.satelle/runtime/left`, with the ID of the session and the home that the program uses.
Only what bears the ID of such a record is removed. Everything else stays as it is: each session of a person, also one that
was opened in the folder of the factory, and each session from before the first start of a release that writes these records.

These are the places, looked at with claude 2.1.358, grok 2.0.25 and agy 1.6.4. `ID` is the ID of the session.

| Program | Home | What goes |
|---|---|---|
| `claude` | `~/.claude`, or `CLAUDE_CONFIG_DIR` | `projects/FOLDER/ID.jsonl`, `projects/FOLDER/ID`, `file-history/ID` and `session-env/ID`. Of a session that was cut off also `sessions/PID.json`, which names the ID, and `sessions/PID.*.key`. |
| `grok` | `~/.grok`, or `GROK_HOME` | `sessions/FOLDER/ID`, and in `agent-host` the entries `sessions/ID`, `session-leases/ID.lock`, `session-writers/ID.lock` and `last-heads/ID.json`. The log `agent-host/daemon-logs/daemon-PID-*.log` when it names this session and no other, with the `daemon-PID-*.remote-settings.json` and the `memtrace/SECONDS-PID.jsonl` of the same daemon. The lines with this ID in `sessions/FOLDER/prompt_history.jsonl`; every other line stays. |
| `agy` | `~/.gemini/antigravity-cli` | `conversations/ID.db` with its `-wal` and `-shm`, `brain/ID` and `presence/ID.lock`. The log is not written there: Satelle has it written into `.satelle/runtime/sessions`, and removes it at the same time. |

`claude` and `grok` are given the ID by Satelle. `agy` makes its own, and says it in the first line of its output.

A checkout or a worktree of Satelle has a folder of its own in `projects` of claude, and in `sessions` and
`agent-host/projects` of grok. It goes when the checkout or worktree is gone and the last session in it is removed, and only
when nobody else has a session or a prompt there. A reader on grok starts in a folder of its own, `start` in the folder of its
run, which goes in the same way as a checkout. The files in `agent-host/projects` of grok name no session, so they stay
for as long as the worktree does. In the folder of the factory and in a repository they always stay.

**What stays because it cannot be told whose it is:**

- `agy`: the files `implicit/*.pb`, about 230 bytes each, whose name is not that of a session. And what a session left that
  was cut off before its first line of output, because its ID is not known.
- `claude`: a file of `shell-snapshots` that a session left which was cut off. It names no session.
- `grok`: a daemon log that names several sessions. And the log, the `remote-settings.json` and the trace of a daemon that
  was cut off before its log named the session, because they name no session.
- What the sessions of a program share: its databases, common logs and lists of folders.

What cannot be removed stops no work. The log of `satelle serve` names it once, with the reason, and it is tried again every
minute.

To go on with a session of Satelle by hand, fork it, as with `claude --resume ID --fork-session`: the original goes.

## What loads a machine

Tests, builds, browsers, databases and containers load a machine, and several of each run at once when several stories
do. The agents do not: a session mostly waits for an answer. What an agent starts, such as a build or a test run, is
load like any other.

These figures are from a factory at work, on a laptop with 4 cores, 8 threads and 32 GB of memory:

| What | Measured |
|---|---|
| An agent session, 4 looked at, 147 to 336 seconds old | at most 2 s of processor time each, and 180 to 195 MB of memory for the agent program |
| A build of one Go program, `satelle`, with an empty build cache | 24 s, with 95 s of processor time: 4 threads on average |
| One browser without a window, with an empty page | 15 processes, about 350 MB together |
| One Postgres container of the tests | about 70 MB when quiet, 125 MB at work |
| The test check of a story, with about no other one beside it | 191 s, the median of 82 |
| The same with about one other beside it | 301 s, the median of 74 |
| The same with about two | 394 s, the median of 10 |
| The same with three or more | 611 s, the median of 17 |
| A finished story, the median of 182 | 39 min of agent sessions and reviews, 10 min of commands and tests |
| The service with all that it started, over 56 hours | 3.3 of the 8 threads on average |
| Why the number of stories at once changed, 796 times in 3 days | 748 times the load, 43 the history, 5 the hard limit |

So a test check took three times as long beside three or more others. More at once is not always more in an hour.

How they were taken:

- The times are from the start to the finish of each step and gate in the ledger, over three days in December 2026. The
  number beside a test check is the mean number of other test checks that ran on the same machine during it.
- The processor time of the service is `cpu.stat` of its control group, divided by the time since it started. A service
  can work for more than one factory, so this is not what one story costs.
- The sessions are from `ps`, the build from `time`, the container from `docker stats`, and the browser from `Pss` in
  `/proc/PID/smaps_rollup`, which counts shared memory once.
- They are one sample of one machine, and other work ran beside the build and the sessions. They show proportions and
  promise nothing.

Take your own in the same way: `satelle log --json` has the time of each start and finish, `docker stats` the
containers, and `systemctl --user status satelle` the processor time and memory of the service on Linux.

## What to set, in this order

Change one thing, and watch it for a day before the next.

1. **The most stories of a machine.** `max_stories` is how many a machine takes at once. With `-1`, and where nothing
   is set, written or said, the load decides: a machine begins with one, and takes one more only while all its places
   are taken and it is within the limits of its load. Leave it so at first, and give a number to a machine that shall
   never take more. `max_stories` in `machines.toml` is the most, for all machines or as `machines.NAME.max_stories`
   for one, and the running setting moves within it. A machine that a script starts has no name beforehand, so it says
   its number itself: start its worker with `SATELLE_MAX_STORIES=1`. `machines.toml` and the running setting go before
   it. A program from before cannot read `machines.toml` with this key: update every machine, then the server, and
   only then write it. `parallel.limit` is the most of the whole factory. With the table `parallel` in `satelle.toml`
   you may leave it out: then each machine that joins adds its own places. See [Change how much
   runs](RUN.md#change-how-much-runs).
2. **The type of a machine.** A machine takes fewer items while it is busy, with a number as with `-1`. `machine_type` says
   by which limits: `server` for a machine that only processes stories, and `balanced`, which holds where nothing is
   said, for one that you also use.

   | Limit | `balanced` | `server` | Past it |
   |---|---|---|---|
   | at most this use of the processors | 85 % | no limit | one story less after 1 minute |
   | at most this CPU pressure | 30 | 60 | one story less after 1 minute |
   | at most this io pressure | 10 | 10 | one story less after 1 minute |
   | at least this free memory | 30 % | 10 % | at once: no new work at all |
   | at most this memory pressure | 10 | 20 | at once: no new work at all |
   | at most this much of the swap in use | 50 % | 80 % | at once: no further story |
   | no memory disk fuller than this | 80 % | 80 % | at once: no further story |
   | at most this load for each processor, only with `-1` | 2 | 4 | at once: no further story, and one less after 1 minute |

   Without new work at all it also begins no next step, until its memory has been within the limits for 1 minute, see
   [When a machine is short of memory](SUBSTRATE.md#when-a-machine-is-short-of-memory). Without further stories those
   that have a place there go on, and one begins when none has, see [When a machine is held
   back](SUBSTRATE.md#when-a-machine-is-held-back).

   It takes one more after 1 minute within them all, or at its next measurement when it is idle and full, see
   [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes).

   ```sh
   satelle setting machine_type=server --machine nut "It only does stories"
   ```

   `machine_type` in `machines.toml` says it for all machines, and `machines.NAME.machine_type` for one. A machine that a
   script starts has no name beforehand, so it says its type itself: start its worker with
   `SATELLE_MACHINE_TYPE=server`. See [How many items a machine
   takes](SUBSTRATE.md#how-many-items-a-machine-takes).

   `server` was called `dedicated` before, and `dedicated` is still read as `server`. Write `server` only once every
   machine and the server of Satelle run a release that knows it, see [Change how much
   runs](RUN.md#change-how-much-runs).
3. **Give way where somebody works.** On Linux what a factory starts gives way to your other programs from the start, and
   `satelle service install --give-way on` turns that on again where it was turned off. It does not reach containers
   that Docker starts: only the limits above keep those down. See
   [A machine that you also work at](RUN.md#a-machine-that-you-also-work-at).
4. **Several factories on one machine.** The service shares the places of the machine among its factories. How many there
   are is for the user of the machine to say, in `~/.config/satelle/machine.toml`:

   ```toml
   items = 4

   [load]
   cpu = 85
   memory = 10
   down = "1m"
   up = "3m"
   ```

   Without the file the factory that allows the most decides for all. See
   [Several factories on one machine](SUBSTRATE.md#several-factories-on-one-machine).

   The same file can limit the memory of each run, with `run_memory = "8G"` above the table `load`. A run that goes above it
   ends alone, and the machine goes on. The factory can set it too, with `run_memory` in `machines.toml`, and the lower one
   counts. A step or a gate that runs a script can have a lower limit of its own, with `memory` in the workflows. Without
   any of them there is no limit. See
   [How much memory a run takes](SUBSTRATE.md#how-much-memory-a-run-takes).
5. **What each machine can run.** A file of `.satelle/workflows` gives each role of the factory the list of its workflows,
   in `can_run.roles`:

   ```toml
   [can_run.roles]
   lead = ["request"]
   builder = ["delivery", "infra"]
   tester = ["measure"]
   ```

   `machines.NAME.can_run` in `machines.toml` gives a machine one or more of these roles. It then gets only the work of their
   workflows, with all steps and gates, but for a gate that a role lists by its name: that goes only to machines with such
   a role, see [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).
   So a machine can be kept for one workflow:

   ```toml
   [machines.nut]
   can_run = ["tester"]
   ```

   A machine that a script starts has no name beforehand, so it says its roles itself: start its worker with
   `SATELLE_CAN_RUN=tester`. A machine without either gets the work of every workflow. One whose roles lack `lead`
   hands the role of prime back. What only the prime may do it does whatever its roles are. Releases up to 2.3.290 cannot
   read roles that list workflows. The first one that can is the first whose `satelle help` says at `check` that each
   workflow has to be in a role. Update every machine and the server first, and only then write them. See
   [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to). There is also how a machine leaves a workflow
   to other machines for a time, with `machines.NAME.leaves`. A factory with an
   earlier form leaves it as in
   [From one role for a step to lists of workflows](SUBSTRATE.md#from-one-role-for-a-step-to-lists-of-workflows) or
   [From labels to can_run](SUBSTRATE.md#from-labels-to-can_run).

   The machine that hands out the work has the role `lead`, and the others are workers. `orchestrator` means the agent or
   the person that decides for the factory. As the role of a machine it is still read, and counts as `lead`. Write `lead`
   only once every machine and the server run a release that knows it: with an earlier one, a machine that has it alone
   hands the lead back.

## How a busy machine shows

| Sign | Where to look first | It is busy and not broken when |
|---|---|---|
| Tests that fail only now and then | `satelle log ID`: did the check pass and fail for the same revision? `satelle log ID --json` names the revision of each run. | other checks ran at that time, and it passes when nothing runs beside it. Of 532 tested revisions in the factory above, 15 had both results. |
| Checks that run out of time | `satelle log ID`: the reason says `the limit of 20m ran out`. Compare it with `gates.NAME.limit` or `steps.NAME.limit`, and with how long the check took before. | the same check is well within its limit when it runs alone. When other work ran beside it, a machine with `max_stories = -1` takes fewer items by itself for as long as that limit, and `satelle status` names the item and the check. With a number, lower `max_stories` there. See [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes). |
| Memory moved to disk, and everything slow | `satelle status` on that machine: `free memory`, `memory pressure`, `swap`, `memory disk` and `io pressure` under `load`. For another machine, open its row on the page Status, at Load. | the machine says `short of memory`, takes no new work, and takes it again when what runs has ended. Or it says `held back: swap` or `held back: memory disk` and takes no further item, while those that it has go on. When that comes again and again, lower `max_stories` there. |
| `address already in use` | `satelle log ID`: the reason of the check names the port. Then see what else ran on that machine. | it passes when it runs again. The test asks for a fixed port, or lost a race for one: see the next part. Of 99 test checks that did not pass in the factory above, 4 said this. |
| Work that is ready does not start | `satelle status`: the row of each machine says how many items it takes, of how many, and why. | the reason is a limit of the load. With `machine.room_after` set, the page Active says "short of room". |
| The load is held back by `cpu pressure`, although the processors are not all in use | `satelle status` on that machine: the reason under `load`. | the reason names no processor quota. When it does, the quota is used up and not the machine: see below. |

A processor quota that is used up looks like a machine that is full, because the kernel counts the wait for the quota as
cpu pressure. The reason under `load` tells them apart when `cpu pressure` is above its limit:

- **It says "the processor quota of its service holds it back (processors: 3)".** The quota was used up since the
  measurement before. It gives 3 processors, and other programs may still find free ones.
- **It names only the pressure and its limit.** No quota that Satelle can read held the service back since then, so the
  processors themselves are short.

Fewer items run in both cases, because the quota is a true limit of the work. A higher quota or less work gives more
places, and a higher `max_stories` does not. `systemctl --user cat satelle` shows a `CPUQuota` that was set on the service.
Satelle reads the quota on Linux with cgroup v2. Elsewhere the reason never names one.

It is broken and not busy when it also fails with nothing beside it, when `satelle status` lists something under
"machine check not passed" or "machines lack", or when `satelle doctor` names a fault. More room does not help then. Only
the line "agents kept from secrets" stops no work: see
[What keeps a secret from an agent](#what-keeps-a-secret-from-an-agent).

A longer limit hides a busy machine and does not mend it. First let fewer items run there, and then look at the limit.

### When a machine that leads is overloaded

A machine that leads works for its factories also when it has no item. Two signs show that this alone is too much for it.
`satelle status` on that machine says them, and so does the page Machines in the opened row, at Load:

- **Its memory holds it back**: "short of memory", with the free memory and its limit.
- **Its processor quota held it back**: the share of the periods since the measurement before in which the quota was used
  up, and how many processors it gives.

One such line is only a busy moment. The lead is overloaded when one of them comes again and again, also while few items
run there. Then divide its factories over more boxes, or make the box larger.

Which factory to move is said by what each of them uses. On a machine that works for more than one, `satelle status` has a
line for each factory, by its name, with the memory and the processors that it uses. In a
[container with several factories](RUN.md#several-factories-in-one-container) that is `satelle status` of the container,
and `satelle worker --in N status` has the two signs. The page of a factory says at Use how much of the machine this
factory uses, and how much the others use together, and names none of them.

- The memory is that of the measurement, and the processors are the average since the measurement before. So they are
  not known at the first one.
- To a factory counts all that its steps, gates, agents, checks and scripts of a secret started, also what left their group
  of processes. In a container with several factories its own `satelle serve` counts too.
- "satelle itself and what cannot be told apart" is the rest. In [the service](RUN.md#the-service) one `satelle serve` works
  for all factories, so it stands there, with the git commands that it calls itself.
- What another service starts for a run, such as a container of Docker, is in none of these lines.
- What cannot be read is said to be not known. The use is read on Linux only, and the limit of memory and the processor
  quota only with cgroup v2.

## What factories and stories share

The files of each story are in a worktree of their own. The machine is not divided. Apart from the load, all stories of
all factories on it share:

- the TCP ports. This is what they run into first.
- the Docker daemon, with the names of its containers, networks and images.
- `/tmp`, for a program that names it itself, and the caches of the build tools. `TMPDIR` is a folder of each run alone.
- the programs, settings and sign-ins of the user that they run as.

So tests have to keep out of each other's way:

- **A server takes a free port itself.** The test tells it to listen on port 0. The system gives it a free one, the server
  prints which, and the test reads that. A test that looks for a free port first and hands it to the server can lose it
  in between.
- **A container gets a port below the range that the system gives out by itself.** Docker needs the number beforehand. On
  Linux the range begins with the first number in `/proc/sys/net/ipv4/ip_local_port_range`, often 32768. A port below it is
  not given to a server that asked for any. Another test may still take it first: when Docker says that it is taken, try
  another one, a few times and not for ever.
- **Names are made anew for each run**, for containers, databases and folders. What a test starts, it ends.
