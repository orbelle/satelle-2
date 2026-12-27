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
they do not pay for a few short steps. See [What a remote is](#what-a-remote-is) below, [Remotes](RUN.md#remotes) and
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
| A user | One with a home folder that it can write, and a temporary folder. Satelle keeps what belongs to the user in `~/.config/satelle`, or under `XDG_CONFIG_HOME`, and refuses a place inside a factory. |
| A disk | A local one that takes file locks, and no network drive. It holds the factory, its repositories and a worktree for each item. |
| Sign-in to the server | One of these: a person confirms it in the browser, for `satelle login URL` or `satelle login --device URL`; a key; or a pass together with its `SATELLE_REMOTE`. With a key the clock must be within one minute of the server's. See [Sign a machine in](RUN.md#sign-a-machine-in). |
| Access to git | It clones and fetches the factory and each repository without a question. The address holds no sign-in: git asks its own credential helper, or uses an ssh key. A machine started with `satelle worker --start` needs neither for the git server of its factory when it is given `SATELLE_GIT_TOKEN`, or when the server gives it its git tokens, see [Without a git token](RUN.md#without-a-git-token). An address for ssh needs the ssh client, which the worker image does not have, and the server of git must be known to it. A repository without a git remote is worked on by the prime only. |
| Addresses that it reaches | The server, over https unless it is on the machine itself; the address for machines, when the server names another one; and the git addresses of the factory and its repositories. Nothing has to come in. |

On each machine that was started with `satelle worker --start`, Satelle gives `SATELLE_GIT_TOKEN` to git. It goes over
https and only to the host of `SATELLE_FACTORY_URL`, and no credential helper is needed for it. A repository at another
server needs an access of its own. While the variable is set, the server is not asked for a token. On a machine that was
not started so, the variable does nothing for git: give git its access yourself.

**Memory and disk.** Measured are the figures under [What loads a machine](#what-loads-a-machine), and the size of the
worker image, see [In a container service](RUN.md#in-a-container-service). The least memory and the least disk that a
machine needs were not measured. The clones, the tools, a worktree for each item at once, and what the agents and the
commands use come on top of the image.

### What only some work needs

A machine without one of these still does its other work.

| Need | What a machine without it does not get |
|---|---|
| An agent program, signed in by a person or with the variables of `agents.NAME.sign_in`, and the addresses that it calls | The steps, gates and reviews of that agent. Where the program is there and only not signed in, its `agents.NAME.fallback` does them, if that works there. |
| The right to push to a repository | A machine started with `satelle worker --start` tries it by itself. When it only reads, it gets the gates and the commands without `writes`, and no step of an agent and no command with `writes`. When it cannot even read, it gets nothing in that repository. On a machine that joined in another way the right is not tried beforehand: unless that machine is prime, a result whose commit it cannot push does not count, and the work is done again. |
| The right of its person in the factory: `manage` to `lead`, `change` to `work`, `contribute` to `own` | Without `manage` it is never prime. With `contribute` alone it gets only the work of stories that its person contributes to, and no secret. With less it gets no work. See [Sign a machine in](RUN.md#sign-a-machine-in). |
| `user.name` and `user.email` of git | No work is kept away, but a script that commits or merges fails. `satelle doctor` names what is not set. The worker image has both. |
| `tar`, and `xz` for an archive that is packed with it | Satelle cannot install a tool that comes as such an archive. The work that needs the tool does not come. |
| For [the service](RUN.md#the-service): systemd of the user or launchd, a login shell that says its PATH, and leave to start at boot | Without systemd or launchd the service cannot be set up, and `satelle serve` does all the work. Until the login shell says its PATH, the service works for no factory. Without the leave it starts only when the user signs in, and may end with the session. |
| ssh to the machine without a password | Nothing. Only `satelle worker MACHINE` needs it, to set the machine up. |
| The address of the releases: GitHub, or the one in `SATELLE_RELEASE_BASE` | Nothing, as long as its release can read the applied commit. Only the install, `satelle update` and `machine.follow_prime` need it. A machine whose release is too old for that commit gets no work until it has a newer one. |
| A folder of the program `satelle` that the user can write, on a file system that takes hard links | The same as in the row above: `satelle update` and `machine.follow_prime` change nothing and say why. The install script needs no hard link. |
| A port that can be reached from outside | Nothing. It is there only for whoever asks [whether a worker is well](RUN.md#whether-a-worker-is-well), where `SATELLE_HEALTH_PORT` is set. |

### What the factory itself names

What one factory needs beyond this stays in that factory, and is not listed here:

- **The programs of [tools.toml](SUBSTRATE.md#toolstoml)**, each in the version that is named there, and the addresses that
  they come from. A machine that lacks one gets no script and no agent that may run scripts. A tool that is also the
  program of an agent keeps no script away.
- **The programs of `secrets.NAME.command`**, with a sign-in of their own where they need one. A machine on which one gives
  nothing gets no step and no gate that names this secret.
- **What the scripts call and no file of the factory names**, such as docker, a browser, a database or an address. Satelle
  cannot see that it is missing, so the step or gate names a label. See
  [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).
- **A load that can be read.** Satelle reads it in `/proc`, so on Linux alone. A measure that cannot be read does not
  count, so where none can, no limit holds the machine back. Give such a machine a number with `max_stories`, or it takes
  one more each time that all its places have been taken for a while. See
  [How many items a machine takes](SUBSTRATE.md#how-many-items-a-machine-takes).

### What Satelle does by itself

`satelle worker --start` is given `SATELLE_SERVER`, `SATELLE_FACTORY_URL`, `SATELLE_FACTORY`, which the worker image sets,
and a key in `SATELLE_AGENT_SIGNIN_KEY`, or a pass on its standard input together with `SATELLE_REMOTE`. The table under
[A worker in a container](RUN.md#a-worker-in-a-container) says what each is. From there on it does this, and nobody sets it
up beforehand:

1. It signs in, clones the factory and joins it. It hands the role of prime back, unless `SATELLE_DOES` is `lead`. When
   it was given roles, with `SATELLE_CAN_RUN` or in `machines.toml`, they decide instead: it hands the role back unless
   `orchestrator` is among them and its key may lead. Each of these is tried again until it works. Without
   `SATELLE_GIT_TOKEN`, and where git is not signed in otherwise, it asks the server for a token each time that git
   needs one, from this first clone on. See [Without a git token](RUN.md#without-a-git-token).
2. It clones each repository that has `repositories.NAME.url`, and installs the programs of `tools.toml`, in up to three
   attempts. What is still missing then keeps only the work away that needs it.
3. It goes on as `satelle serve`, so it needs no service. It records for the agent programs that they may trust the folders
   in which they work.
4. It checks its agents, tools, repositories and access to git, and takes work only after that.

It does not install `satelle` or git, and signs no agent program in. It gives git no access but the tokens of the server.
It installs an agent program only when `tools.toml` lists it.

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

1. **The most stories of a machine.** `max_stories` is how many a machine takes at once. Without it, or with `-1`, the
   load decides: a machine begins with one, and takes one more only while all its places are taken and it is within the
   limits of its load. Leave it so at first, and give a number to a machine that shall never take more. `max_stories`
   in `machines.toml` is the most, for all machines or as `machines.NAME.max_stories` for one, and the running setting
   moves within it. A program from before cannot read `machines.toml` with this key: update every machine, then the
   server, and only then write it. `parallel.limit` is the most of the whole factory. With the table `parallel` in
   `satelle.toml` you may leave it out: then each machine that joins adds its own places. See [Change how much
   runs](RUN.md#change-how-much-runs).
2. **The type of a machine.** A machine takes fewer items while it is busy, with a number as with `-1`. `machine_type` says
   by which limits: `dedicated` for a machine that only processes stories, and `balanced`, which holds where nothing is
   said, for one that you also use.

   | It takes one story less after 1 minute | `balanced` | `dedicated` |
   |---|---|---|
   | above this use of the processors | 85 % | no limit |
   | below this free memory | 10 % | 10 % |
   | above this CPU pressure | 30 | 60 |
   | above this io pressure | 10 | 10 |

   It takes one more after 1 minute within them all.

   ```sh
   satelle setting machine_type=dedicated --machine nuc "It only does stories"
   ```

   `machine_type` in `machines.toml` says it for all machines, and `machines.NAME.machine_type` for one. A machine that a
   script starts has no name beforehand, so it says its type itself: start its worker with
   `SATELLE_MACHINE_TYPE=dedicated`. See [How many items a machine
   takes](SUBSTRATE.md#how-many-items-a-machine-takes).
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
5. **What each machine can run.** A file of `.satelle/workflows` lists the roles of the factory in `can_run.roles`, and a
   step or a gate names the one that it needs. `machines.NAME.can_run` in `machines.toml` gives a machine one or more of
   them, and then it gets only their work. So a machine can be kept for tests:

   ```toml
   [machines.nuc]
   can_run = ["tester"]
   ```

   A machine that a script starts has no name beforehand, so it says its roles itself: start its worker with
   `SATELLE_CAN_RUN=tester`. A machine without either gets the work of every role. One whose roles lack `orchestrator`
   hands the role of prime back. Releases up to 2.3.270 cannot read these keys and do not know the variable. The first one
   that has them is the first whose `satelle status` calls the machine that hands out the work orchestrator. Update every
   machine and the server first, and only then write them. See
   [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).
6. **Labels, which `can_run` takes the place of.** They are still read. A remote has labels, `remotes.NAME.labels`, and
   so can a machine that joined by itself, `machines.NAME.labels`. A step or a gate names the ones that it needs,
   `steps.NAME.labels` or `gates.NAME.labels`. `steps.NAME.label_wait` says after how long it may go to any other
   machine. A step that names none goes to every machine that can run its role: no label of a machine keeps other work
   away from it. See [Which machine a step goes to](SUBSTRATE.md#which-machine-a-step-goes-to).

## How a busy machine shows

| Sign | Where to look first | It is busy and not broken when |
|---|---|---|
| Tests that fail only now and then | `satelle log ID`: did the check pass and fail for the same revision? `satelle log ID --json` names the revision of each run. | other checks ran at that time, and it passes when nothing runs beside it. Of 532 tested revisions in the factory above, 15 had both results. |
| Checks that run out of time | `satelle log ID`: the reason says `the limit of 20m ran out`. Compare it with `gates.NAME.limit` or `steps.NAME.limit`, and with how long the check took before. | the same check is well within its limit when it runs alone. |
| Memory moved to disk, and everything slow | `satelle status` on that machine: `free memory`, `memory pressure` and `io pressure` under `load`. For another machine, open its row on the page Status, at Load. | the pressure falls when fewer items run. Lower `max_stories` there. |
| `address already in use` | `satelle log ID`: the reason of the check names the port. Then see what else ran on that machine. | it passes when it runs again. The test asks for a fixed port, or lost a race for one: see the next part. Of 99 test checks that did not pass in the factory above, 4 said this. |
| Work that is ready does not start | `satelle status`: the row of each machine says how many items it takes, of how many, and why. | the reason is a limit of the load. With `machine.room_after` set, the page Active says "short of room". |

It is broken and not busy when it also fails with nothing beside it, when `satelle status` lists something under
"machines lack", or when `satelle doctor` names a fault. More room does not help then.

A longer limit hides a busy machine and does not mend it. First let fewer items run there, and then look at the limit.

## What factories and stories share

The files of each story are in a worktree of their own. The machine is not divided. Apart from the load, all stories of
all factories on it share:

- the TCP ports. This is what they run into first.
- the Docker daemon, with the names of its containers, networks and images.
- the temporary folder, and the caches of the build tools.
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

## What a remote is

To Satelle a remote is three scripts that you bring: one that checks whether a machine is there, one that starts it and
one that stops it. Satelle runs them, reads their exit codes, and gives work to the machine that joins. It has no hosting
of its own and no say over yours: what the machine is, where it stands and what it costs are between you and your scripts.
[remotes.toml](SUBSTRATE.md#remotestoml) has all keys, and [Remotes](SUBSTRATE.md#remotes) what the scripts are given.

This example is a Linux machine that you reach with `ssh box`. It needs no provider and no store of secrets: without
`remotes.NAME.key` Satelle gives `start` a pass that is good once.

`.satelle/remotes.toml`:

```toml
[remotes.box]
check = "box-check"
start = "box-start"
stop = "box-stop"
limit = 1
after = "2m"
idle = "10m"
life = "8h"
silent = "15m"
every = "1m"
script_time = "5m"
tries = 3
```

`.satelle/scripts/box-start`:

```sh
#!/bin/sh
set -eu
printf '%s\n' "$SATELLE_AGENT_SIGNIN_PASS" | ssh box "
	set -eu
	mkdir -p satelle/$SATELLE_REMOTE
	cd satelle/$SATELLE_REMOTE
	if [ -s pid ] && kill -0 \$(cat pid) 2> /dev/null; then exit 0; fi
	export SATELLE_REMOTE='$SATELLE_REMOTE' SATELLE_SERVER='$SATELLE_SERVER'
	export SATELLE_FACTORY_URL='$SATELLE_FACTORY_URL' SATELLE_FACTORY=\$PWD/factory
	exec 3<&0
	nohup satelle worker --start <&3 > log 2>&1 &
	echo \$! > pid
"
```

`.satelle/scripts/box-check`:

```sh
#!/bin/sh
ssh box "[ -s satelle/$SATELLE_REMOTE/pid ] && kill -0 \$(cat satelle/$SATELLE_REMOTE/pid)"
code=$?
[ "$code" -ne 255 ] || exit 75
exit "$code"
```

`.satelle/scripts/box-stop`:

```sh
#!/bin/sh
ssh box "
	cd satelle/$SATELLE_REMOTE 2> /dev/null || exit 0
	if [ -s pid ]; then
		pid=\$(cat pid)
		kill \$pid 2> /dev/null
		while kill -0 \$pid 2> /dev/null; do sleep 1; done
	fi
	cd .. && rm -rf $SATELLE_REMOTE
" || exit 75
```

Here `limit` is the most machines that there may be at once, and one is there. A commit that changes it counts from its
apply. To have fewer for a while, set the running setting `remotes.NAME.limit`, which cannot be above it.

Make the scripts executable, commit and apply them. Then one can be started:

```sh
satelle remote start box
```

- The pass goes over the standard input alone. It is in no argument and no file on that machine, where others could
  read it.
- `box-start` leaves a worker that already runs as it is, so a second start makes no second one.
- When ssh fails, `box-check` and `box-stop` end with 75: it cannot be told, and Satelle tries again.
- Each worker has a folder of its own there, `satelle/ID`, with its log. `box-stop` takes it away with all that is in it.
- That machine needs what is under [What a machine needs](#what-a-machine-needs), with the programs where `ssh box` finds
  them. `ssh box` must work without a question. Use a user of its own there, with nothing else to lose.
- The worker must outlive the ssh session that started it. An administrator allows that once with
  `sudo loginctl enable-linger NAME`, where NAME is that user.
- For the steps of an agent see [What only some work needs](#what-only-some-work-needs). As it stands, the machine gets
  the work of every role. With `SATELLE_CAN_RUN=tester` among the variables that `box-start` exports it gets only the
  steps and gates of that role.
- A machine that is switched off between uses is switched on by a command of yours before the ssh line in `box-start`, and
  off after it in `box-stop`.
